package plane

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// testClient answers every request with h, in memory, so the client's
// timers run on synctest's clock.
func testClient(h http.HandlerFunc) *Client {
	c := New("http://plane.test/", "k", "ws")
	c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		h(rec, r)
		return rec.Result(), nil
	})
	return c
}

func threePages(requests *int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		*requests++
		p := map[string]any{"next_page_results": true}
		switch r.URL.Query().Get("cursor") {
		case "":
			p["results"], p["next_cursor"] = []map[string]string{{"id": "1"}, {"id": "2"}}, "100:1:0"
		case "100:1:0":
			p["results"], p["next_cursor"] = []map[string]string{{"id": "3"}, {"id": "4"}}, "100:2:0"
		default:
			p["results"], p["next_page_results"] = []map[string]string{{"id": "5"}}, false
		}
		_ = json.NewEncoder(w).Encode(p)
	}
}

func TestListReadsEveryPage(t *testing.T) {
	var requests int
	c := testClient(threePages(&requests))
	states, err := c.States(context.Background(), "p")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, s := range states {
		ids = append(ids, s.ID)
	}
	if strings.Join(ids, ",") != "1,2,3,4,5" || requests != 3 {
		t.Fatalf("got ids %v in %d requests, want 1-5 in 3", ids, requests)
	}
}

func TestIssuesStopsFetchingWhenTheCallerStops(t *testing.T) {
	var requests int
	c := testClient(threePages(&requests))
	var got []string
	for is, err := range c.Issues(context.Background(), "p", "-created_at") {
		if err != nil {
			t.Fatal(err)
		}
		if got = append(got, is.ID); len(got) == 3 {
			break
		}
	}
	if requests != 2 {
		t.Fatalf("read %v in %d requests, want 2: the third page was not needed", got, requests)
	}
}

func TestEmptyListEncodesAsEmptyArray(t *testing.T) {
	c := testClient(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"results":[],"next_page_results":false}`)
	})
	labels, err := c.Labels(context.Background(), "p")
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(labels); string(b) != "[]" {
		t.Fatalf("empty list encodes as %s, want []", b)
	}
}

func TestRetriesRateLimitAsRetryAfterSays(t *testing.T) {
	cases := map[string]struct {
		header string
		want   time.Duration
	}{
		"seconds":   {"7", 7 * time.Second},
		"http date": {"", 45 * time.Second}, // filled in inside the bubble
		"capped":    {"86400", maxRetryWait},
		"absent":    {"", time.Second},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				if name == "http date" {
					tc.header = time.Now().Add(45 * time.Second).UTC().Format(http.TimeFormat)
				}
				var calls int
				c := testClient(func(w http.ResponseWriter, _ *http.Request) {
					calls++
					if calls == 1 {
						if tc.header != "" {
							w.Header().Set("Retry-After", tc.header)
						}
						w.WriteHeader(http.StatusTooManyRequests)
						return
					}
					fmt.Fprint(w, `{"id":"u"}`)
				})
				start := time.Now()
				u, err := c.Me(context.Background())
				if err != nil || u.ID != "u" {
					t.Fatalf("Me() = %+v, %v", u, err)
				}
				if waited := time.Since(start); waited != tc.want {
					t.Fatalf("waited %v, want %v", waited, tc.want)
				}
			})
		})
	}
}

func TestGivesUpOnRateLimitAfterMaxRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls int
		c := testClient(func(w http.ResponseWriter, _ *http.Request) {
			calls++
			w.WriteHeader(http.StatusTooManyRequests)
		})
		start := time.Now()
		_, err := c.Me(context.Background())
		apiErr, ok := errors.AsType[*APIError](err)
		if !ok || apiErr.Status != http.StatusTooManyRequests || calls != maxRetries+1 {
			t.Fatalf("err = %v after %d calls, want HTTP 429 after %d", err, calls, maxRetries+1)
		}
		if waited, want := time.Since(start), (1+2+4+8+16)*time.Second; waited != want {
			t.Fatalf("waited %v, want %v of exponential backoff", waited, want)
		}
	})
}

func TestCancelStopsARateLimitWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := testClient(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusTooManyRequests)
		})
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		start := time.Now()
		_, err := c.Me(ctx)
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != 5*time.Second {
			t.Fatalf("err = %v after %v, want the deadline after 5s", err, time.Since(start))
		}
	})
}

func TestDoesNotFollowRedirects(t *testing.T) {
	var seen []string
	c := testClient(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.Path)
		http.Redirect(w, r, r.URL.Path+"/", http.StatusMovedPermanently)
	})
	_, err := c.Raw(context.Background(), http.MethodDelete, "workspaces/ws/projects/p", nil, nil)
	apiErr, ok := errors.AsType[*APIError](err)
	if !ok || apiErr.Status != http.StatusMovedPermanently || len(seen) != 1 || !strings.HasSuffix(err.Error(), "; API paths end with /") {
		t.Fatalf("err = %v, requests %v; want one DELETE answered with an HTTP 301 error naming the slash", err, seen)
	}
}

func TestErrorBodyIsCutOnACharacterBoundary(t *testing.T) {
	err := &APIError{Method: "GET", Path: "x/", Status: 500, Body: strings.Repeat("a", 499) + "é"}
	if msg := err.Error(); !utf8.ValidString(msg) || !strings.HasSuffix(msg, "a…") {
		t.Fatalf("message is not cut to valid UTF-8: %q", msg[len(msg)-8:])
	}
}

func TestCommentsAreOldestFirst(t *testing.T) {
	c := testClient(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"results":[
			{"id":"c3","created_at":"2026-12-05T13:42:20Z","actor":{"id":"u","display_name":"caleb"}},
			{"id":"c2","created_at":"2026-12-05T13:42:19Z","actor":"u"},
			{"id":"c1","created_at":"2026-12-05T13:42:18Z","actor":"u"}],"next_page_results":false}`)
	})
	cms, err := c.Comments(context.Background(), "p", "i")
	if err != nil {
		t.Fatal(err)
	}
	if len(cms) != 3 || cms[0].ID != "c1" || cms[2].ID != "c3" || cms[2].Actor.Obj.DisplayName != "caleb" {
		t.Fatalf("got %+v", cms)
	}
}

