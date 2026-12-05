package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"

	"github.com/spf13/cobra"
)

func newAPICmd(a *app) *cobra.Command {
	var data string
	cmd := &cobra.Command{
		Use:   "api METHOD PATH",
		Short: "Call any REST API v1 endpoint",
		Long: `Send one request to /api/v1/PATH with the saved API key and print the JSON
response. ":workspace" in PATH becomes the workspace slug. Use it for what no
command covers; the endpoints are listed at /api/v1/schema/swagger-ui/.`,
		Example: `  planectl api GET workspaces/:workspace/projects/
  planectl api PATCH workspaces/:workspace/projects/$ID/ --data '{"cycle_view": true}'
  jq -n --arg n "$NAME" '{name: $n}' | planectl api POST workspaces/:workspace/projects/$ID/labels/ --data -`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.connect(); err != nil {
				return err
			}
			method := strings.ToUpper(args[0])
			path := strings.ReplaceAll(args[1], ":workspace", url.PathEscape(a.cfg.Workspace))
			var query url.Values
			if i := strings.IndexByte(path, '?'); i >= 0 {
				q, err := url.ParseQuery(path[i+1:])
				if err != nil {
					return err
				}
				path, query = path[:i], q
			}
			var body any
			if data != "" {
				raw := []byte(data)
				if data == "-" {
					var err error
					if raw, err = io.ReadAll(os.Stdin); err != nil {
						return err
					}
				}
				var v any
				if err := json.Unmarshal(raw, &v); err != nil {
					return fmt.Errorf("--data is not JSON: %w", err)
				}
				body = v
			}
			resp, err := a.client.Raw(cmd.Context(), method, path, query, body)
			if err != nil {
				return err
			}
			if len(resp) == 0 {
				return nil
			}
			var v any
			if json.Unmarshal(resp, &v) != nil {
				_, err = a.out.Write(resp)
				return err
			}
			return a.printJSON(v)
		},
	}
	cmd.Flags().StringVarP(&data, "data", "d", "", "JSON request body (- reads stdin)")
	return cmd
}
