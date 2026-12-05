package plane

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// issueExpand is what every issue read expands, so callers get names
// instead of ids.
const issueExpand = "state,labels,assignees,project"

// Me returns the user the API key belongs to.
func (c *Client) Me(ctx context.Context) (User, error) {
	var u User
	err := c.Do(ctx, http.MethodGet, "users/me/", nil, nil, &u)
	return u, err
}

// Members lists the workspace's members.
func (c *Client) Members(ctx context.Context) ([]User, error) {
	var users []User
	err := c.Do(ctx, http.MethodGet, c.WorkspacePath("members/"), nil, nil, &users)
	return users, err
}

// Projects lists the workspace's projects.
func (c *Client) Projects(ctx context.Context) ([]Project, error) {
	return List[Project](ctx, c, c.WorkspacePath("projects/"), nil, 0, nil)
}

func (c *Client) projectPath(projectID, rest string) string {
	return c.WorkspacePath("projects/" + projectID + "/" + strings.TrimLeft(rest, "/"))
}

// States lists a project's workflow states.
func (c *Client) States(ctx context.Context, projectID string) ([]State, error) {
	return List[State](ctx, c, c.projectPath(projectID, "states/"), nil, 0, nil)
}

// Labels lists a project's labels.
func (c *Client) Labels(ctx context.Context, projectID string) ([]Label, error) {
	return List[Label](ctx, c, c.projectPath(projectID, "labels/"), nil, 0, nil)
}

// CreateLabel adds a label to a project.
func (c *Client) CreateLabel(ctx context.Context, projectID, name, color string) (Label, error) {
	body := map[string]any{"name": name}
	if color != "" {
		body["color"] = color
	}
	var l Label
	err := c.Do(ctx, http.MethodPost, c.projectPath(projectID, "labels/"), nil, body, &l)
	return l, err
}

// DeleteLabel removes a label from a project.
func (c *Client) DeleteLabel(ctx context.Context, projectID, labelID string) error {
	return c.Do(ctx, http.MethodDelete, c.projectPath(projectID, "labels/"+labelID+"/"), nil, nil, nil)
}

// Cycles lists a project's cycles.
func (c *Client) Cycles(ctx context.Context, projectID string) ([]Cycle, error) {
	return List[Cycle](ctx, c, c.projectPath(projectID, "cycles/"), nil, 0, nil)
}

// Modules lists a project's modules.
func (c *Client) Modules(ctx context.Context, projectID string) ([]Module, error) {
	return List[Module](ctx, c, c.projectPath(projectID, "modules/"), nil, 0, nil)
}

// AddToCycle adds work items to a cycle; a work item is in at most one.
func (c *Client) AddToCycle(ctx context.Context, projectID, cycleID string, issueIDs ...string) error {
	return c.Do(ctx, http.MethodPost, c.projectPath(projectID, "cycles/"+cycleID+"/cycle-issues/"), nil,
		map[string]any{"issues": issueIDs}, nil)
}

// RemoveFromCycle takes a work item out of a cycle.
func (c *Client) RemoveFromCycle(ctx context.Context, projectID, cycleID, issueID string) error {
	return c.Do(ctx, http.MethodDelete, c.projectPath(projectID, "cycles/"+cycleID+"/cycle-issues/"+issueID+"/"), nil, nil, nil)
}

// AddToModule adds work items to a module.
func (c *Client) AddToModule(ctx context.Context, projectID, moduleID string, issueIDs ...string) error {
	return c.Do(ctx, http.MethodPost, c.projectPath(projectID, "modules/"+moduleID+"/module-issues/"), nil,
		map[string]any{"issues": issueIDs}, nil)
}

// RemoveFromModule takes a work item out of a module.
func (c *Client) RemoveFromModule(ctx context.Context, projectID, moduleID, issueID string) error {
	return c.Do(ctx, http.MethodDelete, c.projectPath(projectID, "modules/"+moduleID+"/module-issues/"+issueID+"/"), nil, nil, nil)
}

// CycleIssues lists the work items in a cycle.
func (c *Client) CycleIssues(ctx context.Context, projectID, cycleID string) ([]Issue, error) {
	q := url.Values{"expand": {issueExpand}}
	return List[Issue](ctx, c, c.projectPath(projectID, "cycles/"+cycleID+"/cycle-issues/"), q, 0, nil)
}

// ModuleIssues lists the work items in a module.
func (c *Client) ModuleIssues(ctx context.Context, projectID, moduleID string) ([]Issue, error) {
	q := url.Values{"expand": {issueExpand}}
	return List[Issue](ctx, c, c.projectPath(projectID, "modules/"+moduleID+"/module-issues/"), q, 0, nil)
}

// Issues lists a project's work items, newest first unless orderBy says
// otherwise, keeping those keep accepts until limit (0 = all).
func (c *Client) Issues(ctx context.Context, projectID, orderBy string, limit int, keep func(Issue) bool) ([]Issue, error) {
	q := url.Values{"expand": {issueExpand}}
	if orderBy != "" {
		q.Set("order_by", orderBy)
	}
	return List[Issue](ctx, c, c.projectPath(projectID, "work-items/"), q, limit, keep)
}

