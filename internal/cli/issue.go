package cli

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/CalebFenton/planectl/internal/markup"
	"github.com/CalebFenton/planectl/internal/plane"
)

// priorities are Plane's work item priorities, most urgent first.
var priorities = []string{"urgent", "high", "medium", "low", "none"}

func checkPriority(p string) (string, error) {
	p = strings.ToLower(p)
	if !slices.Contains(priorities, p) {
		return "", fmt.Errorf("priority %q is not one of %s", p, strings.Join(priorities, ", "))
	}
	return p, nil
}

func newIssueCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "issue",
		Aliases: []string{"work-item", "wi"},
		Short:   "List, read, create and change work items",
	}
	cmd.AddCommand(newIssueListCmd(a), newIssueGetCmd(a), newIssueCreateCmd(a), newIssueUpdateCmd(a),
		newIssueSearchCmd(a), newIssueRelateCmd(a), newIssueRelationsCmd(a))
	return cmd
}

// issueFilter selects work items on the client: Community Edition's list
// endpoint filters nothing but external ids.
type issueFilter struct {
	includeCompleted bool
	states           []string // lower-case names
	groups           []string
	assignee         string   // user id, or "unassigned"
	labels           []string // lower-case names, all required
	priority         string
}

func (f issueFilter) keep(is plane.Issue) bool {
	var st plane.State
	is.State.As(&st)
	if !f.includeCompleted && len(f.states) == 0 && len(f.groups) == 0 &&
		(st.Group == "completed" || st.Group == "cancelled") {
		return false
	}
	if len(f.states) > 0 && !slices.Contains(f.states, strings.ToLower(st.Name)) {
		return false
	}
	if len(f.groups) > 0 && !slices.Contains(f.groups, st.Group) {
		return false
	}
	if f.priority != "" && is.Priority != f.priority {
		return false
	}
	switch f.assignee {
	case "":
	case "unassigned":
		if len(is.Assignees) > 0 {
			return false
		}
	default:
		if !slices.ContainsFunc(is.Assignees, func(r plane.Ref) bool { return r.ID == f.assignee }) {
			return false
		}
	}
	for _, want := range f.labels {
		if !slices.ContainsFunc(is.Labels, func(r plane.Ref) bool {
			var l plane.Label
			return r.As(&l) && strings.EqualFold(l.Name, want)
		}) {
			return false
		}
	}
	return true
}

var stateGroups = []string{"backlog", "unstarted", "started", "completed", "cancelled"}

func newIssueListCmd(a *app) *cobra.Command {
	var (
		project, assignee, priority, sort string
		states, groups, labels            []string
		includeCompleted                  bool
		limit                             int
	)
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List work items, newest first",
		Long: `List work items of one project, or of every project when --project is not
given. Completed and cancelled work items are left out unless
--include-completed, --state or --state-group asks for them.

Plane Community Edition's API cannot filter, so planectl reads pages of 100
and filters them itself; --limit stops it once enough items matched.`,
		Example: `  planectl issue list --assignee me
  planectl issue list --project ENG --state "In Progress" --label bug
  planectl issue list --state-group started,unstarted --json | jq -r '.[].identifier'`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			if err := a.connect(); err != nil {
				return err
			}
			f := issueFilter{includeCompleted: includeCompleted}
			for _, s := range states {
				f.states = append(f.states, strings.ToLower(s))
			}
			for _, g := range groups {
				g = strings.ToLower(g)
				if !slices.Contains(stateGroups, g) {
					return fmt.Errorf("state group %q is not one of %s", g, strings.Join(stateGroups, ", "))
				}
				f.groups = append(f.groups, g)
			}
			for _, l := range labels {
				f.labels = append(f.labels, strings.ToLower(l))
			}
			if priority != "" {
				var err error
				if f.priority, err = checkPriority(priority); err != nil {
					return err
				}
			}
			switch {
			case assignee == "":
			case strings.EqualFold(assignee, "unassigned"), strings.EqualFold(assignee, "none"):
				f.assignee = "unassigned"
			default:
				u, err := a.cache.user(ctx, assignee)
				if err != nil {
					return err
				}
				f.assignee = u.ID
			}
			orderBy, err := orderByFor(sort)
			if err != nil {
				return err
			}
			var projects []plane.Project
			if project != "" {
				p, err := a.cache.project(ctx, project)
				if err != nil {
					return err
				}
				projects = []plane.Project{p}
			} else {
				all, err := a.cache.allProjects(ctx)
				if err != nil {
					return err
				}
				for _, p := range all {
					if p.ArchivedAt == nil {
						projects = append(projects, p)
					}
				}
			}
			views := []IssueView{}
			for _, p := range projects {
				remaining := 0
				if limit > 0 {
					remaining = limit - len(views)
					if remaining <= 0 {
						break
					}
				}
				issues, err := a.client.Issues(ctx, p.ID, orderBy, remaining, f.keep)
				if err != nil {
					return fmt.Errorf("project %s: %w", p.Identifier, err)
				}
				for _, is := range issues {
					v, err := a.view(ctx, is)
					if err != nil {
						return err
					}
					views = append(views, v)
				}
			}
			return a.emit(views, func() error { return a.issueTable(views) })
		},
	}
	fl := cmd.Flags()
	fl.StringVarP(&project, "project", "P", "", "project identifier, name or id (default: every project)")
	fl.StringVarP(&assignee, "assignee", "a", "", "assignee: me, an email, a display name, or unassigned")
	fl.StringSliceVarP(&states, "state", "s", nil, "state names, comma-separated (any of)")
	fl.StringSliceVar(&groups, "state-group", nil, "state groups, comma-separated: "+strings.Join(stateGroups, ", "))
	fl.StringSliceVar(&labels, "label", nil, "label names, comma-separated (all of)")
	fl.StringVarP(&priority, "priority", "r", "", "priority: "+strings.Join(priorities, ", "))
	fl.BoolVarP(&includeCompleted, "include-completed", "c", false, "include completed and cancelled work items")
	fl.IntVarP(&limit, "limit", "l", 50, "most work items to print; 0 prints all")
	fl.StringVarP(&sort, "sort", "o", "created", "order: created, updated or priority (newest or most urgent first)")
	return cmd
}

