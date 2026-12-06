// Package cli holds planectl's commands.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"runtime/debug"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/CalebFenton/planectl/internal/config"
	"github.com/CalebFenton/planectl/internal/plane"
)

type app struct {
	jsonOut   bool
	workspace string
	started   bool // a command's own code ran; see markStarted
	in        io.Reader
	out       io.Writer
	client    *plane.Client
	cache     *cache
}

// Exit codes, as the root command's help states them.
const (
	exitError       = 1
	exitUsage       = 2
	exitNotFound    = 3
	exitAuth        = 4
	exitInterrupted = 130
)

// errorCodes name the exit codes in the JSON error object.
var errorCodes = map[int]string{
	exitError:       "error",
	exitUsage:       "usage",
	exitNotFound:    "not_found",
	exitAuth:        "auth",
	exitInterrupted: "interrupted",
}

// codedError is an error that ends planectl with a given exit code.
type codedError struct {
	status int
	err    error
}

func (e *codedError) Error() string { return e.err.Error() }
func (e *codedError) Unwrap() error { return e.err }

// usage marks err as a mistake in the command line: exit code 2.
func usage(err error) error { return &codedError{exitUsage, err} }

func usagef(format string, args ...any) error { return usage(fmt.Errorf(format, args...)) }

func notFoundf(format string, args ...any) error {
	return &codedError{exitNotFound, fmt.Errorf(format, args...)}
}

func newRoot(a *app) *cobra.Command {
	root := &cobra.Command{
		Use:   "planectl",
		Short: "Read and change work items in a self-hosted Plane workspace",
		Long: `planectl reads and changes work items, projects and their members, states,
labels, cycles and modules in one Plane workspace through Plane's REST API v1,
the API Plane Community Edition serves.

A work item is PROJECT-NUMBER, such as ENG-12, or the browse URL Plane's web
app shows for it. Wherever a command takes a project, state, label, cycle,
module or user, its name or its id works; a user also goes by email, display
name, or me. A name that matches more than one is an error that lists their
ids. On issue update, none clears assignees, parent and dates; issue list
--assignee none finds unassigned work items.

Descriptions and comments are Markdown in and Markdown out; Plane stores HTML.
Mentions and images come out as raw <…-component> tags: keep them as they are
to keep them.

planectl auth login saves the instance URL, workspace and API key.
PLANE_URL, PLANE_API_KEY and PLANE_WORKSPACE override the saved values, and
PLANECTL_CONFIG names another config file.

--json (-j) prints JSON. A command that fails then prints nothing on stdout
and {"error": {"code": ..., "message": ..., "exit_code": ...}} on stderr.
Exit codes: 0 done; 1 error; 2 usage: a wrong command, flag or argument;
3 not found; 4 not configured, or Plane refused the key or the action
(HTTP 401 or 403); 130 interrupted.`,
		Example: `  pass show plane/key | planectl auth login https://plane.example.com/eng
  planectl issue list --assignee me --updated-since 7d
  planectl issue get ENG-12 --comments -j
  planectl issue create -P ENG -t "Fix login" --label bug --idempotency-key fix-login
  planectl issue update ENG-12 --state-group completed --add-assignee me`,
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
	markStarted(a, root)
	return root
}

// markStarted sets a.started when any command's RunE begins. Cobra checks
// commands, flags and arguments before it, so an error while a.started is
// false is a usage error.
func markStarted(a *app, cmd *cobra.Command) {
	if run := cmd.RunE; run != nil {
		cmd.RunE = func(cmd *cobra.Command, args []string) error {
			a.started = true
			return run(cmd, args)
		}
	}
	for _, sub := range cmd.Commands() {
		markStarted(a, sub)
	}
}

// Execute runs planectl and returns the process exit code. Ctrl-C cancels
// the request in flight, including a wait on a rate limit; a second Ctrl-C
// kills planectl.
func Execute() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	context.AfterFunc(ctx, stop)
	return execute(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
}

func execute(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	a := &app{}
	root := newRoot(a)
	root.SetArgs(args)
	root.SetIn(stdin)
	root.SetOut(stdout)
	root.SetErr(stderr)
	err := root.ExecuteContext(ctx)
	if err == nil {
		return 0
	}
	status := exitStatus(err, a.started)
	// Cobra stops parsing at an unknown command or flag, before it reaches
	// a -j after it.
	if !a.jsonOut && !slices.Contains(args, "-j") && !slices.Contains(args, "--json") {
		fmt.Fprintln(stderr, "planectl:", err)
		return status
	}
	type errorBody struct {
		Code     string `json:"code"`
		Message  string `json:"message"`
		ExitCode int    `json:"exit_code"`
	}
	_ = writeJSON(stderr, struct {
		Error errorBody `json:"error"`
	}{errorBody{errorCodes[status], err.Error(), status}})
	return status
}

func exitStatus(err error, started bool) int {
	if e, ok := errors.AsType[*codedError](err); ok {
		return e.status
	}
	switch {
	case errors.Is(err, context.Canceled):
		return exitInterrupted
	case !started:
		return exitUsage
	}
	switch plane.HTTPStatus(err) {
	case http.StatusNotFound:
		return exitNotFound
	case http.StatusUnauthorized, http.StatusForbidden:
		return exitAuth
	}
	return exitError
}

// version is what the go command stamped into the binary: the module
// version for go install, or the commit for a build in a checkout.
func version() string {
	if bi, ok := debug.ReadBuildInfo(); ok {
		return bi.Main.Version
	}
	return "unknown"
}

// group makes a command that only holds subcommands; a list subcommand
// also answers to ls. Cobra answers an unknown subcommand of a command
// that cannot run with help and exit code 0, which a script reads as
// success.
func group(use string, aliases []string, short string, subs ...*cobra.Command) *cobra.Command {
	cmd := &cobra.Command{
		Use:     use,
		Aliases: aliases,
		Short:   short,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return usagef("unknown command %q for %q", args[0], cmd.CommandPath())
			}
			return cmd.Help()
		},
	}
	for _, sub := range subs {
		if sub.Name() == "list" {
			sub.Aliases = append(sub.Aliases, "ls")
		}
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
		missing = append(missing, "URL")
	}
	if cfg.APIKey == "" {
		missing = append(missing, "API key")
	}
	if cfg.Workspace == "" {
		missing = append(missing, "workspace")
	}
	if len(missing) > 0 {
		return &codedError{exitAuth, fmt.Errorf("not configured: no %s. Save them with "+
			"`planectl auth login https://PLANE-HOST/WORKSPACE < KEY-FILE`, or set PLANE_URL, PLANE_API_KEY and PLANE_WORKSPACE",
			strings.Join(missing, ", "))}
	}
	u, err := checkURL(cfg.URL)
	if err != nil {
		return err
	}
	a.client = plane.New(u.Scheme+"://"+u.Host, cfg.APIKey, cfg.Workspace)
	a.cache = &cache{client: a.client}
	return nil
}

