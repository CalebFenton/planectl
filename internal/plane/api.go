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

// CreateProject creates a project. Plane makes the key's user and the lead
// its admins and gives it the default states.
func (c *Client) CreateProject(ctx context.Context, fields map[string]any) (Project, error) {
	return post[Project](ctx, c, c.workspacePath("projects"), fields)
}

// UpdateProject changes a project's fields. Plane refuses to change an
// archived project.
func (c *Client) UpdateProject(ctx context.Context, projectID string, fields map[string]any) (Project, error) {
	return patch[Project](ctx, c, c.projectPath(projectID), fields)
}

// DeleteProject deletes a project with its work items, cycles and modules.
func (c *Client) DeleteProject(ctx context.Context, projectID string) error {
	return c.do(ctx, http.MethodDelete, c.projectPath(projectID), nil, nil, nil)
}

// ArchiveProject archives a project: it stays readable, and Plane refuses
// to change it.
func (c *Client) ArchiveProject(ctx context.Context, projectID string) error {
	return c.do(ctx, http.MethodPost, c.projectPath(projectID, "archive"), nil, nil, nil)
}

// UnarchiveProject restores an archived project.
func (c *Client) UnarchiveProject(ctx context.Context, projectID string) error {
	return c.do(ctx, http.MethodDelete, c.projectPath(projectID, "archive"), nil, nil, nil)
}

// ProjectMembers lists a project's members with their project roles,
// removed ones too.
func (c *Client) ProjectMembers(ctx context.Context, projectID string) ([]ProjectMember, error) {
	return list[ProjectMember](ctx, c, c.projectPath(projectID, "project-members-lite"), nil)
}

// AddProjectMember adds a workspace member to a project. Plane refuses a
// role above the user's workspace role, and a user who is or was a member.
func (c *Client) AddProjectMember(ctx context.Context, projectID, userID string, role int) error {
	return c.do(ctx, http.MethodPost, c.projectPath(projectID, "members"), nil,
		map[string]any{"member": userID, "role": role}, nil)
}

// States lists a project's workflow states.
func (c *Client) States(ctx context.Context, projectID string) ([]State, error) {
	return list[State](ctx, c, c.projectPath(projectID, "states"), nil)
}

// CreateState adds a workflow state to a project.
func (c *Client) CreateState(ctx context.Context, projectID string, fields map[string]any) (State, error) {
	return post[State](ctx, c, c.projectPath(projectID, "states"), fields)
}

// UpdateState changes a state's fields. Making one state the default makes
// the others not.
func (c *Client) UpdateState(ctx context.Context, projectID, stateID string, fields map[string]any) (State, error) {
	return patch[State](ctx, c, c.projectPath(projectID, "states", stateID), fields)
}

// DeleteState deletes a state. Plane refuses the default state and a state
// that work items are in.
func (c *Client) DeleteState(ctx context.Context, projectID, stateID string) error {
	return c.do(ctx, http.MethodDelete, c.projectPath(projectID, "states", stateID), nil, nil, nil)
}

// Labels lists a project's labels.
func (c *Client) Labels(ctx context.Context, projectID string) ([]Label, error) {
	return list[Label](ctx, c, c.projectPath(projectID, "labels"), nil)
}

// Cycles lists a project's cycles but the archived ones.
func (c *Client) Cycles(ctx context.Context, projectID string) ([]Cycle, error) {
	return list[Cycle](ctx, c, c.projectPath(projectID, "cycles"), nil)
}

// ArchivedCycles lists a project's archived cycles.
func (c *Client) ArchivedCycles(ctx context.Context, projectID string) ([]Cycle, error) {
	return list[Cycle](ctx, c, c.projectPath(projectID, "archived-cycles"), nil)
}

// CreateCycle creates a cycle. Plane takes start_date and end_date both or
// neither, and refuses a cycle in a project with cycles turned off.
func (c *Client) CreateCycle(ctx context.Context, projectID string, fields map[string]any) (Cycle, error) {
	return post[Cycle](ctx, c, c.projectPath(projectID, "cycles"), fields)
}

