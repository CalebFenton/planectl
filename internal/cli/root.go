// Package cli holds planectl's commands.
package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/CalebFenton/planectl/internal/config"
	"github.com/CalebFenton/planectl/internal/plane"
)

// offline marks commands that run without a Plane connection.
const offline = "planectl/offline"

// app is the state one invocation shares between commands.
type app struct {
	jsonOut   bool
	workspace string
	in        io.Reader
	out       io.Writer
	client    *plane.Client
	cache     *cache
}

// NewRoot builds the command tree.
func NewRoot() *cobra.Command {
	a := &app{}
	root := &cobra.Command{
		Use:   "planectl",
		Short: "Read and change work items in a self-hosted Plane workspace",
		Long: `planectl reads and changes work items, projects, states, labels, cycles and
modules in one Plane workspace through Plane's REST API v1, the API Plane
Community Edition serves.

Work items are named PROJECT-NUMBER (ENG-12). Descriptions and comments are
Markdown on the way in and on the way out; Plane stores them as HTML.

Pass --json (-j) when another program reads the output.`,
		Version:       version(),
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			a.in, a.out = cmd.InOrStdin(), cmd.OutOrStdout()
			if _, ok := cmd.Annotations[offline]; ok {
				return nil
			}
			return a.connect()
		},
	}
	root.PersistentFlags().BoolVarP(&a.jsonOut, "json", "j", false, "JSON output")
	root.PersistentFlags().StringVarP(&a.workspace, "workspace", "w", "", "workspace slug (default: the saved one, or PLANE_WORKSPACE)")
	root.AddCommand(
		newAuthCmd(a), newWhoamiCmd(a), newUserCmd(a), newProjectCmd(a), newStateCmd(a),
		newLabelCmd(a), newIssueCmd(a), newCommentCmd(a), newCycleCmd(a), newModuleCmd(a),
		newAPICmd(a),
	)
	return root
}

// Execute runs planectl and returns the process exit code. Ctrl-C cancels
// the request in flight, including a wait on a rate limit.
func Execute() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := NewRoot().ExecuteContext(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "planectl:", err)
		return 1
	}
	return 0
}

// version is what the go command stamped into the binary: the module
// version for go install, or the commit for a build in a checkout.
func version() string {
	if bi, ok := debug.ReadBuildInfo(); ok {
		return bi.Main.Version
	}
	return "unknown"
}

// connect loads the config and builds the API client.
func (a *app) connect() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if a.workspace != "" {
		cfg.Workspace = a.workspace
	}
	var missing []string
	if cfg.URL == "" {
		missing = append(missing, "URL (PLANE_URL)")
	}
	if cfg.APIKey == "" {
		missing = append(missing, "API key (PLANE_API_KEY)")
	}
	if cfg.Workspace == "" {
		missing = append(missing, "workspace (PLANE_WORKSPACE or --workspace)")
	}
	if len(missing) > 0 {
		return fmt.Errorf("not configured: no %s; run planectl auth login", strings.Join(missing, ", "))
	}
	a.client = plane.New(cfg.URL, cfg.APIKey, cfg.Workspace)
	a.cache = newCache(a.client)
	return nil
}

// emit prints v as JSON with --json, else calls human.
func (a *app) emit(v any, human func() error) error {
	if !a.jsonOut {
		return human()
	}
	enc := json.NewEncoder(a.out)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// table writes rows under header, columns aligned.
func (a *app) table(header []string, rows [][]string) error {
	tw := tabwriter.NewWriter(a.out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, strings.Join(header, "\t"))
	for _, r := range rows {
		fmt.Fprintln(tw, strings.Join(r, "\t"))
	}
	return tw.Flush()
}

// readText returns value, or the contents of file when file is set; "-"
// reads stdin.
func (a *app) readText(value, file string) (string, error) {
	var data []byte
	var err error
	switch file {
	case "":
		return value, nil
	case "-":
		data, err = io.ReadAll(a.in)
	default:
		data, err = os.ReadFile(file) //nolint:gosec // G304: reading the file the user named is the point

	}
	return string(data), err
}

// truncate shortens s to n runes for table cells.
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
