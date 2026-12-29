# Prepare incoming reviews automatically

Open an assigned PR or MR with a guide that explains what changed. Each chapter compares behavior before and after the change and links to the code. Check every model suggestion yourself. The plugin leaves suggestions as drafts and never publishes comments or makes decisions.

## Try a local model

1. [Connect GitHub, GitLab or Forgejo](../README.md#sources), verify that the card appears in Inbox, then stop Inbox.
2. Start [Ollama](https://docs.ollama.com/api/chat) on this computer with `qwen2.5-coder:7b`. If needed, download it with `ollama pull qwen2.5-coder:7b`.
3. Run the following commands at the root of a trusted Crit Team checkout. Replace the clone path with the project you review. Keep the Crit Team checkout in place because Crit stores the provider path.

```sh
crit-team plugins enable auto-review "$PWD/plugins/auto-review/ollama.py"
crit-team privacy allow /absolute/path/to/approved-clone
crit-team plugins status
crit-team inbox
```

Open the full diff of a small incoming request. The example uses `127.0.0.1:11434`, accepts up to 24,000 bytes of input JSON, and waits up to 45 seconds for the server. Verify that the model runs locally. If it’s unavailable or the response is invalid, open a regular review manually.

## Prepare a guide before opening a card

Stop Inbox and enable `review-preloader`. Run `crit-team privacy allow . --background` inside the approved source clone, then restart `crit-team inbox`. This lets the provider receive assigned and watched changes before you open a card. Run `crit-team privacy allow .` to remove background access or `crit-team privacy deny .` to revoke both grants. [Privacy controls](../../PRIVACY.md) It runs with your permissions and receives the title, revisions, code hunks, and commit messages. Only use a provider authorized to handle that data. Installing a Codex or Claude Code skill alone does not enable this analysis.

For screenshots, connect [visual-diff](../visual-diff/README.md). Its provider receives revisions and hunk locations after the chapters are ready. Supply images from your project or CI. Without a screenshot provider, you still get text comparisons.

Crit reuses a guide for up to seven days. The file may stay in a local repository snapshot until cleanup. On restart, Inbox checks the source, diff, discussions, and preparation profile. If the model changes at the same endpoint, update the provider file to trigger a rebuild. Crit rebuilds older cache formats once. An open round with edits keeps its chapters.

Your settings for your own work, stacks, incremental reviews, and agent exports still apply. For full incoming reviews, auto-review takes precedence over [ai-review](../ai-review/README.md). A custom Story generator can replace built-in preparation. Run `crit-team plugins disable auto-review` and restart Inbox to turn it off. Disable `review-preloader` too if you want to stop background preparation.

## Use another provider

Replace the path to `ollama.py` with the absolute path to your executable. Read one JSON request from stdin with `version` (1), `operation` (`review.prepare`), `id`, and `data`. Write one JSON response to stdout with the same `version` and `id`. Put the following example object under `data`. Send diagnostics to stderr.

```json
{
  "overview": "The library closes later on Sundays.",
  "chapters": [
    {"title": "Opening hours", "summary": "Sunday closing time", "before": "3 pm", "after": "4 pm", "blocks": [0]}
  ],
  "review_drafts": []
}
```

Use zero-based indices from `data.hunks` in `blocks`. Assign each block to exactly one chapter. The limits are 48 characters for `title`, 160 for `summary`, and 300 each for `before` and `after`. Each draft needs `path`, `side` (`old` or `new`), a one-based `line`, and `body`. Crit checks positions against the visible code. See [ollama.py](ollama.py) for the example implementation and response schema.
