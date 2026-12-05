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
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/CalebFenton/planectl/internal/config"
	"github.com/CalebFenton/planectl/internal/plane"
)

func newAuthCmd(a *app) *cobra.Command {
	return group("auth", nil, "Save, check and remove the Plane connection",
		newAuthLoginCmd(a), newAuthStatusCmd(a), newAuthLogoutCmd(a))
}

type authView struct {
	URL       string   `json:"url"`
	Workspace string   `json:"workspace"`
	User      userView `json:"user"`
	Config    string   `json:"config,omitempty"`
}

func checkAuth(ctx context.Context, c *plane.Client) (plane.User, error) {
	u, err := c.Me(ctx)
	if err != nil {
		return u, fmt.Errorf("check the API key: %w", err)
	}
	if _, err := c.Members(ctx); err != nil {
		return u, fmt.Errorf("check workspace %s: %w", c.Workspace, err)
	}
	return u, nil
}

// reservedPaths are the first path segments of pages that belong to no
// workspace: Plane's web app serves them at the top level, beside its admin
// app (god-mode), its published views (spaces) and its API.
var reservedPaths = []string{
	"accounts", "api", "create-workspace", "god-mode", "invitations", "login", "onboarding",
	"profile", "register", "settings", "sign-in", "sign-up", "signin", "spaces", "workspace-invitations",
}

func newAuthLoginCmd(a *app) *cobra.Command {
	var baseURL string
	cmd := &cobra.Command{
		Use:   "login [URL]",
		Short: "Check and save the instance URL, workspace and API key",
		Long: `Check an API key against Plane, then save it with the instance URL and
workspace.

URL is any page of the workspace as the browser shows it, such as
https://plane.example.com/eng/browse/ENG-12/: planectl keeps its origin and
takes the workspace from the first part of its path. --workspace overrides
that; PLANE_URL and PLANE_WORKSPACE stand in for what is not given.

Create the key in Plane at <origin>/settings/profile/api-tokens/. planectl
reads it from stdin, never from an argument, so it stays out of shell history
and process lists: on a terminal it prompts without echo; otherwise it reads
one line, or takes PLANE_API_KEY when stdin is empty. The config file is
written readable by you only.`,
		Example: `  planectl auth login https://plane.example.com/acme
  pass show plane/api-key | planectl auth login https://plane.example.com/acme
  planectl auth login --url https://plane.example.com --workspace acme`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rawURL := cmp.Or(baseURL, os.Getenv("PLANE_URL"))
			if len(args) == 1 {
				if baseURL != "" {
					return usagef("give the URL as an argument or as --url, not both")
				}
				rawURL = args[0]
			}
			if rawURL == "" {
				return usagef("no URL; give the address of a workspace page, such as https://plane.example.com/WORKSPACE")
			}
			u, err := checkURL(rawURL)
			if err != nil {
				return err
			}
			workspace := cmp.Or(a.workspace, workspaceOf(u), os.Getenv("PLANE_WORKSPACE"))
			if workspace == "" {
				return usagef("no workspace in %s; give the address of a workspace page, or --workspace", rawURL)
			}
			origin := u.Scheme + "://" + u.Host
			ctx := cmd.Context()
			key, err := a.readKey(ctx, cmd.ErrOrStderr(), origin)
			if err != nil {
				return err
			}
			c := plane.New(origin, key, workspace)
			me, err := checkAuth(ctx, c)
			if err != nil {
				return err
			}
			path, err := config.Save(config.Config{URL: origin, APIKey: key, Workspace: workspace})
			if err != nil {
				return err
			}
			out := authView{origin, workspace, newUserView(me), path}
			return a.emit(out, func() error {
				fmt.Fprintf(a.out, "Logged in to %s as %s <%s>, workspace %s. Saved %s\n", origin, me.DisplayName, me.Email, workspace, path)
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&baseURL, "url", "", "the URL, as a flag (default: PLANE_URL)")
	return cmd
}

// workspaceOf returns the workspace slug a web app URL names, or "".
func workspaceOf(u *url.URL) string {
	first, _, _ := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/")
	if slices.Contains(reservedPaths, first) {
		return ""
	}
	return first
}

func (a *app) readKey(ctx context.Context, prompt io.Writer, origin string) (string, error) {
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
		fmt.Fprintf(prompt, "Create an API key at %s/settings/profile/api-tokens/\nPlane API key: ", origin)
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
		key = cmp.Or(strings.TrimSpace(line), os.Getenv("PLANE_API_KEY"))
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return "", usagef("no API key on stdin or in PLANE_API_KEY")
	}
	return key, nil
}

func newAuthStatusCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show the connection and check the key and workspace still work",
		Args:  cobra.NoArgs,
		RunE: a.online(func(cmd *cobra.Command, _ []string) error {
			u, err := checkAuth(cmd.Context(), a.client)
			if err != nil {
				return err
			}
			// Without a config directory ($HOME unset) the environment alone
			// configures, and there is no path to show.
			path, _ := config.Path()
			out := authView{a.client.BaseURL, a.client.Workspace, newUserView(u), path}
			return a.emit(out, func() error {
				fmt.Fprintf(a.out, "%s as %s <%s>, workspace %s\n", out.URL, u.DisplayName, u.Email, out.Workspace)
				if path != "" {
					fmt.Fprintf(a.out, "Config: %s (PLANE_URL, PLANE_API_KEY and PLANE_WORKSPACE override it)\n", path)
				} else {
					fmt.Fprintln(a.out, "Config: environment (PLANE_URL, PLANE_API_KEY and PLANE_WORKSPACE)")
				}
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
