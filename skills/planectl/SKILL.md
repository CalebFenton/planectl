---
name: planectl
description: >-
  Read and change Plane work items, comments, links, projects, states,
  labels, cycles and modules with planectl, a CLI for Plane Community
  Edition's REST API v1. Use when asked to "get ENG-12", "list my issues",
  "move this to Done", "comment on ENG-12", "link the PR", or "create a Plane
  work item". Not for deciding what to implement.
---

# planectl

Change a work item's state, assignees, labels, cycle or module only when the
user asks. Run `planectl --help` or `planectl <command> --help` for every flag.

## Read JSON, check the exit code

Pass `--json` (`-j`) and read stdout. A failed command prints nothing on
stdout and `{"error": {"code", "message", "exit_code"}}` on stderr.

| Exit | Code | Means |
|---|---|---|
| 0 | | done |
| 1 | `error` | runtime or API error; a retry may work |
| 2 | `usage` | wrong command, flag or argument; fix it, do not retry it as is |
| 3 | `not_found` | no such work item, or no such name; the message lists the names there are |
| 4 | `auth` | not configured, or Plane refused the key or the action (HTTP 401/403); a retry will not help |
| 130 | `interrupted` | Ctrl-C |

Not configured: `printf %s "$KEY" | planectl auth login https://HOST/WORKSPACE`,
or set `PLANE_URL`, `PLANE_API_KEY` and `PLANE_WORKSPACE`.

## Names

- A work item is `ENG-12` or its browse URL (`https://HOST/WS/browse/ENG-12/`).
- Projects, states, labels, cycles and modules go by name or id; users by
  email, display name, id or `me`.
- `planectl project get ENG -j` gives the project's states and labels in one
  call; read it before guessing a state's name.

## Read

```bash
planectl issue list --assignee me --updated-since 7d -j   # also -P ENG, --state, --label, -c
planectl issue get ENG-12 --comments -j
planectl issue search "login" -j
planectl cycle issues "Sprint 4" -P ENG -j
planectl issue link list ENG-12 -j
```

List output leaves out descriptions; `issue get` has them. `issue list` reads
every active project unless `-P` names one, so give `-P` or `--updated-since`
on a large workspace.

## Write

```bash
planectl issue create -P ENG -t "Fix login" -d "Markdown" --label bug -r high \
  --idempotency-key fix-login-ENG -j
planectl issue update ENG-12 --state-group completed --add-assignee me -j
planectl issue update ENG-12 --remove-label triage --add-label ready -j
planectl issue batch-update ENG-3 ENG-4 --cycle "Sprint 5" -j
planectl comment create ENG-12 --body-file notes.md -j
planectl issue link create ENG-12 "$PR_URL" --title "PR #42" -j
```

- `--add-assignee` and `--remove-assignee` keep the other assignees;
  `--assignee` replaces them all, and `--assignee none` clears them.
- `--state-group completed` picks the project's one state in that group; with
  several, it fails and names them, so pass `--state`.
- `--idempotency-key KEY` makes a retried create return the first work item.
  Use a key unique to the task.
- `--dry-run` on create, update and batch-update prints the request as JSON
  and writes nothing.
- `--remove-cycle` and `--remove-module` succeed when the item is already out.
- `none` clears `--parent`, `--start-date` and `--target-date`; dates are
  `YYYY-MM-DD`. `-d ""` clears the description.
- `comment update ENG-12 COMMENT_ID -b TEXT` edits a comment; `comment list`
  shows the ids. `issue delete ENG-12 --yes` deletes for good.

## Markdown

Descriptions and comments are Markdown in and out. Mentions and images come
out as raw `<mention-component …>` and `<image-component …>` tags: when you
edit a description, keep them as they are. Other HTML you write shows as text.

## Limits of Plane Community Edition

- A work item read does not say which cycle or modules hold it; ask
  `cycle issues` or `module issues`.
- A relation cannot be removed through the API; use the web app.
- For anything else, `planectl api METHOD PATH [-d JSON]` calls the v1 API;
  `:workspace` in PATH becomes the slug, and paths end with `/`.