func orderByFor(sort string) (string, error) {
	switch strings.ToLower(sort) {
	case "created", "":
		return "-created_at", nil
	case "updated":
		return "-updated_at", nil
	case "priority":
		return "priority", nil
	}
	return "", fmt.Errorf("sort %q is not created, updated or priority", sort)
}

func (a *app) issueTable(views []IssueView) error {
	rows := make([][]string, 0, len(views))
	for _, v := range views {
		rows = append(rows, []string{v.Identifier, v.State.Name, v.Priority, orDash(v.assigneeNames()), truncate(v.Title, 70)})
	}
	return a.table([]string{"ID", "STATE", "PRIORITY", "ASSIGNEE", "TITLE"}, rows)
}

// getIssue fetches a work item by identifier.
func (a *app) getIssue(ctx context.Context, ident string) (plane.Issue, error) {
	id, err := plane.ParseIdentifier(ident)
	if err != nil {
		return plane.Issue{}, err
	}
	return a.client.Issue(ctx, id)
}

func newIssueGetCmd(a *app) *cobra.Command {
	var comments bool
	cmd := &cobra.Command{
		Use:     "get ID",
		Short:   "Show one work item",
		Example: `  planectl issue get ENG-12 --json | jq -r .description`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if err := a.connect(); err != nil {
				return err
			}
			is, err := a.getIssue(ctx, args[0])
			if err != nil {
				return err
			}
			v, err := a.view(ctx, is)
			if err != nil {
				return err
			}
			if v.ParentID != "" {
				parent, err := a.client.IssueByID(ctx, is.Project.ID, v.ParentID)
				if err != nil {
					return fmt.Errorf("parent of %s: %w", v.Identifier, err)
				}
				v.Parent = fmt.Sprintf("%s-%d", v.Project.Identifier, parent.SequenceID)
			}
			if comments {
				cms, err := a.client.Comments(ctx, is.Project.ID, is.ID)
				if err != nil {
					return err
				}
				for _, cm := range cms {
					out, err := commentOut(cm)
					if err != nil {
						return err
					}
					v.Comments = append(v.Comments, out)
				}
			}
			return a.emit(v, func() error { return a.printIssue(v) })
		},
	}
	cmd.Flags().BoolVar(&comments, "comments", false, "include the comments")
	return cmd
}

func (a *app) printIssue(v IssueView) error {
	w := a.out
	fmt.Fprintf(w, "%s  %s\n", v.Identifier, v.Title)
	fmt.Fprintf(w, "State:     %s (%s)\n", v.State.Name, v.State.Group)
	fmt.Fprintf(w, "Priority:  %s\n", v.Priority)
	fmt.Fprintf(w, "Assignees: %s\n", orDash(v.assigneeNames()))
	fmt.Fprintf(w, "Labels:    %s\n", orDash(strings.Join(v.Labels, ", ")))
	if v.Parent != "" {
		fmt.Fprintf(w, "Parent:    %s\n", v.Parent)
	}
	if v.StartDate != "" || v.TargetDate != "" {
		fmt.Fprintf(w, "Dates:     %s → %s\n", orDash(v.StartDate), orDash(v.TargetDate))
	}
	fmt.Fprintf(w, "URL:       %s\n", v.URL)
	if v.Description != "" {
		fmt.Fprintf(w, "\n%s\n", v.Description)
	}
	for _, c := range v.Comments {
		when := ""
		if c.CreatedAt != nil {
			when = c.CreatedAt.Format("2006-01-02 15:04")
		}
		fmt.Fprintf(w, "\n--- %s, %s\n%s\n", c.Author, when, c.Body)
	}
	return nil
}

