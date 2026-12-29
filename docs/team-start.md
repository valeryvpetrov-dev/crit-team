# Your first Crit Team review

[Install Crit Team](../README.md#install-from-source), then run `crit-team --version` and `crit-team doctor`. The installer example ends with `crit-team demo`. Run it again any time to try a three-chapter review. Open the link locally and leave a comment. Keep the link private and hide the address bar when sharing your screen. The URL contains an access key.

## Review a local change

In your project, run `crit-team open` to review the last commit or `crit-team open main HEAD` to compare your branch with its base. Replace `main` with your project's base branch. Use `crit-team review` for uncommitted changes.

To see your queue, run `crit-team inbox` in a separate terminal, open the URL, and leave the process running. You can [try an agent](#review-with-an-agent) without connecting a code hosting service.

## Connect GitLab

You'll need Git, Python 3.9+, the [GitLab CLI](https://gitlab.com/gitlab-org/cli), and a local clone. Run the commands from the project root. Substitute your server, numeric project ID, and target branch.

```sh
host=gitlab.example.org
project=42
glab auth status --hostname "$host"
```

If needed, run `glab auth login --hostname "$host"`. Verify the account, then compare these URLs in the same terminal.

```sh
git remote get-url origin
glab api --hostname "$host" "projects/$project" | python3 -c 'import json,sys; p=json.load(sys.stdin); print(p["ssh_url_to_repo"], p["http_url_to_repo"])'
```

Your `origin` must match one of the two clone URLs. Pass the hostname without a protocol or port to the plugin. If Inbox is running, press Ctrl+C in its terminal before restarting it.

```sh
git fetch origin main
crit-team plugins enable gitlab "$host" "$project" "$PWD"
crit-team plugins status
crit-team inbox
```

Open the private URL. By default, the source lists open merge requests assigned to you for review, excluding drafts and your own MRs. To follow a single MR, repeat the enable command with `--watch 17` at the end, substituting its number. Restart Inbox. Connecting a source publishes nothing.

Start with one MR. Enable [review-editor](../plugins/review-editor/README.md), start typing a line comment, and check that Finish warns about the draft. To reply on GitLab, enable [review-delivery](../plugins/review-delivery/README.md), type under the relevant line, and choose **Review → Comment → Preview**. Check which threads will close before you send.

For a guide ready when you open a card, enable [auto-review](../plugins/auto-review/README.md) and `review-preloader`. Only in an approved source clone, run `crit-team privacy allow . --background`. Check [what the provider receives](../PRIVACY.md). To review [Forgejo PRs](../plugins/forgejo/README.md), configure a source and use Inbox.

## Review with an agent

Leave Inbox running. In another terminal, run `crit-team setup codex` or `crit-team setup claude`. Append `--check` to verify the installation. Sign in to your agent and start a new chat in the project directory. Use `$crit-team` in Codex or `/crit-team` in Claude Code for either example.

**Your branch.** Ask `$crit-team Review my branch against origin/main.` Open the overview and chapters in Inbox, leave a comment, and choose **Finish Review**. After the agent makes a fix, ask for changes since your last review. Check the reply and the new diff.

**Someone else’s branch.** Run `git fetch origin`. Ask `/crit-team Show origin/feature against origin/main. Leave the branch unchanged.` After **Finish Review**, compare the agent’s summary with your comments. Publishing to GitLab requires a separate action.

Choose **Approve** when there are no issues. Closing the tab leaves the round open.

## Compare behavior

For an API, calculation, or error handler, show an example input and the results before and after the change. Include test evidence. For UI changes, capture the same state with the same data and viewport on both revisions.

Any platform can supply PNG or JPEG pairs. Your project or CI produces the images. An agent can attach them to a chapter, or you can automate the process with [visual-diff](../plugins/visual-diff/README.md). The provider receives revisions and chapters and returns pairs keyed by chapter ID. Omit a pair if you cannot verify the revisions. Check where the provider sends data before enabling it.

## Troubleshooting

| Symptom | What to check |
| --- | --- |
| Missing MR | Check assignment, draft status, and the project filter. Use `--watch` for a specific MR. |
| `check_glab` | In the same terminal, check `glab --version`, connectivity, and `glab auth status --hostname "$host"`. Repeat the project query. `doctor` doesn't contact GitLab. |
| `project_mismatch` | Check the numeric project ID, clone path, and exact `origin` URL. |
| Missing commits | Fetch the target branch and run `git fetch origin refs/merge-requests/17/head` with your MR number. |
| `revision_changed` | Refresh Inbox, verify the new commit, and open the current card. The earlier decision applies to the earlier code. |
| GitLab offline | Continue the open local review. Once connected, refresh Inbox and check the revision and discussions before sending. |
| Agent stopped | Ask it to resume the same round. Check both commits and the round number. Share **Copy result command** only with your local agent. A missing result never implies approval. |
| No audio on Linux | Install `pw-play`, `paplay`, or `aplay`, or run `crit-team plugins disable sound`. |

After restarting Crit, reopen the same commit range in the same clone. Ask the agent to recover the saved round and verify its IDs. If a branch moved, check which commits you reviewed. If saved results were cleared, start a new review. The old key cannot retrieve a new decision. Recheck the contents of documents and uncommitted changes.

## Update without closing a review

Check your version with `crit-team --version`. On .20 or earlier, [install the updater once](../README.md#first-upgrade). From .21 onward, run `crit-team update` from any directory.

Leave the review tab and its process open. Restart Inbox to apply the new privacy rules. Older processes keep their previous permissions. Run `crit-team doctor` and `crit-team plugins status` to check the installation. Keep access keys, review contents and personal paths out of diagnostic reports.

To undo the last update, see [Rollback and recovery](../README.md#undo-an-update).
