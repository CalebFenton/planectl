package cli

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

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
		return "", usagef("priority %q is not one of %s", p, strings.Join(priorities, ", "))
	}
	return p, nil
}

func checkStateGroup(g string) (string, error) {
	g = strings.ToLower(g)
	if !slices.Contains(stateGroups, g) {
		return "", usagef("state group %q is not one of %s", g, strings.Join(stateGroups, ", "))
	}
	return g, nil
}

func isNone(s string) bool { return strings.EqualFold(s, "none") }

func dateValue(flag, val string) (any, error) {
	if isNone(val) {
		return nil, nil
	}
	if _, err := time.Parse(time.DateOnly, val); err != nil {
		return nil, usagef("--%s %q is not YYYY-MM-DD", flag, val)
	}
	return val, nil
}

func newIssueCmd(a *app) *cobra.Command {
	return group("issue", []string{"issues", "work-item", "wi"}, "List, read, create, change and delete work items",
		newIssueListCmd(a), newIssueGetCmd(a), newIssueCreateCmd(a), newIssueUpdateCmd(a),
		newIssueBatchUpdateCmd(a), newIssueDeleteCmd(a), newIssueSearchCmd(a),
		newIssueRelateCmd(a), newIssueRelationsCmd(a), newIssueActivityCmd(a), newIssueLinkCmd(a))
}

