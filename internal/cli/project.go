package cli

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/CalebFenton/planectl/internal/plane"
)

func newProjectCmd(a *app) *cobra.Command {
	return group("project", []string{"projects"}, "List, show, create, change, archive and delete projects",
		newProjectListCmd(a), newProjectGetCmd(a), newProjectCreateCmd(a), newProjectUpdateCmd(a),
		projectActCmd(a, "archive", "Archive a project: it stays readable, and Plane refuses changes to it",
			(*plane.Client).ArchiveProject),
		projectActCmd(a, "unarchive", "Restore an archived project", (*plane.Client).UnarchiveProject),
		newProjectDeleteCmd(a), newProjectMemberCmd(a))
}

func newProjectListCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the workspace's projects",
		Args:  cobra.NoArgs,
		RunE: a.online(func(cmd *cobra.Command, _ []string) error {
			projects, err := a.client.Projects(cmd.Context())
			if err != nil {
				return err
			}
			return emitTable(a, projects, []string{"IDENTIFIER", "NAME", "STATUS"}, func(p plane.Project) []string {
				status := "active"
				if p.ArchivedAt != nil {
					status = "archived"
				}
				return []string{p.Identifier, p.Name, status}
			})
		}),
	}
}

func newProjectGetCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "get PROJECT",
		Aliases: []string{"view", "show"},
		Short:   "Show a project with its states and labels",
		Args:    cobra.ExactArgs(1),
		RunE: a.online(func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			p, err := a.cache.project(ctx, args[0])
			if err != nil {
				return err
			}
			states, err := a.client.States(ctx, p.ID)
			if err != nil {
				return err
			}
			labels, err := a.client.Labels(ctx, p.ID)
			if err != nil {
				return err
			}
			out := struct {
				plane.Project
				States []plane.State `json:"states"`
				Labels []plane.Label `json:"labels"`
			}{p, states, labels}
			return a.emit(out, func() error {
				// A lead who left the workspace shows as their id.
				lead := orDash(p.ProjectLead)
				if p.ProjectLead != "" {
					u, err := a.cache.user(ctx, p.ProjectLead)
					switch {
					case err == nil:
						lead = cmp.Or(u.DisplayName, u.ID)
					case exitStatus(err, true) != exitNotFound:
						return err
					}
				}
				stateNames := make([]string, len(states))
				for i, s := range states {
					stateNames[i] = fmt.Sprintf("%s (%s)", s.Name, s.Group)
				}
				labelNames := make([]string, len(labels))
				for i, l := range labels {
					labelNames[i] = l.Name
				}
				fmt.Fprintf(a.out, "%s  %s\n", p.Identifier, p.Name)
				if p.Description != "" {
					fmt.Fprintln(a.out, p.Description)
				}
				fmt.Fprintf(a.out, "Lead: %s  Network: %s\nCycles: %t  Modules: %t  Intake: %t\nStates: %s\nLabels: %s\n",
					lead, networkName(p.Network), p.CycleView, p.ModuleView, p.IntakeView,
					orDash(strings.Join(stateNames, ", ")), orDash(strings.Join(labelNames, ", ")))
				return nil
			})
		}),
	}
}

func networkName(network int) string {
	if network == plane.NetworkPrivate {
		return "private"
	}
	return "public"
}

func projectCmd(a *app, cmd *cobra.Command, run func(cmd *cobra.Command, p plane.Project, args []string) error) *cobra.Command {
	var key string
	cmd.Flags().StringVarP(&key, "project", "P", "", "project identifier, name or id (required)")
	_ = cmd.MarkFlagRequired("project")
	cmd.RunE = a.online(func(cmd *cobra.Command, args []string) error {
		p, err := a.cache.project(cmd.Context(), key)
		if err != nil {
			return err
		}
		return run(cmd, p, args)
	})
	return cmd
}

type projectEdit struct {
	name, identifier, description, lead string
	private, cycles, modules, intake    bool
}

