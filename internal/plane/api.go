package plane

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// issueExpand is what every work item read expands, so callers get names
// instead of ids.
const issueExpand = "state,labels,assignees,project,parent"

// Me returns the user the API key belongs to.
func (c *Client) Me(ctx context.Context) (User, error) {
	var u User
	err := c.do(ctx, http.MethodGet, "users/me/", nil, nil, &u)
	return u, err
}

// Members lists the workspace's members. The endpoint is not paginated.
func (c *Client) Members(ctx context.Context) ([]User, error) {
	users := []User{}
	err := c.do(ctx, http.MethodGet, c.workspacePath("members/"), nil, nil, &users)
	return users, err
}

// Projects lists the workspace's projects.
func (c *Client) Projects(ctx context.Context) ([]Project, error) {
	return collect(all[Project](ctx, c, c.workspacePath("projects/"), nil))
}

func (c *Client) projectPath(projectID, rest string) string {
	return c.workspacePath("projects/" + projectID + "/" + rest)
}

// States lists a project's workflow states.
func (c *Client) States(ctx context.Context, projectID string) ([]State, error) {
	return collect(all[State](ctx, c, c.projectPath(projectID, "states/"), nil))
}

// Labels lists a project's labels.
func (c *Client) Labels(ctx context.Context, projectID string) ([]Label, error) {
	return collect(all[Label](ctx, c, c.projectPath(projectID, "labels/"), nil))
}

// CreateLabel adds a label to a project. An empty color lets Plane pick.
func (c *Client) CreateLabel(ctx context.Context, projectID, name, color string) (Label, error) {
	body := map[string]string{"name": name}
	if color != "" {
		body["color"] = color
	}
	var l Label
	err := c.do(ctx, http.MethodPost, c.projectPath(projectID, "labels/"), nil, body, &l)
	return l, err
}

// DeleteLabel removes a label from a project.
func (c *Client) DeleteLabel(ctx context.Context, projectID, labelID string) error {
	return c.do(ctx, http.MethodDelete, c.projectPath(projectID, "labels/"+labelID+"/"), nil, nil, nil)
}

// Cycles lists a project's cycles.
func (c *Client) Cycles(ctx context.Context, projectID string) ([]Cycle, error) {
	return collect(all[Cycle](ctx, c, c.projectPath(projectID, "cycles/"), nil))
}

// Modules lists a project's modules.
func (c *Client) Modules(ctx context.Context, projectID string) ([]Module, error) {
	return collect(all[Module](ctx, c, c.projectPath(projectID, "modules/"), nil))
}

// AddToCycle adds work items to a cycle; a work item is in one cycle at most.
func (c *Client) AddToCycle(ctx context.Context, projectID, cycleID string, issueIDs ...string) error {
	return c.do(ctx, http.MethodPost, c.projectPath(projectID, "cycles/"+cycleID+"/cycle-issues/"), nil,
		map[string][]string{"issues": issueIDs}, nil)
}

// RemoveFromCycle takes a work item out of a cycle.
func (c *Client) RemoveFromCycle(ctx context.Context, projectID, cycleID, issueID string) error {
	return c.do(ctx, http.MethodDelete, c.projectPath(projectID, "cycles/"+cycleID+"/cycle-issues/"+issueID+"/"), nil, nil, nil)
}

// AddToModule adds work items to a module.
func (c *Client) AddToModule(ctx context.Context, projectID, moduleID string, issueIDs ...string) error {
	return c.do(ctx, http.MethodPost, c.projectPath(projectID, "modules/"+moduleID+"/module-issues/"), nil,
		map[string][]string{"issues": issueIDs}, nil)
}

// RemoveFromModule takes a work item out of a module.
func (c *Client) RemoveFromModule(ctx context.Context, projectID, moduleID, issueID string) error {
	return c.do(ctx, http.MethodDelete, c.projectPath(projectID, "modules/"+moduleID+"/module-issues/"+issueID+"/"), nil, nil, nil)
}

// CycleIssues lists the work items in a cycle.
func (c *Client) CycleIssues(ctx context.Context, projectID, cycleID string) ([]Issue, error) {
	q := url.Values{"expand": {issueExpand}}
	return collect(all[Issue](ctx, c, c.projectPath(projectID, "cycles/"+cycleID+"/cycle-issues/"), q))
}

// ModuleIssues lists the work items in a module.
func (c *Client) ModuleIssues(ctx context.Context, projectID, moduleID string) ([]Issue, error) {
	q := url.Values{"expand": {issueExpand}}
	return collect(all[Issue](ctx, c, c.projectPath(projectID, "modules/"+moduleID+"/module-issues/"), q))
}

// Issues yields a project's work items in orderBy order (Plane's default
// is -created_at), fetching pages as the caller reads.
func (c *Client) Issues(ctx context.Context, projectID, orderBy string) iter.Seq2[Issue, error] {
	q := url.Values{"expand": {issueExpand}, "order_by": {orderBy}}
	return all[Issue](ctx, c, c.projectPath(projectID, "work-items/"), q)
}

// Identifier is a work item id as people write it: ENG-12.
type Identifier struct {
	Project  string
	Sequence int
}