// issueFields are the flags create and update share.
type issueFields struct {
	title, description, descriptionFile string
	state, priority, parent             string
	startDate, targetDate               string
	assignees                           []string
	cycle, module                       string
}

func (f *issueFields) register(cmd *cobra.Command) {
	fl := cmd.Flags()
	fl.StringVarP(&f.title, "title", "t", "", "title")
	fl.StringVarP(&f.description, "description", "d", "", "description, Markdown")
	fl.StringVar(&f.descriptionFile, "description-file", "", "read the Markdown description from this file (- for stdin)")
	fl.StringVarP(&f.state, "state", "s", "", "state name")
	fl.StringVarP(&f.priority, "priority", "r", "", "priority: "+strings.Join(priorities, ", "))
	fl.StringSliceVarP(&f.assignees, "assignee", "a", nil, "assignees: me, emails or display names, comma-separated")
	fl.StringVar(&f.startDate, "start-date", "", "start date, YYYY-MM-DD")
	fl.StringVar(&f.targetDate, "target-date", "", "due date, YYYY-MM-DD")
	fl.StringVar(&f.cycle, "cycle", "", "add to this cycle (a work item is in one cycle at most)")
	fl.StringVar(&f.module, "module", "", "add to this module")
}

// fields converts the flags that were set to API fields. clearable
// values ("none") empty the field, for update.
func (f *issueFields) fields(ctx context.Context, a *app, cmd *cobra.Command, p plane.Project, isUpdate bool) (map[string]any, error) {
	out := map[string]any{}
	changed := cmd.Flags().Changed
	if changed("title") {
		out["name"] = f.title
	}
	if changed("description") || changed("description-file") {
		text, err := readText(f.description, f.descriptionFile, "description")
		if err != nil {
			return nil, err
		}
		html, err := markup.ToHTML(text)
		if err != nil {
			return nil, err
		}
		out["description_html"] = html
	}
	if changed("state") {
		s, err := a.cache.state(ctx, p, f.state)
		if err != nil {
			return nil, err
		}
		out["state"] = s.ID
	}
	if changed("priority") {
		pr, err := checkPriority(f.priority)
		if err != nil {
			return nil, err
		}
		out["priority"] = pr
	}
	if changed("assignee") {
		ids := []string{}
		for _, name := range f.assignees {
			if isUpdate && (strings.EqualFold(name, "none") || strings.EqualFold(name, "unassigned")) {
				continue
			}
			u, err := a.cache.user(ctx, name)
			if err != nil {
				return nil, err
			}
			ids = append(ids, u.ID)
		}
		out["assignees"] = ids
	}
	if changed("parent") {
		if isUpdate && strings.EqualFold(f.parent, "none") {
			out["parent"] = nil
		} else {
			parent, err := a.getIssue(ctx, f.parent)
			if err != nil {
				return nil, fmt.Errorf("--parent: %w", err)
			}
			out["parent"] = parent.ID
		}
	}
	for flag, key := range map[string]string{"start-date": "start_date", "target-date": "target_date"} {
		if !changed(flag) {
			continue
		}
		val, _ := cmd.Flags().GetString(flag)
		if isUpdate && (val == "" || strings.EqualFold(val, "none")) {
			out[key] = nil
		} else {
			out[key] = val
		}
	}
	return out, nil
}

// addToCycleAndModule applies --cycle and --module after the work item
// exists, because they are separate endpoints.
func (f *issueFields) addToCycleAndModule(ctx context.Context, a *app, p plane.Project, issueID string) error {
	if f.cycle != "" {
		c, err := a.cache.cycle(ctx, p, f.cycle)
		if err != nil {
			return err
		}
		if err := a.client.AddToCycle(ctx, p.ID, c.ID, issueID); err != nil {
			return err
		}
	}
	if f.module != "" {
		m, err := a.cache.module(ctx, p, f.module)
		if err != nil {
			return err
		}
		if err := a.client.AddToModule(ctx, p.ID, m.ID, issueID); err != nil {
			return err
		}
	}
	return nil
}

