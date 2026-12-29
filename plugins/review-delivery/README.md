# Send a review to GitHub, GitLab or Forgejo

[Connect a source](../README.md#sources) and sign in to `gh` or `glab`, or [configure a Forgejo token](../forgejo/README.md). Enable the plugin, then reopen the review from Inbox.

```sh
crit-team plugins enable review-delivery
```

Look for **Review** in the toolbar. A dot means there’s a draft. For a stack, select one layer. For a follow-up, open the full diff of the current request. On your own PR or MR, only **Comment** is available.

1. Save your code comments and choose **Review**. Select **Approve**, **Comment** (the default), or **Request Changes** in the comments panel. On narrow screens the editor appears above the code. When requesting changes, explain what needs fixing.
2. Choose **Preview**. Check the project, request number, account, SHA, and text. Line comments appear separately from the overall message. Use the back arrow or Esc to edit, then preview again.
3. Choose **Send review**. The plugin checks the revision, account, and contents again. Confirmation works once and expires in ten minutes. A new preview for the same revision invalidates the previous one.
4. Choose **⋯ → Finish locally** or **Approve locally** to close the local round. Finishing alone publishes nothing.

## What gets published

The plugin sends the overall message and new open comments. Local replies, agent requests, carried-over or outdated comments, imported messages, and attachments stay out of the submission. A local attachment link blocks preview. Remove the link and its label, then try again. Editing a previously published comment creates a new submission. The original remains on the server.

For Forgejo, replies appear as linked text in the review body. Submit or discard your pending review in Forgejo first. Use Forgejo to resolve threads.

For GitHub, the plugin checks line positions against patches for the first 100 files and includes the commit SHA in the review. If it cannot verify a line, it adds the comment to the summary with the file path and line number.

## Reply and resolve on GitLab

In Diff or Guided Review, find the discussion under the code. Type in **Reply in GitLab review**. Choose **Resolve** to queue a resolution or **Undo resolve** to cancel it. You can send a reply, resolve a thread, or do both.

If the revision or diff side is unknown, look in **Source discussions** in the overview or above the files. Agent reactions stay in Crit. Check the thread history and queued actions in the preview. The plugin compares each thread with the version in Inbox. If someone has replied, reopen the MR and check the new messages.

To edit a comment for this submission only, choose **Preview**, then the back arrow. The original text stays in Crit. If you change or delete a source comment and preview stops, choose **Reset comment edits**. This resets publication edits to saved comments while preserving the overall message, replies, and resolutions. Preview again.

In the editor, the close button and Esc collapse the panel. Your draft stays in this tab as you move between chapters and Diff. The trash icon followed by **Discard all** clears the draft. Reloading loses unsaved publication text. The plugin blocks lines containing commands such as `/merge`.

The plugin attaches a single-line note to a [GitLab diff discussion](https://docs.gitlab.com/api/discussions/#create-a-merge-request-thread). For deletions it uses the old file. Ranges, whole-file comments, and lines missing from patches for the first 100 files go into the summary with their locations.

**GitLab publishes actions separately.** Line notes go first, followed by replies and resolutions, then the overall message and decision. The plugin checks the project, account, and MR revision before each write. Approval requests also include the SHA. For notes, replies, resolutions, and change requests, the branch can move between the check and the write.

**Request Changes** requires server support. GitLab’s `draft_notes/bulk_publish` affects all your drafts on the MR. The plugin stops if it finds existing drafts. Avoid creating drafts in another tab until submission finishes.

## If delivery fails

Earlier actions stay published if a later one fails. The plugin stores hashes of sent comments in the profile for that revision. If the connection drops or the response is ambiguous, it blocks retries for that revision. Open the PR or MR, check the comments and decision, and complete any missing actions on the site. Other profiles and `crit-team push` track submissions separately, so retrying there can create duplicates.

Run `crit-team plugins disable review-delivery` to disable publishing from the review panel.
