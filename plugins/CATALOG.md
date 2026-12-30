# Crit Team plugin catalog

Choose a plugin below and run its command in a terminal with Python 3.9 or later. Check declared access with `list` and active settings with `crit-team privacy`. Commands run with your permissions unless you [require isolation](ISOLATION.md). Read the code first and replace example paths, hosts, and IDs with your own.

```sh
crit-team plugins list
crit-team plugins status
```

## Profiles

A fresh install enables inbox, reactions, guided-review, incremental-review, review-history, and agent-workflow. Choose the minimal profile for a diff, comments, and Finish. Switch back to configured to restore your choices. Restart Inbox and open a new round after switching.

```sh
crit-team plugins profile minimal
```

```sh
crit-team plugins profile configured
```

## Chapters and follow-up reviews

**guided-review** builds an overview and chapters from the visible diff. Existing guides stay intact.

```sh
crit-team plugins enable guided-review
```

**incremental-review** shows changes since the last review. The follow-up guide gives each open comment its own chapter. From a terminal, use `crit-team open --since OLD_HEAD main HEAD` with the exact commit you reviewed.

```sh
crit-team plugins enable incremental-review
```

### Accepted answers

**review-history** carries threads and replies across rounds. If a line disappears, its discussion stays in history. Disable this plugin to start fresh.

After **Resolve**, the UI and CLI protect accepted answers. In a committed follow-up opened with `--since PREVIOUS_HEAD`, the agent can propose a correction via `crit-team team guide --session ID --apply FILE`. Keep the exported `revision` and `story`. Add an optional top-level field like this one, using the prior Finish receipt and current diff.

```json
{
  "reply_updates": [{
    "thread_id": "r_example",
    "reply_id": "rp_example",
    "from_head": "<full previous head>",
    "claim": "16:00 is included",
    "path": "booking/hours.py",
    "diff_line": "+    return 10 <= hour < 16",
    "reason": "The closing boundary is now exclusive.",
    "body": "The last bookable whole hour is 15:00."
  }]
}
```

Crit checks the previous commit, thread, last accepted reply, exact quote and signed line against the live delta. An invalid entry rejects the batch. The agent judges whether the change actually invalidates the claim. Crit appends a private correction and reopens only that thread. It preserves the original answer. A new round or a changed commit alone leaves the discussion closed.

```sh
crit-team plugins enable review-history
```

**review-shortcuts** maps ← and → to chapters, ↑ and ↓ to hunks, and Space to marking a chapter viewed. Shift+Space marks it viewed and opens the first unread chapter.

```sh
crit-team plugins enable review-shortcuts
```

## Queue and timing

**review-followup** highlights new revisions and replies on assigned and watched PRs and MRs. It compares the last 20 local results. Update the source plugin to get reply information.

```sh
crit-team plugins enable review-followup
```

**review-estimator** estimates reading time from the size of the change and the time you’ve spent reviewing.

```sh
crit-team plugins enable review-estimator
```

**review-priority** moves blocking changes, replies, and long-waiting reviews up the queue. It preserves manual priorities and pins.

```sh
crit-team plugins enable review-priority
```

**review-analytics** records active time and decisions locally. The timer stops after one idle minute, when the window loses focus, or at Finish. Run `crit-team analytics` for a summary.

```sh
crit-team plugins enable review-analytics
```

**review-preloader** prepares assigned reviews while Inbox runs. After a restart, Inbox checks the assignment and revision before reusing a guide. Guides can be reused for up to seven days while the diff, discussions, and preparation settings match. Local preparation needs no AI grant. If you also enable auto-review or ai-review, the provider needs `crit-team privacy allow . --background` in the source clone before it can process changes automatically. Run `crit-team privacy deny .` to revoke access.

```sh
crit-team plugins enable review-preloader
```

## Agents, screenshots, and delivery

