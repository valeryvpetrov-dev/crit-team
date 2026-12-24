# Crit Team plugins

Crit Team separates review operations from the adapters that provide data and run tools. Inbox and the command line use the same local review state. A source can offer a document or a pinned Git range. A generator can produce a Story for the current range. A notification plugin can handle ready and Finish events.

For ready-to-use sources, a guide generator, a local Finish board and a contributor walkthrough, see the [plugin catalog](../plugins/README.md).

Use `crit-team plugins new my-guide` to create a template. Run `crit-team plugins check --local` from its parent project and review the implementation before enabling it. For one-off work with an agent, use the [guide export and import workflow](team-guide.md).

Keep source IDs stable across revisions and unique per project. Team uses the most recent single-layer Finish for a matching plugin and card ID among the latest 20 results. It checks the clone identity before opening a local delta. Supplying an explicit previous range takes precedence. The host sets the state, verdict, generation and round of local reviews.

<a id="rendering"></a>
## Rendering plugin output

The host renders every catalog and local plugin using the current Crit palette. Sources supply cards and discussions, Story generators supply the overview and chapters, and notifiers receive events without adding browser controls. Use the existing [fields and comparison example](../plugins/README.md#ui). Card labels and discussion messages are plain text. Review documents and Story Markdown go through their usual renderers. Source, Story and event plugins cannot register browser assets. Two trusted UI packages, `inbox` and `reactions`, use the shared Crit controls. They ship enabled for compatibility. The catalog pins an explicit installation by its content digest in `ui_plugins`. The value `off` disables the package. Only the files listed in `plugins/ui.go` are read. Check the code before installing local UI packages, since their scripts have access to review data.

To preview a local change, run `crit-team plugins check --local`, then repeat `enable --local` with the same arguments. Restart Inbox for sources or open a fresh range for a generator. Check the result in light and dark mode and at phone width. Changing a plugin does not require a Crit build.

If a feature needs a new control, add it to the host once. Reuse the controls in `web/style.css`, the shared factories in `web/crit-team-ui.js` and the comment form in `web/crit-comment-form.js`. Put shared layout in `web/crit-team.css` and queue layout in `plugins/inbox/inbox.css`. Use the existing `--crit-*` theme variables. Keep class names and actions in the host and pass labels as text. Host changes require a rebuild.

Run `bash scripts/check-css-vars.sh` and `make test-team` after changing the host. The browser test creates a local source and compares its card with a catalog card. It also checks that a label containing markup stays plain text.

## Configure a plugin

Edit `team.json` in the Crit Team user configuration directory. On macOS and Linux this is `$XDG_CONFIG_HOME/crit-team/team.json`, with `~/.config` as the default configuration root. On Windows without XDG, use `%USERPROFILE%\.crit-team\team.json`. Restart Inbox after changing its settings.

The example below logs ready and Finish events. Replace both paths in `args` and set `program` to an absolute path to Python 3.

```json
{
  "inbox_port": 47642,
  "refresh_seconds": 30,
  "browser_notifications": true,
  "notifier": "local-log",
  "plugins": {
    "local-log": {
      "program": "/usr/bin/python3",
      "args": ["/path/to/crit/examples/team-plugin/notify.py", "/path/to/events.jsonl"],
      "operations": ["events.notify"],
      "timeout_seconds": 5
    }
  }
}
```

Set `sources` to an array of plugin names to add their cards to Inbox. Set `story_generator` to one plugin name to use its guide. Set `priorities` to a map keyed by a local session ID or by `plugin:card-id`, with values from 0 to 3. Set `reactions` to a map from emoji to labels. The empty map hides new reaction choices and still lets a reviewer clear a saved reaction.

The independent `sound` slot runs alongside `notifier`. Local rounds send ready and Finish events even without Inbox. Inbox also sends one `reviews.updated` event when polling finds new assignments or revisions after the initial listing. Use `crit-team plugins new my-tone --kind sound` to create a handler. The catalog accepts an optional volume and event filter. See [settings and compatibility](../plugins/README.md#controls).

## Protocol v1

The host starts one process per request. It sends a UTF-8 JSON object to stdin and expects one JSON object on stdout. Logs belong on stderr. The process must echo the request ID and version. Crit Team enforces request and response size limits of 8 MiB and a configurable timeout. The default timeout is 15 seconds and the maximum is 120 seconds. Notification and guide calls have tighter limits imposed by their callers.

```json
{"version":1,"id":"example","operation":"reviews.list","data":{}}
```

```json
{
  "version": 1,
  "id": "example",
  "data": [
    {
      "id": "change-1",
      "title": "Show Sunday hours",
      "kind": "Assignment",
      "head": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
      "started_at": "2026-01-01T10:00:00Z",
      "has_stack": false,
      "has_delta": false
    }
  ]
}
```

| Operation | Input | Successful `data` |
| --- | --- | --- |
| `reviews.list` | Empty object | Review cards with `id`, `title`, `head` and optional `project`, `kind`, `started_at`, `has_stack`, `has_delta` |
| `reviews.open` | Card `id`, selected `head` and optional `scope` (layer, stack or delta, added in Team .4) | `repository`, `base`, `head`, optional `full_base` or `previous` and `previous_base`. Document sources return `document` and its SHA-256 `head`. Both shapes accept `title` and `project`. A Git source can supply `discussions` with `path`, `line`, `resolved`, `url` and `messages` containing `author` and `body`. |
| `story.build` | Title, base, head, scope fingerprint, hunk references and prepared diff text | [Story JSON](frontend-js.md) with a prologue, chapters and hunk references. Chapters may add `comparison` with `before` and `after`, and `screenshots` with two PNG or JPEG data URLs and an optional percentage rectangle `focus`. |
| `events.notify` for `notifier` | `kind`, `card` and optional `verdict` | Empty object |
| `events.notify` for `sound` | Only `kind`, one of `review.ready`, `reviews.updated` or `review.finished` | Empty object |

To place a card in **My changes**, send `"own": true` in both `reviews.list` and `reviews.open`. This optional flag only changes the Inbox column. Local reviews default to **My changes**, plugin sources to **Others’ changes**. Keep checking access and revision on open.

Set `include_scope` to true on a source command to receive the requested scope. The default keeps the original two-field request. A stack request must return `full_base` or the host will decline to open it. Use full Git commit IDs. A document source can offer UTF-8 Markdown or text. The runner reads a private snapshot and checks the chosen revision before opening it. `review.ready` marks an available session. `review.finished` follows a saved Finish and includes `approved`, `changes_requested` or `discussed` in `verdict`. Use the session ID, generation and round together to identify that decision.

For an error, return `{"version":1,"id":"example","error":{"code":"revision_changed","message":"Refresh the list."}}`. Inbox displays the error code. It displays the original diff if a guide cannot be generated. Notification delivery is best effort. Use `crit-team team result` when you need the saved decision.

Plugins run with your user permissions. Install plugins you trust and pass credentials through the project's existing connector or explicitly selected environment variables. User configuration chooses the executable, arguments and additional environment variable names. Review contents cannot configure a plugin.

Crit Team keeps a private snapshot of each range or document opened from a source. Saved Finish results can include comments and replies. The agent can use them to resume a round or carry discussions to a later delta. Run `crit-team team cleanup --days 30` to preview expired files. Add `--force` to remove them. Reviews with a live daemon are kept.

Keep project-specific adapters and any state, credentials or fixtures containing real review data outside the repository you distribute.
