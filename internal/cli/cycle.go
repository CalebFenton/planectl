package cli

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/CalebFenton/planectl/internal/plane"
)

// issueGroup is a cycle or a module: both hold work items, and Plane
// deletes, archives and fills them through endpoints of the same shape.
type issueGroup struct {
	kind                    string // as flags, commands and messages name it
	find, findArchived      func(c *cache, ctx context.Context, p plane.Project, name string) (string, error)
	issues                  func(c *plane.Client, ctx context.Context, projectID, groupID string) ([]plane.Issue, error)
	add, remove             func(c *plane.Client, ctx context.Context, projectID, groupID, issueID string) error
	del, archive, unarchive func(c *plane.Client, ctx context.Context, projectID, groupID string) error
	archivable              string // which ones Plane archives
}

var (
	cycleGroup = &issueGroup{
		kind: "cycle", find: (*cache).cycleID, findArchived: (*cache).archivedCycleID,
		issues: (*plane.Client).CycleIssues, add: (*plane.Client).AddToCycle, remove: (*plane.Client).RemoveFromCycle,
		del: (*plane.Client).DeleteCycle, archive: (*plane.Client).ArchiveCycle, unarchive: (*plane.Client).UnarchiveCycle,
		archivable: "a cycle that has ended",
	}
	moduleGroup = &issueGroup{
		kind: "module", find: (*cache).moduleID, findArchived: (*cache).archivedModuleID,
		issues: (*plane.Client).ModuleIssues, add: (*plane.Client).AddToModule, remove: (*plane.Client).RemoveFromModule,
		del: (*plane.Client).DeleteModule, archive: (*plane.Client).ArchiveModule, unarchive: (*plane.Client).UnarchiveModule,
		archivable: "a completed or cancelled module",
	}
)

func (g *issueGroup) commands(a *app) []*cobra.Command {
	issues := projectCmd(a, &cobra.Command{
		Use:   "issues " + strings.ToUpper(g.kind),
		Short: "List the work items in a " + g.kind,
		Args:  cobra.ExactArgs(1),
	}, func(cmd *cobra.Command, p plane.Project, args []string) error {
		ctx := cmd.Context()
		id, err := g.find(a.cache, ctx, p, args[0])
		if err != nil {
			return err
		}
		list, err := g.issues(a.client, ctx, p.ID, id)
		if err != nil {
			return err
		}
		return a.printIssues(ctx, list)
	})
	return []*cobra.Command{
		issues,
		g.actCmd(a, "delete", "Delete a "+g.kind+"; its work items stay", false, g.del),
		g.actCmd(a, "archive", "Archive "+g.archivable, false, g.archive),
		g.actCmd(a, "unarchive", "Restore an archived "+g.kind, true, g.unarchive),
	}
}

func (g *issueGroup) actCmd(a *app, use, short string, archived bool,
	act func(*plane.Client, context.Context, string, string) error,
) *cobra.Command {
	done := use + "d"
	return projectCmd(a, &cobra.Command{
		Use:   use + " " + strings.ToUpper(g.kind),
		Short: short,
		Args:  cobra.ExactArgs(1),
	}, func(cmd *cobra.Command, p plane.Project, args []string) error {
		ctx := cmd.Context()
		find := g.find
		if archived {
			find = g.findArchived
		}
		id, err := find(a.cache, ctx, p, args[0])
		if err != nil {
			return err
		}
		if err := act(a.client, ctx, p.ID, id); err != nil {
			return err
		}
		out := map[string]any{"id": id, done: true}
		return a.emit(out, func() error {
			fmt.Fprintf(a.out, "%s %s %s in %s\n", strings.ToUpper(done[:1])+done[1:], g.kind, args[0], p.Identifier)
			return nil
		})
	})
}

// dateOf formats a cycle date. In a project on Plane's default timezone,
// UTC, a cycle set to 1-14 December is stored as 1 Dec 00:00:01Z to
// 14 Dec 23:59Z, so the UTC date is the day the user set.
func dateOf(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return t.UTC().Format(time.DateOnly)
}

func (a *app) userID(ctx context.Context, flag, name string, allowNone bool) (any, error) {
	if allowNone && isNone(name) {
		return nil, nil
	}
	u, err := a.cache.user(ctx, name)
	if err != nil {
		return nil, fmt.Errorf("--%s: %w", flag, err)
	}
	return u.ID, nil
}

