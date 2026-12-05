package cli

import (
	"encoding/json"
	"testing"

	"github.com/CalebFenton/planectl/internal/plane"
)

func issue(t *testing.T, data string) plane.Issue {
	t.Helper()
	var is plane.Issue
	if err := json.Unmarshal([]byte(data), &is); err != nil {
		t.Fatal(err)
	}
	return is
}

func TestIssueFilter(t *testing.T) {
	done := issue(t, `{"state":{"id":"s","name":"Done","group":"completed"},"priority":"high","assignees":[],"labels":[]}`)
	open := issue(t, `{"state":{"id":"s","name":"In Progress","group":"started"},"priority":"low",
		"assignees":[{"id":"u1"}],"labels":[{"id":"l1","name":"Bug"},{"id":"l2","name":"ui"}]}`)
	cases := []struct {
		name       string
		f          issueFilter
		done, open bool
	}{
		{"default hides completed", issueFilter{}, false, true},
		{"include completed", issueFilter{includeCompleted: true}, true, true},
		{"state name shows completed", issueFilter{states: []string{"done"}}, true, false},
		{"state group", issueFilter{groups: []string{"started"}}, false, true},
		{"priority", issueFilter{includeCompleted: true, priority: "high"}, true, false},
		{"assignee", issueFilter{includeCompleted: true, assignee: "u1"}, false, true},
		{"unassigned", issueFilter{includeCompleted: true, assignee: "unassigned"}, true, false},
		{"labels are all required", issueFilter{labels: []string{"bug", "ui"}}, false, true},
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