func TestParseIdentifier(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want Identifier
	}{
		{"ENG-12", Identifier{"ENG", 12}},
		{"eng-12", Identifier{"ENG", 12}},
		{" WEB2-1\n", Identifier{"WEB2", 1}},
		{"MY-PROJ-3", Identifier{"MY-PROJ", 3}},
		{"https://plane.example.com/eng/browse/ENG-12/", Identifier{"ENG", 12}},
		{"http://localhost:8080/eng/browse/eng-7", Identifier{"ENG", 7}},
	} {
		got, err := ParseIdentifier(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("ParseIdentifier(%q) = %v, %v; want %v", tc.in, got, err, tc.want)
		}
	}
	for _, in := range []string{
		"", "ENG", "ENG-", "-12", "ENG-0", "ENG-x", "ENG-+5", "12", "ENG -12", "ENG/2-1",
		"https://plane.example.com/eng/projects/ENG-12/", "https://plane.example.com/eng/browse/",
	} {
		if _, err := ParseIdentifier(in); err == nil {
			t.Errorf("ParseIdentifier(%q) succeeded, want an error", in)
		}
	}
}

func TestExpandableDecodesIDsAndObjects(t *testing.T) {
	var is Issue
	data := `{"state":"s1","project":{"id":"p1","identifier":"ENG"},"assignees":["u1",{"id":"u2","email":"a@b"}],"parent":null}`
	if err := json.Unmarshal([]byte(data), &is); err != nil {
		t.Fatal(err)
	}
	if is.State.ID != "s1" || is.State.Obj != nil {
		t.Errorf("state = %+v, want id s1, not expanded", is.State)
	}
	if is.Project.ID != "p1" || is.Project.Obj == nil || is.Project.Obj.Identifier != "ENG" {
		t.Errorf("project = %+v", is.Project)
	}
	if is.Assignees[0].ID != "u1" || is.Assignees[1].ID != "u2" || is.Assignees[1].Obj.Email != "a@b" {
		t.Errorf("assignees = %+v", is.Assignees)
	}
	if is.Parent.ID != "" || is.Parent.Obj != nil {
		t.Errorf("parent = %+v, want empty", is.Parent)
	}
}

func TestRemovingAWorkItemThatIsNotThereSucceeds(t *testing.T) {
	for status, wantErr := range map[int]bool{http.StatusNotFound: false, http.StatusInternalServerError: true} {
		var got []string
		c := testClient(func(w http.ResponseWriter, r *http.Request) {
			got = append(got, r.Method+" "+r.URL.Path)
			w.WriteHeader(status)
		})
		for _, remove := range []func(context.Context, string, string, string) error{c.RemoveFromCycle, c.RemoveFromModule} {
			if err := remove(context.Background(), "p", "g", "i"); (err != nil) != wantErr {
				t.Errorf("HTTP %d: err = %v, want error %v", status, err, wantErr)
			}
		}
		want := []string{
			"DELETE /api/v1/workspaces/ws/projects/p/cycles/g/cycle-issues/i/",
			"DELETE /api/v1/workspaces/ws/projects/p/modules/g/module-issues/i/",
		}
		if !slices.Equal(got, want) {
			t.Errorf("sent %v, want %v", got, want)
		}
	}
}

func TestCreateIssueReturnsTheWorkItemThatHasTheExternalID(t *testing.T) {
	c := testClient(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v1/workspaces/ws/projects/p/work-items/":
			// Plane's answer when external_source and external_id are taken.
			w.WriteHeader(http.StatusConflict)
			fmt.Fprint(w, `{"error":"Issue with the same external id and external source already exists","id":"first"}`)
		case "GET /api/v1/workspaces/ws/projects/p/work-items/first/":
			fmt.Fprint(w, `{"id":"first","sequence_id":4}`)
		default:
			http.NotFound(w, r)
		}
	})
	is, err := c.CreateIssue(context.Background(), "p", map[string]any{"name": "x", "external_source": "planectl", "external_id": "k"})
	if err != nil || is.ID != "first" || is.SequenceID != 4 {
		t.Fatalf("got %+v, %v; want the work item that has the key", is, err)
	}
}

func TestPathSegmentsAreEscaped(t *testing.T) {
	var got string
	c := testClient(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.EscapedPath()
		fmt.Fprint(w, `{}`)
	})
	if _, err := c.Comment(context.Background(), "p", "i", "../../x?y"); err != nil {
		t.Fatal(err)
	}
	if want := "/api/v1/workspaces/ws/projects/p/work-items/i/comments/..%2F..%2Fx%3Fy/"; got != want {
		t.Fatalf("requested %s, want %s: an id must stay one path segment", got, want)
	}
}
