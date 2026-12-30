# Browser demo

[Open Inbox](https://valeryvpetrov-dev.github.io/crit-team/) and choose a review. The example selector and plugin controls sit above the usual Crit toolbar. Each example includes a change and a regression test.

| Example | What to try |
| --- | --- |
| Web | Compare the illustrated states, add an inline comment and preview a GitHub review. |
| Android | Review your own change, check the threshold and finish locally. |
| iOS | Reply to the GitLab discussion, resolve it and preview a request for changes. |
| Backend | Open **Comments → All**. The opening time stays resolved. Only the closing time has a correction and a new review request. |

For a private conversation, save an overview or chapter comment and choose **Ask agent**. In the Web example, choose **Next review** or let the viewer return to Inbox after three seconds. Reopen **Field Notes** to see **Round #2** and the scripted answer in **Comments → Open**. Save another reply and ask again to try **Round #3**. The demo saves its simulated reply in this tab. The installed app runs the command in the background even if you close the tab. Each example keeps its own count. After Finish, use **Reset** to ask new questions. This clears all four examples. **Resolve** locks the conversation until you choose **Unresolve**. Check the delivery preview to see which comments would be published. Toggle **Ask agent (simulated)** in the plugin menu to hide the action.

Use **Plugins** and **Apply** to switch features. Save any open editor first. On incoming requests, choose **Approve**, **Comment**, or **Request Changes** in the toolbar. Check the preview and choose **Send review**. This saves the simulated decision in Inbox history. No message leaves the tab.

After a simulated send or a local finish, choose **Next review** or press **Enter** to open the next item in your current project filter. **Keep open** stops the three-second countdown. Otherwise the review closes and you return to Inbox in the same tab. The installed app uses a compact **Review** menu and keeps actual publication separate from local completion.

## What runs

The builder copies the production review shell, Inbox, Pierre renderer, theme and browser plugins. It rewrites asset paths and limits Inbox links to the four examples. These changes apply only to the generated files. The browser adapter supplies fictional API responses, diffs, chapter text and illustrated before/after cards. Plugin switches select bundled UI features. No plugin process, Git repository, agent or code host is connected. Live updates, uploading files, changing branches and sharing reviews require a local installation. Use **Reset** to clear this tab's sample work.

## Build and test

From the repository root with Python 3.9 or later and npm, choose a new output directory.

```sh
npm ci --ignore-scripts
python3 -B demo/build.py dist/playground
python3 -m http.server 8000 --bind 127.0.0.1 --directory dist/playground
```

The builder reads license and notice files from the locked npm packages. Only static files go into the output directory.

Open [the local demo](http://127.0.0.1:8000/). The server must serve JavaScript modules with their normal MIME type. The build expands the vendored Pierre assets, so no compression configuration is needed.

To test the generated pages, use the same Playwright installation as the team test suite.

```sh
(cd test/e2e && npm ci && npx playwright install chromium)
node test/team/demo.mjs
```

The test builds in a temporary directory, serves files at a project subpath and fails on unexpected network requests. Set `CRIT_DEMO_SHOTS` to an existing empty directory to save sample screenshots. For GitHub Pages, publish only the generated directory, including `.nojekyll`, from a clean release checkout. Never copy a profile, a live review URL or a working repository into the site.
