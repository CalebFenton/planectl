package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"github.com/spf13/cobra"
)

func newAPICmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "api METHOD PATH",
		Short: "Call any REST API v1 endpoint",
		Long: `Send one request to /api/v1/PATH with the saved API key and print the
response. ":workspace" in PATH becomes the workspace slug. Use it for what no
command covers; the endpoints are listed at /api/v1/schema/swagger-ui/.`,
		Example: `  planectl api GET 'workspaces/:workspace/projects/?per_page=5'
  planectl api PATCH workspaces/:workspace/projects/$ID/ --data '{"cycle_view": true}'
  jq -n --arg n "$NAME" '{name: $n}' | planectl api POST workspaces/:workspace/projects/$ID/labels/ --data-file -`,
		Args: cobra.ExactArgs(2),
		RunE: a.online(func(cmd *cobra.Command, args []string) error {
			path := strings.TrimLeft(strings.ReplaceAll(args[1], ":workspace", url.PathEscape(a.client.Workspace)), "/")
			u, err := url.Parse(path)
			if err != nil {
				return err
			}
			var body any
			if cmd.Flags().Changed("data") || cmd.Flags().Changed("data-file") {
				text, err := a.readText(cmd, "data")
				if err != nil {
					return err
				}
				if !json.Valid([]byte(text)) {
					return errors.New("the request body is not JSON")
				}
				body = json.RawMessage(text)
			}
			resp, err := a.client.Raw(cmd.Context(), strings.ToUpper(args[0]), u.EscapedPath(), u.Query(), body)
			if err != nil || len(resp) == 0 {
				return err
			}
			var pretty bytes.Buffer
			if json.Indent(&pretty, resp, "", "  ") == nil {
				resp = pretty.Bytes()
			}
			_, err = a.out.Write(append(resp, '\n'))
			return err
		}),
	}
	cmd.Flags().StringP("data", "d", "", "JSON request body")
	cmd.Flags().String("data-file", "", "read the JSON request body from this file (- for stdin)")
	cmd.MarkFlagsMutuallyExclusive("data", "data-file")
	return cmd
}
