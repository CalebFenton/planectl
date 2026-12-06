package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/CalebFenton/planectl/internal/config"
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

// calebID is the assignee in testdata/work-item.json.
const calebID = "3f0c6a52-7d4e-4b8a-9c1e-5a2b8d6f9e01"

var members = []map[string]any{
	{"id": calebID, "email": "caleb@example.com", "display_name": "caleb", "first_name": "Caleb", "last_name": "Fenton", "role": 20},
	{"id": "ada-id", "email": "ada@example.com", "display_name": "ada", "first_name": "Ada", "last_name": "", "role": 15},
}

// fakePlane answers the requests planectl sends the way Plane does:
// paths end with a slash, lists are cursor pages ordered by order_by, and
// anything else is 404.
type fakePlane struct {
	mu       sync.Mutex
	projects []map[string]any
	items    []map[string]any
	labels   []map[string]any
	states   []map[string]any
	cycles   []map[string]any
	comments []map[string]any
	// projectMembers answers every project's member list.
	projectMembers []map[string]any
	patches        []map[string]any
	posts          []map[string]any // body of every POST
	lists          []string         // query of every work item list request
	writes         []string         // method and path of every request that is not a GET
}

// page is one page of a list, as Plane's cursor pagination answers it.
func page(results []map[string]any, next string) map[string]any {
	if results == nil {
		results = []map[string]any{}
	}
	return map[string]any{"results": results, "next_page_results": next != "", "next_cursor": next}
}

func (f *fakePlane) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Method != http.MethodGet {
		f.writes = append(f.writes, r.Method+" "+r.URL.Path)
	}
	if r.Method == http.MethodPost {
		data, err := io.ReadAll(r.Body)
		var body map[string]any
		if err == nil && len(data) > 0 {
			err = json.Unmarshal(data, &body)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f.posts = append(f.posts, body)
		r.Body = io.NopCloser(bytes.NewReader(data))
	}
	if !strings.HasSuffix(r.URL.Path, "/") {
		http.Redirect(w, r, r.URL.Path+"/", http.StatusMovedPermanently)
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/api/v1/users/me/" {
		_ = json.NewEncoder(w).Encode(members[0])
		return
	}
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/workspaces/ws/"), "/"), "/")
	route := r.Method + " " + strings.Join(parts, "/")
	var out any
	switch {
	case route == "GET members":
		out = members
	case route == "GET projects":
		out = page(f.projects, "")
	case route == "POST projects":
		created := maps.Clone(f.posts[len(f.posts)-1])
		created["id"] = "new-pid"
		out = created
	case r.Method == http.MethodGet && len(parts) == 3 && parts[2] == "project-members-lite":
		out = page(f.projectMembers, "")
	case r.Method == http.MethodPost && len(parts) == 3 && parts[2] == "members":
		out = map[string]any{}
	case r.Method == http.MethodGet && len(parts) == 3 && parts[2] == "archived-cycles":
		out = page(nil, "")
	case r.Method == http.MethodGet && len(parts) == 3 && parts[2] == "labels":
		out = page(f.labels, "")
	case r.Method == http.MethodGet && len(parts) == 3 && parts[2] == "states":
		out = page(f.states, "")
	case r.Method == http.MethodGet && len(parts) == 3 && parts[2] == "cycles":
		out = page(f.cycles, "")
	case r.Method == http.MethodGet && len(parts) == 3 && parts[2] == "work-items":
		f.lists = append(f.lists, r.URL.RawQuery)
		out = f.list(parts[1], r.URL.Query())
	case r.Method == http.MethodGet && len(parts) == 2 && parts[0] == "work-items":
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
	case r.Method == http.MethodPost && len(parts) == 5 && parts[2] == "cycles" && parts[4] == "cycle-issues":
		out = []any{}
	case r.Method == http.MethodDelete && len(parts) == 6 && parts[2] == "cycles" && parts[4] == "cycle-issues":
		w.WriteHeader(http.StatusNoContent)
		return
	case r.Method == http.MethodPost && len(parts) == 5 && parts[2] == "work-items" && parts[4] == "comments":
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		// Plane returns the new comment's actor as an id.
		cm := map[string]any{"id": "c" + strconv.Itoa(len(f.comments)+1), "comment_html": body["comment_html"], "actor": calebID, "created_at": "2026-12-05T13:42:18Z"}
		f.comments = append(f.comments, cm)
		out = cm
	case r.Method == http.MethodGet && len(parts) == 6 && parts[2] == "work-items" && parts[4] == "comments":
		for _, cm := range f.comments {
			if cm["id"] == parts[5] {
				cm = maps.Clone(cm)
				if r.URL.Query().Get("expand") == "actor" {
					cm["actor"] = members[0]
				}
				out = cm
			}
		}
	}
	if out == nil {
		http.NotFound(w, r)
		return
	}
	_ = json.NewEncoder(w).Encode(out)
}

