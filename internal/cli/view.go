package cli

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/CalebFenton/planectl/internal/markup"
	"github.com/CalebFenton/planectl/internal/plane"
)

// IssueView is a work item as planectl prints it: names instead of ids,
// Markdown instead of HTML.
type IssueView struct {
	ID          string        `json:"id"`
	Identifier  string        `json:"identifier"`
	URL         string        `json:"url"`
	Title       string        `json:"title"`
	Description string        `json:"description"`
	State       StateView     `json:"state"`
	Priority    string        `json:"priority"`
	Assignees   []UserView    `json:"assignees"`
	Labels      []string      `json:"labels"`
	Project     ProjectView   `json:"project"`
	Parent      string        `json:"parent,omitempty"`
	StartDate   string        `json:"start_date,omitempty"`
	TargetDate  string        `json:"target_date,omitempty"`
	CreatedAt   time.Time     `json:"created_at"`
	UpdatedAt   time.Time     `json:"updated_at"`
	CompletedAt *time.Time    `json:"completed_at,omitempty"`
	Comments    []CommentView `json:"comments,omitzero"` // nil, so left out, unless asked for
}

// StateView names a work item's state and its group.
type StateView struct {
	Name  string `json:"name"`
	Group string `json:"group"`
}

// UserView names a user. Role is set for workspace members only.
type UserView struct {
	ID          string `json:"id"`
	Email       string `json:"email,omitempty"`
	DisplayName string `json:"display_name,omitempty"`
	Name        string `json:"name,omitempty"`
	Role        string `json:"role,omitempty"`
}

// ProjectView names a project.
type ProjectView struct {
	ID         string `json:"id"`
	Identifier string `json:"identifier"`
	Name       string `json:"name"`
}

// CommentView is a comment as planectl prints it.
type CommentView struct {
	ID        string    `json:"id"`
	Author    string    `json:"author"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

func userView(u plane.User) UserView {
	return UserView{ID: u.ID, Email: u.Email, DisplayName: u.DisplayName, Name: fullName(u)}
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

func (a *app) issueURL(id plane.Identifier) string {
	return fmt.Sprintf("%s/%s/browse/%s/", a.client.BaseURL, a.client.Workspace, id)
}

// view converts a work item. A field that came back unexpanded shows its
// id, except the project, which the identifier needs.
func (a *app) view(ctx context.Context, is plane.Issue) (IssueView, error) {
	v := IssueView{
		ID:          is.ID,
		Title:       is.Name,
		Priority:    is.Priority,
		StartDate:   is.StartDate,
		TargetDate:  is.TargetDate,
		CreatedAt:   is.CreatedAt,
		UpdatedAt:   is.UpdatedAt,
		CompletedAt: is.CompletedAt,
		Assignees:   []UserView{},
		Labels:      []string{},
	}
	p, err := a.issueProject(ctx, is)
	if err != nil {
		return v, err
	}
	v.Project = ProjectView{ID: p.ID, Identifier: p.Identifier, Name: p.Name}
	id := plane.Identifier{Project: p.Identifier, Sequence: is.SequenceID}
	v.Identifier, v.URL = id.String(), a.issueURL(id)
	if s := is.State.Obj; s != nil {
		v.State = StateView{Name: s.Name, Group: s.Group}
	} else {
		v.State = StateView{Name: is.State.ID}
	}
	for _, r := range is.Assignees {
		if u := r.Obj; u != nil {
			v.Assignees = append(v.Assignees, userView(*u))
		} else {
			v.Assignees = append(v.Assignees, UserView{ID: r.ID})
		}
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
	desc, err := markup.ToMarkdown(is.DescriptionHTML)
	if err != nil {
		return v, fmt.Errorf("%s: convert description: %w", v.Identifier, err)
	}
	v.Description = desc
	return v, nil
}

func (v IssueView) assigneeNames() string {
	names := make([]string, 0, len(v.Assignees))
	for _, u := range v.Assignees {
		names = append(names, cmp.Or(u.DisplayName, u.ID))
	}
	return strings.Join(names, ", ")
}

func commentView(cm plane.Comment) (CommentView, error) {
	body, err := markup.ToMarkdown(cm.CommentHTML)
	if err != nil {
		return CommentView{}, err
	}
	author := cm.Actor.ID
	if u := cm.Actor.Obj; u != nil {
		author = cmp.Or(u.DisplayName, author)
	}
	return CommentView{ID: cm.ID, Author: author, Body: body, CreatedAt: cm.CreatedAt}, nil
}

func (a *app) printIssues(ctx context.Context, issues []plane.Issue) error {
	views := make([]IssueView, 0, len(issues))
	for _, is := range issues {
		v, err := a.view(ctx, is)
		if err != nil {
			return err
		}
		views = append(views, v)
	}
	return emitTable(a, views, []string{"ID", "STATE", "PRIORITY", "ASSIGNEE", "TITLE"}, func(v IssueView) []string {
		return []string{v.Identifier, v.State.Name, v.Priority, orDash(v.assigneeNames()), truncate(v.Title, 70)}
	})
}

func (a *app) printComment(c CommentView) {
	fmt.Fprintf(a.out, "--- %s, %s\n%s\n", c.Author, c.CreatedAt.Local().Format("2006-01-02 15:04"), c.Body)
}
