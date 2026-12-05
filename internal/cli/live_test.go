package cli

import (
	"encoding/json"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestLive runs planectl against a real Plane instance, the only oracle for
// what Plane accepts and returns. It needs a workspace where the key may
// create projects:
//
//	PLANECTL_LIVE_URL=https://issues.example PLANECTL_LIVE_API_KEY=... \
//	PLANECTL_LIVE_WORKSPACE=scratch go test ./internal/cli -run TestLive -v
//
// It creates one project and deletes it at the end.
func TestLive(t *testing.T) {
	url, key, ws := os.Getenv("PLANECTL_LIVE_URL"), os.Getenv("PLANECTL_LIVE_API_KEY"), os.Getenv("PLANECTL_LIVE_WORKSPACE")
	if url == "" || key == "" || ws == "" {
		t.Skip("set PLANECTL_LIVE_URL, PLANECTL_LIVE_API_KEY and PLANECTL_LIVE_WORKSPACE to run against Plane")
	}
	pl := func(args ...string) string {
		t.Helper()
		r := runAgainst(t, url, key, ws, args...)
		if r.code != 0 {
			t.Fatalf("planectl %s: exit %d: %s", strings.Join(args, " "), r.code, r.stderr)
		}
		return r.stdout
	}
	decode := func(out string, v any) {
		t.Helper()
		if err := json.Unmarshal([]byte(out), v); err != nil {
			t.Fatalf("%v in %s", err, out)
		}
	}

	// Project identifiers are letters; a random one keeps runs apart.
	letters := []byte("PT____")
	for i := 2; i < len(letters); i++ {
		letters[i] = byte('A' + rand.IntN(26))
	}
	ident := string(letters)
	var p struct{ ID string }
	decode(pl("api", "POST", "workspaces/:workspace/projects/", "-d",
		`{"name":"planectl live test `+ident+`","identifier":"`+ident+`","cycle_view":true,"module_view":true}`), &p)
	t.Cleanup(func() { pl("api", "DELETE", "workspaces/:workspace/projects/"+p.ID+"/") })
	pl("label", "create", "bug", "-P", ident)

	desc := "## Plan\n\n- [ ] step one\n- [x] step two\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\nReturn `Vec<String>`."
	var parent, child issueView
	decode(pl("issue", "create", "-P", ident, "-t", "parent", "-d", desc, "--label", "bug", "-a", "me", "-r", "high", "-j"), &parent)
	if parent.Identifier != ident+"-1" || parent.Description != desc || !slices.Equal(parent.Labels, []string{"bug"}) ||
		parent.Priority != "high" || len(parent.Assignees) != 1 {
		t.Fatalf("created %+v", parent)
	}
	decode(pl("issue", "create", "-P", ident, "-t", "child", "--parent", parent.URL, "-a", "me", "-r", "urgent",
		"--target-date", "2026-12-20", "-d", "temporary", "-j"), &child)
	if child.Parent != parent.Identifier || child.TargetDate != "2026-12-20" {
		t.Fatalf("created %+v", child)
	}

	var updated issueView
	decode(pl("issue", "update", child.Identifier, "--target-date", "none", "-a", "none", "-d", "", "--state", "In Progress", "-j"), &updated)
	if updated.TargetDate != "" || len(updated.Assignees) != 0 || updated.Description != "" || updated.State.Group != "started" {
		t.Fatalf("updated %+v", updated)
	}
	decode(pl("issue", "update", child.Identifier, "--add-assignee", "me", "-j"), &updated)
	if len(updated.Assignees) != 1 {
		t.Fatalf("--add-assignee me gave %+v", updated.Assignees)
	}
	decode(pl("issue", "update", child.Identifier, "--remove-assignee", "me", "--state-group", "completed", "-j"), &updated)
	if len(updated.Assignees) != 0 || updated.State.Name != "Done" {
		t.Fatalf("--remove-assignee me --state-group completed gave %+v", updated)
	}

	// Only the child changed since its last update.
	var recent []issueSummary
	decode(pl("issue", "list", "-P", ident, "--updated-since", updated.UpdatedAt.Format(time.RFC3339Nano), "-c", "-j"), &recent)
	if len(recent) != 1 || recent[0].Identifier != child.Identifier {
		t.Fatalf("--updated-since %s listed %+v, want only %s", updated.UpdatedAt.Format(time.RFC3339Nano), recent, child.Identifier)
	}

	var me userView
	var first, edited commentView
	decode(pl("whoami", "-j"), &me)
	decode(pl("comment", "create", child.Identifier, "-b", "first", "-j"), &first)
	if first.Author.ID != me.ID || first.Author.DisplayName != me.DisplayName {
		t.Fatalf("comment author %+v, want %+v", first.Author, me)
	}
	var second commentView
	decode(pl("comment", "create", child.Identifier, "-b", "second **bold**", "-j"), &second)
	var comments []commentView
	decode(pl("comment", "list", child.Identifier, "-j"), &comments)
	if len(comments) != 2 || comments[0].Body != "first" || comments[1].Body != "second **bold**" {
		t.Fatalf("comments %+v, want oldest first", comments)
	}
	decode(pl("comment", "update", child.Identifier, first.ID, "-b", "first, *edited*", "-j"), &edited)
	if edited.ID != first.ID || edited.Body != "first, *edited*" || edited.Author.ID != me.ID {
		t.Fatalf("edited comment %+v", edited)
	}
	pl("comment", "delete", child.Identifier, second.ID)
	decode(pl("comment", "list", child.Identifier, "-j"), &comments)
	if len(comments) != 1 || comments[0].Body != "first, *edited*" {
		t.Fatalf("after update and delete, comments %+v", comments)
	}

	pl("issue", "relate", parent.Identifier, "blocking", child.Identifier)
	var rel map[string][]string
	decode(pl("issue", "relations", child.Identifier, "-j"), &rel)
	if !slices.Equal(rel["blocked_by"], []string{parent.Identifier}) {
		t.Fatalf("relations %v", rel)
	}

	var list, byPriority []issueSummary
	decode(pl("issue", "list", "-P", ident, "-c", "-j"), &list)
	if len(list) != 2 || list[0].Identifier != child.Identifier || list[1].Parent != "" || list[0].Parent != parent.Identifier {
		t.Fatalf("list %+v, want child then parent", list)
	}
	decode(pl("issue", "list", "-P", ident, "-c", "--sort", "priority", "-j"), &byPriority)
	if len(byPriority) != 2 || byPriority[0].Identifier != child.Identifier {
		t.Fatalf("priority sort gave %+v, want the urgent %s before the high one", byPriority, child.Identifier)
	}

	// A cycle without dates stays open, so work items can join it.
	pl("api", "POST", "workspaces/:workspace/projects/"+p.ID+"/cycles/", "-d", `{"name":"Sprint 1"}`)
	pl("issue", "update", child.Identifier, "--cycle", "Sprint 1")
	var inCycle []issueSummary
	decode(pl("cycle", "issues", "Sprint 1", "-P", ident, "-j"), &inCycle)
	if len(inCycle) != 1 || inCycle[0].Identifier != child.Identifier {
		t.Fatalf("cycle holds %+v, want %s", inCycle, child.Identifier)
	}
	// The second removal finds nothing to remove; a retry must still succeed.
	pl("issue", "update", child.Identifier, "--remove-cycle", "Sprint 1")
	pl("issue", "update", child.Identifier, "--remove-cycle", "Sprint 1")
	decode(pl("cycle", "issues", "Sprint 1", "-P", ident, "-j"), &inCycle)
	if len(inCycle) != 0 {
		t.Fatalf("cycle still holds %+v", inCycle)
	}

	type link struct{ ID, URL, Title string }
	var pr, doc link
	decode(pl("issue", "link", "create", child.Identifier, "https://github.com/CalebFenton/planectl/pull/1", "--title", "PR 1", "-j"), &pr)
	decode(pl("issue", "link", "create", child.URL, "https://example.com/spec", "-j"), &doc)
	var links []link
	decode(pl("issue", "link", "list", child.Identifier, "-j"), &links)
	if len(links) != 2 || pr.Title != "PR 1" || !slices.ContainsFunc(links, func(l link) bool { return l.ID == doc.ID }) {
		t.Fatalf("links %+v after creating %+v and %+v", links, pr, doc)
	}
	pl("issue", "link", "delete", child.Identifier, pr.ID)
	pl("issue", "link", "delete", child.Identifier, doc.URL)
	decode(pl("issue", "link", "list", child.Identifier, "-j"), &links)
	if len(links) != 0 {
		t.Fatalf("links %+v after deleting both", links)
	}

	var once, again issueView
	decode(pl("issue", "create", "-P", ident, "-t", "retried", "--idempotency-key", "live-"+ident, "-j"), &once)
	decode(pl("issue", "create", "-P", ident, "-t", "retried", "--idempotency-key", "live-"+ident, "-j"), &again)
	if again.ID != once.ID {
		t.Fatalf("a retried create made %s beside %s", again.Identifier, once.Identifier)
	}

	var batch []issueSummary
	decode(pl("issue", "batch-update", parent.Identifier, once.Identifier, "-r", "low", "-j"), &batch)
	if len(batch) != 2 || batch[0].Priority != "low" || batch[1].Priority != "low" {
		t.Fatalf("batch-update gave %+v", batch)
	}

	pl("issue", "delete", once.Identifier, "--yes")
	if r := runAgainst(t, url, key, ws, "issue", "get", once.Identifier); r.code != exitNotFound {
		t.Fatalf("get after delete: exit %d, %s; want 3", r.code, r.stderr)
	}
}
