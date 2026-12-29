# Configure Crit Team plugins

[Catalog](CATALOG.md) · [Create a plugin](AUTHORING.md) · [Install Crit Team](../README.md#install-from-source) · [Requests and responses](../docs/team-plugins.md)

Run `crit-team demo` to try the defaults. Inbox, reactions, chapters, revision comparisons, review history, and agent waiting are enabled. Run `crit-team plugins profile minimal` to turn plugins off temporarily and `crit-team plugins profile configured` to restore your choices. Restart Inbox and open a new round after switching.

The [catalog](CATALOG.md) has commands for all 25 plugins, including priorities, estimates, analytics, follow-ups, preloading, and keyboard navigation. See the dedicated guides for [sending reviews](review-delivery/README.md), [AI suggestions](ai-review/README.md), [automated guides](auto-review/README.md), [editing drafts](review-editor/README.md), and [screenshot pairs](visual-diff/README.md).

## Sources

| Plugin | What it does | Setup |
| --- | --- | --- |
| [inbox](inbox/) | Shows the queue and decision history | `crit-team plugins enable inbox` |
| [reactions](reactions/) | Adds message reactions and agent requests on code | `crit-team plugins enable reactions` |
| [sound](sound/plugin.py) | Plays alerts for review updates and decisions | `crit-team plugins enable sound` |
| [documents](documents/plugin.py) | Lists documents from one folder | `crit-team plugins enable documents "$HOME/Review"` |
| [file-guide](file-guide/plugin.py) | Builds one chapter per file in a new guide | `crit-team plugins enable file-guide` |
| [finish-board](finish-board/plugin.py) | Records events and summarizes decisions in Markdown | `crit-team plugins enable finish-board` |
| [github](github/plugin.py) | Lists assigned PRs and code comments | [Set up GitHub](#github) |
| [forgejo](forgejo/plugin.py) | Lists assigned or watched PRs and discussions | [Set up Forgejo](forgejo/README.md) |
| [gitlab](gitlab/plugin.py) | Lists assigned MRs, discussions, and available stacks | [Set up GitLab](#gitlab) |

The bundled catalog works from any directory on macOS and Linux with Python 3.9+. Run `crit-team plugins list` to read manifests without executing plugins.

Run `crit-team plugins list` for access declarations and `crit-team privacy` for the active profile. Review the code before enabling a plugin. Commands run with your permissions unless you [require isolation](ISOLATION.md). [AI access](../PRIVACY.md) requires an explicit grant for each clone. Sources receive the card ID and revision, generators see the diff, and event handlers receive card details and the decision. The catalog copies your selected version into the configuration directory and records it in `team.json`. Run `enable` again to pick up source edits. Keep the configured Python interpreter installed.

Restart Inbox after configuration changes. Use `crit-team team list` to check cards and source errors. Disabling a plugin, for example with `crit-team plugins disable documents`, leaves its files and history on disk. You can combine multiple distinct sources, one generator, one notifier, and one sound plugin. If a manually configured plugin occupies a slot, change the selection in `team.json`.

<a id="controls"></a>
## Inbox, reactions, and sound

These controls require 0.25.1-team.10 or later. Once you've upgraded, change settings and plugin code without rebuilding. In `crit-team plugins status`, `bundled` means the version shipped with the app, `installed` means a pinned copy, and `off` means disabled. During an [application update](../README.md#update), official copies can advance to new revisions. Local copies keep their pins.

```sh
crit-team plugins enable inbox --port 47642 --refresh 15
crit-team plugins enable reactions --labels '{"👍":"Helpful","❓":"More detail, please"}'
crit-team plugins enable sound 35 ready
crit-team plugins status
```

- **Inbox** accepts ports 1–65535 and refresh intervals of 2–600 seconds. Start it with `crit-team inbox`. Running `crit-team plugins disable inbox` hides the review link and prevents new starts. Stop any running instance with Ctrl+C. Your sources and history remain available. You can still run `crit-team team list`.
- **Reactions** include a smiley menu for [agent requests](../README.md#ask-an-agent-about-a-line) from .11 onward. Set up to 24 labels for comments and replies with `--labels`. The seven code requests live separately in [reactions.js](reactions/reactions.js). Restore the defaults with `crit-team plugins enable reactions --labels default`. Disabling reactions hides the picker and prevents changes while preserving existing reactions. Reload the page after changing settings.
- **Sound** takes a volume from 1 to 100 and an event type. Use `ready` for local rounds, new assignments, and updated revisions, `finished` for Finish, or `all` for both. The default is `30 ready`. Use `crit-team plugins disable sound` to mute audio without changing visual notifications or the decision log.

Local rounds can play sounds without Inbox. Inbox detects remote changes on refresh. The initial poll is silent. Restart Inbox after adjusting the settings.

Audio plays on the computer running Crit Team. Use `afplay` on macOS or `pw-play`, `paplay`, or `aplay` on Linux. Check availability with `crit-team doctor`. Older profiles with `browser_notifications` keep the browser sound until you explicitly configure audio.

To update the UI from a trusted checkout, run `crit-team plugins check --local` at its root, then `crit-team plugins enable --local inbox` or `crit-team plugins enable --local reactions`. Inspect the JavaScript first. These packages run on pages with review data. The check validates the files and label format, not runtime behavior. To restore a bundled version, repeat `enable` without `--local`.

<a id="local"></a>
## Customize without rebuilding

Repeat `enable` with new arguments to change settings. To customize a plugin privately, create it in a separate directory. This example starts from the documents source.

```sh
mkdir -p "$HOME/crit-extensions" "$HOME/Review"
cd "$HOME/crit-extensions"
crit-team plugins new my-docs --kind source
crit-team plugins check --local
crit-team plugins enable --local my-docs "$HOME/Review"
crit-team plugins status
```

Edit `plugins/my-docs/plugin.py`, for example by changing the card’s `kind`. Repeat `check --local` and `enable --local` with the same arguments, then restart Inbox. Until then, the installed copy stays active. You can keep your plugin outside the application repository without publishing it.

Without `--local`, `enable` uses the bundled version. To update from a trusted checkout, run `crit-team plugins enable --local documents "$HOME/Review"` at its root. Review the code even if the syntax check passes.

## Documents and decisions

Create the directory with `mkdir -p "$HOME/Review"` before enabling documents. Each refresh reads regular UTF-8 files up to 8 MiB with a `.md`, `.markdown`, or `.txt` extension. The source skips hidden files, symlinks, and subdirectories. Refresh Inbox after editing a file and before opening it.

After the first Finish event, look for `~/.config/crit-team/catalog/finish-board/data/decisions.md`. Nearby JSON files contain titles, revisions, and decisions. Keep those files private. An absolute `XDG_CONFIG_HOME` replaces `~/.config`. Event delivery can fail, so automation should check the receipt with `crit-team team result`.

## Watch a single PR or MR

Both sources list assignments by default. To watch a particular open request, including your own, append `--watch` and its number within the project.

```sh
crit-team plugins enable github demo/library "$HOME/code/library" --watch 42
crit-team plugins enable gitlab gitlab.example.org 42 "$HOME/code/library" --watch 17
```

Watching a request requires Crit Team 0.25.1-team.7 or later and a compatible plugin. Check `crit-team plugins list` or `crit-team plugins list --local`. Update the source first if its entry lacks `--watch`.

Watching one request replaces the assignment list for that source. On GitLab, the first number is the project ID and the second is the MR number. Watch mode opens a single MR without its stack. Drafts and closed requests are excluded. The source rechecks the project, number, status, and SHA on open. Repeat the command without `--watch` to restore assignments. Restart Inbox after switching modes.

If your CLI needs a proxy, add `"HTTPS_PROXY"` and `"NO_PROXY"` to the plugin’s existing `environment` array in `team.json`. Keep `"XDG_CONFIG_HOME"`. Export the variables before starting Inbox. Pass only what the trusted plugin needs. Keep tokens and passwords out of the file.

## GitHub

You need Git, an authenticated GitHub CLI, and a local clone whose `origin` matches the SSH or HTTPS URL under **Code**. Replace `demo/library` and the path with your own.

```sh
gh auth status --hostname github.com
crit-team plugins enable github demo/library "$HOME/code/library"
```

The GitHub.com source lists open PRs with a personal review request. It skips drafts, your own PRs, and team-only requests. When you open a card, it checks the assignment and SHA again and loads code comments and replies. The data omits thread resolution status. Outdated comments keep a link to the original.

The source makes read-only API calls. Fetch the target branch and commits locally, for example `git fetch origin main refs/pull/42/head` for PR 42 targeting main. For `check_gh`, verify access with `gh auth status`. Both sources use your local sign-in. Connect only projects you can access.

## GitLab

You need Git, an authenticated `glab` client for the selected server, and a local clone. Use a hostname without protocol or port, the numeric project ID, and the clone path. The `origin` must match GitLab’s SSH or HTTPS clone URL.

```sh
glab auth status --hostname gitlab.example.org
crit-team plugins enable gitlab gitlab.example.org 42 "$HOME/code/library"
```

The plugin receives `XDG_CONFIG_HOME` and uses the local `glab` sign-in for read-only requests. It lists open MRs assigned to you for review, excluding drafts and your own MRs. A full stack requires a unique chain of assigned MRs in the same project, matching adjacent SHAs, and a path to the default branch. You can still open a single MR if the stack is unavailable.

Fetch the Git objects yourself before opening a review. For MR 17, run `git fetch origin refs/merge-requests/17/head` and fetch its target branch. See [revision comparison](../docs/team-guide.md#compare-revisions) for follow-ups. For `check_glab`, check PATH, authentication, and project access. Large projects are subject to the Inbox timeout and a limit of 20 pages per list request.

<a id="ui"></a>
## Use the Crit UI

Crit renders cards, chapters, comparisons, and discussions using the current theme. Sources and generators return JSON data only. The browser loads UI code from the trusted inbox, reactions, review-shortcuts, review-analytics, review-editor, and review-delivery packages. Time estimates and analytics use the same timer. All share Crit components and styles.

| To display | What to return |
| --- | --- |
| Inbox card | Include `id`, `title`, `project`, `kind`, and `head` in `reviews.list`. Return the same `project` in `reviews.open` to keep cards and decisions together. If both omit it, Inbox uses the source name. Set `own: true` in both operations for your own work. |
| Discussion | Include `discussions` with the path, line, and messages in `reviews.open`. |
| Overview and chapters | Fill `prologue` and `chapters` in `story.build`. Crit adds navigation and progress. |
| Comparison | Fill `comparison.before` and `comparison.after` in the relevant chapter. Add `screenshots` for an image pair. |

For example, in a generator based on file-guide, add this comparison before returning the result if the first chapter describes a search change.

```python
chapters[0]["comparison"] = {
    "before": "Returning to the catalog cleared the filters.",
    "after": "The catalog keeps the selected filters.",
}
```

[Check the result and add a new component to Crit](../docs/team-plugins.md#rendering).

<a id="contribute"></a>
## Contribute a plugin

The [authoring guide](AUTHORING.md) walks through creating a generator, testing it locally, and proposing it for the catalog. See [protocol v1](../docs/team-plugins.md) for operation details.

| `kind` | Keys in `OPERATIONS` |
| --- | --- |
| `source` | `reviews.list` and `reviews.open` |
| `story_generator` | `story.build` |
| `notifier` | `events.notify` |
| `sound` | `events.notify` with a `kind` field |

For an executable in another language, set the absolute path and operations manually in the [configuration](../docs/team-plugins.md).
