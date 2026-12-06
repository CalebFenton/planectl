# planectl

A command line client for a self-hosted [Plane](https://plane.so) workspace, built for people and coding agents. It speaks Plane's REST API v1, the API that Plane Community Edition serves, and mirrors the command layout of `linctl`.

- Work items are named `PROJECT-NUMBER`, such as `ENG-12`, or by the browse URL Plane's web app shows for them.
- Descriptions and comments are Markdown in and Markdown out. Plane stores HTML; planectl converts both ways. Task lists and tables come out in the shape Plane's editor reads. Mentions, images and embeds stay as their raw `<…-component>` HTML, so a description read, edited and written back keeps them. Other HTML in Markdown you write shows as text.
- Every command prints text for people by default and JSON with `--json` (`-j`); `api` prints Plane's response as is. A failed command exits with a code that says what kind of failure it was.
- Names work wherever an id would: project identifiers, state, label, cycle and module names, member emails, display names and `me`. When a name matches nothing, the error lists the names there are; when it matches more than one, the error lists their ids.

## Install

**macOS and Linux:**

```sh
curl -fsSL https://raw.githubusercontent.com/CalebFenton/planectl/master/install.sh | sh
```

It installs the latest release for your OS and CPU (amd64 or arm64) to `~/.local/bin/planectl`, after it checks the download against the release's SHA-256 checksums. If `~/.local/bin` is not on your `PATH`, it prints the line to add.

**Windows**, in PowerShell:

```powershell
irm https://raw.githubusercontent.com/CalebFenton/planectl/master/install.ps1 | iex
```

It installs to `%LOCALAPPDATA%\Programs\planectl` and adds that folder to your user `PATH`. It needs no administrator rights, and the window you ran it in finds `planectl` right away.

Both scripts take two environment variables: `PLANECTL_VERSION` picks a release, such as `v0.1.1`, and `PLANECTL_INSTALL_DIR` picks the folder. Run the same command again to upgrade.

**With Go** 1.26 or later:

```sh
go install github.com/CalebFenton/planectl@latest
```

You can also download an archive from [Releases](https://github.com/CalebFenton/planectl/releases) and put `planectl` on your `PATH` yourself.

### For coding agents

[skills/planectl/SKILL.md](skills/planectl/SKILL.md) is a short guide to planectl for agents. Every release archive includes it too. Put it in your agent's skills folder, for example:

```sh
mkdir -p ~/.claude/skills/planectl
curl -fsSL https://raw.githubusercontent.com/CalebFenton/planectl/master/skills/planectl/SKILL.md -o ~/.claude/skills/planectl/SKILL.md
```

## Log in

```sh
planectl auth login https://plane.example.com/acme
```

Paste the address of any page of the workspace: planectl keeps its origin and takes the workspace from the first part of the path. `--url` and `--workspace` give them apart. Before it asks for the API key, planectl prints where to create one: `<origin>/settings/profile/api-tokens/`.

planectl prompts for the key without echo, or reads it from stdin, or, when stdin is empty, takes `PLANE_API_KEY`. It never takes the key as an argument. It checks the key and the workspace, then saves all three with mode 600 to `planectl/config.json` in the OS config directory: `~/.config` on Linux, `~/Library/Application Support` on macOS, `%AppData%` on Windows. `PLANE_URL`, `PLANE_API_KEY` and `PLANE_WORKSPACE` override the saved values; `PLANECTL_CONFIG` moves the file. `--workspace` on any command picks another workspace.

## Commands

| Command | Does |
|---|---|
| `auth login [URL]`, `auth status`, `auth logout` | Save, check and delete the connection |
| `whoami`, `user list` | The token's user; the workspace's members |
| `project list`, `project get ENG` | Projects; one project with its states and labels |
| `project create NAME -i ENG ...`, `project update ENG ...` | Create a project; change only the fields given |
| `project archive ENG`, `project unarchive ENG`, `project delete ENG --yes` | Archive, restore or delete a project |
| `project member list -P ENG`, `project member add USER... -P ENG [--role ROLE]` | A project's members and their roles |
| `state list`, `state create NAME --group GROUP`, `state update STATE ...`, `state delete STATE` (`-P ENG`) | Workflow states and their groups |
| `label list`, `label create NAME`, `label delete NAME` (`-P ENG`) | Labels |
| `issue list` | Work items, newest first; filters below |
| `issue get ENG-12 [--comments]` | One work item, description as Markdown |
| `issue create -P ENG -t TITLE ...` | New work item |
| `issue update ENG-12 ...` | Change only the fields given |
| `issue batch-update ENG-3 ENG-4 ...` | The same change to several work items |
| `issue delete ENG-12 --yes` | Delete a work item |
| `issue search TEXT` | Title and number search across the workspace |
| `issue relate ENG-1 blocking ENG-2 ...`, `issue relations ENG-1` | Relations |
| `issue activity ENG-12` | Who changed what and when, oldest first |
| `issue link list ENG-12`, `issue link create ENG-12 URL [--title T]`, `issue link delete ENG-12 LINK` | URLs attached to a work item; a link goes by its id or its URL |
| `comment list ENG-12`, `comment create ENG-12 -b TEXT` | Comments; the list shows each one's id |
| `comment update ENG-12 COMMENT_ID -b TEXT`, `comment delete ENG-12 COMMENT_ID` | Change or delete a comment |
| `cycle list [--archived]`, `cycle issues NAME` (`-P ENG`) | Cycles and their work items |
| `cycle create NAME [--start DATE --end DATE]`, `cycle update NAME ...`, `cycle transfer FROM TO` (`-P ENG`) | Create and change cycles; move a cycle's unfinished work items to another |
| `module list [--archived]`, `module issues NAME` (`-P ENG`) | Modules and their work items |
| `module create NAME ...`, `module update NAME ...` (`-P ENG`) | Create and change modules: status, lead, members, dates |
| `cycle` or `module` `archive NAME`, `unarchive NAME`, `delete NAME` (`-P ENG`) | Archive, restore or delete a cycle or module; its work items stay |
| `api METHOD PATH [-d JSON]` | Any v1 endpoint, for what no command covers; `:workspace` in PATH becomes the slug |

Every `list` also answers to `ls`; `issue get` and `project get` to `view` and `show`; every `update` to `edit`; `issue activity` to `history`; and each noun to its plural, such as `issues`. `planectl <command> --help` lists every flag with examples.

### Setting up a project

```sh
planectl project create Engineering -i ENG --lead ada@example.com
planectl project member add bob carol -P ENG
planectl project member add dave -P ENG --role guest
planectl state create "In Review" -P ENG --group started
planectl cycle create "Sprint 1" -P ENG --start 2026-12-07 --end 2026-12-18
planectl module create Billing -P ENG --lead bob --member bob,carol --target 2027-01-31
```

- `project create` turns cycles and modules on, as Plane's web app does; Plane's API turns them off unless asked. `--cycles=false`, `--modules=false` and `--intake` change that, on create and on update. `--private` shows the project to its members only.
- `project member add` gives the role `member` unless `--role` says `admin` or `guest`. Plane refuses a role above the user's workspace role. A user who is already a member keeps their role.
- A cycle takes both dates or neither; one without dates is a draft. `cycle update` changes dates together too.
- `module update --member` replaces every member; Plane drops users who are not project members. `none` clears `--lead`, `--member`, `--start` and `--target`.

### Listing work items

`issue list` reads one project with `-P ENG`, else every active project, and merges them in the `--sort` order (`created`, `updated`, or `priority`). It hides completed and cancelled work items unless `--include-completed`, `--state` or `--state-group` asks for them.

```sh
planectl issue list --assignee me --updated-since 7d
planectl issue list -P ENG --state "In Progress" --label bug --priority high
planectl issue list --state-group started,unstarted --sort updated -j | jq -r '.[].identifier'
```

Plane Community Edition's list endpoint does not filter, so planectl reads pages of 100 and filters them itself. `--limit` (default 50, `0` for all) stops it once enough items match. `--updated-since` takes a date (`2026-12-01`), an RFC 3339 time or an age (`36h`, `7d`, `2w`); it sorts by update time unless `--sort` says otherwise, and then stops reading a project at its first older work item.

### Writing work items

```sh
planectl issue create -P ENG -t "Fix login" -a me --label bug -r high --state Todo
planectl issue create -P ENG -t "Spec" --description-file spec.md --parent ENG-3 --cycle "Sprint 4" --idempotency-key spec-ENG-3
planectl issue update ENG-12 --state-group completed --add-label shipped --remove-label triage
planectl issue update ENG-12 --add-assignee me --remove-cycle "Sprint 4" --cycle "Sprint 5"
planectl issue update ENG-12 --assignee none --target-date none --dry-run
git log -1 --format=%B | planectl comment create ENG-12 --body-file -
```

- `--assignee` replaces every assignee; `--add-assignee` and `--remove-assignee` keep the others. `none` clears assignees, `--parent`, `--start-date` and `--target-date`. Dates are `YYYY-MM-DD`.
- `--state-group GROUP` moves to the project's one state in that group; when the project has several, it fails and names them.
- `--idempotency-key KEY` on `issue create` makes a retry safe: a second create with the same key in the same project returns the first work item. Plane stores the key as the work item's `external_id`, with `external_source` `planectl`.
- `--remove-cycle` and `--remove-module` succeed when the work item is already out, so a retry succeeds too.
- `--dry-run` on `create`, `update` and `batch-update` resolves every name, checks every value, prints the request as JSON and writes nothing.
- `update` and `batch-update` read every work item and resolve every name before they write, so a bad id or name changes nothing.

### JSON

`issue get` and the write commands print a work item as:

```json
{
  "id": "f3dedd69-…",
  "identifier": "ENG-12",
  "url": "https://plane.example.com/acme/browse/ENG-12/",
  "title": "Fix login",
  "state": { "id": "…", "name": "In Progress", "group": "started" },
  "priority": "high",
  "assignees": [{ "id": "…", "email": "…", "display_name": "…", "name": "…" }],
  "labels": ["bug"],
  "project": { "id": "…", "identifier": "ENG", "name": "Engineering" },
  "parent": "ENG-3",
  "start_date": "2026-12-05",
  "target_date": "2026-12-20",
  "created_at": "…",
  "updated_at": "…",
  "description": "Markdown"
}
```

Lists (`issue list`, `issue batch-update`, `cycle issues`, `module issues`) print the same without `description`. Empty lists print `[]`. `issue get --comments` adds `comments`, oldest first, each with an `author` shaped like an assignee.

`--dry-run` prints the request instead:

```json
{
  "dry_run": true,
  "action": "update",
  "project": "ENG",
  "identifier": "ENG-12",
  "fields": { "state": "…", "assignees": ["…"] },
  "cycle": { "remove": "…", "add": "…" }
}
```

### Errors and exit codes

| Exit | `code` | Means |
|---|---|---|
| 0 | | Done |
| 1 | `error` | A runtime or API error |
| 2 | `usage` | A wrong command, flag or argument, such as an unknown flag, a bad date or a name that matches several |
| 3 | `not_found` | No such work item or name, or HTTP 404 |
| 4 | `auth` | Not configured, or HTTP 401 or 403: Plane refused the key or the action |
| 130 | `interrupted` | Ctrl-C |

With `--json`, a failed command prints nothing on stdout and this on stderr:

```json
{ "error": { "code": "not_found", "message": "no work item ENG-99 in workspace acme", "exit_code": 3 } }
```

## Limits of Plane Community Edition

These come from the API, not from planectl:

- No server-side filtering or query language; `issue list` filters on the client.
- A relation cannot be removed through v1; use the web app.
- A project member's role cannot be changed, a member cannot be removed, and a removed member cannot be added back through v1: those need the membership's id, and the member list gives user ids ([makeplane/plane#9955](https://github.com/makeplane/plane/issues/9955)). Use the web app.
- Plane archives only a cycle that has ended and a module that is completed or cancelled. It refuses to change a cycle that has ended, and anything archived.
- A work item read does not say which cycle or modules hold it; `cycle issues` and `module issues` answer that from the other side.
- Community Edition's v1 API has no pages endpoints; the v2 API and OAuth apps are Commercial Edition features. Intake works on Community Edition once a project turns it on (`project update ENG --intake`); planectl has no intake commands, and `planectl api` reaches `projects/ID/intake-issues/`.

One limit is planectl's: Markdown tables have no line breaks inside a cell, so a table whose cells hold more than one paragraph or line comes out as plain paragraphs.

## Development

See [AGENTS.md](AGENTS.md) for setup and checks. To release, push a tag such as `v0.2.0` on `master`: the release workflow builds the archives with GoReleaser, publishes them, then installs the release with both scripts on Linux, macOS and Windows.

## License

MIT: see [LICENSE](LICENSE). Each release archive also holds `THIRD_PARTY_LICENSES`, the licenses of Go and of the modules compiled into planectl.
