package cli

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/CalebFenton/planectl/internal/plane"
)

func newWhoamiCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Show the user the API key belongs to",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := a.connect(); err != nil {
				return err
			}
			u, err := a.cache.whoami(cmd.Context())
			if err != nil {
				return err
			}
			return a.emit(userView(u), func() error {
				fmt.Fprintf(a.out, "%s <%s> in workspace %s at %s\n", u.DisplayName, u.Email, a.cfg.Workspace, a.cfg.URL)
				return nil
			})
		},
	}
}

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
			if err := a.connect(); err != nil {
				return err
			}
			members, err := a.cache.allMembers(cmd.Context())
			if err != nil {
				return err
			}
			return a.emit(members, func() error {
				rows := [][]string{}
				for _, u := range members {
					rows = append(rows, []string{u.DisplayName, u.Email, strings.TrimSpace(u.FirstName + " " + u.LastName), roleName(u.Role)})
				}
				return a.table([]string{"DISPLAY NAME", "EMAIL", "NAME", "ROLE"}, rows)
			})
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
			if err := a.connect(); err != nil {
				return err
			}
			projects, err := a.cache.allProjects(cmd.Context())
			if err != nil {
				return err
			}
			return a.emit(projects, func() error {
				rows := [][]string{}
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
			if err := a.connect(); err != nil {
				return err
			}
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
					fmt.Fprintf(a.out, "%s\n", p.Description)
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

// projectFlag registers the required --project flag.
func projectFlag(cmd *cobra.Command, target *string) {
	cmd.Flags().StringVarP(target, "project", "P", "", "project identifier, name or id (required)")
	_ = cmd.MarkFlagRequired("project")
}

func newStateCmd(a *app) *cobra.Command {
	var project string
	list := &cobra.Command{
		Use:   "list",
		Short: "List a project's workflow states",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			if err := a.connect(); err != nil {
				return err
			}
			p, err := a.cache.project(ctx, project)
			if err != nil {
				return err
			}
			states, err := a.cache.projectStates(ctx, p.ID)
			if err != nil {
				return err
			}
			return a.emit(states, func() error {
				rows := [][]string{}
				for _, s := range states {
					rows = append(rows, []string{s.Name, s.Group})
				}
				return a.table([]string{"STATE", "GROUP"}, rows)
			})
		},
	}
	projectFlag(list, &project)
	cmd := &cobra.Command{Use: "state", Short: "List workflow states"}
	cmd.AddCommand(list)
	return cmd
}

func newLabelCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "label", Short: "List, create and delete labels"}

	var listProject string
	list := &cobra.Command{
		Use:   "list",
		Short: "List a project's labels",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			if err := a.connect(); err != nil {
				return err
			}
			p, err := a.cache.project(ctx, listProject)
			if err != nil {
				return err
			}
			labels, err := a.cache.projectLabels(ctx, p.ID)
			if err != nil {
				return err
			}
			return a.emit(labels, func() error {
				rows := [][]string{}
				for _, l := range labels {
					rows = append(rows, []string{l.Name, l.Color})
				}
				return a.table([]string{"LABEL", "COLOR"}, rows)
			})
		},
	}
	projectFlag(list, &listProject)

	var createProject, color string
	create := &cobra.Command{
		Use:   "create NAME",
		Short: "Add a label to a project",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if err := a.connect(); err != nil {
				return err
			}
			p, err := a.cache.project(ctx, createProject)
			if err != nil {
				return err
			}
			l, err := a.client.CreateLabel(ctx, p.ID, args[0], color)
			if err != nil {
				return err
			}
			return a.emit(l, func() error {
				fmt.Fprintf(a.out, "Created label %s in %s\n", l.Name, p.Identifier)
				return nil
			})
		},
	}
	projectFlag(create, &createProject)
	create.Flags().StringVar(&color, "color", "", "hex color, such as #ff0000")

	var deleteProject string
	del := &cobra.Command{
		Use:   "delete NAME",
		Short: "Delete a label from a project",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if err := a.connect(); err != nil {
				return err
			}
			p, err := a.cache.project(ctx, deleteProject)
			if err != nil {
				return err
			}
			l, err := a.cache.label(ctx, p, args[0])
			if err != nil {
				return err
			}
			if err := a.client.DeleteLabel(ctx, p.ID, l.ID); err != nil {
				return err
			}
			return a.emit(l, func() error {
				fmt.Fprintf(a.out, "Deleted label %s from %s\n", l.Name, p.Identifier)
				return nil
			})
		},
	}
	projectFlag(del, &deleteProject)

	cmd.AddCommand(list, create, del)
	return cmd
}

func newCycleCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "cycle",
		Short: "List cycles and their work items",
		Long:  "Add a work item to a cycle with planectl issue update ID --cycle NAME.",
	}
	var listProject string
	list := &cobra.Command{
		Use:   "list",
		Short: "List a project's cycles",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			if err := a.connect(); err != nil {
				return err
			}
			p, err := a.cache.project(ctx, listProject)
			if err != nil {
				return err
			}
			cycles, err := a.client.Cycles(ctx, p.ID)
			if err != nil {
				return err
			}
			return a.emit(cycles, func() error {
				rows := [][]string{}
				for _, c := range cycles {
					rows = append(rows, []string{c.Name, dateOf(c.StartDate), dateOf(c.EndDate),
						fmt.Sprintf("%d/%d", c.CompletedIssues, c.TotalIssues)})
				}
				return a.table([]string{"CYCLE", "START", "END", "DONE"}, rows)
			})
		},
	}
	projectFlag(list, &listProject)

	var issuesProject string
	issues := &cobra.Command{
		Use:   "issues CYCLE",
		Short: "List the work items in a cycle",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if err := a.connect(); err != nil {
				return err
			}
			p, err := a.cache.project(ctx, issuesProject)
			if err != nil {
				return err
			}
			c, err := a.cache.cycle(ctx, p, args[0])
			if err != nil {
				return err
			}
			list, err := a.client.CycleIssues(ctx, p.ID, c.ID)
			if err != nil {
				return err
			}
			return a.printIssues(cmd, list)
		},
	}
	projectFlag(issues, &issuesProject)
	cmd.AddCommand(list, issues)
	return cmd
}

func newModuleCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "module",
		Short: "List modules and their work items",
		Long:  "Add a work item to a module with planectl issue update ID --module NAME.",
	}
	var listProject string
	list := &cobra.Command{
		Use:   "list",
		Short: "List a project's modules",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			if err := a.connect(); err != nil {
				return err
			}
			p, err := a.cache.project(ctx, listProject)
			if err != nil {
				return err
			}
			modules, err := a.client.Modules(ctx, p.ID)
			if err != nil {
				return err
			}
			return a.emit(modules, func() error {
				rows := [][]string{}
				for _, m := range modules {
					rows = append(rows, []string{m.Name, m.Status, strconv.Itoa(m.TotalIssues)})
				}
				return a.table([]string{"MODULE", "STATUS", "WORK ITEMS"}, rows)
			})
		},
	}
	projectFlag(list, &listProject)

	var issuesProject string
	issues := &cobra.Command{
		Use:   "issues MODULE",
		Short: "List the work items in a module",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if err := a.connect(); err != nil {
				return err
			}
			p, err := a.cache.project(ctx, issuesProject)
			if err != nil {
				return err
			}
			m, err := a.cache.module(ctx, p, args[0])
			if err != nil {
				return err
			}
			list, err := a.client.ModuleIssues(ctx, p.ID, m.ID)
			if err != nil {
				return err
			}
			return a.printIssues(cmd, list)
		},
	}
	projectFlag(issues, &issuesProject)
	cmd.AddCommand(list, issues)
	return cmd
}

// printIssues prints a list of work items as issue list does.
func (a *app) printIssues(cmd *cobra.Command, list []plane.Issue) error {
	views := []IssueView{}
	for _, is := range list {
		v, err := a.view(cmd.Context(), is)
		if err != nil {
			return err
		}
		views = append(views, v)
	}
	return a.emit(views, func() error { return a.issueTable(views) })
}

func dateOf(t *plane.Time) string {
	if t == nil {
		return "-"
	}
	return t.Format("2006-01-02")
}
