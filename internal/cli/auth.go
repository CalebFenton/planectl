package cli

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/CalebFenton/planectl/internal/config"
	"github.com/CalebFenton/planectl/internal/plane"
)

func newAuthCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "auth", Short: "Save, check and remove the Plane connection"}
	cmd.AddCommand(newAuthLoginCmd(a), newAuthStatusCmd(a), newAuthLogoutCmd(a))
	return cmd
}

func newAuthLoginCmd(a *app) *cobra.Command {
	var baseURL string
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Check and save the instance URL, workspace and API key",
		Long: `Create the API key in Plane under Profile settings → Personal access tokens.

The key is read from stdin, never from an argument, so it stays out of shell
history and process lists. On a terminal planectl prompts for it without
echo. The config file is written readable by you only.`,
		Example: `  planectl auth login --url https://plane.example.com --workspace acme
  pass show plane/api-key | planectl auth login --url https://plane.example.com -w acme`,
		Args:        cobra.NoArgs,
		Annotations: map[string]string{offline: ""},
		RunE: func(cmd *cobra.Command, _ []string) error {
			baseURL = cmp.Or(baseURL, os.Getenv("PLANE_URL"))
			workspace := cmp.Or(a.workspace, os.Getenv("PLANE_WORKSPACE"))
			if baseURL == "" || workspace == "" {
				return errors.New("--url and --workspace are required")
			}
			key, err := a.readKey(cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			c := plane.New(baseURL, key, workspace)
			ctx := cmd.Context()
			u, err := c.Me(ctx)
			if err != nil {
				return fmt.Errorf("check the API key: %w", err)
			}
			if _, err := c.Members(ctx); err != nil {
				return fmt.Errorf("check workspace %s: %w", workspace, err)
			}
			path, err := config.Save(config.Config{URL: c.BaseURL, APIKey: key, Workspace: workspace})
			if err != nil {
				return err
			}
			fmt.Fprintf(a.out, "Logged in to %s as %s <%s>, workspace %s. Saved %s\n", c.BaseURL, u.DisplayName, u.Email, workspace, path)
			return nil
		},
	}
	cmd.Flags().StringVar(&baseURL, "url", "", "Plane instance URL, such as https://plane.example.com (default: PLANE_URL)")
	return cmd
}

// readKey prompts without echo when stdin is a terminal, else reads one
// line of stdin.
func (a *app) readKey(prompt io.Writer) (string, error) {
	var key string
	if f, ok := a.in.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		fmt.Fprint(prompt, "Plane API key: ")
		b, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(prompt)
		if err != nil {
			return "", err
		}
		key = string(b)
	} else {
		line, err := bufio.NewReader(a.in).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		key = line
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return "", errors.New("no API key on stdin")
	}
	return key, nil
}

func newAuthStatusCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show the connection and check the key still works",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			u, err := a.cache.whoami(cmd.Context())
			if err != nil {
				return err
			}
			path, err := config.Path()
			if err != nil {
				return err
			}
			out := struct {
				URL       string   `json:"url"`
				Workspace string   `json:"workspace"`
				User      UserView `json:"user"`
				Config    string   `json:"config"`
			}{a.client.BaseURL, a.client.Workspace, userView(u), path}
			return a.emit(out, func() error {
				fmt.Fprintf(a.out, "%s as %s <%s>, workspace %s\nConfig: %s (PLANE_URL, PLANE_API_KEY and PLANE_WORKSPACE override it)\n",
					out.URL, u.DisplayName, u.Email, out.Workspace, path)
				return nil
			})
		},
	}
}

func newAuthLogoutCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:         "logout",
		Short:       "Delete the saved connection",
		Long:        "Deletes the config file. The API key stays valid in Plane until you delete it under Profile settings → Personal access tokens.",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{offline: ""},
		RunE: func(*cobra.Command, []string) error {
			path, err := config.Remove()
			if err != nil {
				return err
			}
			fmt.Fprintf(a.out, "Deleted %s\n", path)
			return nil
		},
	}
}
