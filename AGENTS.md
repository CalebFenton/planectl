# planectl

Go command line client for Plane's REST API v1 (Plane Community Edition). See README.md for what it does.

## Commands

- Set up a clone: `mise install && prek install`
- Run one check: `prek run <hook-id> --files <path>` (hook ids are in `.pre-commit-config.yaml`), or `mise exec -- go test ./internal/markup/`
- Run every check: `prek run --all-files`

## Layout

- `internal/plane`: the HTTP client. One method per endpoint; `List` follows cursor pages; 429 responses are retried after `Retry-After`.
- `internal/markup`: Markdown ↔ HTML. Plane's editor is TipTap, which reads task lists only as `ul[data-type=taskList] > li[data-type=taskItem][data-checked]`; keep both directions in that shape.
- `internal/cli`: cobra commands. `cache` resolves names to ids once per run; `view` turns API objects into the JSON planectl prints.

## Rules

- Endpoint paths end with `/`; without it Plane answers 301, which drops a request body.
- Read the endpoint's behavior from a live instance before relying on it: the published API docs describe Commercial Edition too, and several documented filters (`pql`, `filters`) return 400 on Community Edition.
- Tests never reach the network: use `httptest` for the client.
