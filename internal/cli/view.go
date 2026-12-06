package cli

import (
	"cmp"
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/CalebFenton/planectl/internal/markup"
	"github.com/CalebFenton/planectl/internal/plane"
)

// issueSummary is a work item as lists print it: names instead of ids,
// and no description, which would cost a reader of a long list more than
// the rest together.
type issueSummary struct {
	ID          string      `json:"id"`
	Identifier  string      `json:"identifier"`
	URL         string      `json:"url"`
	Title       string      `json:"title"`
	State       stateView   `json:"state"`
	Priority    string      `json:"priority"`
	Assignees   []userView  `json:"assignees"`
	Labels      []string    `json:"labels"`
	Project     projectView `json:"project"`
	Parent      string      `json:"parent,omitempty"`
	StartDate   string      `json:"start_date,omitempty"`
	TargetDate  string      `json:"target_date,omitempty"`
	CreatedAt   time.Time   `json:"created_at"`
	UpdatedAt   time.Time   `json:"updated_at"`
	CompletedAt *time.Time  `json:"completed_at,omitempty"`
}

// issueView is one work item as planectl prints it, with its description
// as Markdown.
type issueView struct {
	issueSummary
	Description string        `json:"description"`
	Comments    []commentView `json:"comments,omitzero"` // nil, so left out, unless asked for
}

type stateView struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Group string `json:"group"`
}

// userView names a user. Role is set for workspace members only.
type userView struct {
	ID          string `json:"id"`
	Email       string `json:"email,omitempty"`
	DisplayName string `json:"display_name,omitempty"`
	Name        string `json:"name,omitempty"`
	Role        string `json:"role,omitempty"`
}

type projectView struct {
	ID         string `json:"id"`
	Identifier string `json:"identifier"`
	Name       string `json:"name"`
}