// list answers a work item list: the project's items in order_by order,
// per_page at a time, with the offset as the cursor.
func (f *fakePlane) list(projectID string, q map[string][]string) map[string]any {
	var items []map[string]any
	for _, it := range f.items {
		if it["project"].(map[string]any)["id"] == projectID {
			items = append(items, it)
		}
	}
	key := strings.TrimPrefix(q["order_by"][0], "-")
	slices.SortStableFunc(items, func(a, b map[string]any) int { return strings.Compare(b[key].(string), a[key].(string)) })
	perPage, _ := strconv.Atoi(q["per_page"][0])
	offset := 0
	if c := q["cursor"]; len(c) > 0 {
		offset, _ = strconv.Atoi(c[0])
	}
	end := min(offset+perPage, len(items))
	next := ""
	if end < len(items) {
		next = strconv.Itoa(end)
	}
	return page(items[offset:end], next)
}

func (f *fakePlane) find(match func(map[string]any) bool) any {
	for _, it := range f.items {
		if match(it) {
			return it
		}
	}
	return nil
}

type result struct {
	stdout, stderr string
	code           int
}

// run executes planectl against srv, given with the trailing slash people
// paste.
func run(t *testing.T, srv *httptest.Server, args ...string) result {
	t.Helper()
	return runAgainst(t, srv.URL+"/", "k", "ws", args...)
}

func runAgainst(t *testing.T, url, key, workspace string, args ...string) result {
	t.Helper()
	t.Setenv("PLANECTL_CONFIG", filepath.Join(t.TempDir(), "config.json"))
	t.Setenv("PLANE_URL", url)
	t.Setenv("PLANE_API_KEY", key)
	t.Setenv("PLANE_WORKSPACE", workspace)
	return runWith(context.Background(), args...)
}

// runWith executes planectl with empty stdin.
func runWith(ctx context.Context, args ...string) result {
	var out, errOut bytes.Buffer
	code := execute(ctx, args, strings.NewReader(""), &out, &errOut)
	return result{out.String(), errOut.String(), code}
}

func mustRun(t *testing.T, srv *httptest.Server, args ...string) string {
	t.Helper()
	r := run(t, srv, args...)
	if r.code != 0 {
		t.Fatalf("planectl %s: exit %d: %s", strings.Join(args, " "), r.code, r.stderr)
	}
	return r.stdout
}

func decode[T any](t *testing.T, s string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("%v in %s", err, s)
	}
	return v
}

func TestIssueListMergesProjectsNewestFirstWithoutDescriptions(t *testing.T) {
	old, newer := project("OLD"), project("NEW")
	f := &fakePlane{projects: []map[string]any{old, newer}}
	start := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 1; i <= 60; i++ {
		f.items = append(f.items, workItem(t, old, i, start.Add(time.Duration(i)*time.Hour)))
	}
	f.items = append(f.items, workItem(t, newer, 1, start.AddDate(6, 0, 0)))
	srv := httptest.NewServer(f)
	defer srv.Close()

	out := mustRun(t, srv, "issue", "ls", "--json", "--limit", "3")
	var ids []string
	for _, v := range decode[[]map[string]any](t, out) {
		ids = append(ids, v["identifier"].(string))
		if _, ok := v["description"]; ok {
			t.Errorf("%s has a description; lists leave it out", v["identifier"])
		}
	}
	if want := "NEW-1,OLD-60,OLD-59"; strings.Join(ids, ",") != want {
		t.Fatalf("got %v, want %s: the newest item of a later project first", ids, want)
	}
}