func newIssueCreateCmd(a *app) *cobra.Command {
	var (
		f       issueFields
		project string
		labels  []string
	)
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a work item",
		Example: `  planectl issue create --project ENG --title "Fix login" --assignee me --label bug
  planectl issue create -P ENG -t "Spec" --description-file spec.md --json | jq -r .identifier`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			if err := a.connect(); err != nil {
				return err
			}
			if f.title == "" {
				return fmt.Errorf("--title is required")
			}
			p, err := a.cache.project(ctx, project)
			if err != nil {
				return err
			}
			fields, err := f.fields(ctx, a, cmd, p, false)
			if err != nil {
				return err
			}
			if len(labels) > 0 {
				ids := []string{}
				for _, name := range labels {
					l, err := a.cache.label(ctx, p, name)
					if err != nil {
						return err
					}
					ids = append(ids, l.ID)
				}
				fields["labels"] = ids
			}
			created, err := a.client.CreateIssue(ctx, p.ID, fields)
			if err != nil {
				return err
			}
			if err := f.addToCycleAndModule(ctx, a, p, created.ID); err != nil {
				return fmt.Errorf("created %s-%d, then: %w", p.Identifier, created.SequenceID, err)
			}
			return a.printUpdated(ctx, p.ID, created.ID)
		},
	}
	f.register(cmd)
	cmd.Flags().StringVarP(&project, "project", "P", "", "project identifier, name or id (required)")
	cmd.Flags().StringVar(&f.parent, "parent", "", "parent work item, such as ENG-3")
	cmd.Flags().StringSliceVar(&labels, "label", nil, "label names, comma-separated")
	_ = cmd.MarkFlagRequired("project")
	return cmd
}

func newIssueUpdateCmd(a *app) *cobra.Command {
	var (
		f                                 issueFields
		addLabels, removeLabels           []string
		removeFromCycle, removeFromModule string
	)
	cmd := &cobra.Command{
		Use:   "update ID",
		Short: "Change fields of a work item",
		Long: `Change only the fields whose flags are given. --assignee replaces every
assignee (none clears them); --parent none, --start-date none and
--target-date none clear those fields.`,
		Example: `  planectl issue update ENG-12 --state "In Progress" --assignee me
  planectl issue update ENG-12 --add-label blocked --remove-label triage
  planectl issue update ENG-12 --cycle "Sprint 4"`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if err := a.connect(); err != nil {
				return err
			}
			is, err := a.getIssue(ctx, args[0])
			if err != nil {
				return err
			}
			p, err := a.cache.project(ctx, is.Project.ID)
			if err != nil {
				return err
			}
			fields, err := f.fields(ctx, a, cmd, p, true)
			if err != nil {
				return err
			}
			if len(addLabels) > 0 || len(removeLabels) > 0 {
				ids := []string{}
				for _, r := range is.Labels {
					ids = append(ids, r.ID)
				}
				for _, name := range addLabels {
					l, err := a.cache.label(ctx, p, name)
					if err != nil {
						return err
					}
					if !slices.Contains(ids, l.ID) {
						ids = append(ids, l.ID)
					}
				}
				for _, name := range removeLabels {
					l, err := a.cache.label(ctx, p, name)
					if err != nil {
						return err
					}
					ids = slices.DeleteFunc(ids, func(id string) bool { return id == l.ID })
				}
				fields["labels"] = ids
			}
			if len(fields) == 0 && f.cycle == "" && f.module == "" && removeFromCycle == "" && removeFromModule == "" {
				return errNothingToChange
			}
			if len(fields) > 0 {
				if err := a.client.UpdateIssue(ctx, p.ID, is.ID, fields); err != nil {
					return err
				}
			}
			if err := f.addToCycleAndModule(ctx, a, p, is.ID); err != nil {
				return err
			}
			if removeFromCycle != "" {
				c, err := a.cache.cycle(ctx, p, removeFromCycle)
				if err != nil {
					return err
				}
				if err := a.client.RemoveFromCycle(ctx, p.ID, c.ID, is.ID); err != nil {
					return err
				}
			}
			if removeFromModule != "" {
				m, err := a.cache.module(ctx, p, removeFromModule)
				if err != nil {
					return err
				}
				if err := a.client.RemoveFromModule(ctx, p.ID, m.ID, is.ID); err != nil {
					return err
				}
			}
			return a.printUpdated(ctx, p.ID, is.ID)
		},
	}
	f.register(cmd)
	fl := cmd.Flags()
	fl.StringVar(&f.parent, "parent", "", "parent work item, such as ENG-3, or none")
	fl.StringSliceVar(&addLabels, "add-label", nil, "labels to add, comma-separated")
	fl.StringSliceVar(&removeLabels, "remove-label", nil, "labels to remove, comma-separated")
	fl.StringVar(&removeFromCycle, "remove-cycle", "", "take the work item out of this cycle")
	fl.StringVar(&removeFromModule, "remove-module", "", "take the work item out of this module")
	return cmd
}

