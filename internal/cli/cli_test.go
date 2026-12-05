package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/CalebFenton/planectl/internal/plane"
)

// testdata/work-item.json is one result of a real list call, with
// description_binary removed:
//
//	curl -H "X-API-Key: $KEY" "$URL/api/v1/workspaces/$WS/projects/$P/work-items/?expand=state,labels,assignees,project,parent&per_page=1"
//
// Fixtures are copies of it, so field names and shapes are Plane's own.
func workItem(t *testing.T, project map[string]any, seq int, created time.Time) map[string]any {
	t.Helper()
	data, err := os.ReadFile("testdata/work-item.json")
	if err != nil {
		t.Fatal(err)
	}
	var item map[string]any
	if err := json.Unmarshal(data, &item); err != nil {
		t.Fatal(err)
	}
	item["id"] = fmt.Sprintf("%s-id-%d", project["identifier"], seq)
	item["sequence_id"] = seq
	item["name"] = fmt.Sprintf("item %d", seq)
	item["project"] = project
	item["created_at"] = created.Format(time.RFC3339Nano)
	item["updated_at"] = created.Format(time.RFC3339Nano)
	return item
}

func project(identifier string) map[string]any {
	return map[string]any{"id": identifier + "-pid", "identifier": identifier, "name": identifier, "archived_at": nil}
}

type fakePlane struct {
	mu       sync.Mutex
	projects []map[string]any
	items    []map[string]any
	labels   []map[string]any
	patches  []map[string]any
	writes   []string // method and path of every request that is not a GET
}

func page(results any) map[string]any {
	return map[string]any{"results": results, "next_page_results": false, "next_cursor": ""}
}

func (f *fakePlane) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Method != http.MethodGet {
		f.writes = append(f.writes, r.Method+" "+r.URL.Path)
	}
	if !strings.HasSuffix(r.URL.Path, "/") {
		http.Redirect(w, r, r.URL.Path+"/", http.StatusMovedPermanently)
		return
	}
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/workspaces/ws/"), "/"), "/")
	var out any
	switch {
	case r.Method == http.MethodGet && len(parts) == 1 && parts[0] == "projects":
		out = page(f.projects)
	case r.Method == http.MethodGet && len(parts) == 3 && parts[2] == "labels":
		out = page(f.labels)
	case r.Method == http.MethodGet && len(parts) == 3 && parts[2] == "cycles":
		out = page([]any{})
	case r.Method == http.MethodGet && len(parts) == 3 && parts[2] == "work-items":
		var items []map[string]any
		for _, it := range f.items {
			if it["project"].(map[string]any)["id"] == parts[1] {
				items = append(items, it)
			}
		}
		// Newest first: the fake ignores order_by.
		slices.SortFunc(items, func(a, b map[string]any) int {
			return strings.Compare(b["created_at"].(string), a["created_at"].(string))
		})
		out = page(items)
	case len(parts) == 2 && parts[0] == "work-items":
		out = f.find(func(it map[string]any) bool {
			return fmt.Sprintf("%s-%v", it["project"].(map[string]any)["identifier"], it["sequence_id"]) == parts[1]
		})
	case r.Method == http.MethodGet && len(parts) == 4 && parts[2] == "work-items":
		out = f.find(func(it map[string]any) bool { return it["id"] == parts[3] })
	case r.Method == http.MethodPatch && len(parts) == 4 && parts[2] == "work-items":
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f.patches = append(f.patches, body)
		out = f.find(func(it map[string]any) bool { return it["id"] == parts[3] })
	}
	if out == nil {
		http.NotFound(w, r)
		return
	}
	_ = json.NewEncoder(w).Encode(out)
}

func (f *fakePlane) find(match func(map[string]any) bool) any {
	for _, it := range f.items {
		if match(it) {
			return it
		}
	}
	return nil
}