type commentView struct {
	ID        string    `json:"id"`
	Author    userView  `json:"author"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

type activityView struct {
	ID        string    `json:"id"`
	Actor     userView  `json:"actor"`
	Verb      string    `json:"verb"`
	Field     string    `json:"field,omitempty"`
	OldValue  string    `json:"old_value,omitempty"`
	NewValue  string    `json:"new_value,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

func newActivityView(act plane.Activity) activityView {
	return activityView{
		ID: act.ID, Actor: expandedUser(act.Actor), Verb: act.Verb, Field: act.Field,
		OldValue: act.OldValue, NewValue: act.NewValue, CreatedAt: act.CreatedAt,
	}
}

// change leaves out a description's values: each is a whole HTML document.
func (v activityView) change() string {
	if v.Field == "" {
		return v.Verb
	}
	s := v.Verb + " " + v.Field
	if v.Field == "description" || v.OldValue == "" && v.NewValue == "" {
		return s
	}
	oneLine := func(s string) string { return orDash(truncate(strings.Join(strings.Fields(s), " "), 40)) }
	return s + ": " + oneLine(v.OldValue) + " → " + oneLine(v.NewValue)
}

// roleName names Plane's workspace and project role codes.
func roleName(role int) string {
	switch role {
	case 0:
		return ""
	case 20:
		return "admin"
	case 15:
		return "member"
	case 5:
		return "guest"
	}
	return strconv.Itoa(role)
}

func newUserView(u plane.User) userView {
	return userView{ID: u.ID, Email: u.Email, DisplayName: u.DisplayName, Name: fullName(u), Role: roleName(u.Role)}
}

// expandedUser views a user that Plane returned as an id, or as the object
// when the request expanded it.
func expandedUser(e plane.Expandable[plane.User]) userView {
	if u := e.Obj; u != nil {
		return newUserView(*u)
	}
	return userView{ID: e.ID}
}

func fullName(u plane.User) string { return strings.TrimSpace(u.FirstName + " " + u.LastName) }

// issueProject returns the work item's project, from the read when it was
// expanded.
func (a *app) issueProject(ctx context.Context, is plane.Issue) (plane.Project, error) {
	if p := is.Project.Obj; p != nil {
		return *p, nil
	}
	return a.cache.project(ctx, is.Project.ID)
}

func identifier(p plane.Project, is plane.Issue) plane.Identifier {
	return plane.Identifier{Project: p.Identifier, Sequence: is.SequenceID}
}

// summary converts a work item. A field that came back unexpanded shows
// its id, except the project, which the identifier needs.
func (a *app) summary(ctx context.Context, is plane.Issue) (issueSummary, error) {
	v := issueSummary{
		ID:          is.ID,
		Title:       is.Name,
		State:       stateView{ID: is.State.ID},
		Priority:    is.Priority,
		StartDate:   is.StartDate,
		TargetDate:  is.TargetDate,
		CreatedAt:   is.CreatedAt,
		UpdatedAt:   is.UpdatedAt,
		CompletedAt: is.CompletedAt,
		Assignees:   []userView{},
		Labels:      []string{},
	}
	p, err := a.issueProject(ctx, is)
	if err != nil {
		return v, err
	}
	v.Project = projectView{ID: p.ID, Identifier: p.Identifier, Name: p.Name}
	id := identifier(p, is)
	v.Identifier, v.URL = id.String(), a.client.IssueURL(id)
	if s := is.State.Obj; s != nil {
		v.State.Name, v.State.Group = s.Name, s.Group
	}
	for _, r := range is.Assignees {
		v.Assignees = append(v.Assignees, expandedUser(r))
	}
	for _, r := range is.Labels {
		if l := r.Obj; l != nil {
			v.Labels = append(v.Labels, l.Name)
		} else {
			v.Labels = append(v.Labels, r.ID)
		}
	}
	// Plane's API accepts a parent from the same project only.
	if ref := is.Parent.Obj; ref != nil {
		v.Parent = plane.Identifier{Project: p.Identifier, Sequence: ref.SequenceID}.String()
	} else {
		v.Parent = is.Parent.ID
	}
	return v, nil
}

// view converts a work item with its description.
func (a *app) view(ctx context.Context, is plane.Issue) (issueView, error) {
	s, err := a.summary(ctx, is)
	if err != nil {
		return issueView{}, err
	}
	desc, err := markup.ToMarkdown(is.DescriptionHTML)
	if err != nil {
		return issueView{}, fmt.Errorf("%s: convert description: %w", s.Identifier, err)
	}
	return issueView{issueSummary: s, Description: desc}, nil
}

func (v issueSummary) assigneeNames() string {
	names := make([]string, 0, len(v.Assignees))
	for _, u := range v.Assignees {
		names = append(names, cmp.Or(u.DisplayName, u.ID))
	}
	return strings.Join(names, ", ")
}

func newCommentView(cm plane.Comment) (commentView, error) {
	body, err := markup.ToMarkdown(cm.CommentHTML)
	if err != nil {
		return commentView{}, err
	}
	return commentView{ID: cm.ID, Author: expandedUser(cm.Actor), Body: body, CreatedAt: cm.CreatedAt}, nil
}

// printIssues prints work items as a list.
func (a *app) printIssues(ctx context.Context, issues []plane.Issue) error {
	views := make([]issueSummary, 0, len(issues))
	for _, is := range issues {
		v, err := a.summary(ctx, is)
		if err != nil {
			return err
		}
		views = append(views, v)
	}
	return emitTable(a, views, []string{"ID", "STATE", "PRIORITY", "ASSIGNEE", "TITLE"}, func(v issueSummary) []string {
		return []string{v.Identifier, v.State.Name, v.Priority, orDash(v.assigneeNames()), truncate(v.Title, 70)}
	})
}

func (a *app) printComment(c commentView) {
	fmt.Fprintf(a.out, "--- %s, %s, id %s\n%s\n",
		cmp.Or(c.Author.DisplayName, c.Author.ID), c.CreatedAt.Local().Format("2006-01-02 15:04"), c.ID, c.Body)
}
