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
		PersistentPreRun: func(cmd *cobra.Command, _ []string) {
			a.in, a.out = cmd.InOrStdin(), cmd.OutOrStdout()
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
// the request in flight, including a wait on a rate limit; a second Ctrl-C
// kills planectl.
func Execute() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	context.AfterFunc(ctx, stop)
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

// group makes a command that only holds subcommands. Cobra answers an
// unknown subcommand of a command that cannot run with help and exit code
// 0, which a script reads as success.
func group(use, short string, subs ...*cobra.Command) *cobra.Command {
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return fmt.Errorf("unknown command %q for %q", args[0], cmd.CommandPath())
			}
			return cmd.Help()
		},
	}
	cmd.AddCommand(subs...)
	return cmd
}

// online connects to Plane before run. Connecting in the command itself,
// not in a pre-run hook, keeps help, completion and auth login working
// before planectl is configured, and lets cobra report flag errors first.
func (a *app) online(run func(*cobra.Command, []string) error) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		if err := a.connect(); err != nil {
			return err
		}
		return run(cmd, args)
	}
}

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

func (a *app) emit(v any, human func() error) error {
	if !a.jsonOut {
		return human()
	}
	enc := json.NewEncoder(a.out)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// emitTable prints items as JSON with --json, else one table row each.
func emitTable[T any](a *app, items []T, header []string, row func(T) []string) error {
	return a.emit(items, func() error {
		rows := make([][]string, 0, len(items))
		for _, item := range items {
			rows = append(rows, row(item))
		}
		return a.table(header, rows)
	})
}

func (a *app) table(header []string, rows [][]string) error {
	tw := tabwriter.NewWriter(a.out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, strings.Join(header, "\t"))
	for _, r := range rows {
		fmt.Fprintln(tw, strings.Join(r, "\t"))
	}
	return tw.Flush()
}

// readText returns the value of the string flag named flag, or, when its
// flag-file twin is set, that file's contents; "-" reads stdin.
func (a *app) readText(cmd *cobra.Command, flag string) (string, error) {
	fl := cmd.Flags()
	if !fl.Changed(flag + "-file") {
		return fl.GetString(flag)
	}
	var data []byte
	var err error
	switch file, _ := fl.GetString(flag + "-file"); file {
	case "":
		return "", fmt.Errorf("--%s-file is empty; give a path, or - for stdin", flag)
	case "-":
		data, err = io.ReadAll(a.in)
	default:
		data, err = os.ReadFile(file) //nolint:gosec // G304: reading the file the user named is the point
	}
	return string(data), err
}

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