// issueFilter selects work items on the client: Community Edition's list
// endpoint filters on nothing but external ids.
type issueFilter struct {
	includeCompleted bool
	states           []string // names or ids, any of
	groups           []string // any of
	assigneeID       string
	unassigned       bool
	labels           []string // names or ids, all of
	priority         string
	updatedSince     time.Time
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
	if len(f.states) > 0 && !slices.ContainsFunc(f.states, func(want string) bool {
		return want == is.State.ID || strings.EqualFold(want, st.Name)
	}) {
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
	if is.UpdatedAt.Before(f.updatedSince) {
		return false
	}
	for _, want := range f.labels {
		if !slices.ContainsFunc(is.Labels, func(l plane.Expandable[plane.Label]) bool {
			return want == l.ID || l.Obj != nil && strings.EqualFold(want, l.Obj.Name)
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
		return cmp.Or(
			cmp.Compare(slices.Index(priorities, a.Priority), slices.Index(priorities, b.Priority)),
			b.CreatedAt.Compare(a.CreatedAt),
		)
	}},
}

// parseSince reads a point in time as a date, an RFC 3339 time, or an age
// such as 36h, 7d or 2w.
func parseSince(s string, now time.Time) (time.Time, error) {
	if t, err := time.ParseInLocation(time.DateOnly, s, time.Local); err == nil {
		return t, nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	if days, ok := map[string]int{"d": 1, "w": 7}[s[max(len(s)-1, 0):]]; ok {
		if n, err := strconv.Atoi(s[:len(s)-1]); err == nil && n >= 0 {
			return now.AddDate(0, 0, -n*days), nil
		}
	}
	if d, err := time.ParseDuration(s); err == nil && d >= 0 {
		return now.Add(-d), nil
	}
	return time.Time{}, usagef("--updated-since %q is not YYYY-MM-DD, an RFC 3339 time, or an age such as 36h, 7d or 2w", s)
}

func newIssueListCmd(a *app) *cobra.Command {
	var (
		project, assignee, priority, sortBy, since string
		states, groups, labels                     []string
		includeCompleted                           bool
		limit                                      int
	)
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List work items, newest first",
		Long: `List work items of one project, or of every active project when --project is
not given. Completed and cancelled work items are left out unless
--include-completed, --state or --state-group asks for them.

Plane Community Edition's API cannot filter, so planectl reads pages of 100
and filters them itself. --limit stops it once enough items matched;
--updated-since sorts by update time unless --sort is given, and then stops
reading a project at its first older work item.`,
		Example: `  planectl issue list --assignee me --updated-since 7d
  planectl issue list --project ENG --state "In Progress" --label bug
  planectl issue list --state-group started,unstarted --json | jq -r '.[].identifier'`,
		Args: cobra.NoArgs,
		RunE: a.online(func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			if limit < 0 {
				return usagef("--limit %d is negative; 0 lists all", limit)
			}
			f := issueFilter{includeCompleted: includeCompleted}
			if cmd.Flags().Changed("updated-since") {
				var err error
				if f.updatedSince, err = parseSince(since, time.Now()); err != nil {
					return err
				}
				if !cmd.Flags().Changed("sort") {
					sortBy = "updated"
				}
			}
			sort, ok := issueSorts[strings.ToLower(sortBy)]
			if !ok {
				return usagef("--sort %q is not created, updated or priority", sortBy)
			}
			var err error
			if f.states, _, err = sliceFlag(cmd, "state", states); err != nil {
				return err
			}
			if f.labels, _, err = sliceFlag(cmd, "label", labels); err != nil {
				return err
			}
			if groups, _, err = sliceFlag(cmd, "state-group", groups); err != nil {
				return err
			}
			for _, g := range groups {
				if g, err = checkStateGroup(g); err != nil {
					return err
				}
				f.groups = append(f.groups, g)
			}
			if cmd.Flags().Changed("priority") {
				if f.priority, err = checkPriority(priority); err != nil {
					return err
				}
			}
			switch {
			case !cmd.Flags().Changed("assignee"):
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
			// Each project's list arrives in sort order, so the first limit
			// matches of every project hold the first limit overall.
			var issues []plane.Issue
			for _, p := range projects {
				n := 0
				for is, err := range a.client.Issues(ctx, p.ID, sort.orderBy) {
					if err != nil {
						return fmt.Errorf("project %s: %w", p.Identifier, err)
					}
					if sortBy == "updated" && is.UpdatedAt.Before(f.updatedSince) {
						break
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
			return a.printIssues(ctx, issues)
		}),
	}
	fl := cmd.Flags()
	fl.StringVarP(&project, "project", "P", "", "project identifier, name or id (default: every active project)")
	fl.StringVarP(&assignee, "assignee", "a", "", "assignee: me, an email, a display name, an id, or none")
	fl.StringSliceVarP(&states, "state", "s", nil, "state names or ids, comma-separated (any of)")
	fl.StringSliceVar(&groups, "state-group", nil, "state groups, comma-separated: "+strings.Join(stateGroups, ", "))
	fl.StringSliceVar(&labels, "label", nil, "label names or ids, comma-separated (all of)")
	fl.StringVarP(&priority, "priority", "r", "", "priority: "+strings.Join(priorities, ", "))
	fl.StringVar(&since, "updated-since", "", "only work items updated since then: YYYY-MM-DD, RFC 3339, or an age such as 36h, 7d, 2w")
	fl.BoolVarP(&includeCompleted, "include-completed", "c", false, "include completed and cancelled work items")
	fl.IntVarP(&limit, "limit", "l", 50, "most work items to print; 0 prints all")
	fl.StringVarP(&sortBy, "sort", "o", "created", "order: created or updated (newest first), or priority (most urgent first)")
	return cmd
}

func (a *app) listProjects(ctx context.Context, key string) ([]plane.Project, error) {
	if key != "" {
		p, err := a.cache.project(ctx, key)
		if err != nil {
			return nil, err
		}
		return []plane.Project{p}, nil
	}
	all, err := a.cache.allProjects(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(slices.Clone(all), func(p plane.Project) bool { return p.ArchivedAt != nil }), nil
}

// getIssue fetches a work item by identifier or browse URL.
func (a *app) getIssue(ctx context.Context, ident string) (plane.Issue, error) {
	id, err := plane.ParseIdentifier(ident)
	if err != nil {
		return plane.Issue{}, usage(err)
	}
	is, err := a.client.Issue(ctx, id)
	if plane.HTTPStatus(err) == http.StatusNotFound {
		return is, notFoundf("no work item %s in workspace %s", id, a.client.Workspace)
	}
	return is, err
}

func newIssueGetCmd(a *app) *cobra.Command {
	var comments bool
	cmd := &cobra.Command{
		Use:     "get ID",
		Aliases: []string{"view", "show"},
		Short:   "Show one work item",
		Example: `  planectl issue get ENG-12 --json | jq -r .description`,
		Args:    cobra.ExactArgs(1),
		RunE: a.online(func(cmd *cobra.Command, args []string) error {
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
		}),
	}
	cmd.Flags().BoolVar(&comments, "comments", false, "include the comments")
	return cmd
}

func (a *app) printIssue(v issueView) error {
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

type issueEdit struct {
	title, state, stateGroup, priority, parent string
	startDate, targetDate                      string
	assignees, labels                          listEdit
	cycle, module, removeCycle, removeModule   string
	dryRun                                     bool
}

// listEdit holds the flags of a list field NAME: --NAME replaces the list,
// --add-NAME and --remove-NAME change it.
type listEdit struct{ set, add, remove []string }

func (e *issueEdit) register(cmd *cobra.Command, update bool) {
	fl := cmd.Flags()
	fl.StringVarP(&e.title, "title", "t", "", "title")
	textFlags(cmd, "description", "d", "description, Markdown", "Markdown description")
	fl.StringVarP(&e.state, "state", "s", "", "state name or id")
	fl.StringVar(&e.stateGroup, "state-group", "", "the project's one state in this group: "+strings.Join(stateGroups, ", "))
	cmd.MarkFlagsMutuallyExclusive("state", "state-group")
	fl.StringVarP(&e.priority, "priority", "r", "", "priority: "+strings.Join(priorities, ", "))
	orNone := ""
	if update {
		orNone = ", or none"
	}
	fl.StringSliceVarP(&e.assignees.set, "assignee", "a", nil, "assignees: me, emails, display names or ids, comma-separated"+orNone)
	fl.StringVar(&e.parent, "parent", "", "parent work item, such as ENG-3"+orNone)
	fl.StringVar(&e.startDate, "start-date", "", "start date, YYYY-MM-DD"+orNone)
	fl.StringVar(&e.targetDate, "target-date", "", "due date, YYYY-MM-DD"+orNone)
	fl.StringVar(&e.cycle, "cycle", "", "add to this cycle, name or id (a work item is in one cycle at most)")
	fl.StringVar(&e.module, "module", "", "add to this module, name or id")
	fl.BoolVar(&e.dryRun, "dry-run", false, "resolve and check everything, print the request as JSON, and change nothing")
	if !update {
		fl.StringSliceVar(&e.labels.set, "label", nil, "label names or ids, comma-separated")
		return
	}
	fl.StringSliceVar(&e.assignees.add, "add-assignee", nil, "assignees to add, comma-separated")
	fl.StringSliceVar(&e.assignees.remove, "remove-assignee", nil, "assignees to remove, comma-separated")
	cmd.MarkFlagsMutuallyExclusive("assignee", "add-assignee")
	cmd.MarkFlagsMutuallyExclusive("assignee", "remove-assignee")
	fl.StringSliceVar(&e.labels.add, "add-label", nil, "label names or ids to add, comma-separated")
	fl.StringSliceVar(&e.labels.remove, "remove-label", nil, "label names or ids to remove, comma-separated")
	fl.StringVar(&e.removeCycle, "remove-cycle", "", "take the work item out of this cycle, name or id")
	fl.StringVar(&e.removeModule, "remove-module", "", "take the work item out of this module, name or id")
}

// ids resolves the flags of the list field name to the list's new ids,
// given its current ids. ok is false when none of the flags was given.
func (l listEdit) ids(cmd *cobra.Command, name string, current []string, resolve func(string) (string, error)) (ids []string, ok bool, err error) {
	set, setOK, err := sliceFlag(cmd, name, l.set)
	if err != nil {
		return nil, false, err
	}
	add, addOK, err := sliceFlag(cmd, "add-"+name, l.add)
	if err != nil {
		return nil, false, err
	}
	remove, removeOK, err := sliceFlag(cmd, "remove-"+name, l.remove)
	if err != nil || !setOK && !addOK && !removeOK {
		return nil, false, err
	}
	ids = []string{}
	if setOK {
		add = set
	} else {
		ids = append(ids, current...)
	}
	// Removing first lets a name given to both flags stay.
	for _, step := range []struct {
		names []string
		add   bool
	}{{remove, false}, {add, true}} {
		for _, n := range step.names {
			id, err := resolve(n)
			if err != nil {
				return nil, false, err
			}
			ids = slices.DeleteFunc(ids, func(have string) bool { return have == id })
			if step.add {
				ids = append(ids, id)
			}
		}
	}
	return ids, true, nil
}

// membershipOp is one cycle or module change, which Plane takes on its own
// endpoints rather than in a work item's fields.
type membershipOp struct {
	group  *issueGroup
	id     string
	remove bool
}

// resolve converts the flags that were set to API fields and membership
// changes. existing is the work item an update changes, nil on create.
func (e *issueEdit) resolve(ctx context.Context, a *app, cmd *cobra.Command, p plane.Project, existing *plane.Issue) (map[string]any, []membershipOp, error) {
	out := map[string]any{}
	set := cmd.Flags().Changed
	if set("title") {
		if strings.TrimSpace(e.title) == "" {
			return nil, nil, usagef("--title is empty")
		}
		out["name"] = e.title
	}
	if text, ok, err := a.readText(cmd, "description"); err != nil {
		return nil, nil, err
	} else if ok {
		if out["description_html"], err = markup.ToHTML(text); err != nil {
			return nil, nil, err
		}
	}
	switch {
	case set("state"):
		s, err := a.cache.state(ctx, p, e.state)
		if err != nil {
			return nil, nil, err
		}
		out["state"] = s.ID
	case set("state-group"):
		s, err := a.cache.stateInGroup(ctx, p, e.stateGroup)
		if err != nil {
			return nil, nil, err
		}
		out["state"] = s.ID
	}
	if set("priority") {
		pr, err := checkPriority(e.priority)
		if err != nil {
			return nil, nil, err
		}
		out["priority"] = pr
	}
	var assignees, labels []string
	if existing != nil {
		for _, u := range existing.Assignees {
			assignees = append(assignees, u.ID)
		}
		for _, l := range existing.Labels {
			labels = append(labels, l.ID)
		}
	}
	if slices.ContainsFunc(e.assignees.set, isNone) {
		if len(e.assignees.set) > 1 {
			return nil, nil, usagef("--assignee none cannot go with other assignees")
		}
		out["assignees"] = []string{}
	} else if ids, ok, err := e.assignees.ids(cmd, "assignee", assignees, func(name string) (string, error) {
		u, err := a.cache.user(ctx, name)
		return u.ID, err
	}); err != nil {
		return nil, nil, err
	} else if ok {
		out["assignees"] = ids
	}
	if ids, ok, err := e.labels.ids(cmd, "label", labels, func(name string) (string, error) {
		l, err := a.cache.label(ctx, p, name)
		return l.ID, err
	}); err != nil {
		return nil, nil, err
	} else if ok {
		out["labels"] = ids
	}
	if set("parent") {
		if isNone(e.parent) {
			out["parent"] = nil
		} else {
			parent, err := a.getIssue(ctx, e.parent)
			if err != nil {
				return nil, nil, fmt.Errorf("--parent: %w", err)
			}
			out["parent"] = parent.ID
		}
	}
	for _, d := range []struct{ flag, key, val string }{
		{"start-date", "start_date", e.startDate},
		{"target-date", "target_date", e.targetDate},
	} {
		if set(d.flag) {
			v, err := dateValue(d.flag, d.val)
			if err != nil {
				return nil, nil, err
			}
			out[d.key] = v
		}
	}
	var ops []membershipOp
	for _, m := range []struct {
		flag, name string
		group      *issueGroup
		remove     bool
	}{
		{"remove-cycle", e.removeCycle, cycleGroup, true},
		{"remove-module", e.removeModule, moduleGroup, true},
		{"cycle", e.cycle, cycleGroup, false},
		{"module", e.module, moduleGroup, false},
	} {
		if !set(m.flag) {
			continue
		}
		id, err := m.group.find(a.cache, ctx, p, m.name)
		if err != nil {
			return nil, nil, err
		}
		ops = append(ops, membershipOp{m.group, id, m.remove})
	}
	return out, ops, nil
}

// plannedEdit is a resolved change to one work item.
type plannedEdit struct {
	is     plane.Issue
	p      plane.Project
	fields map[string]any
	ops    []membershipOp
}

// apply writes the fields, then the cycle and module changes, removals
// first: adding a work item to a cycle moves it out of the one it was in.
func (a *app) apply(ctx context.Context, e plannedEdit) error {
	if len(e.fields) > 0 {
		if err := a.client.UpdateIssue(ctx, e.p.ID, e.is.ID, e.fields); err != nil {
			return err
		}
	}
	for _, op := range e.ops {
		change := op.group.add
		if op.remove {
			change = op.group.remove
		}
		if err := change(a.client, ctx, e.p.ID, op.id, e.is.ID); err != nil {
			return fmt.Errorf("%s was saved, then: %w", identifier(e.p, e.is), err)
		}
	}
	return nil
}

// dryRun is what --dry-run prints: the request that would be sent.
type dryRun struct {
	DryRun     bool              `json:"dry_run"`
	Action     string            `json:"action"`
	Project    string            `json:"project"`
	Identifier string            `json:"identifier,omitempty"`
	Fields     map[string]any    `json:"fields"`
	Cycle      map[string]string `json:"cycle,omitempty"`  // add and remove: cycle ids
	Module     map[string]string `json:"module,omitempty"` // add and remove: module ids
}

func dryRunView(action string, e plannedEdit) dryRun {
	v := dryRun{DryRun: true, Action: action, Project: e.p.Identifier, Fields: e.fields}
	if e.is.ID != "" {
		v.Identifier = identifier(e.p, e.is).String()
	}
	for _, op := range e.ops {
		change := &v.Module
		if op.group == cycleGroup {
			change = &v.Cycle
		}
		if *change == nil {
			*change = map[string]string{}
		}
		if op.remove {
			(*change)["remove"] = op.id
		} else {
			(*change)["add"] = op.id
		}
	}
	return v
}

func newIssueCreateCmd(a *app) *cobra.Command {
	var (
		e   issueEdit
		key string
	)
	cmd := projectCmd(a, &cobra.Command{
		Use:   "create",
		Short: "Create a work item",
		Long: `Create a work item in a project.

--idempotency-key makes a retry safe: Plane keeps the key with the work item,
and a second create with the same key in the same project returns the first
work item instead of making another.`,
		Example: `  planectl issue create --project ENG --title "Fix login" --assignee me --label bug
  planectl issue create -P ENG -t "Spec" --description-file spec.md --json | jq -r .identifier`,
		Args: cobra.NoArgs,
	}, func(cmd *cobra.Command, p plane.Project, _ []string) error {
		ctx := cmd.Context()
		fields, ops, err := e.resolve(ctx, a, cmd, p, nil)
		if err != nil {
			return err
		}
		if key != "" {
			fields["external_source"], fields["external_id"] = "planectl", key
		}
		if e.dryRun {
			return writeJSON(a.out, dryRunView("create", plannedEdit{p: p, fields: fields, ops: ops}))
		}
		created, err := a.client.CreateIssue(ctx, p.ID, fields)
		if err != nil {
			return err
		}
		if err := a.apply(ctx, plannedEdit{is: created, p: p, ops: ops}); err != nil {
			return err
		}
		return a.printStored(ctx, p.ID, created.ID)
	})
	e.register(cmd, false)
	cmd.Flags().StringVar(&key, "idempotency-key", "", "a key of yours for this work item; a retry with the same key returns it")
	_ = cmd.MarkFlagRequired("title")
	return cmd
}

// planEdits reads every work item and resolves every flag before anything
// is written, so a bad id, name or value changes nothing.
func (a *app) planEdits(ctx context.Context, cmd *cobra.Command, e *issueEdit, idents []string) ([]plannedEdit, error) {
	plans := make([]plannedEdit, 0, len(idents))
	for _, ident := range idents {
		is, err := a.getIssue(ctx, ident)
		if err != nil {
			return nil, err
		}
		p, err := a.issueProject(ctx, is)
		if err != nil {
			return nil, err
		}
		fields, ops, err := e.resolve(ctx, a, cmd, p, &is)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", identifier(p, is), err)
		}
		if len(fields) == 0 && len(ops) == 0 {
			return nil, usagef("nothing to change: pass at least one flag")
		}
		plans = append(plans, plannedEdit{is, p, fields, ops})
	}
	return plans, nil
}

const updateHelp = `Change only the fields whose flags are given. --assignee replaces every
assignee, and none clears them; --add-assignee, --remove-assignee,
--add-label and --remove-label change the lists. --parent none,
--start-date none and --target-date none clear those fields; an empty
description clears it.`

func newIssueUpdateCmd(a *app) *cobra.Command {
	var e issueEdit
	cmd := &cobra.Command{
		Use:     "update ID",
		Aliases: []string{"edit"},
		Short:   "Change fields of a work item",
		Long:    updateHelp,
		Example: `  planectl issue update ENG-12 --state "In Progress" --add-assignee me
  planectl issue update ENG-12 --state-group completed --add-label shipped --remove-label triage
  planectl issue update ENG-12 --remove-cycle "Sprint 4" --cycle "Sprint 5" --dry-run`,
		Args: cobra.ExactArgs(1),
		RunE: a.online(func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			plans, err := a.planEdits(ctx, cmd, &e, args)
			if err != nil {
				return err
			}
			plan := plans[0]
			if e.dryRun {
				return writeJSON(a.out, dryRunView("update", plan))
			}
			if err := a.apply(ctx, plan); err != nil {
				return err
			}
			return a.printStored(ctx, plan.p.ID, plan.is.ID)
		}),
	}
	e.register(cmd, true)
	return cmd
}

func newIssueBatchUpdateCmd(a *app) *cobra.Command {
	var e issueEdit
	cmd := &cobra.Command{
		Use:   "batch-update ID...",
		Short: "Make the same change to several work items",
		Long: `Make the same change to several work items, and list them after.

planectl reads every work item and resolves every name first, so a bad id or
name changes nothing. The flags are issue update's: ` + updateHelp,
		Example: `  planectl issue batch-update ENG-3 ENG-4 ENG-9 --state-group completed`,
		Args:    cobra.MinimumNArgs(1),
		RunE: a.online(func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			plans, err := a.planEdits(ctx, cmd, &e, args)
			if err != nil {
				return err
			}
			if e.dryRun {
				views := make([]dryRun, len(plans))
				for i, plan := range plans {
					views[i] = dryRunView("update", plan)
				}
				return writeJSON(a.out, views)
			}
			issues := make([]plane.Issue, 0, len(plans))
			for i, plan := range plans {
				if err := a.apply(ctx, plan); err != nil {
					return fmt.Errorf("%s: %w; the %d before it are updated", identifier(plan.p, plan.is), err, i)
				}
				is, err := a.client.IssueByID(ctx, plan.p.ID, plan.is.ID)
				if err != nil {
					return err
				}
				issues = append(issues, is)
			}
			return a.printIssues(ctx, issues)
		}),
	}
	e.register(cmd, true)
	return cmd
}

func newIssueDeleteCmd(a *app) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete ID",
		Short: "Delete a work item",
		Long: `Delete a work item for good. Plane lets project admins and the work item's
creator do it. Without --yes planectl refuses, so a command that names the
wrong work item by accident changes nothing.`,
		Args: cobra.ExactArgs(1),
		RunE: a.online(func(cmd *cobra.Command, args []string) error {
			if !yes {
				return usagef("deleting %s cannot be undone; pass --yes", args[0])
			}
			ctx := cmd.Context()
			is, err := a.getIssue(ctx, args[0])
			if err != nil {
				return err
			}
			p, err := a.issueProject(ctx, is)
			if err != nil {
				return err
			}
			if err := a.client.DeleteIssue(ctx, p.ID, is.ID); err != nil {
				return err
			}
			out := struct {
				ID         string `json:"id"`
				Identifier string `json:"identifier"`
				Deleted    bool   `json:"deleted"`
			}{is.ID, identifier(p, is).String(), true}
			return a.emit(out, func() error {
				fmt.Fprintf(a.out, "Deleted %s\n", out.Identifier)
				return nil
			})
		}),
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "confirm the deletion")
	return cmd
}

// printStored reads the work item back with its fields expanded: create and
// update return related fields as ids.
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
		fmt.Fprintf(a.out, "%s  %s\n%s, priority %s\n%s\n", v.Identifier, v.Title, v.State.Name, v.Priority, v.URL)
		return nil
	})
}

