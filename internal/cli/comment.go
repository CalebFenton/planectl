package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/CalebFenton/planectl/internal/markup"
	"github.com/CalebFenton/planectl/internal/plane"
)

func newCommentCmd(a *app) *cobra.Command {
	return group("comment", []string{"comments"}, "Read, add, change and delete work item comments",
		newCommentListCmd(a), newCommentCreateCmd(a), newCommentUpdateCmd(a), newCommentDeleteCmd(a))
}

func (a *app) comments(ctx context.Context, is plane.Issue) ([]commentView, error) {
	cms, err := a.client.Comments(ctx, is.Project.ID, is.ID)
	if err != nil {
		return nil, err
	}
	out := make([]commentView, 0, len(cms))
	for _, cm := range cms {
		c, err := newCommentView(cm)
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

// commentHTML reads the --body or --body-file comment as HTML.
func (a *app) commentHTML(cmd *cobra.Command) (string, error) {
	text, _, err := a.readText(cmd, "body")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(text) == "" {
		return "", usagef("the comment is empty")
	}
	return markup.ToHTML(text)
}

func bodyFlags(cmd *cobra.Command) {
	textFlags(cmd, "body", "b", "comment, Markdown", "Markdown comment")
	cmd.MarkFlagsOneRequired("body", "body-file")
}

// printSavedComment reads a comment back with its author expanded, which
// create and update return as an id.
func (a *app) printSavedComment(ctx context.Context, is plane.Issue, commentID, verb string) error {
	cm, err := a.client.Comment(ctx, is.Project.ID, is.ID, commentID)
	if err != nil {
		return err
	}
	out, err := newCommentView(cm)
	if err != nil {
		return err
	}
	return a.emit(out, func() error {
		fmt.Fprintf(a.out, "%s comment %s\n", verb, out.ID)
		return nil
	})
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
			html, err := a.commentHTML(cmd)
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
			return a.printSavedComment(ctx, is, cm.ID, "Added")
		}),
	}
	bodyFlags(cmd)
	return cmd
}

func newCommentUpdateCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "update ID COMMENT_ID",
		Short:   "Replace a comment's text",
		Example: `  planectl comment update ENG-12 0c6f… --body "Status: merged"`,
		Args:    cobra.ExactArgs(2),
		RunE: a.online(func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			html, err := a.commentHTML(cmd)
			if err != nil {
				return err
			}
			is, err := a.getIssue(ctx, args[0])
			if err != nil {
				return err
			}
			cm, err := a.client.UpdateComment(ctx, is.Project.ID, is.ID, args[1], html)
			if err != nil {
				return err
			}
			return a.printSavedComment(ctx, is, cm.ID, "Updated")
		}),
	}
	bodyFlags(cmd)
	return cmd
}

func newCommentDeleteCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "delete ID COMMENT_ID",
		Short: "Delete a comment",
		Args:  cobra.ExactArgs(2),
		RunE: a.online(func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			is, err := a.getIssue(ctx, args[0])
			if err != nil {
				return err
			}
			if err := a.client.DeleteComment(ctx, is.Project.ID, is.ID, args[1]); err != nil {
				return err
			}
			out := struct {
				ID      string `json:"id"`
				Deleted bool   `json:"deleted"`
			}{args[1], true}
			return a.emit(out, func() error {
				fmt.Fprintf(a.out, "Deleted comment %s\n", out.ID)
				return nil
			})
		}),
	}
}
