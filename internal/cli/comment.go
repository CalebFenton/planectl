package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/CalebFenton/planectl/internal/markup"
	"github.com/CalebFenton/planectl/internal/plane"
)

func newCommentCmd(a *app) *cobra.Command {
	return group("comment", "Read and add work item comments", newCommentListCmd(a), newCommentCreateCmd(a))
}

func (a *app) comments(ctx context.Context, is plane.Issue) ([]CommentView, error) {
	cms, err := a.client.Comments(ctx, is.Project.ID, is.ID)
	if err != nil {
		return nil, err
	}
	out := make([]CommentView, 0, len(cms))
	for _, cm := range cms {
		c, err := commentView(cm)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

func newCommentListCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "list ID",
		Short: "List a work item's comments, oldest first",
		Args:  cobra.ExactArgs(1),
		RunE: a.online(func(cmd *cobra.Command, args []string) error {
			is, err := a.getIssue(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			out, err := a.comments(cmd.Context(), is)
			if err != nil {
				return err
			}
			return a.emit(out, func() error {
				for i, c := range out {
					if i > 0 {
						fmt.Fprintln(a.out)
					}
					a.printComment(c)
				}
				return nil
			})
		}),
	}
}

func newCommentCreateCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "create ID",
		Short: "Add a Markdown comment to a work item",
		Example: `  planectl comment create ENG-12 --body "Fixed in abc123"
  git log -1 --format=%B | planectl comment create ENG-12 --body-file -`,
		Args: cobra.ExactArgs(1),
		RunE: a.online(func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			id, err := plane.ParseIdentifier(args[0])
			if err != nil {
				return err
			}
			text, err := a.readText(cmd, "body")
			if err != nil {
				return err
			}
			if strings.TrimSpace(text) == "" {
				return errors.New("the comment is empty")
			}
			html, err := markup.ToHTML(text)
			if err != nil {
				return err
			}
			is, err := a.client.Issue(ctx, id)
			if err != nil {
				return err
			}
			cm, err := a.client.CreateComment(ctx, is.Project.ID, is.ID, html)
			if err != nil {
				return err
			}
			// Plane returns a new comment's actor as an id, even with
			// expand=actor; the key's user wrote it.
			me, err := a.cache.whoami(ctx)
			if err != nil {
				return err
			}
			cm.Actor.Obj = &me
			out, err := commentView(cm)
			if err != nil {
				return err
			}
			return a.emit(out, func() error {
				fmt.Fprintf(a.out, "Commented on %s\n", id)
				return nil
			})
		}),
	}
	cmd.Flags().StringP("body", "b", "", "comment, Markdown")
	cmd.Flags().String("body-file", "", "read the Markdown comment from this file (- for stdin)")
	cmd.MarkFlagsMutuallyExclusive("body", "body-file")
	cmd.MarkFlagsOneRequired("body", "body-file")
	return cmd
}