func newIssueSearchCmd(a *app) *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "search QUERY",
		Short: "Find work items by title or number across the workspace",
		Args:  cobra.ExactArgs(1),
		RunE: a.online(func(cmd *cobra.Command, args []string) error {
			if limit < 0 {
				return usagef("--limit %d is negative", limit)
			}
			hits, err := a.client.Search(cmd.Context(), args[0], limit)
			if err != nil {
				return err
			}
			type hit struct {
				ID         string `json:"id"`
				Identifier string `json:"identifier"`
				URL        string `json:"url"`
				Title      string `json:"title"`
			}
			out := make([]hit, 0, len(hits))
			for _, h := range hits {
				id := plane.Identifier{Project: h.ProjectIdentifier, Sequence: h.SequenceID}
				out = append(out, hit{ID: h.ID, Identifier: id.String(), URL: a.client.IssueURL(id), Title: h.Name})
			}
			return emitTable(a, out, []string{"ID", "TITLE"}, func(h hit) []string {
				return []string{h.Identifier, truncate(h.Title, 90)}
			})
		}),
	}
	cmd.Flags().IntVarP(&limit, "limit", "l", 0, "most results (default: Plane's, 10)")
	return cmd
}

func newIssueRelateCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "relate ID RELATION OTHER...",
		Short: "Record a relation between work items",
		Long: `Record that work item ID has RELATION to each OTHER work item.

RELATION is one of: ` + strings.Join(plane.RelationTypes, ", ") + `.
Plane stores the reverse side too: ENG-1 blocking ENG-2 also shows ENG-2
blocked_by ENG-1. Plane Community Edition's API cannot remove a relation;
use the web app.`,
		Example: `  planectl issue relate ENG-1 blocking ENG-2 ENG-3`,
		Args:    cobra.MinimumNArgs(3),
		RunE: a.online(func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			relation := strings.ToLower(args[1])
			if !slices.Contains(plane.RelationTypes, relation) {
				return usagef("relation %q is not one of %s", args[1], strings.Join(plane.RelationTypes, ", "))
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
		}),
	}
}

func newIssueRelationsCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "relations ID",
		Short: "List a work item's relations",
		Args:  cobra.ExactArgs(1),
		RunE: a.online(func(cmd *cobra.Command, args []string) error {
			is, err := a.getIssue(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return a.printRelations(cmd.Context(), is)
		}),
	}
}

func newIssueActivityCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "activity ID",
		Aliases: []string{"history"},
		Short:   "List a work item's changes, oldest first",
		Long: `List who changed what on a work item and when, oldest first. Comments are
not in it; planectl comment list reads them. Values are what Plane shows: a
state's name, a priority, a description's HTML.`,
		Args: cobra.ExactArgs(1),
		RunE: a.online(func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			is, err := a.getIssue(ctx, args[0])
			if err != nil {
				return err
			}
			acts, err := a.client.Activities(ctx, is.Project.ID, is.ID)
			if err != nil {
				return err
			}
			views := make([]activityView, len(acts))
			for i, act := range acts {
				views[i] = newActivityView(act)
			}
			return emitTable(a, views, []string{"TIME", "ACTOR", "CHANGE"}, func(v activityView) []string {
				return []string{v.CreatedAt.Local().Format("2006-01-02 15:04"), cmp.Or(v.Actor.DisplayName, v.Actor.ID), v.change()}
			})
		}),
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
			switch status := plane.HTTPStatus(err); {
			case status == http.StatusNotFound || status == http.StatusForbidden:
			case err != nil:
				return err
			case other.Project.Obj != nil:
				name = identifier(*other.Project.Obj, other).String()
			}
			out[typ] = append(out[typ], name)
		}
		if ids := out[typ]; len(ids) > 0 {
			rows = append(rows, []string{typ, strings.Join(ids, ", ")})
		}
	}
	return a.emit(out, func() error { return a.table([]string{"RELATION", "WORK ITEMS"}, rows) })
}
