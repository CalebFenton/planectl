package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/CalebFenton/planectl/internal/markup"
)

func newCommentCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "comment", Short: "Read and add work item comments"}
	cmd.AddCommand(newCommentListCmd(a), newCommentCreateCmd(a))
	return cmd
}

func newCommentListCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "list ID",
		Short: "List a work item's comments, oldest first",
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
			cms, err := a.client.Comments(ctx, is.Project.ID, is.ID)
			if err != nil {
				return err
			}
			out := []CommentOut{}
			for _, cm := range cms {
				c, err := commentOut(cm)
				if err != nil {
					return err
				}
				out = append(out, c)
			}
			return a.emit(out, func() error {
				for i, c := range out {
					if i > 0 {
						fmt.Fprintln(a.out)
					}
					when := ""
					if c.CreatedAt != nil {
						when = c.CreatedAt.Format("2006-01-02 15:04")
					}
					fmt.Fprintf(a.out, "--- %s, %s\n%s\n", c.Author, when, c.Body)
				}
				return nil
			})
		},
	}
}

func newCommentCreateCmd(a *app) *cobra.Command {
	var body, bodyFile string
	cmd := &cobra.Command{
		Use:   "create ID",
		Short: "Add a Markdown comment to a work item",
		Example: `  planectl comment create ENG-12 --body "Fixed in abc123"
  git log -1 --format=%B | planectl comment create ENG-12 --body-file -`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if err := a.connect(); err != nil {
				return err
			}
			text, err := readText(body, bodyFile, "body")
			if err != nil {
				return err
			}
			if strings.TrimSpace(text) == "" {
				return fmt.Errorf("the comment is empty: pass --body or --body-file")
			}
			html, err := markup.ToHTML(text)
			if err != nil {
				return err
			}
			is, err := a.getIssue(ctx, args[0])
			if err != nil {
				return err
			}
			cm, err := a.client.CreateComment(ctx, is.Project.ID, is.ID, html)
			if err != nil {
				return err
			}
			out, err := commentOut(cm)
			if err != nil {
				return err
			}
			return a.emit(out, func() error {
				fmt.Fprintf(a.out, "Commented on %s\n", args[0])
				return nil
			})
		},
	}
	cmd.Flags().StringVarP(&body, "body", "b", "", "comment, Markdown")
	cmd.Flags().StringVar(&bodyFile, "body-file", "", "read the Markdown comment from this file (- for stdin)")
	return cmd
}