// checkURL parses an http or https URL.
func checkURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, usagef("%q is not an http or https URL", raw)
	}
	return u, nil
}

func (a *app) emit(v any, human func() error) error {
	if !a.jsonOut {
		return human()
	}
	return writeJSON(a.out, v)
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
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

// textFlags adds a text flag and its flag-file twin; readText reads them.
func textFlags(cmd *cobra.Command, flag, short, usage, what string) {
	cmd.Flags().StringP(flag, short, "", usage)
	cmd.Flags().String(flag+"-file", "", fmt.Sprintf("read the %s from this file (- for stdin)", what))
	cmd.MarkFlagsMutuallyExclusive(flag, flag+"-file")
}

// readText returns the value of flag, or, when flag-file is set, that file's
// contents ("-" reads stdin). ok is false when neither flag was passed.
func (a *app) readText(cmd *cobra.Command, flag string) (text string, ok bool, err error) {
	fl := cmd.Flags()
	if !fl.Changed(flag + "-file") {
		if !fl.Changed(flag) {
			return "", false, nil
		}
		s, err := fl.GetString(flag)
		return s, true, err
	}
	var data []byte
	switch file, _ := fl.GetString(flag + "-file"); file {
	case "":
		return "", false, usagef("--%s-file is empty; give a path, or - for stdin", flag)
	case "-":
		data, err = io.ReadAll(a.in)
	default:
		data, err = os.ReadFile(file) //nolint:gosec // G304: reading the file the user named is the point
	}
	return string(data), true, err
}

// sliceFlag returns a StringSlice flag's values when it was given. pflag
// parses "" as an empty slice, so an unset shell variable would silently
// drop a filter or clear a field; an empty value is an error instead.
func sliceFlag(cmd *cobra.Command, flag string, vals []string) (out []string, ok bool, err error) {
	if !cmd.Flags().Changed(flag) {
		return nil, false, nil
	}
	if len(vals) == 0 || slices.ContainsFunc(vals, func(s string) bool { return strings.TrimSpace(s) == "" }) {
		return nil, false, usagef("--%s is empty", flag)
	}
	return vals, true, nil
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
