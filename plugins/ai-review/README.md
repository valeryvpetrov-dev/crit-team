# AI review drafts

Enable a trusted executable that can read the entire visible diff, review title and commit messages. Crit starts it without a shell in an empty temporary directory. The executable runs with your permissions and can send data elsewhere. Check its behavior before enabling it.

```sh
crit-team plugins enable ai-review /absolute/path/to/reviewer
crit-team privacy allow /absolute/path/to/approved-clone
```

[auto-review](../auto-review/README.md) takes precedence on eligible incoming full reviews when both plugins are enabled. Otherwise the provider runs when Crit builds a fresh local guide, including a new agent export. **Background access is separate.** With review-preloader enabled, `crit-team privacy allow . --background` in the source clone lets Inbox submit assigned diffs before you open a card. Revoke with `crit-team privacy deny .` or disable this plugin with `crit-team plugins disable ai-review`. [Privacy controls](../../PRIVACY.md) Prepared drafts can be reused for up to seven days on the same full range with matching visible changes, discussions and settings. Opening a cached guide or applying an authored Story does not run it. A custom Story generator takes precedence when automatically opening a review.

Read one UTF-8 JSON object from standard input. The following example shortens the hashes and diff.

```json
{
  "version": 1,
  "id": "request-id",
  "operation": "review.suggest",
  "data": {
    "title": "Sunday hours",
    "base": "base-sha",
    "head": "head-sha",
    "scope_fingerprint": "scope-digest",
    "hunks": [{"file_path":"hours.py","old_start":1}],
    "diff": "@@ -1 +1 @@\n-close_at = 14\n+close_at = 16\n"
  }
}
```

Write one JSON object to standard output. Echo the request ID. Return an empty array when there is no evidence for a suggestion.

```json
{
  "version": 1,
  "id": "request-id",
  "data": {
    "review_drafts": [
      {"path":"hours.py","side":"new","line":1,"body":"Does the Sunday schedule also change on holidays?"}
    ]
  }
}
```

Use one-based line numbers on the indicated side (`old` or `new`) of a visible hunk. Crit accepts up to 200 distinct drafts with nonempty bodies of at most 16 KiB each. Drafts only become comments when accepted by the reviewer. Nothing is published automatically.

The provider has 50 seconds and an 8 MiB stdout limit. Crit also limits the extension request and response to 8 MiB each. A failed or invalid response leaves the last valid guide intact.
