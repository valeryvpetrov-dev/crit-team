# Save and recover drafts

Save open comments before changing the setting. Run `crit-team plugins enable review-editor` and reload the review. To turn it off, run `crit-team plugins disable review-editor` and reload again.

Start a line comment and choose **Finish**. Crit returns you to the draft. If the editor has disappeared, copy the text from the recovery prompt. **Discard draft** removes that draft. To save your text in the review, choose **Comment**, **Update**, or **Reply** in the editor.

For a slow request, the editor shows **Saving…**. Pressing the shortcut or button again while a save is pending won’t submit another copy. Wait for the response before finishing or publishing. After a network failure, check the thread before retrying.

Crit keeps file and line drafts in local browser storage for up to 24 hours and restores them in the same session and round. The next time you open a review with the plugin enabled, it removes expired drafts for that origin. Save or cancel edits before switching document views. Older versions of Crit and reviews with this plugin disabled use separate storage. Keep the tab open for general comments and replies. Reloading can lose unsaved text.
