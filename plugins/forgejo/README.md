# Forgejo

The Forgejo source lists open, non-draft pull requests that request your individual review in one repository. Open a card from Inbox to review its pinned commits and read its discussions.

## Set up the source

1. Clone the target repository. Use its standard Forgejo HTTPS or SSH clone URL for the `origin` remote. Fetch the PR commits into the clone, including the target branch. Crit uses local Git objects when it opens a review.
2. Create a Forgejo access token in **Settings → Applications**. For Inbox, grant `read:user`, `read:repository` and `read:issue`. For publishing, use `write:repository` in place of `read:repository`. Limit repository access to the repository you review.
3. Set `FORGEJO_TOKEN` from your secret manager in the environment that starts Crit. Set `FORGEJO_URL` to the same origin you pass to the source, including any non-default port. On a shared machine, use a protected launcher for these variables.

```sh
export FORGEJO_URL='https://forge.example.org'
crit-team plugins enable forgejo "$FORGEJO_URL" orchard/ledger "$PWD/ledger"
crit-team inbox
```

For an open PR without an individual review request, add `--watch 7` to the enable command. The source supports one repository per profile and one watched PR at a time. Team review requests remain in Forgejo until an individual review is requested or the PR is watched.

The API client requires HTTPS for remote instances. Loopback HTTP is supported for local instances. Use a Forgejo instance served at the root of its origin. The client sends the token in an Authorization header to that origin and does not follow redirects or use proxy settings. Crit stores the origin and clone path in the profile. Crit Team removes the token from the environment inherited by Git, hooks and in-app agents. It forwards the token to its own review daemon and verified bundled Forgejo handlers. A local copy installed with `--local` does not receive it. Use the bundled source and delivery plugin for authenticated work. Other programs you start from the same shell can still inherit the token.

## Publish from Crit

```sh
crit-team plugins enable review-delivery
```

Open an assigned or watched PR and choose **Review on Forgejo**. Choose **Comment**, **Approve** or **Request Changes**, then select **Preview**. Check the account, PR, commit and text before you select **Send review**. A change to the review, account or remote revision invalidates the preview. Use **Finish** to close the local Crit round.

Crit checks for your pending Forgejo drafts at preview and again before sending. Submit or discard them in Forgejo first. Avoid editing drafts in another client while sending. Older line comments keep their file context when the current line cannot be verified.

Crit sends a single Forgejo review with the examined commit ID. A comment on a single changed line can be placed inline. Other comments are shown in the review body with their file or line labels. Stable Forgejo releases expose no threaded review-reply endpoint. Crit publishes replies as linked text in the review body and shows that format in the preview. Resolve discussions in Forgejo.

If the send status is uncertain, check the PR in Forgejo. Crit blocks automatic retries of an uncertain send.

The adapter uses the Forgejo REST API. Its request and response fields were checked against the Forgejo 15 LTS and 17 specifications. The automated test runs against a local HTTP fixture. [Forgejo API guide](https://forgejo.org/docs/latest/user/api/usage/) · [Forgejo 15 Swagger source](https://codeberg.org/forgejo/forgejo/src/tag/v15.0.15/templates/swagger/v1_json.tmpl) · [Forgejo 17 Swagger source](https://codeberg.org/forgejo/forgejo/src/tag/v17.0.5/templates/swagger/v1_json.tmpl)
