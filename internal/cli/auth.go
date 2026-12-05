package cli

import (
	"bufio"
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
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if baseURL == "" || a.workspace == "" {
				return fmt.Errorf("--url and --workspace are required")
			}
			key, err := readKey(cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			c := plane.New(baseURL, key, a.workspace)
			ctx := cmd.Context()
			u, err := c.Me(ctx)
			if err != nil {
				return fmt.Errorf("check the API key: %w", err)
			}
			if _, err := c.Projects(ctx); err != nil {
				return fmt.Errorf("check workspace %s: %w", a.workspace, err)
			}
			path, err := config.Save(config.Config{URL: c.BaseURL, APIKey: key, Workspace: a.workspace})
			if err != nil {
				return err
			}
			fmt.Fprintf(a.out, "Logged in to %s as %s <%s>, workspace %s. Saved %s\n", c.BaseURL, u.DisplayName, u.Email, a.workspace, path)
			return nil
		},
	}
	cmd.Flags().StringVar(&baseURL, "url", "", "Plane instance URL, such as https://plane.example.com (required)")
	return cmd
}

// readKey prompts without echo on a terminal, else reads one line of stdin.
func readKey(prompt io.Writer) (string, error) {
	fd := int(os.Stdin.Fd())
	var key string
	if term.IsTerminal(fd) {
		fmt.Fprint(prompt, "Plane API key: ")
		b, err := term.ReadPassword(fd)
		fmt.Fprintln(prompt)
		if err != nil {
			return "", err
		}
		key = string(b)
	} else {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && err != io.EOF {
			return "", err
		}
		key = line
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return "", fmt.Errorf("no API key on stdin")
	}
	return key, nil
}

func newAuthStatusCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show the connection and check the key still works",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := a.connect(); err != nil {
				return err
			}
			u, err := a.client.Me(cmd.Context())
			if err != nil {
				return err
			}
			path, _ := config.Path()
			out := struct {
				URL       string   `json:"url"`
				Workspace string   `json:"workspace"`
				User      UserView `json:"user"`
				Config    string   `json:"config"`
			}{a.cfg.URL, a.cfg.Workspace, userView(u), path}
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
		Use:   "logout",
		Short: "Delete the saved connection",
		Long:  "Deletes the config file. The API key stays valid in Plane until you delete it under Profile settings → Personal access tokens.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path, err := config.Remove()
			if err != nil {
				return err
			}
			fmt.Fprintf(a.out, "Deleted %s\n", path)
			return nil
		},
	}
}