type cycleEdit struct{ name, description, start, end, owner string }

func (e *cycleEdit) register(cmd *cobra.Command, update bool) {
	fl := cmd.Flags()
	orNone := ""
	if update {
		fl.StringVar(&e.name, "name", "", "new name")
		orNone = "; none with --end none clears both"
	}
	fl.StringVarP(&e.description, "description", "d", "", "description, plain text")
	fl.StringVar(&e.start, "start", "", "first day, YYYY-MM-DD, given with --end"+orNone)
	fl.StringVar(&e.end, "end", "", "last day, YYYY-MM-DD, given with --start")
	fl.StringVar(&e.owner, "owner", "", "owner: me, an email, display name or id (default on create: you)")
}

func (e *cycleEdit) fields(ctx context.Context, a *app, cmd *cobra.Command) (map[string]any, error) {
	set := cmd.Flags().Changed
	out := map[string]any{}
	if set("name") {
		if strings.TrimSpace(e.name) == "" {
			return nil, usagef("--name is empty")
		}
		out["name"] = e.name
	}
	if set("description") {
		out["description"] = e.description
	}
	if set("start") != set("end") {
		return nil, usagef("--start and --end go together: Plane takes both dates of a cycle or neither")
	}
	if set("start") {
		start, err := dateValue("start", e.start)
		if err != nil {
			return nil, err
		}
		end, err := dateValue("end", e.end)
		if err != nil {
			return nil, err
		}
		if (start == nil) != (end == nil) {
			return nil, usagef("--start and --end are both dates or both none")
		}
		out["start_date"], out["end_date"] = start, end
	}
	if set("owner") {
		id, err := a.userID(ctx, "owner", e.owner, false)
		if err != nil {
			return nil, err
		}
		out["owned_by"] = id
	}
	return out, nil
}

func (a *app) printCycle(c plane.Cycle, p plane.Project, verb string) error {
	return a.emit(c, func() error {
		fmt.Fprintf(a.out, "%s cycle %s in %s, %s to %s\n", verb, c.Name, p.Identifier, dateOf(c.StartDate), dateOf(c.EndDate))
		return nil
	})
}