func (id Identifier) String() string { return id.Project + "-" + strconv.Itoa(id.Sequence) }

// ParseIdentifier splits ENG-12 into its project identifier and number.
func ParseIdentifier(s string) (Identifier, error) {
	s = strings.TrimSpace(s)
	i := strings.LastIndexByte(s, '-')
	digits := s[i+1:]
	if i <= 0 || digits == "" || strings.Trim(digits, "0123456789") != "" {
		return Identifier{}, fmt.Errorf("work item %q is not PROJECT-NUMBER, such as ENG-12", s)
	}
	n, err := strconv.Atoi(digits)
	if err != nil || n == 0 {
		return Identifier{}, fmt.Errorf("work item %q is not PROJECT-NUMBER, such as ENG-12", s)
	}
	return Identifier{Project: strings.ToUpper(s[:i]), Sequence: n}, nil
}

// Issue fetches a work item by identifier.
func (c *Client) Issue(ctx context.Context, id Identifier) (Issue, error) {
	var is Issue
	err := c.do(ctx, http.MethodGet, c.workspacePath("work-items/"+url.PathEscape(id.String())+"/"),
		url.Values{"expand": {issueExpand}}, nil, &is)
	if apiErr, ok := errors.AsType[*APIError](err); ok && apiErr.Status == http.StatusNotFound {
		return is, fmt.Errorf("no work item %s in workspace %s", id, c.Workspace)
	}
	return is, err
}

// IssueByID fetches a work item by its UUID.
func (c *Client) IssueByID(ctx context.Context, projectID, issueID string) (Issue, error) {
	var is Issue
	err := c.do(ctx, http.MethodGet, c.projectPath(projectID, "work-items/"+issueID+"/"),
		url.Values{"expand": {issueExpand}}, nil, &is)
	return is, err
}

// CreateIssue creates a work item from fields the API accepts: name,
// description_html, priority, state, assignees, labels, parent,
// start_date and target_date.
func (c *Client) CreateIssue(ctx context.Context, projectID string, fields map[string]any) (Issue, error) {
	var is Issue
	err := c.do(ctx, http.MethodPost, c.projectPath(projectID, "work-items/"), nil, fields, &is)
	return is, err
}

// UpdateIssue changes only the given fields of a work item.
func (c *Client) UpdateIssue(ctx context.Context, projectID, issueID string, fields map[string]any) error {
	return c.do(ctx, http.MethodPatch, c.projectPath(projectID, "work-items/"+issueID+"/"), nil, fields, nil)
}

// Comments lists the comments on a work item, oldest first. Plane sorts
// them newest first and ignores order_by on this endpoint.
func (c *Client) Comments(ctx context.Context, projectID, issueID string) ([]Comment, error) {
	q := url.Values{"expand": {"actor"}}
	cms, err := collect(all[Comment](ctx, c, c.projectPath(projectID, "work-items/"+issueID+"/comments/"), q))
	slices.SortStableFunc(cms, func(a, b Comment) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return cms, err
}

// CreateComment adds an HTML comment to a work item.
func (c *Client) CreateComment(ctx context.Context, projectID, issueID, html string) (Comment, error) {
	var cm Comment
	err := c.do(ctx, http.MethodPost, c.projectPath(projectID, "work-items/"+issueID+"/comments/"),
		url.Values{"expand": {"actor"}}, map[string]string{"comment_html": html}, &cm)
	return cm, err
}

// Search finds work items whose title, number or project identifier
// matches query across the workspace. Plane returns 10 unless limit says
// otherwise.
func (c *Client) Search(ctx context.Context, query string, limit int) ([]SearchHit, error) {
	res := struct {
		Issues []SearchHit `json:"issues"`
	}{Issues: []SearchHit{}}
	q := url.Values{"search": {query}}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	err := c.do(ctx, http.MethodGet, c.workspacePath("work-items/search/"), q, nil, &res)
	return res.Issues, err
}

// RelationTypes are the relations the v1 API creates. Plane stores each
// from both sides: A blocking B also lists A under B's blocked_by.
var RelationTypes = []string{
	"blocking", "blocked_by", "duplicate", "relates_to",
	"start_before", "start_after", "finish_before", "finish_after",
}

// RelationRef points at the other work item of a relation.
type RelationRef struct {
	ProjectID string `json:"project_id"`
	IssueID   string `json:"issue_id"`
}

// Relations returns a work item's relations by type.
func (c *Client) Relations(ctx context.Context, projectID, issueID string) (map[string][]RelationRef, error) {
	var rel map[string][]RelationRef
	err := c.do(ctx, http.MethodGet, c.projectPath(projectID, "work-items/"+issueID+"/relations/"), nil, nil, &rel)
	return rel, err
}

// Relate records that issueID has the relation to every one of others.
func (c *Client) Relate(ctx context.Context, projectID, issueID, relation string, others ...string) error {
	return c.do(ctx, http.MethodPost, c.projectPath(projectID, "work-items/"+issueID+"/relations/"), nil,
		map[string]any{"relation_type": relation, "issues": others}, nil)
}
