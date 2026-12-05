package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/CalebFenton/planectl/internal/markup"
	"github.com/CalebFenton/planectl/internal/plane"
)

// IssueView is a work item as planectl prints it: names instead of ids,
// Markdown instead of HTML.
type IssueView struct {
	ID          string       `json:"id"`
	Identifier  string       `json:"identifier"`
	URL         string       `json:"url"`
	Title       string       `json:"title"`
	Description string       `json:"description"`
	State       StateView    `json:"state"`
	Priority    string       `json:"priority"`
	Assignees   []UserView   `json:"assignees"`
	Labels      []string     `json:"labels"`
	Project     ProjectView  `json:"project"`
	ParentID    string       `json:"parent_id,omitempty"`
	Parent      string       `json:"parent,omitempty"`
	StartDate   string       `json:"start_date,omitempty"`
	TargetDate  string       `json:"target_date,omitempty"`
	CreatedAt   *plane.Time  `json:"created_at,omitempty"`
	UpdatedAt   *plane.Time  `json:"updated_at,omitempty"`
	CompletedAt *plane.Time  `json:"completed_at,omitempty"`
	Comments    []CommentOut `json:"comments,omitempty"`
}

// StateView names a work item's state and its group.
type StateView struct {
	Name  string `json:"name"`
	Group string `json:"group"`
}

// UserView names a user.
type UserView struct {
	ID          string `json:"id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
}

// ProjectView names a project.
type ProjectView struct {
	ID         string `json:"id"`
	Identifier string `json:"identifier"`
	Name       string `json:"name"`
}

// CommentOut is a comment as planectl prints it.
type CommentOut struct {
	ID        string      `json:"id"`
	Author    string      `json:"author"`
	Body      string      `json:"body"`
	CreatedAt *plane.Time `json:"created_at,omitempty"`
}

func userView(u plane.User) UserView {
	return UserView{ID: u.ID, Email: u.Email, DisplayName: u.DisplayName}
}

// view converts an issue read with state, labels, assignees and project
// expanded.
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
	var p plane.Project
	if !is.Project.As(&p) {
		var err error
		if p, err = a.cache.project(ctx, is.Project.ID); err != nil {
			return v, err
		}
	}
	v.Project = ProjectView{ID: p.ID, Identifier: p.Identifier, Name: p.Name}
	v.Identifier = fmt.Sprintf("%s-%d", p.Identifier, is.SequenceID)
	v.URL = fmt.Sprintf("%s/%s/browse/%s/", a.cfg.URL, a.cfg.Workspace, v.Identifier)

	var st plane.State
	if is.State.As(&st) {
		v.State = StateView{Name: st.Name, Group: st.Group}
	}
	for _, r := range is.Assignees {
		var u plane.User
		if r.As(&u) {
			v.Assignees = append(v.Assignees, userView(u))
		} else {
			v.Assignees = append(v.Assignees, UserView{ID: r.ID})
		}
	}
	for _, r := range is.Labels {
		var l plane.Label
		if r.As(&l) {
			v.Labels = append(v.Labels, l.Name)
		}
	}
	if is.Parent != nil {
		v.ParentID = is.Parent.ID
	}
	desc, err := markup.ToMarkdown(is.DescriptionHTML)
	if err != nil {
		return v, fmt.Errorf("%s: convert description: %w", v.Identifier, err)
	}
	v.Description = desc
	return v, nil
}

// assigneeNames joins the display names of a work item's assignees.
func (v IssueView) assigneeNames() string {
	names := make([]string, 0, len(v.Assignees))
	for _, u := range v.Assignees {
		names = append(names, u.DisplayName)
	}
	return strings.Join(names, ", ")
}

// commentOut converts a comment read with its actor expanded.
func commentOut(cm plane.Comment) (CommentOut, error) {
	body, err := markup.ToMarkdown(cm.CommentHTML)
	if err != nil {
		return CommentOut{}, err
	}
	author := cm.Actor.ID
	var u plane.User
	if cm.Actor.As(&u) {
		author = u.DisplayName
	} else if cm.ActorDetail != nil {
		author = cm.ActorDetail.DisplayName
	}
	return CommentOut{ID: cm.ID, Author: author, Body: body, CreatedAt: cm.CreatedAt}, nil
}