func newCycleCmd(a *app) *cobra.Command {
	var archived bool
	list := projectCmd(a, &cobra.Command{
		Use:   "list",
		Short: "List a project's cycles",
		Args:  cobra.NoArgs,
	}, func(cmd *cobra.Command, p plane.Project, _ []string) error {
		fetch := a.client.Cycles
		if archived {
			fetch = a.client.ArchivedCycles
		}
		cycles, err := fetch(cmd.Context(), p.ID)
		if err != nil {
			return err
		}
		return emitTable(a, cycles, []string{"CYCLE", "START", "END", "DONE"}, func(c plane.Cycle) []string {
			return []string{c.Name, dateOf(c.StartDate), dateOf(c.EndDate), fmt.Sprintf("%d/%d", c.CompletedIssues, c.TotalIssues)}
		})
	})
	list.Flags().BoolVar(&archived, "archived", false, "list the archived cycles instead")

	var create cycleEdit
	createCmd := projectCmd(a, &cobra.Command{
		Use:   "create NAME",
		Short: "Create a cycle",
		Long: `Create a cycle, with both its dates or neither. A cycle without dates is a
draft. The project must have cycles turned on: planectl project update
PROJECT --cycles.`,
		Example: `  planectl cycle create "Sprint 5" -P ENG --start 2026-12-07 --end 2026-12-18`,
		Args:    cobra.ExactArgs(1),
	}, func(cmd *cobra.Command, p plane.Project, args []string) error {
		ctx := cmd.Context()
		fields, err := create.fields(ctx, a, cmd)
		if err != nil {
			return err
		}
		if strings.TrimSpace(args[0]) == "" {
			return usagef("the cycle name is empty")
		}
		fields["name"] = args[0]
		c, err := a.client.CreateCycle(ctx, p.ID, fields)
		if err != nil {
			return err
		}
		return a.printCycle(c, p, "Created")
	})
	create.register(createCmd, false)

	var update cycleEdit
	updateCmd := projectCmd(a, &cobra.Command{
		Use:     "update CYCLE",
		Aliases: []string{"edit"},
		Short:   "Change a cycle's name, description, dates or owner",
		Long: `Change only the fields given. Dates change together: give --start and --end.
Plane refuses to change a cycle that has ended.`,
		Example: `  planectl cycle update "Sprint 5" -P ENG --start 2026-12-07 --end 2026-12-21`,
		Args:    cobra.ExactArgs(1),
	}, func(cmd *cobra.Command, p plane.Project, args []string) error {
		ctx := cmd.Context()
		fields, err := update.fields(ctx, a, cmd)
		if err != nil {
			return err
		}
		if len(fields) == 0 {
			return usagef("nothing to change; give a flag such as --name or --start and --end")
		}
		id, err := a.cache.cycleID(ctx, p, args[0])
		if err != nil {
			return err
		}
		c, err := a.client.UpdateCycle(ctx, p.ID, id, fields)
		if err != nil {
			return err
		}
		return a.printCycle(c, p, "Updated")
	})
	update.register(updateCmd, true)

	transfer := projectCmd(a, &cobra.Command{
		Use:   "transfer FROM TO",
		Short: "Move a cycle's unfinished work items to another cycle",
		Long: `Move the work items of cycle FROM that are not completed or cancelled to
cycle TO, and list the work items TO holds. Plane refuses while FROM's end
date is ahead.`,
		Example: `  planectl cycle transfer "Sprint 4" "Sprint 5" -P ENG`,
		Args:    cobra.ExactArgs(2),
	}, func(cmd *cobra.Command, p plane.Project, args []string) error {
		ctx := cmd.Context()
		from, err := a.cache.cycleID(ctx, p, args[0])
		if err != nil {
			return err
		}
		to, err := a.cache.cycleID(ctx, p, args[1])
		if err != nil {
			return err
		}
		if from == to {
			return usagef("FROM and TO are the same cycle")
		}
		if err := a.client.TransferCycleIssues(ctx, p.ID, from, to); err != nil {
			return err
		}
		issues, err := a.client.CycleIssues(ctx, p.ID, to)
		if err != nil {
			return err
		}
		return a.printIssues(ctx, issues)
	})

	subs := append([]*cobra.Command{list, createCmd, updateCmd, transfer}, cycleGroup.commands(a)...)
	cmd := group("cycle", []string{"cycles"}, "List, create, change, archive and delete cycles, and list their work items", subs...)
	cmd.Long = `List, create, change, archive and delete a project's cycles, and list the
work items in each.

Add a work item to a cycle with planectl issue update ID --cycle NAME, and
take it out with --remove-cycle NAME.`
	return cmd
}

var moduleStatuses = []string{"backlog", "planned", "in-progress", "paused", "completed", "cancelled"}

type moduleEdit struct {
	name, description, status, lead, start, target string
	members                                        []string
}

func (e *moduleEdit) register(cmd *cobra.Command, update bool) {
	fl := cmd.Flags()
	orNone := ""
	if update {
		fl.StringVar(&e.name, "name", "", "new name")
		orNone = ", or none"
	}
	fl.StringVarP(&e.description, "description", "d", "", "description, plain text")
	fl.StringVar(&e.status, "status", "", "status: "+strings.Join(moduleStatuses, ", ")+" (default on create: planned)")
	fl.StringVar(&e.lead, "lead", "", "lead: me, an email, display name or id"+orNone)
	fl.StringSliceVar(&e.members, "member", nil, "members, comma-separated; Plane drops users who are not project members"+orNone)
	fl.StringVar(&e.start, "start", "", "start date, YYYY-MM-DD"+orNone)
	fl.StringVar(&e.target, "target", "", "target date, YYYY-MM-DD"+orNone)
}

