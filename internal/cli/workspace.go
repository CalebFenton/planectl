package cli

import (
	"context"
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

func newProjectCmd(a *app) *cobra.Command {
	return group("project", []string{"projects"}, "List and show projects", &cobra.Command{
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
	}, &cobra.Command{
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
				fmt.Fprintf(a.out, "Cycles: %t  Modules: %t\nStates: %s\nLabels: %s\n", p.CycleView, p.ModuleView,
					orDash(strings.Join(stateNames, ", ")), orDash(strings.Join(labelNames, ", ")))
				return nil
			})
		}),
	})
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

func newStateCmd(a *app) *cobra.Command {
	return group("state", []string{"states"}, "List workflow states", projectCmd(a, &cobra.Command{
		Use:   "list",
		Short: "List a project's workflow states",
		Args:  cobra.NoArgs,
	}, func(cmd *cobra.Command, p plane.Project, _ []string) error {
		states, err := a.client.States(cmd.Context(), p.ID)
		if err != nil {
			return err
		}
		return emitTable(a, states, []string{"STATE", "GROUP"}, func(s plane.State) []string {
			return []string{s.Name, s.Group}
		})
	}))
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

// issueGroup is a cycle or a module: both hold work items, through
// endpoints of the same shape.
type issueGroup struct {
	kind   string // as flags, commands and messages name it
	find   func(c *cache, ctx context.Context, p plane.Project, name string) (string, error)
	issues func(c *plane.Client, ctx context.Context, projectID, groupID string) ([]plane.Issue, error)
	add    func(c *plane.Client, ctx context.Context, projectID, groupID, issueID string) error
	remove func(c *plane.Client, ctx context.Context, projectID, groupID, issueID string) error
}

var (
	cycleGroup = &issueGroup{
		"cycle", (*cache).cycleID,
		(*plane.Client).CycleIssues, (*plane.Client).AddToCycle, (*plane.Client).RemoveFromCycle,
	}
	moduleGroup = &issueGroup{
		"module", (*cache).moduleID,
		(*plane.Client).ModuleIssues, (*plane.Client).AddToModule, (*plane.Client).RemoveFromModule,
	}
)

func groupIssuesCmd(a *app, g *issueGroup) *cobra.Command {
	return projectCmd(a, &cobra.Command{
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
}

func newCycleCmd(a *app) *cobra.Command {
	list := projectCmd(a, &cobra.Command{
		Use:   "list",
		Short: "List a project's cycles",
		Args:  cobra.NoArgs,
	}, func(cmd *cobra.Command, p plane.Project, _ []string) error {
		cycles, err := a.client.Cycles(cmd.Context(), p.ID)
		if err != nil {
			return err
		}
		return emitTable(a, cycles, []string{"CYCLE", "START", "END", "DONE"}, func(c plane.Cycle) []string {
			return []string{c.Name, dateOf(c.StartDate), dateOf(c.EndDate), fmt.Sprintf("%d/%d", c.CompletedIssues, c.TotalIssues)}
		})
	})
	cmd := group("cycle", []string{"cycles"}, "List cycles and their work items", list, groupIssuesCmd(a, cycleGroup))
	cmd.Long = `List a project's cycles and the work items in each.

Add a work item to a cycle with planectl issue update ID --cycle NAME, and
take it out with --remove-cycle NAME.`
	return cmd
}

func newModuleCmd(a *app) *cobra.Command {
	list := projectCmd(a, &cobra.Command{
		Use:   "list",
		Short: "List a project's modules",
		Args:  cobra.NoArgs,
	}, func(cmd *cobra.Command, p plane.Project, _ []string) error {
		modules, err := a.client.Modules(cmd.Context(), p.ID)
		if err != nil {
			return err
		}
		return emitTable(a, modules, []string{"MODULE", "STATUS", "WORK ITEMS"}, func(m plane.Module) []string {
			return []string{m.Name, m.Status, strconv.Itoa(m.TotalIssues)}
		})
	})
	cmd := group("module", []string{"modules"}, "List modules and their work items", list, groupIssuesCmd(a, moduleGroup))
	cmd.Long = `List a project's modules and the work items in each.

Add a work item to a module with planectl issue update ID --module NAME, and
take it out with --remove-module NAME.`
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
