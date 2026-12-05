package cli

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/CalebFenton/planectl/internal/config"
	"github.com/CalebFenton/planectl/internal/plane"
)

func newAuthCmd(a *app) *cobra.Command {
	return group("auth", "Save, check and remove the Plane connection",
		newAuthLoginCmd(a), newAuthStatusCmd(a), newAuthLogoutCmd(a))
}

type authView struct {
	URL       string   `json:"url"`
	Workspace string   `json:"workspace"`
	User      UserView `json:"user"`
	Config    string   `json:"config"`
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
			rawURL := cmp.Or(baseURL, os.Getenv("PLANE_URL"))
			workspace := cmp.Or(a.workspace, os.Getenv("PLANE_WORKSPACE"))
			if rawURL == "" || workspace == "" {
				return errors.New("--url (or PLANE_URL) and --workspace (or PLANE_WORKSPACE) are required")
			}
			if u, err := url.Parse(rawURL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
				return fmt.Errorf("--url %q is not an http or https URL, such as https://plane.example.com", rawURL)
			}
			ctx := cmd.Context()
			key, err := a.readKey(ctx, cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			c := plane.New(rawURL, key, workspace)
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
			out := authView{c.BaseURL, workspace, userView(u), path}
			return a.emit(out, func() error {
				fmt.Fprintf(a.out, "Logged in to %s as %s <%s>, workspace %s. Saved %s\n", out.URL, u.DisplayName, u.Email, workspace, path)
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&baseURL, "url", "", "Plane instance URL, such as https://plane.example.com (default: PLANE_URL)")
	return cmd
}

func (a *app) readKey(ctx context.Context, prompt io.Writer) (string, error) {
	var key string
	if f, ok := a.in.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		fd := int(f.Fd())
		state, err := term.GetState(fd)
		if err != nil {
			return "", err
		}
		// Ctrl-C cancels ctx but cannot interrupt the read; turn echo back on
		// so the terminal stays usable when a second Ctrl-C kills planectl.
		defer context.AfterFunc(ctx, func() { _ = term.Restore(fd, state) })()
		fmt.Fprint(prompt, "Plane API key: ")
		b, err := term.ReadPassword(fd)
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
		Short: "Show the connection and check the key and workspace still work",
		Args:  cobra.NoArgs,
		RunE: a.online(func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			u, err := a.cache.whoami(ctx)
			if err != nil {
				return err
			}
			if _, err := a.cache.allMembers(ctx); err != nil {
				return fmt.Errorf("check workspace %s: %w", a.client.Workspace, err)
			}
			path, err := config.Path()
			if err != nil {
				return err
			}
			out := authView{a.client.BaseURL, a.client.Workspace, userView(u), path}
			return a.emit(out, func() error {
				fmt.Fprintf(a.out, "%s as %s <%s>, workspace %s\nConfig: %s (PLANE_URL, PLANE_API_KEY and PLANE_WORKSPACE override it)\n",
					out.URL, u.DisplayName, u.Email, out.Workspace, path)
				return nil
			})
		}),
	}
}

func newAuthLogoutCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Delete the saved connection",
		Long:  "Deletes the config file. The API key stays valid in Plane until you delete it under Profile settings → Personal access tokens.",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			path, err := config.Remove()
			deleted := err == nil
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			out := struct {
				Config  string `json:"config"`
				Deleted bool   `json:"deleted"`
			}{path, deleted}
			return a.emit(out, func() error {
				if deleted {
					fmt.Fprintf(a.out, "Deleted %s\n", path)
				} else {
					fmt.Fprintf(a.out, "Nothing saved at %s\n", path)
				}
				return nil
			})
		},
	}
}