// UpdateCycle changes a cycle's fields. Plane refuses to change a cycle
// that has ended or is archived.
func (c *Client) UpdateCycle(ctx context.Context, projectID, cycleID string, fields map[string]any) (Cycle, error) {
	return patch[Cycle](ctx, c, c.projectPath(projectID, "cycles", cycleID), fields)
}

// DeleteCycle deletes a cycle; its work items stay.
func (c *Client) DeleteCycle(ctx context.Context, projectID, cycleID string) error {
	return c.deleteGroup(ctx, "cycle", projectID, cycleID)
}

// ArchiveCycle archives a cycle that has ended.
func (c *Client) ArchiveCycle(ctx context.Context, projectID, cycleID string) error {
	return c.archive(ctx, "cycle", projectID, cycleID)
}

// UnarchiveCycle restores an archived cycle.
func (c *Client) UnarchiveCycle(ctx context.Context, projectID, cycleID string) error {
	return c.unarchive(ctx, "cycle", projectID, cycleID)
}

// TransferCycleIssues moves the work items of a cycle that are not
// completed or cancelled to another cycle. Plane refuses while the first
// cycle's end date is ahead.
func (c *Client) TransferCycleIssues(ctx context.Context, projectID, fromID, toID string) error {
	return c.do(ctx, http.MethodPost, c.projectPath(projectID, "cycles", fromID, "transfer-issues"), nil,
		map[string]string{"new_cycle_id": toID}, nil)
}

// Modules lists a project's modules but the archived ones.
func (c *Client) Modules(ctx context.Context, projectID string) ([]Module, error) {
	return list[Module](ctx, c, c.projectPath(projectID, "modules"), nil)
}

// ArchivedModules lists a project's archived modules.
func (c *Client) ArchivedModules(ctx context.Context, projectID string) ([]Module, error) {
	return list[Module](ctx, c, c.projectPath(projectID, "archived-modules"), nil)
}

// CreateModule creates a module. Plane drops members who are not project
// members, and refuses a module in a project with modules turned off.
func (c *Client) CreateModule(ctx context.Context, projectID string, fields map[string]any) (Module, error) {
	return post[Module](ctx, c, c.projectPath(projectID, "modules"), fields)
}

// UpdateModule changes a module's fields; members replaces them all. Plane
// refuses to change an archived module.
func (c *Client) UpdateModule(ctx context.Context, projectID, moduleID string, fields map[string]any) (Module, error) {
	return patch[Module](ctx, c, c.projectPath(projectID, "modules", moduleID), fields)
}

// DeleteModule deletes a module; its work items stay.
func (c *Client) DeleteModule(ctx context.Context, projectID, moduleID string) error {
	return c.deleteGroup(ctx, "module", projectID, moduleID)
}

// ArchiveModule archives a completed or cancelled module.
func (c *Client) ArchiveModule(ctx context.Context, projectID, moduleID string) error {
	return c.archive(ctx, "module", projectID, moduleID)
}

// UnarchiveModule restores an archived module.
func (c *Client) UnarchiveModule(ctx context.Context, projectID, moduleID string) error {
	return c.unarchive(ctx, "module", projectID, moduleID)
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

func (c *Client) deleteGroup(ctx context.Context, kind, projectID, groupID string) error {
	return c.do(ctx, http.MethodDelete, c.projectPath(projectID, kind+"s", groupID), nil, nil, nil)
}

func (c *Client) archive(ctx context.Context, kind, projectID, groupID string) error {
	return c.do(ctx, http.MethodPost, c.projectPath(projectID, kind+"s", groupID, "archive"), nil, nil, nil)
}

func (c *Client) unarchive(ctx context.Context, kind, projectID, groupID string) error {
	return c.do(ctx, http.MethodDelete, c.projectPath(projectID, "archived-"+kind+"s", groupID, "unarchive"), nil, nil, nil)
}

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
	return patch[Comment](ctx, c, c.projectPath(projectID, "work-items", issueID, "comments", commentID),
		map[string]string{"comment_html": html})
}

// Activities lists a work item's history, oldest first. Plane leaves out
// comments, which Comments reads.
func (c *Client) Activities(ctx context.Context, projectID, issueID string) ([]Activity, error) {
	return list[Activity](ctx, c, c.projectPath(projectID, "work-items", issueID, "activities"),
		url.Values{"expand": {"actor"}, "order_by": {"created_at"}})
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