// Identifier is a work item id as people write it: ENG-12.
type Identifier struct {
	Project  string
	Sequence int
}

func (id Identifier) String() string { return fmt.Sprintf("%s-%d", id.Project, id.Sequence) }

// ParseIdentifier splits ENG-12 into its project identifier and number.
func ParseIdentifier(s string) (Identifier, error) {
	i := strings.LastIndexByte(s, '-')
	if i <= 0 || i == len(s)-1 {
		return Identifier{}, fmt.Errorf("work item %q is not PROJECT-NUMBER, such as ENG-12", s)
	}
	n, err := strconv.Atoi(s[i+1:])
	if err != nil || n <= 0 {
		return Identifier{}, fmt.Errorf("work item %q is not PROJECT-NUMBER, such as ENG-12", s)
	}
	return Identifier{Project: strings.ToUpper(s[:i]), Sequence: n}, nil
}

// Issue fetches a work item by identifier, with state, labels, assignees
// and project expanded.
func (c *Client) Issue(ctx context.Context, id Identifier) (Issue, error) {
	var is Issue
	err := c.Do(ctx, http.MethodGet, c.WorkspacePath("work-items/"+url.PathEscape(id.String())+"/"),
		url.Values{"expand": {issueExpand}}, nil, &is)
	if IsNotFound(err) {
		return is, fmt.Errorf("no work item %s in workspace %s", id, c.Workspace)
	}
	return is, err
}

// IssueByID fetches a work item by its UUID.
func (c *Client) IssueByID(ctx context.Context, projectID, issueID string) (Issue, error) {
	var is Issue
	err := c.Do(ctx, http.MethodGet, c.projectPath(projectID, "work-items/"+issueID+"/"),
		url.Values{"expand": {issueExpand}}, nil, &is)
	return is, err
}

// CreateIssue creates a work item from fields the API accepts (name,
// description_html, priority, state, assignees, labels, parent, start_date,
// target_date).
func (c *Client) CreateIssue(ctx context.Context, projectID string, fields map[string]any) (Issue, error) {
	var is Issue
	err := c.Do(ctx, http.MethodPost, c.projectPath(projectID, "work-items/"), nil, fields, &is)
	return is, err
}

// UpdateIssue changes only the given fields of a work item.
func (c *Client) UpdateIssue(ctx context.Context, projectID, issueID string, fields map[string]any) error {
	return c.Do(ctx, http.MethodPatch, c.projectPath(projectID, "work-items/"+issueID+"/"), nil, fields, nil)
}

// Comments lists the comments on a work item, oldest first.
func (c *Client) Comments(ctx context.Context, projectID, issueID string) ([]Comment, error) {
	q := url.Values{"expand": {"actor"}, "order_by": {"created_at"}}
	return List[Comment](ctx, c, c.projectPath(projectID, "work-items/"+issueID+"/comments/"), q, 0, nil)
}

// CreateComment adds an HTML comment to a work item.
func (c *Client) CreateComment(ctx context.Context, projectID, issueID, html string) (Comment, error) {
	var cm Comment
	err := c.Do(ctx, http.MethodPost, c.projectPath(projectID, "work-items/"+issueID+"/comments/"), nil,
		map[string]any{"comment_html": html}, &cm)
	return cm, err
}

// Search finds work items whose title or number matches query across the
// workspace.
func (c *Client) Search(ctx context.Context, query string, limit int) ([]SearchHit, error) {
	var res struct {
		Issues []SearchHit `json:"issues"`
	}
	q := url.Values{"search": {query}}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	err := c.Do(ctx, http.MethodGet, c.WorkspacePath("work-items/search/"), q, nil, &res)
	return res.Issues, err
}

// RelationTypes are the relations the v1 API creates. Each is stored from
// both sides: A blocking B also lists A under B's blocked_by.
var RelationTypes = []string{
	"blocking", "blocked_by", "duplicate", "relates_to",
	"start_before", "start_after", "finish_before", "finish_after",
}

// RelationRef points at the other work item of a relation.
type RelationRef struct {
	ProjectID string `json:"project_id"`
	IssueID   string `json:"issue_id"`
}

// Relations returns a work item's relations grouped by type.
func (c *Client) Relations(ctx context.Context, projectID, issueID string) (map[string][]RelationRef, error) {
	var rel map[string][]RelationRef
	err := c.Do(ctx, http.MethodGet, c.projectPath(projectID, "work-items/"+issueID+"/relations/"), nil, nil, &rel)
	return rel, err
}

// Relate records that issueID has relation to every one of others.
func (c *Client) Relate(ctx context.Context, projectID, issueID, relation string, others ...string) error {
	return c.Do(ctx, http.MethodPost, c.projectPath(projectID, "work-items/"+issueID+"/relations/"), nil,
		map[string]any{"relation_type": relation, "issues": others}, nil)
}
