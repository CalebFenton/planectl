# planectl

Go command line client for Plane's REST API v1 (Plane Community Edition). See README.md for what it does.

## Commands

- Set up a clone: `mise install && prek install`
- Run one check: `prek run <hook-id> --files <path>` (hook ids are in `.pre-commit-config.yaml`), or `mise exec -- go test ./internal/markup/`
- Run every check: `prek run --all-files`, then `prek run --stage pre-push --all-files`
- Build the release archives locally: `mise exec -- goreleaser release --snapshot --clean`

CI (`.github/workflows/ci.yml`) runs both hook stages again and the tests on macOS and Windows. A `v*` tag publishes a release and test-installs it with `install.sh` and `install.ps1` (`release.yml`).

This repository is public. The `private-text` hook (`scripts/check-private`) needs `~/.config/private-patterns`, which may be empty; never commit the owner's hostnames, addresses, names or paths. Examples use `plane.example.com` and the workspace `acme`.

## Layout

- `internal/plane`: the HTTP client, one method per endpoint. Build paths with `workspacePath` or `projectPath`, which escape each segment. `all` yields cursor pages lazily; 429 responses wait for `Retry-After`; redirects are errors; `HTTPStatus` reads an error's status.
- `internal/markup`: Markdown ↔ HTML. Plane's editor is TipTap, which reads task lists only as `ul[data-type=taskList] > li[data-type=taskItem][data-checked]` and stores mentions and images as `<…-component>` elements; keep both directions in those shapes.
- `internal/cli`: cobra commands. `cache` resolves names to ids once per run, and its misses list the names there are; `view` turns work items, users, comments and activities into the shapes planectl prints; other objects print as the API returns them.
- Exit codes and the `--json` error shape live in `root.go`. Return `usagef` for a bad argument and `notFoundf` for a name that matches nothing; Plane's own errors map by HTTP status. Cobra's own errors (unknown flag, wrong argument count) come before any `RunE` starts and exit 2.
- `issueGroup` in `cycle.go` is the one table of what differs between cycles and modules; `issues`, `delete`, `archive` and `unarchive` of both, and the `--cycle`/`--module` flags, all go through it.

## Plane's API

- Endpoint paths end with `/`; without it Plane answers 301.
- Check an endpoint's behavior on a live instance before relying on it. Plane's published docs cover Commercial Edition too: `pql` and `filters` return 400 on Community Edition, and the comments endpoint ignores `order_by`.
- `TestLive` in `internal/cli` runs planectl against a real instance; the comment above it says how. Run it after changing what planectl sends.
