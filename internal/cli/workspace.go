package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/CalebFenton/planectl/internal/plane"
)

func newWhoamiCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Show the user the API key belongs to",
		Args:  cobra.NoArgs,
		RunE: a.online(func(cmd *cobra.Command, _ []string) error {
			u, err := a.client.Me(cmd.Context())
			if err != nil {
				return err
			}
			return a.emit(newUserView(u), func() error {
				fmt.Fprintf(a.out, "%s <%s> in workspace %s at %s\n", u.DisplayName, u.Email, a.client.Workspace, a.client.BaseURL)
				return nil
			})
		}),
	}
}

func newUserCmd(a *app) *cobra.Command {
	return group("user", []string{"users"}, "List workspace members", &cobra.Command{
		Use:   "list",
		Short: "List the workspace's members",
		Args:  cobra.NoArgs,
		RunE: a.online(func(cmd *cobra.Command, _ []string) error {
			members, err := a.client.Members(cmd.Context())
			if err != nil {
				return err
			}
			views := make([]userView, len(members))
			for i, u := range members {
				views[i] = newUserView(u)
			}
			return emitTable(a, views, []string{"DISPLAY NAME", "EMAIL", "NAME", "ROLE"}, func(v userView) []string {
				return []string{v.DisplayName, v.Email, v.Name, v.Role}
			})
		}),
	})
}

// stateColors are the colors Plane gives its default states, by group.
var stateColors = map[string]string{
	"backlog": "#60646C", "unstarted": "#60646C", "started": "#F59E0B", "completed": "#46A758", "cancelled": "#9AA4BC",
}

type stateEdit struct {
	name, group, color, description string
	isDefault                       bool
}

func (e *stateEdit) register(cmd *cobra.Command, update bool) {
	fl := cmd.Flags()
	if update {
		fl.StringVar(&e.name, "name", "", "new name")
	}
	fl.StringVarP(&e.group, "group", "g", "", "state group: "+strings.Join(stateGroups, ", "))
	fl.StringVar(&e.color, "color", "", "hex color, such as #ff0000 (default on create: the color of Plane's own state in the group)")
	fl.StringVarP(&e.description, "description", "d", "", "description, plain text")
	fl.BoolVar(&e.isDefault, "default", false, "make it the state new work items get")
}

func (e *stateEdit) fields(cmd *cobra.Command) (map[string]any, error) {
	set := cmd.Flags().Changed
	out := map[string]any{}
	if set("name") {
		if strings.TrimSpace(e.name) == "" {
			return nil, usagef("--name is empty")
		}
		out["name"] = e.name
	}
	if set("group") {
		g, err := checkStateGroup(e.group)
		if err != nil {
			return nil, err
		}
		out["group"] = g
	}
	if set("color") {
		out["color"] = e.color
	}
	if set("description") {
		out["description"] = e.description
	}
	if set("default") {
		if !e.isDefault {
			return nil, usagef("a project always has a default state; give --default to the state that takes over")
		}
		out["default"] = true
	}
	return out, nil
}

func (a *app) printState(s plane.State, p plane.Project, verb string) error {
	return a.emit(s, func() error {
		fmt.Fprintf(a.out, "%s state %s (%s) in %s\n", verb, s.Name, s.Group, p.Identifier)
		return nil
	})
}