func (e *projectEdit) register(cmd *cobra.Command, update bool) {
	fl := cmd.Flags()
	orNone := ""
	if update {
		fl.StringVar(&e.name, "name", "", "new name")
		orNone = ", or none"
	}
	fl.StringVarP(&e.identifier, "identifier", "i", "", "the prefix of work item ids, such as ENG; at most 12 characters")
	fl.StringVarP(&e.description, "description", "d", "", "description, plain text")
	fl.StringVar(&e.lead, "lead", "", "project lead: me, an email, display name or id"+orNone)
	fl.BoolVar(&e.private, "private", false, "only the project's members see it; --private=false lets every workspace member but guests see and join it")
	// Plane's API turns cycles and modules off unless asked; its web app
	// turns them on, and so does planectl.
	fl.BoolVar(&e.cycles, "cycles", !update, "turn cycles on; --cycles=false turns them off")
	fl.BoolVar(&e.modules, "modules", !update, "turn modules on; --modules=false turns them off")
	fl.BoolVar(&e.intake, "intake", false, "turn intake on; --intake=false turns it off")
}

func (e *projectEdit) fields(ctx context.Context, a *app, cmd *cobra.Command, create bool) (map[string]any, error) {
	set := cmd.Flags().Changed
	if create {
		// A new project gets its name from the argument and every field
		// with a default; the lead and description only when given.
		set = func(flag string) bool { return flag != "lead" && flag != "description" || cmd.Flags().Changed(flag) }
	}
	out := map[string]any{}
	if set("name") {
		if strings.TrimSpace(e.name) == "" {
			return nil, usagef("the project name is empty")
		}
		out["name"] = e.name
	}
	if set("identifier") {
		ident := strings.ToUpper(strings.TrimSpace(e.identifier))
		if ident == "" || len([]rune(ident)) > 12 {
			return nil, usagef("identifier %q is not 1 to 12 characters", e.identifier)
		}
		out["identifier"] = ident
	}
	if set("description") {
		out["description"] = e.description
	}
	if set("lead") {
		id, err := a.userID(ctx, "lead", e.lead, true)
		if err != nil {
			return nil, err
		}
		out["project_lead"] = id
	}
	if set("private") {
		out["network"] = plane.NetworkPublic
		if e.private {
			out["network"] = plane.NetworkPrivate
		}
	}
	for _, f := range []struct {
		flag, field string
		on          bool
	}{{"cycles", "cycle_view", e.cycles}, {"modules", "module_view", e.modules}, {"intake", "intake_view", e.intake}} {
		if set(f.flag) {
			out[f.field] = f.on
		}
	}
	return out, nil
}

func (a *app) printProject(p plane.Project, verb string) error {
	return a.emit(p, func() error {
		fmt.Fprintf(a.out, "%s project %s  %s\n", verb, p.Identifier, p.Name)
		return nil
	})
}

func newProjectCreateCmd(a *app) *cobra.Command {
	var e projectEdit
	cmd := &cobra.Command{
		Use:   "create NAME",
		Short: "Create a project",
		Long: `Create a project. Plane makes you and the lead its admins and gives it the
default states: Backlog, Todo, In Progress, Done and Cancelled. Cycles and
modules are on unless --cycles=false or --modules=false; intake is off unless
--intake. Add members with planectl project member add.`,
		Example: `  planectl project create Engineering --identifier ENG --lead ada@example.com
  planectl project create "Side quest" -i SQ --private --modules=false -j`,
		Args: cobra.ExactArgs(1),
		RunE: a.online(func(cmd *cobra.Command, args []string) error {
			e.name = args[0]
			fields, err := e.fields(cmd.Context(), a, cmd, true)
			if err != nil {
				return err
			}
			p, err := a.client.CreateProject(cmd.Context(), fields)
			if err != nil {
				return err
			}
			return a.printProject(p, "Created")
		}),
	}
	e.register(cmd, false)
	_ = cmd.MarkFlagRequired("identifier")
	return cmd
}

func newProjectUpdateCmd(a *app) *cobra.Command {
	var e projectEdit
	cmd := &cobra.Command{
		Use:     "update PROJECT",
		Aliases: []string{"edit"},
		Short:   "Change a project's name, identifier, lead, visibility or features",
		Long: `Change only the fields given. Changing the identifier renames every work
item: ENG-12 becomes the new identifier's 12. Plane refuses to change an
archived project.`,
		Example: `  planectl project update ENG --lead me --intake
  planectl project update ENG --name "Platform" --cycles=false`,
		Args: cobra.ExactArgs(1),
		RunE: a.online(func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			fields, err := e.fields(ctx, a, cmd, false)
			if err != nil {
				return err
			}
			if len(fields) == 0 {
				return usagef("nothing to change; give a flag such as --name or --lead")
			}
			p, err := a.cache.project(ctx, args[0])
			if err != nil {
				return err
			}
			if p, err = a.client.UpdateProject(ctx, p.ID, fields); err != nil {
				return err
			}
			return a.printProject(p, "Updated")
		}),
	}
	e.register(cmd, true)
	return cmd
}

