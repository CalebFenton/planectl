package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/CalebFenton/planectl/internal/markup"
	"github.com/CalebFenton/planectl/internal/plane"
)

// priorities are Plane's work item priorities, most urgent first, the
// order Plane sorts them in.
var priorities = []string{"urgent", "high", "medium", "low", "none"}

var stateGroups = []string{"backlog", "unstarted", "started", "completed", "cancelled"}

func checkPriority(p string) (string, error) {
	p = strings.ToLower(p)
	if !slices.Contains(priorities, p) {
		return "", fmt.Errorf("priority %q is not one of %s", p, strings.Join(priorities, ", "))
	}
	return p, nil
}

// isNone reports whether a flag value asks to clear the field.
func isNone(s string) bool {
	return strings.EqualFold(s, "none") || strings.EqualFold(s, "unassigned")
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
// endpoint filters on nothing but external ids.
type issueFilter struct {
	includeCompleted bool
	states           []string // lower-case names, any of
	groups           []string // any of
	assigneeID       string
	unassigned       bool
	labels           []string // lower-case names, all of
	priority         string
}

func (f issueFilter) keep(is plane.Issue) bool {
	var st plane.State
	if is.State.Obj != nil {
		st = *is.State.Obj
	}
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
	if f.unassigned && len(is.Assignees) > 0 {
		return false
	}
	if f.assigneeID != "" && !slices.ContainsFunc(is.Assignees, func(u plane.Expandable[plane.User]) bool { return u.ID == f.assigneeID }) {
		return false
	}
	for _, want := range f.labels {
		if !slices.ContainsFunc(is.Labels, func(l plane.Expandable[plane.Label]) bool {
			return l.Obj != nil && strings.EqualFold(l.Obj.Name, want)
		}) {
			return false
		}
	}
	return true
}

// issueSort is one --sort choice: how Plane orders a project's list, and
// the same order for merging several projects.
type issueSort struct {
	orderBy string
	cmp     func(a, b plane.Issue) int
}

var issueSorts = map[string]issueSort{
	"created": {"-created_at", func(a, b plane.Issue) int { return b.CreatedAt.Compare(a.CreatedAt) }},
	"updated": {"-updated_at", func(a, b plane.Issue) int { return b.UpdatedAt.Compare(a.UpdatedAt) }},
	"priority": {"priority", func(a, b plane.Issue) int {
		return cmp.Compare(slices.Index(priorities, a.Priority), slices.Index(priorities, b.Priority))
	}},
}

func newIssueListCmd(a *app) *cobra.Command {
	var (
		project, assignee, priority, sortBy string
		states, groups, labels              []string
		includeCompleted                    bool
		limit                               int
	)
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List work items, newest first",
		Long: `List work items of one project, or of every active project when --project is
not given. Completed and cancelled work items are left out unless
--include-completed, --state or --state-group asks for them.

Plane Community Edition's API cannot filter, so planectl reads pages of 100
and filters them itself; --limit stops it once enough items matched.`,
		Example: `  planectl issue list --assignee me
  planectl issue list --project ENG --state "In Progress" --label bug
  planectl issue list --state-group started,unstarted --json | jq -r '.[].identifier'`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			if limit < 0 {
				return fmt.Errorf("--limit %d is negative; 0 lists all", limit)
			}
			sort, ok := issueSorts[strings.ToLower(sortBy)]
			if !ok {
				return fmt.Errorf("--sort %q is not created, updated or priority", sortBy)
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
			case isNone(assignee):
				f.unassigned = true
			default:
				u, err := a.cache.user(ctx, assignee)
				if err != nil {
					return err
				}
				f.assigneeID = u.ID
			}
			projects, err := a.listProjects(ctx, project)
			if err != nil {
				return err
			}
			// The newest items overall are among each project's newest, so
			// reading up to limit from each and merging is exact.
			var issues []plane.Issue
			for _, p := range projects {
				n := 0
				for is, err := range a.client.Issues(ctx, p.ID, sort.orderBy) {
					if err != nil {
						return fmt.Errorf("project %s: %w", p.Identifier, err)
					}
					if !f.keep(is) {
						continue
					}
					issues = append(issues, is)
					n++
					if n == limit {
						break
					}
				}
			}
			slices.SortStableFunc(issues, sort.cmp)
			if limit > 0 && len(issues) > limit {
				issues = issues[:limit]
			}
			views, err := a.views(ctx, issues)
			if err != nil {
				return err
			}
			return a.printIssues(views)
		},
	}
	fl := cmd.Flags()
	fl.StringVarP(&project, "project", "P", "", "project identifier, name or id (default: every active project)")
	fl.StringVarP(&assignee, "assignee", "a", "", "assignee: me, an email, a display name, or none")
	fl.StringSliceVarP(&states, "state", "s", nil, "state names, comma-separated (any of)")
	fl.StringSliceVar(&groups, "state-group", nil, "state groups, comma-separated: "+strings.Join(stateGroups, ", "))
	fl.StringSliceVar(&labels, "label", nil, "label names, comma-separated (all of)")
	fl.StringVarP(&priority, "priority", "r", "", "priority: "+strings.Join(priorities, ", "))
	fl.BoolVarP(&includeCompleted, "include-completed", "c", false, "include completed and cancelled work items")
	fl.IntVarP(&limit, "limit", "l", 50, "most work items to print; 0 prints all")
	fl.StringVarP(&sortBy, "sort", "o", "created", "order: created or updated (newest first), or priority (most urgent first)")
	return cmd
}

