# planectl

Go command line client for Plane's REST API v1 (Plane Community Edition). See README.md for what it does.

## Commands

- Set up a clone: `mise install && prek install`
- Run one check: `prek run <hook-id> --files <path>` (hook ids are in `.pre-commit-config.yaml`), or `mise exec -- go test ./internal/markup/`
- Run every check: `prek run --all-files`, then `prek run --stage pre-push --all-files`

There is no CI; the hooks are the only gate.

## Layout

- `internal/plane`: the HTTP client, one method per endpoint. `all` yields cursor pages lazily; 429 responses wait for `Retry-After`; redirects are errors.
- `internal/markup`: Markdown ↔ HTML. Plane's editor is TipTap, which reads task lists only as `ul[data-type=taskList] > li[data-type=taskItem][data-checked]` and stores mentions and images as `<…-component>` elements; keep both directions in those shapes.
- `internal/cli`: cobra commands. `cache` resolves names to ids once per run; `view` turns work items, users and comments into the shapes planectl prints; other objects print as the API returns them.

## Plane's API

- Endpoint paths end with `/`; without it Plane answers 301.
- Check an endpoint's behavior on a live instance before relying on it. Plane's published docs cover Commercial Edition too: `pql` and `filters` return 400 on Community Edition, and the comments endpoint ignores `order_by`.
- `TestLive` in `internal/cli` runs planectl against a real instance; the comment above it says how. Run it after changing what planectl sends.
