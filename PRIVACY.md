# What leaves your computer?

You can review a local branch, build chapters, comment and finish without an AI account. A fresh Crit Team installation has no repository grants, external review sources or AI providers. Enabling a review provider alone does not grant access to code.

## Browser demo

GitHub Pages serves the [demo](https://valeryvpetrov-dev.github.io/crit-team/) and its static assets. Your browser requests pages and scripts from GitHub, including the selected example in the URL. The demo keeps comments, decisions and preferences in session storage. **Reset** clears the demo data in that tab. Use sample text only. The demo does not connect to your local Crit instance, code hosts or AI providers.

## Check this repository

Run these commands in the clone you review. For Inbox, use the clone configured in the source plugin.

```sh
crit-team privacy
crit-team plugins list
crit-team plugins status
```

The report shows the effective grant, active handlers, declared access and any required isolation. It shows plugin origin (bundled, local or unknown), recognized provider filenames and forge hosts. A program can choose its own network destination. The report cannot infer that destination or verify a declaration. Treat the report as private.

| Action | Data and destination |
| --- | --- |
| Review local commits or files | The browser talks to a local process. Git reads your clone. Chapters, comments and decisions stay in local state by default. A partial clone may fetch missing objects. |
| Connect an Inbox source | The source queries its configured host for assignments, revisions and discussions, including during refresh. GitHub and GitLab use their CLIs. Forgejo uses the configured instance and environment token. |
| Enable the preloader | Inbox may open snapshots, fetch discussions and prepare local chapters before you open a card. It needs a separate background grant to run AI. |
| Run AI analysis | The selected program receives the visible diff, review title, revisions and commit context. It may send them to a remote model. A guide export can also trigger analysis. |
| Click **Ask agent** | The global `agent_cmd` receives the selected thread, revision IDs and any file and line references. It runs in the local repository with your permissions and can contact a provider. The request starts on your click and can finish after you close the tab. A saved answer makes the thread private to review delivery. Local review files and Finish receipts still include it. |
| Use an in-app agent or custom generator | The configured command may receive code, a prompt and comments, or a guide request with the visible diff. The program and its credentials determine where that goes. |
| Enable visual comparisons | The screenshot provider receives revision and location information. It can read additional data with its process permissions. Use a trusted program. |
| Send a review | The delivery plugin reads remote state during preview and sends selected feedback to the host after confirmation. Finish saves a local decision. Configured hooks or agents can act on it. |
| Install or update | Git and Go may download sources and dependencies. An explicit update check queries the release source. Ordinary Inbox refresh reads the saved update notice. |

## Control AI

```sh
crit-team privacy ai off
```

This blocks Crit Team's AI providers, custom Story generators and in-app `agent_cmd` across repositories. Grants stay saved. The local guide and bundled file-by-file generator work without AI. To stop background preparation altogether, disable `review-preloader` and restart Inbox.

For a new installation that needs foreground analysis, inspect and configure the provider first. Then run the following in the approved clone.

```sh
crit-team privacy allow .
crit-team privacy --repo .
```

- **Foreground** includes questions you send with **Ask agent**, building a guide on open, rebuilding it and exporting a fresh guide. An agent can request these actions too.
- **Background** requires `crit-team privacy allow . --background` plus an enabled preloader and provider. Assigned or watched changes can then reach the provider before you open them. Run `crit-team privacy allow .` again to return to foreground only.
- **Revoke** with `crit-team privacy deny .`. To restore saved grants after a global stop, run `crit-team privacy ai on`. Check the report before restarting work. Setting `CRIT_TEAM_AI=off` when starting a process also blocks access. Any nonempty value blocks it.
- **Scope** covers all current and future AI providers for this clone. Worktrees sharing the same Git object directory share a grant. A replacement clone needs a new grant. Reopen the review if you move or replace a clone. An open session cannot inherit permission from its replacement. On Linux the filesystem must expose the directory birth time. Unidentified repositories and invalid policies cannot use these providers.

Direct `--pr` and `--mr` reviews cannot prove that the local clone owns the remote diff. For AI, open the request through a configured Inbox source or use a local Git range. Non-Git sessions (including Jujutsu and Sapling), file-only sessions and Git environment overrides such as `GIT_DIR` also disable these providers.

Grants live in `privacy.json` beside `team.json`. Repository keys are digests of the canonical Git object directory and its filesystem identity. They contain no raw project paths. Inspect a replacement provider before enabling it in a profile with saved grants.

**Python setup** matters for plugin trust. Use the same Python 3 interpreter to install and run plugins. If a shim or a changed PATH points to a different executable, Crit Team treats the command as unknown. It withholds Forgejo credentials and requires a grant for file-guide. Check `crit-team privacy`, put the interpreter directory first on PATH and enable the affected plugins again.

## Limits and retention

**After updating**, restart Inbox. Older processes and versions restored by rollback use their own rules. Stop any previous background worker before relying on .22 controls. Revoking access affects subsequent calls. It cannot recall data already sent, stop a running program or erase open reviews.

**Independent programs** such as Codex, Claude Code, hooks, workflow launchers and other plugins can read or transmit data under their own permissions. The AI switch does not control these tools, forge requests, sharing or remote images. Check the agent's data policy before asking it to review private code. See [plugin isolation](plugins/ISOLATION.md) for executable plugins that only need their input and temporary storage.

**Local data** can include code, discussions, images, drafts, link keys and past decisions. Run `crit-team doctor` to locate the profile. Browser storage can contain preferences, pins and drafts. Prepared guides are eligible for reuse for up to seven days while revision, content, discussions and settings match. This limit does not delete old files. Existing rounds retain their chapters. Protect your home directory and backups.

**Keep review and Inbox links private.** They include access keys. Avoid sending them in screenshots, logs or chat. See [Security](SECURITY.md) for reporting and [the catalog](plugins/CATALOG.md) for setup.

## How to verify

[Provider traffic tests](test/team/privacy.py) use a synthetic repository and a loopback listener. They check the default, explicit consent, revocation and broken settings, with an allowed request as a positive control. [Adapter tests](internal/team/adapter/auto_review_test.go) cover background preparation. [Isolation tests](internal/team/adapter/plugin_sandbox_test.go) exercise network, files and environment access. These tests cover the specified paths, not all traffic from your machine.
