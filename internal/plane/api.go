package plane

import (
	"context"
	"encoding/json"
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

func expandQuery() url.Values { return url.Values{"expand": {issueExpand}} }

// Me returns the user the API key belongs to.
func (c *Client) Me(ctx context.Context) (User, error) {
	return get[User](ctx, c, joinPath("users", "me"), nil)
}

// Members lists the workspace's members. The endpoint is not paginated.
func (c *Client) Members(ctx context.Context) ([]User, error) {
	users := []User{}
	err := c.do(ctx, http.MethodGet, c.workspacePath("members"), nil, nil, &users)
	return users, err
}

// Projects lists the workspace's projects.
func (c *Client) Projects(ctx context.Context) ([]Project, error) {
	return list[Project](ctx, c, c.workspacePath("projects"), nil)
}

// States lists a project's workflow states.
func (c *Client) States(ctx context.Context, projectID string) ([]State, error) {
	return list[State](ctx, c, c.projectPath(projectID, "states"), nil)
}

// Labels lists a project's labels.
func (c *Client) Labels(ctx context.Context, projectID string) ([]Label, error) {
	return list[Label](ctx, c, c.projectPath(projectID, "labels"), nil)
}

// Cycles lists a project's cycles.
func (c *Client) Cycles(ctx context.Context, projectID string) ([]Cycle, error) {
	return list[Cycle](ctx, c, c.projectPath(projectID, "cycles"), nil)
}

// Modules lists a project's modules.
func (c *Client) Modules(ctx context.Context, projectID string) ([]Module, error) {
	return list[Module](ctx, c, c.projectPath(projectID, "modules"), nil)
}

// CreateLabel adds a label to a project. An empty color lets Plane pick.
func (c *Client) CreateLabel(ctx context.Context, projectID, name, color string) (Label, error) {
	body := map[string]string{"name": name}
	if color != "" {
		body["color"] = color
	}
	return post[Label](ctx, c, c.projectPath(projectID, "labels"), body)
}

// DeleteLabel removes a label from a project.
func (c *Client) DeleteLabel(ctx context.Context, projectID, labelID string) error {
	return c.do(ctx, http.MethodDelete, c.projectPath(projectID, "labels", labelID), nil, nil, nil)
}

// AddToCycle adds a work item to a cycle. A work item is in one cycle at
// most, so this moves it out of any other.
func (c *Client) AddToCycle(ctx context.Context, projectID, cycleID, issueID string) error {
	return c.addTo(ctx, "cycle", projectID, cycleID, issueID)
}

// RemoveFromCycle takes a work item out of a cycle; one already out is no
// error.
func (c *Client) RemoveFromCycle(ctx context.Context, projectID, cycleID, issueID string) error {
	return c.removeFrom(ctx, "cycle", projectID, cycleID, issueID)
}

// CycleIssues lists the work items in a cycle.
func (c *Client) CycleIssues(ctx context.Context, projectID, cycleID string) ([]Issue, error) {
	return list[Issue](ctx, c, c.projectPath(projectID, "cycles", cycleID, "cycle-issues"), expandQuery())
}

// AddToModule adds a work item to a module.
func (c *Client) AddToModule(ctx context.Context, projectID, moduleID, issueID string) error {
	return c.addTo(ctx, "module", projectID, moduleID, issueID)
}

// RemoveFromModule takes a work item out of a module; one already out is no
// error.
func (c *Client) RemoveFromModule(ctx context.Context, projectID, moduleID, issueID string) error {
	return c.removeFrom(ctx, "module", projectID, moduleID, issueID)
}

// ModuleIssues lists the work items in a module.
func (c *Client) ModuleIssues(ctx context.Context, projectID, moduleID string) ([]Issue, error) {
	return list[Issue](ctx, c, c.projectPath(projectID, "modules", moduleID, "module-issues"), expandQuery())
}

// addTo and removeFrom serve cycles and modules, whose membership
// endpoints differ only in the kind's name.
func (c *Client) addTo(ctx context.Context, kind, projectID, groupID, issueID string) error {
	return c.do(ctx, http.MethodPost, c.projectPath(projectID, kind+"s", groupID, kind+"-issues"), nil,
		map[string][]string{"issues": {issueID}}, nil)
}

// removeFrom treats 404, which Plane answers when the work item is not in
// the group, as done, so a retried removal succeeds.
func (c *Client) removeFrom(ctx context.Context, kind, projectID, groupID, issueID string) error {
	err := c.do(ctx, http.MethodDelete, c.projectPath(projectID, kind+"s", groupID, kind+"-issues", issueID), nil, nil, nil)
	if HTTPStatus(err) == http.StatusNotFound {
		return nil
	}
	return err
}

// Issues yields a project's work items in orderBy order, fetching pages as
// the caller reads.
func (c *Client) Issues(ctx context.Context, projectID, orderBy string) iter.Seq2[Issue, error] {
	q := expandQuery()
	q.Set("order_by", orderBy)
	return all[Issue](ctx, c, c.projectPath(projectID, "work-items"), q)
}

// Identifier is a work item id as people write it: ENG-12.
type Identifier struct {
	Project  string
	Sequence int
}

func (id Identifier) String() string { return id.Project + "-" + strconv.Itoa(id.Sequence) }

// ParseIdentifier reads a work item id as people write it, ENG-12, or as
// Plane's web app links to it, https://plane.example/ws/browse/ENG-12/.
func ParseIdentifier(s string) (Identifier, error) {
	in := strings.TrimSpace(s)
	bad := func() error {
		return fmt.Errorf("work item %q is not PROJECT-NUMBER, such as ENG-12, or a browse URL", in)
	}
	s = in
	if u, err := url.Parse(s); err == nil && u.Host != "" {
		_, after, _ := strings.Cut(u.Path, "/browse/")
		s, _, _ = strings.Cut(after, "/")
	}
	i := strings.LastIndexByte(s, '-')
	if i <= 0 {
		return Identifier{}, bad()
	}
	proj, digits := s[:i], s[i+1:]
	if digits == "" || strings.Trim(digits, "0123456789") != "" || strings.ContainsAny(proj, " \t\r\n/") {
		return Identifier{}, bad()
	}
	n, err := strconv.Atoi(digits)
	if err != nil || n == 0 {
		return Identifier{}, bad()
	}
	return Identifier{Project: strings.ToUpper(proj), Sequence: n}, nil
}

// Issue fetches a work item by identifier.
func (c *Client) Issue(ctx context.Context, id Identifier) (Issue, error) {
	return get[Issue](ctx, c, c.workspacePath("work-items", id.String()), expandQuery())
}

// IssueByID fetches a work item by its UUID.
func (c *Client) IssueByID(ctx context.Context, projectID, issueID string) (Issue, error) {
	return get[Issue](ctx, c, c.projectPath(projectID, "work-items", issueID), expandQuery())
}

// CreateIssue creates a work item from fields the API accepts: name,
// description_html, priority, state, assignees, labels, parent,
// start_date, target_date, external_source and external_id. When a work
// item of the project already has the given external_source and
// external_id, Plane answers 409 with its id, and CreateIssue returns that
// work item.
func (c *Client) CreateIssue(ctx context.Context, projectID string, fields map[string]any) (Issue, error) {
	is, err := post[Issue](ctx, c, c.projectPath(projectID, "work-items"), fields)
	if apiErr, ok := errors.AsType[*APIError](err); ok && apiErr.Status == http.StatusConflict {
		var existing struct {
			ID string `json:"id"`
		}
		if json.Unmarshal([]byte(apiErr.Body), &existing) == nil && existing.ID != "" {
			return c.IssueByID(ctx, projectID, existing.ID)
		}
	}
	return is, err
}

// UpdateIssue changes only the given fields of a work item.
func (c *Client) UpdateIssue(ctx context.Context, projectID, issueID string, fields map[string]any) error {
	return c.do(ctx, http.MethodPatch, c.projectPath(projectID, "work-items", issueID), nil, fields, nil)
}

// DeleteIssue deletes a work item. Plane lets project admins and the work
// item's creator do it.
func (c *Client) DeleteIssue(ctx context.Context, projectID, issueID string) error {
	return c.do(ctx, http.MethodDelete, c.projectPath(projectID, "work-items", issueID), nil, nil, nil)
}

// Comments lists the comments on a work item, oldest first. Plane sorts
// them newest first and ignores order_by on this endpoint.
func (c *Client) Comments(ctx context.Context, projectID, issueID string) ([]Comment, error) {
	cms, err := list[Comment](ctx, c, c.projectPath(projectID, "work-items", issueID, "comments"), url.Values{"expand": {"actor"}})
	slices.SortStableFunc(cms, func(a, b Comment) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return cms, err
}

// Comment fetches one comment with its author.
func (c *Client) Comment(ctx context.Context, projectID, issueID, commentID string) (Comment, error) {
	return get[Comment](ctx, c, c.projectPath(projectID, "work-items", issueID, "comments", commentID), url.Values{"expand": {"actor"}})
}

// CreateComment adds an HTML comment to a work item.
func (c *Client) CreateComment(ctx context.Context, projectID, issueID, html string) (Comment, error) {
	return post[Comment](ctx, c, c.projectPath(projectID, "work-items", issueID, "comments"), map[string]string{"comment_html": html})
}

// UpdateComment replaces a comment's HTML.
func (c *Client) UpdateComment(ctx context.Context, projectID, issueID, commentID, html string) (Comment, error) {
	var cm Comment
	err := c.do(ctx, http.MethodPatch, c.projectPath(projectID, "work-items", issueID, "comments", commentID), nil,
		map[string]string{"comment_html": html}, &cm)
	return cm, err
}

// DeleteComment deletes a comment.
func (c *Client) DeleteComment(ctx context.Context, projectID, issueID, commentID string) error {
	return c.do(ctx, http.MethodDelete, c.projectPath(projectID, "work-items", issueID, "comments", commentID), nil, nil, nil)
}

// Links lists the URLs attached to a work item, newest first.
func (c *Client) Links(ctx context.Context, projectID, issueID string) ([]Link, error) {
	return list[Link](ctx, c, c.projectPath(projectID, "work-items", issueID, "links"), nil)
}

// CreateLink attaches a URL to a work item. Without a title Plane fetches
// the page's own.
func (c *Client) CreateLink(ctx context.Context, projectID, issueID, linkURL, title string) (Link, error) {
	body := map[string]string{"url": linkURL}
	if title != "" {
		body["title"] = title
	}
	return post[Link](ctx, c, c.projectPath(projectID, "work-items", issueID, "links"), body)
}

// DeleteLink removes a link from a work item.
func (c *Client) DeleteLink(ctx context.Context, projectID, issueID, linkID string) error {
	return c.do(ctx, http.MethodDelete, c.projectPath(projectID, "work-items", issueID, "links", linkID), nil, nil, nil)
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
	err := c.do(ctx, http.MethodGet, c.workspacePath("work-items", "search"), q, nil, &res)
	return res.Issues, err
}

// RelationTypes are the relations the v1 API creates. Plane stores each
// from both sides: A blocking B also lists A under B's blocked_by.
var RelationTypes = []string{
	"blocking", "blocked_by", "duplicate", "relates_to",
	"start_before", "start_after", "finish_before", "finish_after",
}

// Relations returns a work item's relations by type.
func (c *Client) Relations(ctx context.Context, projectID, issueID string) (map[string][]RelationRef, error) {
	return get[map[string][]RelationRef](ctx, c, c.projectPath(projectID, "work-items", issueID, "relations"), nil)
}

// Relate records that issueID has the relation to every one of others.
func (c *Client) Relate(ctx context.Context, projectID, issueID, relation string, others ...string) error {
	return c.do(ctx, http.MethodPost, c.projectPath(projectID, "work-items", issueID, "relations"), nil,
		map[string]any{"relation_type": relation, "issues": others}, nil)
}
