package plane

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestListFollowsCursorsAndStopsAtLimit(t *testing.T) {
	var requests int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if got := r.Header.Get("X-API-Key"); got != "k" {
			t.Errorf("X-API-Key = %q", got)
		}
		cursor := r.URL.Query().Get("cursor")
		page := map[string]any{"next_page_results": true}
		switch cursor {
		case "":
			page["results"] = []map[string]string{{"id": "1"}, {"id": "2"}}
			page["next_cursor"] = "100:1:0"
		case "100:1:0":
			page["results"] = []map[string]string{{"id": "3"}, {"id": "4"}}
			page["next_cursor"] = "100:2:0"
		default:
			page["results"] = []map[string]string{{"id": "5"}}
			page["next_page_results"] = false
		}
		_ = json.NewEncoder(w).Encode(page)
	}))
	defer srv.Close()
	c := New(srv.URL, "k", "ws")

	all, err := List[State](context.Background(), c, "x/", nil, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 5 || requests != 3 {
		t.Fatalf("got %d items in %d requests, want 5 in 3", len(all), requests)
	}

	requests = 0
	odd := func(s State) bool { return s.ID == "1" || s.ID == "3" || s.ID == "5" }
	some, err := List(context.Background(), c, "x/", nil, 2, odd)
	if err != nil {
		t.Fatal(err)
	}
	if len(some) != 2 || some[1].ID != "3" || requests != 2 {
		t.Fatalf("got %+v in %d requests, want ids 1,3 in 2", some, requests)
	}
}

func TestRetriesRateLimitWithRetryAfter(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if calls <= 2 {
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		fmt.Fprint(w, `{"id":"u"}`)
	}))
	defer srv.Close()
	c := New(srv.URL, "k", "ws")
	var slept []time.Duration
	c.Sleep = func(d time.Duration) { slept = append(slept, d) }

	u, err := c.Me(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if u.ID != "u" || len(slept) != 2 || slept[0] != 7*time.Second {
		t.Fatalf("user %q after sleeps %v; want u after 7s, 7s", u.ID, slept)
	}
}

func TestGivesUpAfterMaxRetries(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	c := New(srv.URL, "k", "ws")
	c.MaxRetries = 2
	var slept []time.Duration
	c.Sleep = func(d time.Duration) { slept = append(slept, d) }

	_, err := c.Me(context.Background())
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusTooManyRequests {
		t.Fatalf("err = %v, want HTTP 429", err)
	}
	// Without Retry-After the wait doubles from one second.
	if len(slept) != 2 || slept[0] != time.Second || slept[1] != 2*time.Second {
		t.Fatalf("slept %v, want [1s 2s]", slept)
	}
}

func TestParseIdentifier(t *testing.T) {
	good := map[string]Identifier{
		"ENG-12":    {"ENG", 12},
		"eng-12":    {"ENG", 12},
		"WEB2-1":    {"WEB2", 1},
		"MY-PROJ-3": {"MY-PROJ", 3},
	}
	for in, want := range good {
		got, err := ParseIdentifier(in)
		if err != nil || got != want {
			t.Errorf("ParseIdentifier(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "ENG", "ENG-", "-12", "ENG-0", "ENG-x", "12"} {
		if _, err := ParseIdentifier(in); err == nil {
			t.Errorf("ParseIdentifier(%q) succeeded, want an error", in)
		}
	}
}

func TestRefDecodesIDsAndExpandedObjects(t *testing.T) {
	var is Issue
	data := `{"state":"s1","project":{"id":"p1","identifier":"ENG"},"assignees":["u1",{"id":"u2","email":"a@b"}],"parent":null}`
	if err := json.Unmarshal([]byte(data), &is); err != nil {
		t.Fatal(err)
	}
	var p Project
	if is.State.ID != "s1" || is.State.As(&State{}) {
		t.Errorf("state = %+v, want id s1 not expanded", is.State)
	}
	if !is.Project.As(&p) || p.Identifier != "ENG" || is.Project.ID != "p1" {
		t.Errorf("project = %+v", is.Project)
	}
	var u User
	if is.Assignees[0].ID != "u1" || !is.Assignees[1].As(&u) || u.Email != "a@b" {
		t.Errorf("assignees = %+v", is.Assignees)
	}
	if is.Parent != nil {
		t.Errorf("parent = %+v, want nil", is.Parent)
	}
}