// listProjects returns the named project, or every active project when
// key is empty.
func (a *app) listProjects(ctx context.Context, key string) ([]plane.Project, error) {
	if key != "" {
		p, err := a.cache.project(ctx, key)
		return []plane.Project{p}, err
	}
	all, err := a.cache.allProjects(ctx)
	return slices.DeleteFunc(slices.Clone(all), func(p plane.Project) bool { return p.ArchivedAt != nil }), err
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
			is, err := a.getIssue(ctx, args[0])
			if err != nil {
				return err
			}
			v, err := a.view(ctx, is)
			if err != nil {
				return err
			}
			if comments {
				if v.Comments, err = a.comments(ctx, is); err != nil {
					return err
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
		fmt.Fprintln(w)
		a.printComment(c)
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

func (f *issueFields) register(cmd *cobra.Command, parentHelp string) {
	fl := cmd.Flags()
	fl.StringVarP(&f.title, "title", "t", "", "title")
	fl.StringVarP(&f.description, "description", "d", "", "description, Markdown")
	fl.StringVar(&f.descriptionFile, "description-file", "", "read the Markdown description from this file (- for stdin)")
	cmd.MarkFlagsMutuallyExclusive("description", "description-file")
	fl.StringVarP(&f.state, "state", "s", "", "state name")
	fl.StringVarP(&f.priority, "priority", "r", "", "priority: "+strings.Join(priorities, ", "))
	fl.StringSliceVarP(&f.assignees, "assignee", "a", nil, "assignees: me, emails or display names, comma-separated")
	fl.StringVar(&f.parent, "parent", "", parentHelp)
	fl.StringVar(&f.startDate, "start-date", "", "start date, YYYY-MM-DD")
	fl.StringVar(&f.targetDate, "target-date", "", "due date, YYYY-MM-DD")
	fl.StringVar(&f.cycle, "cycle", "", "add to this cycle (a work item is in one cycle at most)")
	fl.StringVar(&f.module, "module", "", "add to this module")
}

// fields converts the flags that were set to API fields. On update, none
// clears assignees, parent and dates.
func (f *issueFields) fields(ctx context.Context, a *app, cmd *cobra.Command, p plane.Project, update bool) (map[string]any, error) {
	out := map[string]any{}
	set := cmd.Flags().Changed
	if set("title") {
		out["name"] = f.title
	}
	if set("description") || set("description-file") {
		text, err := a.readText(f.description, f.descriptionFile)
		if err != nil {
			return nil, err
		}
		if out["description_html"], err = markup.ToHTML(text); err != nil {
			return nil, err
		}
	}
	if set("state") {
		s, err := a.cache.state(ctx, p, f.state)
		if err != nil {
			return nil, err
		}
		out["state"] = s.ID
	}
	if set("priority") {
		pr, err := checkPriority(f.priority)
		if err != nil {
			return nil, err
		}
		out["priority"] = pr
	}
	if set("assignee") {
		ids := []string{}
		for _, name := range f.assignees {
			if update && isNone(name) {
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
	if set("parent") {
		if update && isNone(f.parent) {
			out["parent"] = nil
		} else {
			parent, err := a.getIssue(ctx, f.parent)
			if err != nil {
				return nil, fmt.Errorf("--parent: %w", err)
			}
			out["parent"] = parent.ID
		}
	}
	for _, d := range []struct{ flag, key, val string }{
		{"start-date", "start_date", f.startDate},
		{"target-date", "target_date", f.targetDate},
	} {
		switch {
		case !set(d.flag):
		case update && (d.val == "" || isNone(d.val)):
			out[d.key] = nil
		default:
			out[d.key] = d.val
		}
	}
	return out, nil
}

// addToCycleAndModule applies --cycle and --module, which are separate
// endpoints, once the work item exists.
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
		return a.client.AddToModule(ctx, p.ID, m.ID, issueID)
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
				id := plane.Identifier{Project: p.Identifier, Sequence: created.SequenceID}
				return fmt.Errorf("created %s, then: %w", id, err)
			}
			return a.printStored(ctx, p.ID, created.ID)
		},
	}
	f.register(cmd, "parent work item, such as ENG-3")
	cmd.Flags().StringVarP(&project, "project", "P", "", "project identifier, name or id (required)")
	cmd.Flags().StringSliceVar(&labels, "label", nil, "label names, comma-separated")
	_ = cmd.MarkFlagRequired("project")
	_ = cmd.MarkFlagRequired("title")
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
--target-date none clear those fields; an empty description clears it.`,
		Example: `  planectl issue update ENG-12 --state "In Progress" --assignee me
  planectl issue update ENG-12 --add-label blocked --remove-label triage
  planectl issue update ENG-12 --cycle "Sprint 4"`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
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
				for _, l := range is.Labels {
					ids = append(ids, l.ID)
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
				return errors.New("nothing to change: pass at least one flag")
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
			return a.printStored(ctx, p.ID, is.ID)
		},
	}
	f.register(cmd, "parent work item, such as ENG-3, or none")
	fl := cmd.Flags()
	fl.StringSliceVar(&addLabels, "add-label", nil, "labels to add, comma-separated")
	fl.StringSliceVar(&removeLabels, "remove-label", nil, "labels to remove, comma-separated")
	fl.StringVar(&removeFromCycle, "remove-cycle", "", "take the work item out of this cycle")
	fl.StringVar(&removeFromModule, "remove-module", "", "take the work item out of this module")
	return cmd
}

// printStored reads a work item back and prints it, so the output shows
// what Plane stored.
func (a *app) printStored(ctx context.Context, projectID, issueID string) error {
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
			hits, err := a.client.Search(cmd.Context(), args[0], limit)
			if err != nil {
				return err
			}
			type hit struct {
				ID         string `json:"id"`
				Identifier string `json:"identifier"`
				Title      string `json:"title"`
			}
			out := make([]hit, 0, len(hits))
			rows := make([][]string, 0, len(hits))
			for _, h := range hits {
				id := plane.Identifier{Project: h.ProjectIdentifier, Sequence: h.SequenceID}.String()
				out = append(out, hit{ID: h.ID, Identifier: id, Title: h.Name})
				rows = append(rows, []string{id, truncate(h.Name, 90)})
			}
			return a.emit(out, func() error { return a.table([]string{"ID", "TITLE"}, rows) })
		},
	}
	cmd.Flags().IntVarP(&limit, "limit", "l", 0, "most results (default: Plane's, 10)")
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
			is, err := a.getIssue(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return a.printRelations(cmd.Context(), is)
		},
	}
}

// printRelations prints relations as identifiers, grouped by type. A
// related work item the key's user cannot read shows as its id.
func (a *app) printRelations(ctx context.Context, is plane.Issue) error {
	rel, err := a.client.Relations(ctx, is.Project.ID, is.ID)
	if err != nil {
		return err
	}
	out := map[string][]string{}
	var rows [][]string
	for _, typ := range plane.RelationTypes {
		for _, r := range rel[typ] {
			name := r.IssueID
			other, err := a.client.IssueByID(ctx, r.ProjectID, r.IssueID)
			switch apiErr, ok := errors.AsType[*plane.APIError](err); {
			case ok && apiErr.Status == http.StatusNotFound:
			case err != nil:
				return err
			case other.Project.Obj != nil:
				name = plane.Identifier{Project: other.Project.Obj.Identifier, Sequence: other.SequenceID}.String()
			}
			out[typ] = append(out[typ], name)
		}
		if ids := out[typ]; len(ids) > 0 {
			rows = append(rows, []string{typ, strings.Join(ids, ", ")})
		}
	}
	return a.emit(out, func() error { return a.table([]string{"RELATION", "WORK ITEMS"}, rows) })
}