**agent-workflow** enables [Ask agent](../README.md#ask-a-question-during-review) with a configured command and a repository grant. After submitting a question, you can close the tab or move to the next review. The local service runs the command in the background. When a reply is saved, the card returns to Inbox with the new round number. Reopen it to read the reply. **Resolve** keeps accepted answers closed.

The same plugin lets an agent resume a specific code review. Keep the original workflow key across questions. Use the ID from `crit-team team list` with `crit-team workflow start --session ID`. Save the returned key. Run `crit-team workflow pause KEY` and `crit-team workflow resume KEY` to pause and resume waiting. The review stays open. After an agent restart, use `crit-team workflow wait KEY --wait 45s`. Continue only when the status is `finished` and the result matches the expected revision.

```sh
crit-team plugins enable agent-workflow
```

**auto-review** explains incoming PRs and MRs in chapters and suggests comments. Choose a trusted program that can read the diff and commit messages. Use `crit-team privacy allow .` in the source clone for foreground requests. Background analysis needs a separate grant and review-preloader. Add visual-diff for screenshots. Use auto-review in place of ai-review for this workflow. The checkout includes `plugins/auto-review/ollama.py` for a local Ollama server running `qwen2.5-coder:7b`.

```sh
crit-team plugins enable auto-review /absolute/path/to/provider
```

**review-editor** keeps line and file drafts in the browser for 24 hours within the current round. It checks pending edits and replies before Finish and publication. Save general comments and replies before reloading.

```sh
crit-team plugins enable review-editor
```

**ai-review** asks your chosen program for suggested comments. It receives the diff, title, and commit messages. Check where it sends data. Use `crit-team privacy allow .` for foreground requests. Background processing needs a separate grant and review-preloader.

```sh
crit-team plugins enable ai-review /absolute/path/to/reviewer
```

**visual-diff** asks a program you configure for before and after screenshots using the code revisions and chapter hunks. Supply your own screenshot provider.

```sh
crit-team plugins enable visual-diff /absolute/path/to/screenshot-provider
```

**review-delivery** adds **Review** to the full diff of a single PR or MR opened from Inbox. Choose **Approve**, **Comment**, or **Request Changes**. GitLab supports inline replies and **Resolve**. Line ranges appear in the summary. In **Preview**, check the target, account, revision, text, and each queued action. Only **Send review** publishes. Finish saves the local result.

```sh
crit-team plugins enable review-delivery
```

## Sequence

Enable **inbox** with `--embed` to review within the queue. Choose **← Inbox** to return. If the browser blocks the embedded page or its cookies, choose **Open separately**. After saving a decision, check the next title and press Enter or click **Next review**.

**review-sequence** adds navigation and comparisons for linked MRs. If several MRs depend on the same parent, choose the next one by title after Finish. Both cards must come from the same source, and the parent commit must match. Use → to move from a parent MR to its child. Depending on the revisions supplied, you can review the child alone, the whole stack, or fixes since the previous review.

```sh
crit-team plugins enable inbox --embed
crit-team plugins enable review-sequence
crit-team inbox
```

GitLab finds links among assigned MRs and fetches details for at most the first 12 cards per refresh. The `--watch` option shows one MR. GitHub does not provide links between cards. To update a pinned GitLab source, repeat its setup command with your original arguments.

Enable **review-preloader** separately to prepare the next card. Inbox shows its title while you wait. If preparation fails, you can open it manually.

To remove the arrows and range picker, run `crit-team plugins disable review-sequence`. To open reviews separately, run `crit-team plugins enable inbox --standalone`. Restart Inbox after changing settings.

## Inbox and notifications

**inbox** shows your queue and decisions. It’s enabled by default. Choose a project under **All projects** to filter both columns, history, and the next review after Finish. Inbox groups cards by `project`, falling back to the plugin name or **Local**. This command pins the bundled version and refreshes the queue every 30 seconds.

```sh
crit-team plugins enable inbox --refresh 30
```

**sound** plays an alert for a new review. This example sets the volume to 30 out of 100. Replace `ready` with `finished` for completed rounds or `all` for both.

```sh
crit-team plugins enable sound 30 ready
```

**reactions** adds emoji and agent requests to discussions and code. It’s on by default. Customize message labels with `--labels`.

```sh
crit-team plugins enable reactions
```

## Review sources

**github** lists PRs assigned to you. Sign in with `gh` and supply the owner, repository, and local clone path.

```sh
crit-team plugins enable github demo/library "$HOME/code/library"
```

**[forgejo](forgejo/README.md)** lists individually assigned PRs. Set `FORGEJO_TOKEN` through your secret manager. Use the same environment for Inbox. With review-delivery, replies appear as linked text in the review body.

```sh
export FORGEJO_URL='https://forge.example.org'
crit-team plugins enable forgejo "$FORGEJO_URL" orchard/ledger "$PWD/ledger"
```

**gitlab** lists assigned MRs and discussions. Sign in with `glab` on the correct host. Supply the hostname, numeric project ID, and local clone path.

```sh
crit-team plugins enable gitlab gitlab.example.org 42 "$HOME/code/library"
```

To watch a single PR or MR, append `--watch 17` to the corresponding command and replace 17 with the request number. Restart Inbox after changing sources.

**documents** lists local documents from a directory you choose. Put a Markdown file in the directory.

```sh
mkdir -p "$HOME/Review"
crit-team plugins enable documents "$HOME/Review"
```

## Guide generators and decisions

**file-guide** creates one chapter per changed file. Open a new commit range to try it. Saved guides stay intact.

```sh
crit-team plugins enable file-guide
```

**finish-board** keeps a local log of completed review decisions.

```sh
crit-team plugins enable finish-board
```

## Update or disable a plugin

Repeat `enable` with your settings. Add `--local` to install from a trusted `./plugins` directory. The profile updates without rebuilding Crit Team. Restart Inbox and open a new review. To disable a plugin, supply its name as in this example.

```sh
crit-team plugins disable sound
```

Install agent skills separately with `crit-team setup codex` or `crit-team setup claude`.

[Create and test a plugin](AUTHORING.md)