// run executes planectl against srv, given with the trailing slash people
// paste, and returns what it printed.
func run(t *testing.T, srv *httptest.Server, args ...string) (string, error) {
	t.Helper()
	return runAgainst(t, srv.URL+"/", "k", "ws", args...)
}

func runAgainst(t *testing.T, url, key, workspace string, args ...string) (string, error) {
	t.Helper()
	t.Setenv("PLANECTL_CONFIG", filepath.Join(t.TempDir(), "config.json"))
	t.Setenv("PLANE_URL", url)
	t.Setenv("PLANE_API_KEY", key)
	t.Setenv("PLANE_WORKSPACE", workspace)
	root := NewRoot()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(io.Discard)
	root.SetArgs(args)
	err := root.ExecuteContext(context.Background())
	return out.String(), err
}

func TestIssueListMergesProjectsNewestFirst(t *testing.T) {
	old, newer := project("OLD"), project("NEW")
	f := &fakePlane{projects: []map[string]any{old, newer}}
	start := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 1; i <= 60; i++ {
		f.items = append(f.items, workItem(t, old, i, start.Add(time.Duration(i)*time.Hour)))
	}
	f.items = append(f.items, workItem(t, newer, 1, start.AddDate(6, 0, 0)))
	srv := httptest.NewServer(f)
	defer srv.Close()

	out, err := run(t, srv, "issue", "list", "--json", "--limit", "3")
	if err != nil {
		t.Fatal(err)
	}
	var got []IssueView
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, v := range got {
		ids = append(ids, v.Identifier)
	}
	if want := "NEW-1,OLD-60,OLD-59"; strings.Join(ids, ",") != want {
		t.Fatalf("got %v, want %s: the newest item of a later project first", ids, want)
	}
}

func TestIssueGetShowsNamesAndMarkdown(t *testing.T) {
	dev := project("DEV")
	f := &fakePlane{projects: []map[string]any{dev}}
	f.items = append(f.items, workItem(t, dev, 2, time.Now()))
	srv := httptest.NewServer(f)
	defer srv.Close()

	out, err := run(t, srv, "issue", "get", "dev-2", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var v IssueView
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatal(err)
	}
	if v.Identifier != "DEV-2" || v.Parent != "DEV-1" || v.State.Name != "Backlog" ||
		!slices.Equal(v.Labels, []string{"bug"}) || len(v.Assignees) != 1 || v.Assignees[0].Email != "caleb@example.com" ||
		v.Description != "Hello **world**" || v.URL != srv.URL+"/ws/browse/DEV-2/" {
		t.Fatalf("got %+v", v)
	}
}

func TestIssueUpdateSendsOnlyTheChangesAsked(t *testing.T) {
	dev := project("DEV")
	f := &fakePlane{projects: []map[string]any{dev}, labels: []map[string]any{
		{"id": "cd2754b5-7ae1-4166-95b0-3efd20bdc83a", "name": "bug"}, {"id": "ui-id", "name": "ui"},
	}}
	f.items = append(f.items, workItem(t, dev, 2, time.Now()))
	srv := httptest.NewServer(f)
	defer srv.Close()

	_, err := run(t, srv, "issue", "update", "DEV-2", "--assignee", "none", "--parent", "none",
		"--target-date", "none", "--description", "", "--add-label", "ui", "--remove-label", "bug")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.patches) != 1 {
		t.Fatalf("sent %d PATCH requests, want 1", len(f.patches))
	}
	want := map[string]any{
		"assignees": []any{},
		// Plane rejects "" for a description; "<p></p>" is its empty value.
		"description_html": "<p></p>",
		"labels":           []any{"ui-id"},
		"parent":           nil,
		"target_date":      nil,
	}
	if !reflect.DeepEqual(f.patches[0], want) {
		t.Fatalf("PATCH body\n got %v\nwant %v", f.patches[0], want)
	}
}