// printUpdated reads a work item back and prints it, so the output shows
// what Plane stored.
func (a *app) printUpdated(ctx context.Context, projectID, issueID string) error {
	is, err := a.client.IssueByID(ctx, projectID, issueID)
	if err != nil {
		return err
	}
	v, err := a.view(ctx, is)
	if err != nil {
		return err
	}
	return a.emit(v, func() error {
		fmt.Fprintf(a.out, "%s  %s\n%s\n", v.Identifier, v.Title, v.URL)
		return nil
	})
}

func newIssueSearchCmd(a *app) *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "search QUERY",
		Short: "Find work items by title or number across the workspace",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.connect(); err != nil {
				return err
			}
			hits, err := a.client.Search(cmd.Context(), args[0], limit)
			if err != nil {
				return err
			}
			type hit struct {
				ID         string `json:"id"`
				Identifier string `json:"identifier"`
				Title      string `json:"title"`
			}
			out := []hit{}
			for _, h := range hits {
				out = append(out, hit{ID: h.ID, Identifier: fmt.Sprintf("%s-%d", h.ProjectIdentifier, h.SequenceID), Title: h.Name})
			}
			return a.emit(out, func() error {
				rows := [][]string{}
				for _, h := range out {
					rows = append(rows, []string{h.Identifier, truncate(h.Title, 90)})
				}
				return a.table([]string{"ID", "TITLE"}, rows)
			})
		},
	}
	cmd.Flags().IntVarP(&limit, "limit", "l", 0, "most results (default: Plane's)")
	return cmd
}

func newIssueRelateCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "relate ID RELATION OTHER...",
		Short: "Record a relation between work items",
		Long: "RELATION is one of: " + strings.Join(plane.RelationTypes, ", ") + `.
Plane stores the reverse side too: ENG-1 blocking ENG-2 also shows ENG-2
blocked_by ENG-1. Plane Community Edition's API cannot remove a relation;
use the web app.`,
		Example: `  planectl issue relate ENG-1 blocking ENG-2 ENG-3`,
		Args:    cobra.MinimumNArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if err := a.connect(); err != nil {
				return err
			}
			relation := strings.ToLower(args[1])
			if !slices.Contains(plane.RelationTypes, relation) {
				return fmt.Errorf("relation %q is not one of %s", args[1], strings.Join(plane.RelationTypes, ", "))
			}
			is, err := a.getIssue(ctx, args[0])
			if err != nil {
				return err
			}
			var others []string
			for _, o := range args[2:] {
				other, err := a.getIssue(ctx, o)
				if err != nil {
					return err
				}
				others = append(others, other.ID)
			}
			if err := a.client.Relate(ctx, is.Project.ID, is.ID, relation, others...); err != nil {
				return err
			}
			return a.printRelations(ctx, is)
		},
	}
}

func newIssueRelationsCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "relations ID",
		Short: "List a work item's relations",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if err := a.connect(); err != nil {
				return err
			}
			is, err := a.getIssue(ctx, args[0])
			if err != nil {
				return err
			}
			return a.printRelations(ctx, is)
		},
	}
}

// printRelations prints relations as identifiers, grouped by type.
func (a *app) printRelations(ctx context.Context, is plane.Issue) error {
	rel, err := a.client.Relations(ctx, is.Project.ID, is.ID)
	if err != nil {
		return err
	}
	out := map[string][]string{}
	for _, typ := range plane.RelationTypes {
		for _, r := range rel[typ] {
			other, err := a.client.IssueByID(ctx, r.ProjectID, r.IssueID)
			if err != nil {
				return err
			}
			p, err := a.cache.project(ctx, r.ProjectID)
			if err != nil {
				return err
			}
			out[typ] = append(out[typ], fmt.Sprintf("%s-%d", p.Identifier, other.SequenceID))
		}
	}
	return a.emit(out, func() error {
		rows := [][]string{}
		for _, typ := range plane.RelationTypes {
			if ids := out[typ]; len(ids) > 0 {
				rows = append(rows, []string{typ, strings.Join(ids, ", ")})
			}
		}
		return a.table([]string{"RELATION", "WORK ITEMS"}, rows)
	})
}
