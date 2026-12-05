# planectl

A command line client for a self-hosted [Plane](https://plane.so) workspace, built for people and coding agents. It speaks Plane's REST API v1, the API that Plane Community Edition serves, and mirrors the command layout of `linctl`.

- Work items are named `PROJECT-NUMBER`, such as `ENG-12`.
- Descriptions and comments are Markdown in and Markdown out. Plane stores HTML; planectl converts both ways. Task lists and tables come out in the shape Plane's editor reads. Mentions, images and embeds stay as their raw `<…-component>` HTML, so a description read, edited and written back keeps them. Other HTML in Markdown you write shows as text.
- Every command prints text for people by default and JSON with `--json` (`-j`); `api` prints Plane's response as is.
- Names work wherever an id would: project identifiers, state, label, cycle and module names, member emails, display names and `me`. When a name matches more than one, the error lists their ids.

## Install

```sh
mise install        # Go and the linters, versions from .mise.toml
go install .        # puts planectl in $(go env GOPATH)/bin
```

## Log in

Create a token in Plane under Profile settings → Personal access tokens, then:

```sh
planectl auth login --url https://plane.example.com --workspace acme
```

planectl prompts for the token without echo, or reads it from stdin. It never takes the token as an argument. It checks the token and the workspace, then saves all three with mode 600 to `planectl/config.json` in the OS config directory (`~/.config` on Linux). `PLANE_URL`, `PLANE_API_KEY` and `PLANE_WORKSPACE` override the saved values; `PLANECTL_CONFIG` moves the file. `--workspace` on any command picks another workspace.

## Commands

| Command | Does |
|---|---|
| `auth login`, `auth status`, `auth logout` | Save, check and delete the connection |
| `whoami`, `user list` | The token's user; the workspace's members |
| `project list`, `project get ENG` | Projects; one project with its states |
| `state list -P ENG` | Workflow states and their groups |
| `label list`, `label create NAME`, `label delete NAME` (`-P ENG`) | Labels |
| `issue list` | Work items, newest first; filters below |
| `issue get ENG-12 [--comments]` | One work item, description as Markdown |
| `issue create -P ENG -t TITLE ...` | New work item |
| `issue update ENG-12 ...` | Change only the fields given |
| `issue search TEXT` | Title and number search across the workspace |
| `issue relate ENG-1 blocking ENG-2 ...`, `issue relations ENG-1` | Relations |
| `comment list ENG-12`, `comment create ENG-12 -b TEXT` | Comments |
| `cycle list`, `cycle issues NAME` (`-P ENG`) | Cycles and their work items |
| `module list`, `module issues NAME` (`-P ENG`) | Modules and their work items |
| `api METHOD PATH [-d JSON]` | Any v1 endpoint, for what no command covers; `:workspace` in PATH becomes the slug |

`planectl <command> --help` lists every flag with examples.

### Listing work items

`issue list` reads one project with `-P ENG`, else every active project, and merges them in the `--sort` order (`created`, `updated`, or `priority`). It hides completed and cancelled work items unless `--include-completed`, `--state` or `--state-group` asks for them.

```sh
planectl issue list --assignee me
planectl issue list -P ENG --state "In Progress" --label bug --priority high
planectl issue list --state-group started,unstarted --sort updated -j | jq -r '.[].identifier'
```

Plane Community Edition's list endpoint does not filter, so planectl reads pages of 100 and filters them itself. `--limit` (default 50, `0` for all) stops it once enough items match.

### Writing work items

```sh
planectl issue create -P ENG -t "Fix login" -a me --label bug -r high --state Todo
planectl issue create -P ENG -t "Spec" --description-file spec.md --parent ENG-3 --cycle "Sprint 4"
planectl issue update ENG-12 --state Done --add-label shipped --remove-label triage
planectl issue update ENG-12 --assignee none --target-date none --remove-cycle "Sprint 4"
git log -1 --format=%B | planectl comment create ENG-12 --body-file -
```

### JSON

`issue get`, `issue list` and the write commands print a work item as:

```json
{
  "id": "f3dedd69-…",
  "identifier": "ENG-12",
  "url": "https://plane.example.com/acme/browse/ENG-12/",
  "title": "Fix login",
  "description": "Markdown",
  "state": { "name": "In Progress", "group": "started" },
  "priority": "high",
  "assignees": [{ "id": "…", "email": "…", "display_name": "…" }],
  "labels": ["bug"],
  "project": { "id": "…", "identifier": "ENG", "name": "Engineering" },
  "parent": "ENG-3",
  "start_date": "2026-12-05",
  "target_date": "2026-12-20",
  "created_at": "…",
  "updated_at": "…"
}
```

Empty lists print `[]`. `issue get --comments` adds `comments`, oldest first.

## Limits of Plane Community Edition

These come from the API, not from planectl:

- No server-side filtering or query language; `issue list` filters on the client.
- A relation cannot be removed through v1; use the web app.
- A work item read does not say which cycle or modules hold it; `cycle issues` and `module issues` answer that from the other side.
- Pages, intake, the v2 API and OAuth apps are Commercial Edition features.

One limit is planectl's: Markdown tables have no line breaks inside a cell, so a table whose cells hold more than one paragraph or line comes out as plain paragraphs.

## Development

See [AGENTS.md](AGENTS.md).