func projectActCmd(a *app, use, short string, act func(*plane.Client, context.Context, string) error) *cobra.Command {
	done := use + "d"
	return &cobra.Command{
		Use:   use + " PROJECT",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: a.online(func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			p, err := a.cache.project(ctx, args[0])
			if err != nil {
				return err
			}
			if err := act(a.client, ctx, p.ID); err != nil {
				return err
			}
			out := map[string]any{"id": p.ID, "identifier": p.Identifier, done: true}
			return a.emit(out, func() error {
				fmt.Fprintf(a.out, "%s project %s\n", strings.ToUpper(done[:1])+done[1:], p.Identifier)
				return nil
			})
		}),
	}
}

func newProjectDeleteCmd(a *app) *cobra.Command {
	cmd := projectActCmd(a, "delete", "Delete a project with all its work items", (*plane.Client).DeleteProject)
	cmd.Long = `Delete a project for good, with its work items, cycles and modules. Without
--yes planectl refuses; planectl project archive keeps the project instead.`
	var yes bool
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "confirm the deletion")
	cmd.PreRunE = func(_ *cobra.Command, args []string) error {
		if !yes {
			return usagef("deleting project %s and its work items cannot be undone; pass --yes", args[0])
		}
		return nil
	}
	return cmd
}

var projectRoles = map[string]int{"admin": 20, "member": 15, "guest": 5}

func newProjectMemberCmd(a *app) *cobra.Command {
	list := projectCmd(a, &cobra.Command{
		Use:   "list",
		Short: "List a project's members and their project roles",
		Args:  cobra.NoArgs,
	}, func(cmd *cobra.Command, p plane.Project, _ []string) error {
		return a.printProjectMembers(cmd.Context(), p)
	})

	var role string
	add := projectCmd(a, &cobra.Command{
		Use:   "add USER...",
		Short: "Add workspace members to a project",
		Long: `Add workspace members to a project, by email, display name, id or me, and
print the project's members. A user who is already a member keeps their role.

Plane refuses a project role above the user's workspace role, so add a
workspace guest with --role guest. Plane Community Edition's API cannot change
a member's role or remove a member, nor add back one who was removed; use the
web app for those.`,
		Example: `  planectl project member add ada@example.com bob -P ENG
  planectl project member add carol -P ENG --role admin`,
		Args: cobra.MinimumNArgs(1),
	}, func(cmd *cobra.Command, p plane.Project, args []string) error {
		ctx := cmd.Context()
		code, ok := projectRoles[strings.ToLower(role)]
		if !ok {
			return usagef("role %q is not one of %s", role, strings.Join(slices.Sorted(maps.Keys(projectRoles)), ", "))
		}
		members, err := a.client.ProjectMembers(ctx, p.ID)
		if err != nil {
			return err
		}
		// Resolve every name before adding anyone, so a bad one adds no one.
		var add []string
		for _, name := range args {
			u, err := a.cache.user(ctx, name)
			if err != nil {
				return err
			}
			i := slices.IndexFunc(members, func(m plane.ProjectMember) bool { return m.ID == u.ID })
			switch {
			case i < 0:
				if !slices.Contains(add, u.ID) {
					add = append(add, u.ID)
				}
			case !members[i].IsActive:
				return usagef("%s was removed from project %s, and Plane's API cannot add them back; use the web app",
					cmp.Or(u.DisplayName, u.ID), p.Identifier)
			}
		}
		for _, id := range add {
			if err := a.client.AddProjectMember(ctx, p.ID, id, code); err != nil {
				return err
			}
		}
		return a.printProjectMembers(ctx, p)
	})
	add.Flags().StringVar(&role, "role", "member", "project role: admin, member or guest")
	return group("member", []string{"members"}, "List and add project members", list, add)
}

func (a *app) printProjectMembers(ctx context.Context, p plane.Project) error {
	members, err := a.client.ProjectMembers(ctx, p.ID)
	if err != nil {
		return err
	}
	views := []userView{}
	for _, m := range members {
		if m.IsActive {
			views = append(views, newUserView(m.User))
		}
	}
	return emitTable(a, views, []string{"DISPLAY NAME", "EMAIL", "NAME", "ROLE"}, func(v userView) []string {
		return []string{v.DisplayName, v.Email, v.Name, v.Role}
	})
}
