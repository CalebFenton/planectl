package cli

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/CalebFenton/planectl/internal/plane"
)

func newWhoamiCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Show the user the API key belongs to",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			u, err := a.cache.whoami(cmd.Context())
			if err != nil {
				return err
			}
			return a.emit(userView(u), func() error {
				fmt.Fprintf(a.out, "%s <%s> in workspace %s at %s\n", u.DisplayName, u.Email, a.client.Workspace, a.client.BaseURL)
				return nil
			})
		},
	}
}

// roleName names Plane's workspace roles.
func roleName(role int) string {
	switch role {
	case 20:
		return "admin"
	case 15:
		return "member"
	case 5:
		return "guest"
	}
	return strconv.Itoa(role)
}

func newUserCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "user", Short: "List workspace members"}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List the workspace's members",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			members, err := a.cache.allMembers(cmd.Context())
			if err != nil {
				return err
			}
			out := make([]UserView, 0, len(members))
			rows := make([][]string, 0, len(members))
			for _, u := range members {
				v := userView(u)
				v.Role = roleName(u.Role)
				out = append(out, v)
				rows = append(rows, []string{u.DisplayName, u.Email, strings.TrimSpace(u.FirstName + " " + u.LastName), v.Role})
			}
			return a.emit(out, func() error { return a.table([]string{"DISPLAY NAME", "EMAIL", "NAME", "ROLE"}, rows) })
		},
	})
	return cmd
}

func newProjectCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "project", Short: "List and show projects"}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List the workspace's projects",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			projects, err := a.cache.allProjects(cmd.Context())
			if err != nil {
				return err
			}
			return a.emit(projects, func() error {
				rows := make([][]string, 0, len(projects))
				for _, p := range projects {
					status := "active"
					if p.ArchivedAt != nil {
						status = "archived"
					}
					rows = append(rows, []string{p.Identifier, p.Name, status})
				}
				return a.table([]string{"IDENTIFIER", "NAME", "STATUS"}, rows)
			})
		},
	}, &cobra.Command{
		Use:   "get PROJECT",
		Short: "Show a project and its states",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			p, err := a.cache.project(ctx, args[0])
			if err != nil {
				return err
			}
			states, err := a.cache.projectStates(ctx, p.ID)
			if err != nil {
				return err
			}
			out := struct {
				plane.Project
				States []plane.State `json:"states"`
			}{p, states}
			return a.emit(out, func() error {
				fmt.Fprintf(a.out, "%s  %s\n", p.Identifier, p.Name)
				if p.Description != "" {
					fmt.Fprintln(a.out, p.Description)
				}
				fmt.Fprintf(a.out, "Cycles: %t  Modules: %t\nStates:", p.CycleView, p.ModuleView)
				for _, s := range states {
					fmt.Fprintf(a.out, " %s (%s);", s.Name, s.Group)
				}
				fmt.Fprintln(a.out)
				return nil
			})
		},
	})
	return cmd
}

// projectCmd builds a command that takes the required --project flag and
// runs with that project resolved.
func projectCmd(a *app, cmd *cobra.Command, run func(cmd *cobra.Command, p plane.Project, args []string) error) *cobra.Command {
	var key string
	cmd.Flags().StringVarP(&key, "project", "P", "", "project identifier, name or id (required)")
	_ = cmd.MarkFlagRequired("project")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		p, err := a.cache.project(cmd.Context(), key)
		if err != nil {
			return err
		}
		return run(cmd, p, args)
	}
	return cmd
}

func newStateCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "state", Short: "List workflow states"}
	cmd.AddCommand(projectCmd(a, &cobra.Command{
		Use:   "list",
		Short: "List a project's workflow states",
		Args:  cobra.NoArgs,
	}, func(cmd *cobra.Command, p plane.Project, _ []string) error {
		states, err := a.cache.projectStates(cmd.Context(), p.ID)
		if err != nil {
			return err
		}
		return a.emit(states, func() error {
			rows := make([][]string, 0, len(states))
			for _, s := range states {
				rows = append(rows, []string{s.Name, s.Group})
			}
			return a.table([]string{"STATE", "GROUP"}, rows)
		})
	}))
	return cmd
}

func newLabelCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "label", Short: "List, create and delete labels"}
	list := projectCmd(a, &cobra.Command{
		Use:   "list",
		Short: "List a project's labels",
		Args:  cobra.NoArgs,
	}, func(cmd *cobra.Command, p plane.Project, _ []string) error {
		labels, err := a.cache.projectLabels(cmd.Context(), p.ID)
		if err != nil {
			return err
		}
		return a.emit(labels, func() error {
			rows := make([][]string, 0, len(labels))
			for _, l := range labels {
				rows = append(rows, []string{l.Name, l.Color})
			}
			return a.table([]string{"LABEL", "COLOR"}, rows)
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
	cmd.AddCommand(list, create, del)
	return cmd
}

func newCycleCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "cycle",
		Short: "List cycles and their work items",
		Long:  "Add a work item to a cycle with planectl issue update ID --cycle NAME.",
	}
	list := projectCmd(a, &cobra.Command{
		Use:   "list",
		Short: "List a project's cycles",
		Args:  cobra.NoArgs,
	}, func(cmd *cobra.Command, p plane.Project, _ []string) error {
		cycles, err := a.client.Cycles(cmd.Context(), p.ID)
		if err != nil {
			return err
		}
		return a.emit(cycles, func() error {
			rows := make([][]string, 0, len(cycles))
			for _, c := range cycles {
				rows = append(rows, []string{
					c.Name, dateOf(c.StartDate), dateOf(c.EndDate),
					fmt.Sprintf("%d/%d", c.CompletedIssues, c.TotalIssues),
				})
			}
			return a.table([]string{"CYCLE", "START", "END", "DONE"}, rows)
		})
	})
	issues := projectCmd(a, &cobra.Command{
		Use:   "issues CYCLE",
		Short: "List the work items in a cycle",
		Args:  cobra.ExactArgs(1),
	}, func(cmd *cobra.Command, p plane.Project, args []string) error {
		c, err := a.cache.cycle(cmd.Context(), p, args[0])
		if err != nil {
			return err
		}
		list, err := a.client.CycleIssues(cmd.Context(), p.ID, c.ID)
		if err != nil {
			return err
		}
		views, err := a.views(cmd.Context(), list)
		if err != nil {
			return err
		}
		return a.printIssues(views)
	})
	cmd.AddCommand(list, issues)
	return cmd
}

func newModuleCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "module",
		Short: "List modules and their work items",
		Long:  "Add a work item to a module with planectl issue update ID --module NAME.",
	}
	list := projectCmd(a, &cobra.Command{
		Use:   "list",
		Short: "List a project's modules",
		Args:  cobra.NoArgs,
	}, func(cmd *cobra.Command, p plane.Project, _ []string) error {
		modules, err := a.client.Modules(cmd.Context(), p.ID)
		if err != nil {
			return err
		}
		return a.emit(modules, func() error {
			rows := make([][]string, 0, len(modules))
			for _, m := range modules {
				rows = append(rows, []string{m.Name, m.Status, strconv.Itoa(m.TotalIssues)})
			}
			return a.table([]string{"MODULE", "STATUS", "WORK ITEMS"}, rows)
		})
	})
	issues := projectCmd(a, &cobra.Command{
		Use:   "issues MODULE",
		Short: "List the work items in a module",
		Args:  cobra.ExactArgs(1),
	}, func(cmd *cobra.Command, p plane.Project, args []string) error {
		m, err := a.cache.module(cmd.Context(), p, args[0])
		if err != nil {
			return err
		}
		list, err := a.client.ModuleIssues(cmd.Context(), p.ID, m.ID)
		if err != nil {
			return err
		}
		views, err := a.views(cmd.Context(), list)
		if err != nil {
			return err
		}
		return a.printIssues(views)
	})
	cmd.AddCommand(list, issues)
	return cmd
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
