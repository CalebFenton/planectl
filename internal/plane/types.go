package plane

import (
	"encoding/json"
	"time"
)

// User is a Plane user.
type User struct {
	ID          string `json:"id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	FirstName   string `json:"first_name"`
	LastName    string `json:"last_name"`
	// Role is set by the workspace member list only.
	Role int `json:"role"`
}

// Project is a Plane project. Its Identifier prefixes work item ids (ENG-12).
type Project struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Identifier  string     `json:"identifier"`
	Description string     `json:"description"`
	Network     int        `json:"network"`      // NetworkPublic or NetworkPrivate
	ProjectLead string     `json:"project_lead"` // user id
	CycleView   bool       `json:"cycle_view"`
	ModuleView  bool       `json:"module_view"`
	IntakeView  bool       `json:"intake_view"`
	ArchivedAt  *time.Time `json:"archived_at"`
}

// A project's network says who may see and join it: every workspace member
// but guests, or only the members it adds. Plane calls private "secret".
const (
	NetworkPrivate = 0
	NetworkPublic  = 2
)

// ProjectMember is a user in a project's member list. Its ID is the user's
// id, not the membership's, and Role is the project role.
type ProjectMember struct {
	User
	IsActive bool `json:"is_active"`
}

// State is a workflow state of one project.
type State struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Group       string `json:"group"` // backlog, unstarted, started, completed, cancelled
	Color       string `json:"color"`
	Description string `json:"description"`
	Default     bool   `json:"default"` // the state new work items get
}

// Label is a label of one project.
type Label struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

// Cycle is a time-boxed iteration of one project.
type Cycle struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	Description     string     `json:"description"`
	OwnedBy         string     `json:"owned_by"` // user id
	StartDate       *time.Time `json:"start_date"`
	EndDate         *time.Time `json:"end_date"`
	TotalIssues     int        `json:"total_issues"`
	CompletedIssues int        `json:"completed_issues"`
}

// Module groups work items of one project toward a deliverable.
type Module struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Status      string `json:"status"`
	Lead        string `json:"lead"`        // user id
	StartDate   string `json:"start_date"`  // YYYY-MM-DD
	TargetDate  string `json:"target_date"` // YYYY-MM-DD
	TotalIssues int    `json:"total_issues"`
}

// IssueRef is how Plane expands a work item's parent.
type IssueRef struct {
	SequenceID int `json:"sequence_id"`
}

// Issue is a work item.
type Issue struct {
	ID              string               `json:"id"`
	Name            string               `json:"name"`
	DescriptionHTML string               `json:"description_html"`
	Priority        string               `json:"priority"`
	SequenceID      int                  `json:"sequence_id"`
	Project         Expandable[Project]  `json:"project"`
	State           Expandable[State]    `json:"state"`
	Parent          Expandable[IssueRef] `json:"parent"`
	Assignees       []Expandable[User]   `json:"assignees"`
	Labels          []Expandable[Label]  `json:"labels"`
	StartDate       string               `json:"start_date"`  // YYYY-MM-DD
	TargetDate      string               `json:"target_date"` // YYYY-MM-DD
	CreatedAt       time.Time            `json:"created_at"`
	UpdatedAt       time.Time            `json:"updated_at"`
	CompletedAt     *time.Time           `json:"completed_at"`
}

// Comment is a comment on a work item.
type Comment struct {
	ID          string           `json:"id"`
	CommentHTML string           `json:"comment_html"`
	Actor       Expandable[User] `json:"actor"`
	CreatedAt   time.Time        `json:"created_at"`
}

// Activity is one change in a work item's history. OldValue and NewValue
// are what Plane shows: a state's name, a priority, a description's HTML.
type Activity struct {
	ID        string           `json:"id"`
	Verb      string           `json:"verb"`  // created, updated, deleted
	Field     string           `json:"field"` // empty when the work item itself was created
	OldValue  string           `json:"old_value"`
	NewValue  string           `json:"new_value"`
	Actor     Expandable[User] `json:"actor"`
	CreatedAt time.Time        `json:"created_at"`
}

// Link is a URL attached to a work item.
type Link struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	URL       string    `json:"url"`
	CreatedAt time.Time `json:"created_at"`
}

// SearchHit is one result of the workspace work item search.
type SearchHit struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	SequenceID        int    `json:"sequence_id"`
	ProjectIdentifier string `json:"project__identifier"`
}

// Expandable is a related object that the API returns as its id, or as
// the object when the request names the field in expand.
type Expandable[T any] struct {
	ID  string
	Obj *T // nil unless expanded
}

// UnmarshalJSON accepts null, an id string, or an object with an "id"
// field.
func (e *Expandable[T]) UnmarshalJSON(b []byte) error {
	*e = Expandable[T]{}
	if string(b) == "null" {
		return nil
	}
	if b[0] == '"' {
		return json.Unmarshal(b, &e.ID)
	}
	var withID struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(b, &withID); err != nil {
		return err
	}
	e.ID, e.Obj = withID.ID, new(T)
	return json.Unmarshal(b, e.Obj)
}

// RelationRef points at the other work item of a relation.
type RelationRef struct {
	ProjectID string `json:"project_id"`
	IssueID   string `json:"issue_id"`
}