func newStateCmd(a *app) *cobra.Command {
	list := projectCmd(a, &cobra.Command{
		Use:   "list",
		Short: "List a project's workflow states",
		Args:  cobra.NoArgs,
	}, func(cmd *cobra.Command, p plane.Project, _ []string) error {
		states, err := a.client.States(cmd.Context(), p.ID)
		if err != nil {
			return err
		}
		return emitTable(a, states, []string{"STATE", "GROUP", "DEFAULT"}, func(s plane.State) []string {
			isDefault := ""
			if s.Default {
				isDefault = "yes"
			}
			return []string{s.Name, s.Group, isDefault}
		})
	})

	var create stateEdit
	createCmd := projectCmd(a, &cobra.Command{
		Use:     "create NAME",
		Short:   "Add a workflow state to a project",
		Example: `  planectl state create "In Review" -P ENG --group started`,
		Args:    cobra.ExactArgs(1),
	}, func(cmd *cobra.Command, p plane.Project, args []string) error {
		fields, err := create.fields(cmd)
		if err != nil {
			return err
		}
		if strings.TrimSpace(args[0]) == "" {
			return usagef("the state name is empty")
		}
		fields["name"] = args[0]
		if !cmd.Flags().Changed("color") {
			fields["color"] = stateColors[fields["group"].(string)]
		}
		s, err := a.client.CreateState(cmd.Context(), p.ID, fields)
		if err != nil {
			return err
		}
		return a.printState(s, p, "Created")
	})
	create.register(createCmd, false)
	_ = createCmd.MarkFlagRequired("group")

	var update stateEdit
	updateCmd := projectCmd(a, &cobra.Command{
		Use:     "update STATE",
		Aliases: []string{"edit"},
		Short:   "Change a workflow state's name, group, color, description, or make it the default",
		Example: `  planectl state update "In Review" -P ENG --name Review --color "#8b5cf6"
  planectl state update Todo -P ENG --default`,
		Args: cobra.ExactArgs(1),
	}, func(cmd *cobra.Command, p plane.Project, args []string) error {
		ctx := cmd.Context()
		fields, err := update.fields(cmd)
		if err != nil {
			return err
		}
		if len(fields) == 0 {
			return usagef("nothing to change; give a flag such as --name or --group")
		}
		s, err := a.cache.state(ctx, p, args[0])
		if err != nil {
			return err
		}
		if s, err = a.client.UpdateState(ctx, p.ID, s.ID, fields); err != nil {
			return err
		}
		return a.printState(s, p, "Updated")
	})
	update.register(updateCmd, true)

	del := projectCmd(a, &cobra.Command{
		Use:   "delete STATE",
		Short: "Delete a workflow state that no work item is in",
		Long: `Delete a workflow state. Plane refuses the default state and a state that
work items are in: move them first, such as with planectl issue batch-update.`,
		Args: cobra.ExactArgs(1),
	}, func(cmd *cobra.Command, p plane.Project, args []string) error {
		ctx := cmd.Context()
		s, err := a.cache.state(ctx, p, args[0])
		if err != nil {
			return err
		}
		if err := a.client.DeleteState(ctx, p.ID, s.ID); err != nil {
			return err
		}
		return a.printState(s, p, "Deleted")
	})
	return group("state", []string{"states"}, "List, create, change and delete workflow states", list, createCmd, updateCmd, del)
}

func newLabelCmd(a *app) *cobra.Command {
	list := projectCmd(a, &cobra.Command{
		Use:   "list",
		Short: "List a project's labels",
		Args:  cobra.NoArgs,
	}, func(cmd *cobra.Command, p plane.Project, _ []string) error {
		labels, err := a.client.Labels(cmd.Context(), p.ID)
		if err != nil {
			return err
		}
		return emitTable(a, labels, []string{"LABEL", "COLOR"}, func(l plane.Label) []string {
			return []string{l.Name, l.Color}
		})
	})

	var color string
	create := projectCmd(a, &cobra.Command{
		Use:   "create NAME",
		Short: "Add a label to a project",
		Args:  cobra.ExactArgs(1),
	}, func(cmd *cobra.Command, p plane.Project, args []string) error {
		l, err := a.client.CreateLabel(cmd.Context(), p.ID, args[0], color)
		if err != nil {
			return err
		}
		return a.emit(l, func() error {
			fmt.Fprintf(a.out, "Created label %s in %s\n", l.Name, p.Identifier)
			return nil
		})
	})
	create.Flags().StringVar(&color, "color", "", "hex color, such as #ff0000")

	del := projectCmd(a, &cobra.Command{
		Use:   "delete NAME",
		Short: "Delete a label from a project",
		Args:  cobra.ExactArgs(1),
	}, func(cmd *cobra.Command, p plane.Project, args []string) error {
		l, err := a.cache.label(cmd.Context(), p, args[0])
		if err != nil {
			return err
		}
		if err := a.client.DeleteLabel(cmd.Context(), p.ID, l.ID); err != nil {
			return err
		}
		return a.emit(l, func() error {
			fmt.Fprintf(a.out, "Deleted label %s from %s\n", l.Name, p.Identifier)
			return nil
		})
	})
	return group("label", []string{"labels"}, "List, create and delete labels", list, create, del)
}
