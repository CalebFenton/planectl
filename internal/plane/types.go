package plane

import (
	"encoding/json"
	"time"
)

// User is a workspace member as the v1 API returns it.
type User struct {
	ID          string `json:"id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	FirstName   string `json:"first_name"`
	LastName    string `json:"last_name"`
	// Role is set on workspace member lists: 20 admin, 15 member, 5 guest.
	Role int `json:"role,omitempty"`
}

// Project is a Plane project. Its Identifier prefixes work item ids (ENG-12).
type Project struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Identifier  string `json:"identifier"`
	Description string `json:"description"`
	CycleView   bool   `json:"cycle_view"`
	ModuleView  bool   `json:"module_view"`
	ArchivedAt  *Time  `json:"archived_at"`
}

// State is a workflow state of one project.
type State struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Group string `json:"group"` // backlog, unstarted, started, completed, cancelled
	Color string `json:"color"`
}

// Label is a label of one project.
type Label struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Color  string  `json:"color"`
	Parent *string `json:"parent"`
}

// Cycle is a time-boxed iteration of one project.
type Cycle struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	StartDate       *Time  `json:"start_date"`
	EndDate         *Time  `json:"end_date"`
	TotalIssues     int    `json:"total_issues"`
	CompletedIssues int    `json:"completed_issues"`
}

// Module groups work items of one project toward a deliverable.
type Module struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Status      string `json:"status"`
	TotalIssues int    `json:"total_issues"`
}

// Issue is a work item. With expand=state,labels,assignees the API returns
// objects for those fields; without it, ids. Ref decodes both.
type Issue struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	DescriptionHTML string `json:"description_html"`
	Priority        string `json:"priority"`
	SequenceID      int    `json:"sequence_id"`
	Project         Ref    `json:"project"`
	State           Ref    `json:"state"`
	Parent          *Ref   `json:"parent"`
	Assignees       []Ref  `json:"assignees"`
	Labels          []Ref  `json:"labels"`
	StartDate       string `json:"start_date"`
	TargetDate      string `json:"target_date"`
	CreatedAt       *Time  `json:"created_at"`
	UpdatedAt       *Time  `json:"updated_at"`
	CompletedAt     *Time  `json:"completed_at"`
	CreatedBy       string `json:"created_by"`
}

// Comment is a comment on a work item.
type Comment struct {
	ID          string `json:"id"`
	CommentHTML string `json:"comment_html"`
	Actor       Ref    `json:"actor"`
	ActorDetail *User  `json:"actor_detail"`
	CreatedAt   *Time  `json:"created_at"`
	EditedAt    *Time  `json:"edited_at"`
}

// SearchHit is one result of the workspace work item search.
type SearchHit struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	SequenceID        int    `json:"sequence_id"`
	ProjectIdentifier string `json:"project__identifier"`
	ProjectID         string `json:"project_id"`
}

// Ref is a related object that the API returns either as its id or, when
// expanded, as an object. Raw keeps the expanded object.
type Ref struct {
	ID  string
	Raw json.RawMessage
}

// UnmarshalJSON accepts a string id, null or an object with an "id" field.
func (r *Ref) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		return nil
	}
	if len(b) > 0 && b[0] == '"' {
		return json.Unmarshal(b, &r.ID)
	}
	var obj struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(b, &obj); err != nil {
		return err
	}
	r.ID = obj.ID
	r.Raw = append(json.RawMessage(nil), b...)
	return nil
}

// MarshalJSON writes the expanded object when there is one, else the id.
func (r Ref) MarshalJSON() ([]byte, error) {
	if len(r.Raw) > 0 {
		return r.Raw, nil
	}
	if r.ID == "" {
		return []byte("null"), nil
	}
	return json.Marshal(r.ID)
}

// As decodes the expanded object into v. It reports false when the field
// was not expanded.
func (r Ref) As(v any) bool {
	return len(r.Raw) > 0 && json.Unmarshal(r.Raw, v) == nil
}

// Time parses Plane's timestamps (RFC 3339) and plain dates (YYYY-MM-DD).
type Time struct{ time.Time }

// UnmarshalJSON accepts RFC 3339 timestamps, YYYY-MM-DD dates and null.
func (t *Time) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil || s == "" {
		return err
	}
	for _, layout := range []string{time.RFC3339Nano, time.DateOnly} {
		if parsed, err := time.Parse(layout, s); err == nil {
			t.Time = parsed
			return nil
		}
	}
	return &time.ParseError{Layout: time.RFC3339Nano, Value: s}
}

// MarshalJSON writes RFC 3339 in UTC.
func (t Time) MarshalJSON() ([]byte, error) {
	return json.Marshal(t.UTC().Format(time.RFC3339))
}
