# Browser demo

[Open Inbox](https://valeryvpetrov-dev.github.io/crit-team/) and choose a review. The example selector and plugin controls sit above the usual Crit toolbar. Each example includes a change and a regression test.

| Example | What to try |
| --- | --- |
| Web | Compare the illustrated states, add an inline comment and preview a GitHub review. |
| Android | Review your own change, check the threshold and finish locally. |
| iOS | Reply to the GitLab discussion, resolve it and preview a request for changes. |
| Backend | Read the previous discussion and review the correction in round two. |

Use **Plugins** and **Apply** to switch features. Save any open editor first. The review delivery controls appear on incoming requests. Sending a review simulates a provider decision. Finish the local round separately under **More actions** to see it in Inbox history.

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
