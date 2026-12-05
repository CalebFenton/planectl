package cli

import (
	"encoding/json"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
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
		out, err := runAgainst(t, url, key, ws, args...)
		if err != nil {
			t.Fatalf("planectl %s: %v", strings.Join(args, " "), err)
		}
		return out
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
	var parent, child IssueView
	decode(pl("issue", "create", "-P", ident, "-t", "parent", "-d", desc, "--label", "bug", "-a", "me", "-r", "high", "-j"), &parent)
	if parent.Identifier != ident+"-1" || parent.Description != desc || !slices.Equal(parent.Labels, []string{"bug"}) ||
		parent.Priority != "high" || len(parent.Assignees) != 1 {
		t.Fatalf("created %+v", parent)
	}
	decode(pl("issue", "create", "-P", ident, "-t", "child", "--parent", parent.Identifier, "-a", "me", "-r", "urgent",
		"--target-date", "2026-12-20", "-d", "temporary", "-j"), &child)
	if child.Parent != parent.Identifier || child.TargetDate != "2026-12-20" {
		t.Fatalf("created %+v", child)
	}

	var updated IssueView
	decode(pl("issue", "update", child.Identifier, "--target-date", "none", "-a", "none", "-d", "", "--state", "In Progress", "-j"), &updated)
	if updated.TargetDate != "" || len(updated.Assignees) != 0 || updated.Description != "" || updated.State.Group != "started" {
		t.Fatalf("updated %+v", updated)
	}

	var me UserView
	var first CommentView
	decode(pl("whoami", "-j"), &me)
	decode(pl("comment", "create", child.Identifier, "-b", "first", "-j"), &first)
	if first.Author != me.DisplayName {
		t.Fatalf("comment author %q, want %q", first.Author, me.DisplayName)
	}
	pl("comment", "create", child.Identifier, "-b", "second **bold**")
	var comments []CommentView
	decode(pl("comment", "list", child.Identifier, "-j"), &comments)
	if len(comments) != 2 || comments[0].Body != "first" || comments[1].Body != "second **bold**" {
		t.Fatalf("comments %+v, want oldest first", comments)
	}

	pl("issue", "relate", parent.Identifier, "blocking", child.Identifier)
	var rel map[string][]string
	decode(pl("issue", "relations", child.Identifier, "-j"), &rel)
	if !slices.Equal(rel["blocked_by"], []string{parent.Identifier}) {
		t.Fatalf("relations %v", rel)
	}

	var list, byPriority []IssueView
	decode(pl("issue", "list", "-P", ident, "-j"), &list)
	if len(list) != 2 || list[0].Identifier != child.Identifier || list[1].Parent != "" || list[0].Parent != parent.Identifier {
		t.Fatalf("list %+v, want child then parent", list)
	}
	decode(pl("issue", "list", "-P", ident, "--sort", "priority", "-j"), &byPriority)
	if len(byPriority) != 2 || byPriority[0].Identifier != child.Identifier {
		t.Fatalf("priority sort gave %+v, want the urgent %s before the high one", byPriority, child.Identifier)
	}
}