func TestNothingIsWrittenWhenANameDoesNotResolve(t *testing.T) {
	dev := project("DEV")
	f := &fakePlane{projects: []map[string]any{dev}}
	f.items = append(f.items, workItem(t, dev, 2, time.Now()))
	srv := httptest.NewServer(f)
	defer srv.Close()
	for _, args := range [][]string{
		{"issue", "create", "-P", "DEV", "-t", "new", "--cycle", "Typo"},
		{"issue", "update", "DEV-2", "-t", "renamed", "--cycle", "Typo"},
		{"issue", "update", "DEV-2", "-t", "renamed", "--description-file", ""},
	} {
		if _, err := run(t, srv, args...); err == nil {
			t.Errorf("%v succeeded, want an error", args)
		}
	}
	if len(f.writes) > 0 {
		t.Fatalf("sent %v; a command that fails on its arguments must change nothing", f.writes)
	}
}

func TestUnknownSubcommandFails(t *testing.T) {
	for _, args := range [][]string{{"issue", "delete", "DEV-1"}, {"label", "rm", "bug"}} {
		if _, err := runAgainst(t, "", "", "", args...); err == nil || !strings.Contains(err.Error(), "unknown command") {
			t.Errorf("%v: err = %v, want unknown command", args, err)
		}
	}
}

func TestOfflineCommandsWorkUnconfigured(t *testing.T) {
	for _, args := range [][]string{{"help"}, {"issue", "--help"}, {"completion", "bash"}, {"auth", "logout"}} {
		if _, err := runAgainst(t, "", "", "", args...); err != nil {
			t.Errorf("%v: %v", args, err)
		}
	}
	if _, err := runAgainst(t, "", "", "", "issue", "list"); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Errorf("issue list unconfigured: err = %v, want not configured", err)
	}
}

func TestEmptyListsPrintEmptyArrays(t *testing.T) {
	srv := httptest.NewServer(&fakePlane{projects: []map[string]any{project("DEV")}})
	defer srv.Close()
	for _, args := range [][]string{{"issue", "list", "-j"}, {"label", "list", "-P", "DEV", "-j"}} {
		out, err := run(t, srv, args...)
		if err != nil || out != "[]\n" {
			t.Errorf("%v printed %q, %v; want []", args, out, err)
		}
	}
}

func TestIssueFilter(t *testing.T) {
	var done, open plane.Issue
	for target, data := range map[*plane.Issue]string{
		&done: `{"state":{"id":"s","name":"Done","group":"completed"},"priority":"high","assignees":[],"labels":[]}`,
		&open: `{"state":{"id":"s","name":"In Progress","group":"started"},"priority":"low",
			"assignees":[{"id":"u1"}],"labels":[{"id":"l1","name":"Bug"},{"id":"l2","name":"ui"}]}`,
	} {
		if err := json.Unmarshal([]byte(data), target); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name       string
		f          issueFilter
		done, open bool
	}{
		{"default hides completed", issueFilter{}, false, true},
		{"include completed", issueFilter{includeCompleted: true}, true, true},
		{"state name shows completed", issueFilter{states: []string{"done"}}, true, false},
		{"state id", issueFilter{states: []string{"s"}}, true, true},
		{"state group", issueFilter{groups: []string{"started"}}, false, true},
		{"priority", issueFilter{includeCompleted: true, priority: "high"}, true, false},
		{"assignee", issueFilter{includeCompleted: true, assigneeID: "u1"}, false, true},
		{"unassigned", issueFilter{includeCompleted: true, unassigned: true}, true, false},
		{"labels are all required", issueFilter{labels: []string{"bug", "ui"}}, false, true},
		{"label id", issueFilter{labels: []string{"l2"}}, false, true},
		{"missing label", issueFilter{labels: []string{"bug", "api"}}, false, false},
	}
	for _, c := range cases {
		if got := c.f.keep(done); got != c.done {
			t.Errorf("%s: keep(done) = %v", c.name, got)
		}
		if got := c.f.keep(open); got != c.open {
			t.Errorf("%s: keep(open) = %v", c.name, got)
		}
	}
}