func (e *moduleEdit) fields(ctx context.Context, a *app, cmd *cobra.Command) (map[string]any, error) {
	set := cmd.Flags().Changed
	out := map[string]any{}
	if set("name") {
		if strings.TrimSpace(e.name) == "" {
			return nil, usagef("--name is empty")
		}
		out["name"] = e.name
	}
	if set("description") {
		out["description"] = e.description
	}
	if set("status") {
		s := strings.ToLower(e.status)
		if !slices.Contains(moduleStatuses, s) {
			return nil, usagef("status %q is not one of %s", e.status, strings.Join(moduleStatuses, ", "))
		}
		out["status"] = s
	}
	if set("lead") {
		id, err := a.userID(ctx, "lead", e.lead, true)
		if err != nil {
			return nil, err
		}
		out["lead"] = id
	}
	if names, ok, err := sliceFlag(cmd, "member", e.members); err != nil {
		return nil, err
	} else if ok {
		ids := []any{}
		if slices.ContainsFunc(names, isNone) {
			if len(names) > 1 {
				return nil, usagef("--member none cannot go with other members")
			}
		} else {
			for _, n := range names {
				id, err := a.userID(ctx, "member", n, false)
				if err != nil {
					return nil, err
				}
				ids = append(ids, id)
			}
		}
		out["members"] = ids
	}
	for _, d := range []struct{ flag, key, val string }{{"start", "start_date", e.start}, {"target", "target_date", e.target}} {
		if set(d.flag) {
			v, err := dateValue(d.flag, d.val)
			if err != nil {
				return nil, err
			}
			out[d.key] = v
		}
	}
	return out, nil
}

func (a *app) printModule(m plane.Module, p plane.Project, verb string) error {
	return a.emit(m, func() error {
		fmt.Fprintf(a.out, "%s module %s in %s, %s\n", verb, m.Name, p.Identifier, m.Status)
		return nil
	})
}

func newModuleCmd(a *app) *cobra.Command {
	var archived bool
	list := projectCmd(a, &cobra.Command{
		Use:   "list",
		Short: "List a project's modules",
		Args:  cobra.NoArgs,
	}, func(cmd *cobra.Command, p plane.Project, _ []string) error {
		fetch := a.client.Modules
		if archived {
			fetch = a.client.ArchivedModules
		}
		modules, err := fetch(cmd.Context(), p.ID)
		if err != nil {
			return err
		}
		return emitTable(a, modules, []string{"MODULE", "STATUS", "WORK ITEMS"}, func(m plane.Module) []string {
			return []string{m.Name, m.Status, strconv.Itoa(m.TotalIssues)}
		})
	})
	list.Flags().BoolVar(&archived, "archived", false, "list the archived modules instead")

	var create moduleEdit
	createCmd := projectCmd(a, &cobra.Command{
		Use:   "create NAME",
		Short: "Create a module",
		Long: `Create a module. The project must have modules turned on: planectl project
update PROJECT --modules.`,
		Example: `  planectl module create Billing -P ENG --lead me --member ada,bob --target 2027-01-31`,
		Args:    cobra.ExactArgs(1),
	}, func(cmd *cobra.Command, p plane.Project, args []string) error {
		ctx := cmd.Context()
		fields, err := create.fields(ctx, a, cmd)
		if err != nil {
			return err
		}
		if strings.TrimSpace(args[0]) == "" {
			return usagef("the module name is empty")
		}
		fields["name"] = args[0]
		m, err := a.client.CreateModule(ctx, p.ID, fields)
		if err != nil {
			return err
		}
		return a.printModule(m, p, "Created")
	})
	create.register(createCmd, false)

	var update moduleEdit
	updateCmd := projectCmd(a, &cobra.Command{
		Use:     "update MODULE",
		Aliases: []string{"edit"},
		Short:   "Change a module's name, description, status, lead, members or dates",
		Long:    `Change only the fields given; --member replaces every member.`,
		Example: `  planectl module update Billing -P ENG --status in-progress --start 2026-12-07`,
		Args:    cobra.ExactArgs(1),
	}, func(cmd *cobra.Command, p plane.Project, args []string) error {
		ctx := cmd.Context()
		fields, err := update.fields(ctx, a, cmd)
		if err != nil {
			return err
		}
		if len(fields) == 0 {
			return usagef("nothing to change; give a flag such as --status or --lead")
		}
		id, err := a.cache.moduleID(ctx, p, args[0])
		if err != nil {
			return err
		}
		m, err := a.client.UpdateModule(ctx, p.ID, id, fields)
		if err != nil {
			return err
		}
		return a.printModule(m, p, "Updated")
	})
	update.register(updateCmd, true)

	subs := append([]*cobra.Command{list, createCmd, updateCmd}, moduleGroup.commands(a)...)
	cmd := group("module", []string{"modules"}, "List, create, change, archive and delete modules, and list their work items", subs...)
	cmd.Long = `List, create, change, archive and delete a project's modules, and list the
work items in each.

Add a work item to a module with planectl issue update ID --module NAME, and
take it out with --remove-module NAME.`
	return cmd
}
