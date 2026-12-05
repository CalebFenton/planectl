package cli

import (
	"cmp"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/CalebFenton/planectl/internal/plane"
)

func newIssueLinkCmd(a *app) *cobra.Command {
	list := &cobra.Command{
		Use:   "list ID",
		Short: "List the URLs attached to a work item",
		Args:  cobra.ExactArgs(1),
		RunE: a.online(func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			is, err := a.getIssue(ctx, args[0])
			if err != nil {
				return err
			}
			links, err := a.client.Links(ctx, is.Project.ID, is.ID)
			if err != nil {
				return err
			}
			return emitTable(a, links, []string{"TITLE", "URL", "LINK ID"}, func(l plane.Link) []string {
				return []string{orDash(truncate(l.Title, 50)), l.URL, l.ID}
			})
		}),
	}

	var title string
	create := &cobra.Command{
		Use:     "create ID URL",
		Short:   "Attach a URL, such as a pull request, to a work item",
		Example: `  planectl issue link create ENG-12 https://github.com/org/repo/pull/42 --title "PR #42"`,
		Args:    cobra.ExactArgs(2),
		RunE: a.online(func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if _, err := checkURL(args[1]); err != nil {
				return err
			}
			is, err := a.getIssue(ctx, args[0])
			if err != nil {
				return err
			}
			l, err := a.client.CreateLink(ctx, is.Project.ID, is.ID, args[1], title)
			if err != nil {
				return err
			}
			return a.emit(l, func() error {
				fmt.Fprintf(a.out, "Attached %s, link id %s\n", l.URL, l.ID)
				return nil
			})
		}),
	}
	create.Flags().StringVar(&title, "title", "", "title (default: the page's own, which Plane fetches)")

	del := &cobra.Command{
		Use:   "delete ID LINK",
		Short: "Remove a link from a work item, by its id or its URL",
		Args:  cobra.ExactArgs(2),
		RunE: a.online(func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			is, err := a.getIssue(ctx, args[0])
			if err != nil {
				return err
			}
			links, err := a.client.Links(ctx, is.Project.ID, is.ID)
			if err != nil {
				return err
			}
			p, err := a.issueProject(ctx, is)
			if err != nil {
				return err
			}
			ident := identifier(p, is).String()
			l, err := find(links, args[1], "link", ident, "planectl issue link list "+ident,
				func(l plane.Link) (string, []string) { return l.ID, []string{l.URL} })
			if err != nil {
				return err
			}
			if err := a.client.DeleteLink(ctx, is.Project.ID, is.ID, l.ID); err != nil {
				return err
			}
			return a.emit(l, func() error {
				fmt.Fprintf(a.out, "Removed %s from %s\n", cmp.Or(l.Title, l.URL), ident)
				return nil
			})
		}),
	}
	return group("link", []string{"links"}, "List, attach and remove the URLs attached to a work item", list, create, del)
}