func TestIssueListUpdatedSinceStopsAtTheCutoff(t *testing.T) {
	dev := project("DEV")
	f := &fakePlane{projects: []map[string]any{dev}}
	now := time.Now()
	// 150 work items, one updated each hour back from now: two pages.
	for i := 1; i <= 150; i++ {
		f.items = append(f.items, workItem(t, dev, i, now.Add(-time.Duration(i)*time.Hour+time.Minute)))
	}
	srv := httptest.NewServer(f)
	defer srv.Close()

	got := decode[[]issueSummary](t, mustRun(t, srv, "issue", "list", "--updated-since", "36h", "--limit", "0", "-j"))
	if len(got) != 36 || got[0].Identifier != "DEV-1" || got[35].Identifier != "DEV-36" {
		t.Fatalf("got %d items from %v; want DEV-1 to DEV-36, the ones updated in the last 36 hours", len(got), got[0].Identifier)
	}
	if len(f.lists) != 1 || !strings.Contains(f.lists[0], "order_by=-updated_at") {
		t.Fatalf("list requests %v; want one, ordered by update: the second page is all older than the cutoff", f.lists)
	}
}

func TestIssueGetShowsNamesAndMarkdown(t *testing.T) {
	dev := project("DEV")
	f := &fakePlane{projects: []map[string]any{dev}}
	f.items = append(f.items, workItem(t, dev, 2, time.Now()))
	srv := httptest.NewServer(f)
	defer srv.Close()

	for _, ident := range []string{"dev-2", srv.URL + "/ws/browse/DEV-2/"} {
		v := decode[issueView](t, mustRun(t, srv, "issue", "view", ident, "--json"))
		if v.Identifier != "DEV-2" || v.Parent != "DEV-1" || v.State.Name != "Backlog" || v.State.ID != "631cbfc7-8ea9-4bcf-8bb8-7b9abb59ebd8" ||
			!slices.Equal(v.Labels, []string{"bug"}) || len(v.Assignees) != 1 || v.Assignees[0].Email != "caleb@example.com" ||
			v.Description != "Hello **world**" || v.URL != srv.URL+"/ws/browse/DEV-2/" {
			t.Fatalf("%s: got %+v", ident, v)
		}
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

	mustRun(t, srv, "issue", "update", "DEV-2", "--assignee", "none", "--parent", "none",
		"--target-date", "none", "--description", "", "--add-label", "ui", "--remove-label", "bug")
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

func TestIssueUpdateChangesAssigneesAndStateByGroup(t *testing.T) {
	dev := project("DEV")
	f := &fakePlane{projects: []map[string]any{dev}, states: []map[string]any{
		{"id": "s-todo", "name": "Todo", "group": "unstarted"},
		{"id": "s-done", "name": "Done", "group": "completed"},
		{"id": "s-review", "name": "Review", "group": "started"},
		{"id": "s-doing", "name": "Doing", "group": "started"},
	}}
	f.items = append(f.items, workItem(t, dev, 2, time.Now()))
	srv := httptest.NewServer(f)
	defer srv.Close()

	mustRun(t, srv, "issue", "edit", "DEV-2", "--add-assignee", "ada@example.com", "--state-group", "completed")
	mustRun(t, srv, "issue", "update", "DEV-2", "--remove-assignee", "me")
	want := []map[string]any{
		{"assignees": []any{calebID, "ada-id"}, "state": "s-done"},
		{"assignees": []any{}},
	}
	if !reflect.DeepEqual(f.patches, want) {
		t.Fatalf("PATCH bodies\n got %v\nwant %v: add and remove keep the other assignees", f.patches, want)
	}

	r := run(t, srv, "issue", "update", "DEV-2", "--state-group", "started")
	if r.code != exitUsage || !strings.Contains(r.stderr, "Review, Doing") {
		t.Fatalf("two started states: exit %d, %s; want 2 naming both", r.code, r.stderr)
	}
}

func TestFailedArgumentsChangeNothing(t *testing.T) {
	dev := project("DEV")
	f := &fakePlane{
		projects: []map[string]any{dev},
		states:   []map[string]any{{"id": "s1", "name": "Backlog", "group": "backlog"}, {"id": "s2", "name": "Done", "group": "completed"}},
		labels:   []map[string]any{{"id": "l1", "name": "dup"}, {"id": "l2", "name": "DUP"}},
	}
	f.items = append(f.items, workItem(t, dev, 2, time.Now()), workItem(t, dev, 3, time.Now()))
	srv := httptest.NewServer(f)
	defer srv.Close()
	for _, tc := range []struct {
		args []string
		code int
	}{
		{[]string{"issue", "create", "-P", "DEV", "-t", "new", "--cycle", "Typo"}, exitNotFound},
		{[]string{"issue", "create", "-P", "DEV", "-t", "new", "--label", ""}, exitUsage},
		{[]string{"issue", "create", "-P", "DEV", "-t", "new", "--assignee", ""}, exitUsage},
		{[]string{"issue", "create", "-P", "DEV", "-t", "new", "--state", "Todo", "--state-group", "backlog"}, exitUsage},
		{[]string{"issue", "update", "DEV-2", "-t", "renamed", "--cycle", "Typo"}, exitNotFound},
		{[]string{"issue", "update", "DEV-2", "-t", "renamed", "--description-file", ""}, exitUsage},
		{[]string{"issue", "update", "DEV-2", "-t", "renamed", "--add-label", ""}, exitUsage},
		{[]string{"issue", "update", "DEV-2", "-t", "renamed", "--add-label", "dup"}, exitUsage},
		{[]string{"issue", "update", "DEV-2", "--assignee", ""}, exitUsage},
		{[]string{"issue", "update", "DEV-2", "--assignee", "none,me"}, exitUsage},
		{[]string{"issue", "update", "DEV-2", "--assignee", "me", "--add-assignee", "ada"}, exitUsage},
		{[]string{"issue", "update", "DEV-2", "--target-date", ""}, exitUsage},
		{[]string{"issue", "update", "DEV-2", "--target-date", "tomorrow"}, exitUsage},
		{[]string{"issue", "update", "DEV-2", "--parent", "unassigned"}, exitUsage},
		{[]string{"issue", "update", "DEV-2", "--state-group", "finished"}, exitUsage},
		{[]string{"issue", "update", "DEV-2", "--state", "Closed"}, exitNotFound},
		{[]string{"issue", "update", "DEV-2"}, exitUsage},
		{[]string{"issue", "batch-update", "DEV-2", "DEV-9", "--state", "Done"}, exitNotFound},
		{[]string{"issue", "batch-update", "DEV-2", "DEV-3", "--state", "Done", "--dry-run"}, 0},
		{[]string{"issue", "create", "-P", "DEV", "-t", "new", "--dry-run"}, 0},
		{[]string{"issue", "delete", "DEV-2"}, exitUsage},
		{[]string{"issue", "list", "--state", ""}, exitUsage},
		{[]string{"issue", "list", "--updated-since", "lately"}, exitUsage},
		{[]string{"issue", "search", "x", "--limit", "-1"}, exitUsage},
		{[]string{"project", "create", "Dev", "-i", "THIRTEENCHARS"}, exitUsage},
		{[]string{"project", "create", "Dev", "-i", "D2", "--lead", "nobody"}, exitNotFound},
		{[]string{"project", "update", "DEV"}, exitUsage},
		{[]string{"project", "delete", "DEV"}, exitUsage},
		{[]string{"project", "member", "add", "me", "nobody", "-P", "DEV"}, exitNotFound},
		{[]string{"project", "member", "add", "me", "-P", "DEV", "--role", "owner"}, exitUsage},
		{[]string{"state", "create", "Review", "-P", "DEV"}, exitUsage},
		{[]string{"state", "create", "Review", "-P", "DEV", "--group", "doing"}, exitUsage},
		{[]string{"state", "update", "Done", "-P", "DEV", "--default=false"}, exitUsage},
		{[]string{"cycle", "create", "Sprint", "-P", "DEV", "--start", "2026-12-01"}, exitUsage},
		{[]string{"cycle", "update", "Sprint", "-P", "DEV", "--start", "2026-12-01", "--end", "none"}, exitUsage},
		{[]string{"cycle", "unarchive", "Sprint", "-P", "DEV"}, exitNotFound},
		{[]string{"module", "create", "Billing", "-P", "DEV", "--status", "shipped"}, exitUsage},
		{[]string{"module", "update", "Billing", "-P", "DEV", "--member", "none,me"}, exitUsage},
		{[]string{"module", "update", "Billing", "-P", "DEV", "--target", "soon"}, exitUsage},
	} {
		if r := run(t, srv, tc.args...); r.code != tc.code {
			t.Errorf("%v: exit %d (%s), want %d", tc.args, r.code, strings.TrimSpace(r.stderr), tc.code)
		}
	}
	if len(f.writes) > 0 {
		t.Fatalf("sent %v; a command that fails on its arguments, or is a dry run, must change nothing", f.writes)
	}
}

func TestDryRunPrintsTheRequest(t *testing.T) {
	dev := project("DEV")
	f := &fakePlane{
		projects: []map[string]any{dev},
		states:   []map[string]any{{"id": "s2", "name": "Done", "group": "completed"}},
		cycles:   []map[string]any{{"id": "c1", "name": "Sprint 1"}},
	}
	f.items = append(f.items, workItem(t, dev, 2, time.Now()))
	srv := httptest.NewServer(f)
	defer srv.Close()

	got := decode[map[string]any](t, mustRun(t, srv, "issue", "update", "DEV-2", "--state", "Done", "--cycle", "Sprint 1", "--dry-run"))
	want := map[string]any{
		"dry_run": true, "action": "update", "project": "DEV", "identifier": "DEV-2",
		"fields": map[string]any{"state": "s2"}, "cycle": map[string]any{"add": "c1"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("dry run\n got %v\nwant %v", got, want)
	}
}

func TestProjectCreateTurnsOnCyclesAndModules(t *testing.T) {
	f := &fakePlane{}
	srv := httptest.NewServer(f)
	defer srv.Close()

	mustRun(t, srv, "project", "create", "Engineering", "-i", "eng", "--lead", "ada")
	want := []map[string]any{{
		"name": "Engineering", "identifier": "ENG", "project_lead": "ada-id", "network": float64(2),
		"cycle_view": true, "module_view": true, "intake_view": false,
	}}
	if !reflect.DeepEqual(f.posts, want) {
		t.Fatalf("POST bodies\n got %v\nwant %v: Plane's API turns cycles and modules off unless asked", f.posts, want)
	}
}

func TestProjectMemberAddSkipsMembersAndRefusesRemovedOnes(t *testing.T) {
	dev := project("DEV")
	f := &fakePlane{projects: []map[string]any{dev}, projectMembers: []map[string]any{
		{"id": calebID, "display_name": "caleb", "role": 20, "is_active": true},
	}}
	srv := httptest.NewServer(f)
	defer srv.Close()

	mustRun(t, srv, "project", "member", "add", "me", "ada", "-P", "DEV", "--role", "guest")
	if want := []map[string]any{{"member": "ada-id", "role": float64(5)}}; !reflect.DeepEqual(f.posts, want) {
		t.Fatalf("POST bodies %v, want %v: caleb is a member already", f.posts, want)
	}

	f.posts, f.projectMembers = nil, []map[string]any{{"id": "ada-id", "display_name": "ada", "role": 15, "is_active": false}}
	if r := run(t, srv, "project", "member", "add", "ada", "-P", "DEV"); r.code != exitUsage || !strings.Contains(r.stderr, "web app") {
		t.Fatalf("removed member: exit %d, %s; want 2 pointing to the web app", r.code, r.stderr)
	}
	if len(f.posts) != 0 {
		t.Fatalf("sent %v for a removed member; Plane cannot add one back", f.posts)
	}
}

func TestCycleSwapRemovesBeforeAdding(t *testing.T) {
	dev := project("DEV")
	f := &fakePlane{
		projects: []map[string]any{dev},
		cycles:   []map[string]any{{"id": "c1", "name": "Sprint 1"}, {"id": "c2", "name": "Sprint 2"}},
	}
	f.items = append(f.items, workItem(t, dev, 2, time.Now()))
	srv := httptest.NewServer(f)
	defer srv.Close()

	mustRun(t, srv, "issue", "update", "DEV-2", "--cycle", "Sprint 2", "--remove-cycle", "Sprint 1")
	want := []string{
		"DELETE /api/v1/workspaces/ws/projects/DEV-pid/cycles/c1/cycle-issues/DEV-id-2/",
		"POST /api/v1/workspaces/ws/projects/DEV-pid/cycles/c2/cycle-issues/",
	}
	if !slices.Equal(f.writes, want) {
		t.Fatalf("writes = %v, want %v: add before remove would move the item first and make remove 404", f.writes, want)
	}
}

func TestBatchUpdateChangesEachAndListsThem(t *testing.T) {
	dev := project("DEV")
	f := &fakePlane{projects: []map[string]any{dev}}
	f.items = append(f.items, workItem(t, dev, 2, time.Now()), workItem(t, dev, 3, time.Now()))
	srv := httptest.NewServer(f)
	defer srv.Close()

	got := decode[[]map[string]any](t, mustRun(t, srv, "issue", "batch-update", "DEV-2", "DEV-3", "-r", "low", "-j"))
	if len(f.patches) != 2 || len(got) != 2 || got[0]["identifier"] != "DEV-2" || got[1]["identifier"] != "DEV-3" {
		t.Fatalf("sent %v, printed %v; want one PATCH and one row per work item", f.patches, got)
	}
}

func TestAuthLoginTakesOriginAndWorkspaceFromAPastedURL(t *testing.T) {
	srv := httptest.NewServer(&fakePlane{})
	defer srv.Close()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("PLANECTL_CONFIG", cfgPath)
	t.Setenv("PLANE_URL", "")
	t.Setenv("PLANE_WORKSPACE", "")
	t.Setenv("PLANE_API_KEY", "key-from-env")

	if r := runWith(context.Background(), "auth", "login", srv.URL+"/settings/profile/api-tokens/"); r.code != exitUsage {
		t.Fatalf("a settings URL names no workspace: exit %d, %s; want 2", r.code, r.stderr)
	}
	// stdin is empty, so the key comes from PLANE_API_KEY.
	if r := runWith(context.Background(), "auth", "login", srv.URL+"/ws/browse/DEV-2/"); r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}
	t.Setenv("PLANE_API_KEY", "")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if want := (config.Config{URL: srv.URL, APIKey: "key-from-env", Workspace: "ws"}); cfg != want {
		t.Fatalf("saved %+v, want %+v", cfg, want)
	}
}

func TestAuthStatusWithoutHomeDir(t *testing.T) {
	srv := httptest.NewServer(&fakePlane{})
	defer srv.Close()
	for _, env := range []string{"PLANECTL_CONFIG", "HOME", "XDG_CONFIG_HOME", "AppData"} {
		t.Setenv(env, "")
	}
	t.Setenv("PLANE_URL", srv.URL)
	t.Setenv("PLANE_API_KEY", "k")
	t.Setenv("PLANE_WORKSPACE", "ws")
	r := runWith(context.Background(), "auth", "status", "-j")
	if r.code != 0 {
		t.Fatalf("auth status without $HOME: exit %d: %s", r.code, r.stderr)
	}
	if got := decode[authView](t, r.stdout); got.User.DisplayName != "caleb" || got.Config != "" {
		t.Fatalf("got %+v", got)
	}
}

func TestCommentCreatePrintsItsAuthor(t *testing.T) {
	dev := project("DEV")
	f := &fakePlane{projects: []map[string]any{dev}}
	f.items = append(f.items, workItem(t, dev, 2, time.Now()))
	srv := httptest.NewServer(f)
	defer srv.Close()

	cm := decode[commentView](t, mustRun(t, srv, "comment", "create", "DEV-2", "-b", "hi", "-j"))
	if cm.Author.ID != calebID || cm.Author.DisplayName != "caleb" || cm.Body != "hi" {
		t.Fatalf("comment = %+v; want caleb's, as read back with the author expanded", cm)
	}
}

func TestAPICommandPathHandling(t *testing.T) {
	f := &fakePlane{projects: []map[string]any{project("DEV")}}
	srv := httptest.NewServer(f)
	defer srv.Close()

	mustRun(t, srv, "api", "GET", "/workspaces/:workspace/projects/")
	if r := run(t, srv, "api", "GET", "https://other.example/api/v1/users/me/"); r.code != exitUsage {
		t.Fatalf("full URL: exit %d, want 2", r.code)
	}
	// Plane has no such path; the 404 shows the path was sent whole.
	if r := run(t, srv, "api", "GET", "foo:bar/"); r.code != exitNotFound || !strings.Contains(r.stderr, "GET foo:bar/") {
		t.Fatalf("colon path: exit %d, %s; want a 404 for foo:bar/", r.code, r.stderr)
	}
}

func TestErrorsAsJSONOnStderrWithExitCodes(t *testing.T) {
	dev := project("DEV")
	f := &fakePlane{projects: []map[string]any{dev}, states: []map[string]any{
		{"id": "s1", "name": "Backlog"}, {"id": "s2", "name": "Todo"}, {"id": "s3", "name": "Done"},
	}}
	f.items = append(f.items, workItem(t, dev, 2, time.Now()))
	srv := httptest.NewServer(f)
	defer srv.Close()
	type errorJSON struct {
		Error struct {
			Code     string `json:"code"`
			Message  string `json:"message"`
			ExitCode int    `json:"exit_code"`
		} `json:"error"`
	}
	for _, tc := range []struct {
		args          []string
		code          string
		exit          int
		messageHolds  string
		configuration bool // run unconfigured
	}{
		{[]string{"issue", "get", "DEV-99", "-j"}, "not_found", exitNotFound, "no work item DEV-99 in workspace ws", false},
		{[]string{"issue", "update", "DEV-2", "--state", "Closed", "-j"}, "not_found", exitNotFound, `no state "Closed"; available: Backlog, Todo, Done`, false},
		{[]string{"issue", "list", "--mine", "-j"}, "usage", exitUsage, "unknown flag: --mine", false},
		{[]string{"issue", "get", "-j"}, "usage", exitUsage, "accepts 1 arg", false},
		{[]string{"issue", "list", "-j"}, "auth", exitAuth, "planectl auth login", true},
	} {
		var r result
		if tc.configuration {
			r = runAgainst(t, "", "", "", tc.args...)
		} else {
			r = run(t, srv, tc.args...)
		}
		e := decode[errorJSON](t, r.stderr)
		if r.code != tc.exit || e.Error.ExitCode != tc.exit || e.Error.Code != tc.code ||
			!strings.Contains(e.Error.Message, tc.messageHolds) || r.stdout != "" {
			t.Errorf("%v: exit %d, stdout %q, stderr %s; want exit %d, code %s, a message with %q",
				tc.args, r.code, r.stdout, r.stderr, tc.exit, tc.code, tc.messageHolds)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	t.Setenv("PLANE_URL", srv.URL)
	t.Setenv("PLANE_API_KEY", "k")
	t.Setenv("PLANE_WORKSPACE", "ws")
	if r := runWith(ctx, "issue", "get", "DEV-2"); r.code != exitInterrupted {
		t.Errorf("canceled: exit %d, %s; want 130", r.code, r.stderr)
	}
}

func TestExitStatus(t *testing.T) {
	for _, tc := range []struct {
		err     error
		started bool
		want    int
	}{
		{&plane.APIError{Status: http.StatusNotFound}, true, exitNotFound},
		{&plane.APIError{Status: http.StatusUnauthorized}, true, exitAuth},
		{&plane.APIError{Status: http.StatusForbidden}, true, exitAuth},
		{fmt.Errorf("wrapped: %w", &plane.APIError{Status: http.StatusNotFound}), true, exitNotFound},
		{fmt.Errorf("x: %w", context.Canceled), true, exitInterrupted},
		{errors.New("unknown flag: --x"), false, exitUsage},
		{errors.New("decode response"), true, exitError},
	} {
		if got := exitStatus(tc.err, tc.started); got != tc.want {
			t.Errorf("exitStatus(%v, started %v) = %d, want %d", tc.err, tc.started, got, tc.want)
		}
	}
}

func TestUnknownSubcommandFails(t *testing.T) {
	for _, args := range [][]string{{"issue", "bogus", "DEV-1"}, {"label", "rm", "bug"}, {"bogus"}} {
		if r := runAgainst(t, "", "", "", args...); r.code != exitUsage || !strings.Contains(r.stderr, "unknown command") {
			t.Errorf("%v: exit %d, %s; want 2, unknown command", args, r.code, r.stderr)
		}
	}
}

func TestOfflineCommandsWorkUnconfigured(t *testing.T) {
	for _, args := range [][]string{{"help"}, {"issue", "--help"}, {"completion", "bash"}, {"auth", "logout"}} {
		if r := runAgainst(t, "", "", "", args...); r.code != 0 {
			t.Errorf("%v: exit %d: %s", args, r.code, r.stderr)
		}
	}
}

func TestEmptyListsPrintEmptyArrays(t *testing.T) {
	srv := httptest.NewServer(&fakePlane{projects: []map[string]any{project("DEV")}})
	defer srv.Close()
	for _, args := range [][]string{{"issue", "list", "-j"}, {"label", "list", "-P", "DEV", "-j"}} {
		if out := mustRun(t, srv, args...); out != "[]\n" {
			t.Errorf("%v printed %q; want []", args, out)
		}
	}
}

func TestIssueFilter(t *testing.T) {
	var done, open plane.Issue
	for target, data := range map[*plane.Issue]string{
		&done: `{"state":{"id":"s","name":"Done","group":"completed"},"priority":"high","assignees":[],"labels":[],
			"updated_at":"2026-12-01T00:00:00Z"}`,
		&open: `{"state":{"id":"s","name":"In Progress","group":"started"},"priority":"low",
			"assignees":[{"id":"u1"}],"labels":[{"id":"l1","name":"Bug"},{"id":"l2","name":"ui"}],"updated_at":"2026-12-03T00:00:00Z"}`,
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
		{"updated since", issueFilter{includeCompleted: true, updatedSince: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)}, false, true},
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

func TestParseSince(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	for in, want := range map[string]time.Time{
		"36h":                  now.Add(-36 * time.Hour),
		"7d":                   now.AddDate(0, 0, -7),
		"2w":                   now.AddDate(0, 0, -14),
		"2026-12-01T08:00:00Z": time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC),
		"2026-12-01":           time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local),
	} {
		if got, err := parseSince(in, now); err != nil || !got.Equal(want) {
			t.Errorf("parseSince(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "d", "-3d", "1.5d", "-1h", "yesterday"} {
		if _, err := parseSince(in, now); err == nil {
			t.Errorf("parseSince(%q) succeeded, want an error", in)
		}
	}
}
