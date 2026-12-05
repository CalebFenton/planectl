// Package cli holds planectl's commands.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/CalebFenton/planectl/internal/config"
	"github.com/CalebFenton/planectl/internal/plane"
)

// version is set at build time with -ldflags "-X ...cli.version=v1.2.3".
var version = "dev"

// app is the state one invocation shares between commands.
type app struct {
	jsonOut   bool
	workspace string
	out       io.Writer
	cfg       config.Config
	client    *plane.Client
	cache     *cache
}

// NewRoot builds the command tree writing results to out.
func NewRoot(out io.Writer) *cobra.Command {
	a := &app{out: out}
	root := &cobra.Command{
		Use:   "planectl",
		Short: "Read and change work items in a self-hosted Plane workspace",
		Long: `planectl reads and changes work items, projects, states, labels, cycles and
modules in one Plane workspace through Plane's REST API v1, the API Plane
Community Edition serves.

Work items are named PROJECT-NUMBER (ENG-12). Descriptions and comments are
Markdown on the way in and on the way out; Plane stores them as HTML.

Pass --json (-j) when another program reads the output.`,
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetOut(out)
	root.PersistentFlags().BoolVarP(&a.jsonOut, "json", "j", false, "JSON output")
	root.PersistentFlags().StringVarP(&a.workspace, "workspace", "w", "", "workspace slug (default: the one auth login saved, or PLANE_WORKSPACE)")
	root.AddCommand(
		newAuthCmd(a), newWhoamiCmd(a), newUserCmd(a), newProjectCmd(a), newStateCmd(a),
		newLabelCmd(a), newIssueCmd(a), newCommentCmd(a), newCycleCmd(a), newModuleCmd(a),
		newAPICmd(a),
	)
	return root
}

// Execute runs planectl and returns the process exit code.
func Execute() int {
	root := NewRoot(os.Stdout)
	if err := root.ExecuteContext(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, "planectl:", err)
		return 1
	}
	return 0
}

// connect loads the config and builds the API client. Commands that talk
// to Plane call it first.
func (a *app) connect() error {
	if a.client != nil {
		return nil
	}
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
	a.cfg = cfg
	a.client = plane.New(cfg.URL, cfg.APIKey, cfg.Workspace)
	a.cache = newCache(a.client)
	return nil
}

// printJSON writes v as indented JSON.
func (a *app) printJSON(v any) error {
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

// emit prints v as JSON with --json, else calls human.
func (a *app) emit(v any, human func() error) error {
	if a.jsonOut {
		return a.printJSON(v)
	}
	return human()
}

// readText returns value, or the contents of file when file is set ("-"
// reads stdin). Setting both is an error.
func readText(value, file, flagName string) (string, error) {
	if file == "" {
		return value, nil
	}
	if value != "" {
		return "", fmt.Errorf("--%s and --%s-file are exclusive", flagName, flagName)
	}
	var data []byte
	var err error
	if file == "-" {
		data, err = io.ReadAll(os.Stdin)
	} else {
		data, err = os.ReadFile(file)
	}
	if err != nil {
		return "", fmt.Errorf("--%s-file: %w", flagName, err)
	}
	return string(data), nil
}

var errNothingToChange = errors.New("nothing to change: pass at least one flag")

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
