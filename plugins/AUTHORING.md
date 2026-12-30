# Create a Crit Team plugin

Build a guide generator that groups changes by file and adds a custom hint to the overview. You’ll need Crit Team, Python 3.9 or later, and Git.

## 1. Create a template

Run this once in your Crit Team checkout or an empty working directory.

```sh
crit-team plugins new my-guide --kind story_generator
```

The command creates `plugin.json`, `plugin.py` and `permissions.json` in `plugins/my-guide`. The folder name is the plugin name. Set a short `description` in the manifest. Keep `kind` set to `story_generator` and `arguments` set to an empty array.

### Declare what your plugin accesses

Keep `permissions.json` next to `plugin.json`. It contains a JSON array with one or more distinct access categories. For the guide template, the declaration is `["review_content"]`. Update the list when the plugin starts reading files, using the network, accessing credentials or calling another program. Draw category names from `plugins/permission-labels.json` in the source checkout.

`crit-team plugins list --local` and `crit-team plugins check --local` show the declaration without running the plugin. `crit-team plugins enable --local my-guide` prints it before installing the package. Older packages can omit the file and will show unknown access. Use category names only in the declaration. Describe any required environment variables and the intended destinations in the README without recording their actual values.

The declaration describes expected behavior. Runtime access depends on the plugin and its isolation settings. Browser plugins run within the review page and may see its content and call Crit APIs available to that page. A configured executable can use its own credentials or send data to destinations chosen by the executable.

### Compatibility with updates

An optional integer `"protocol": 1` in `plugin.json` declares the request and response format. Older manifests default to 1. The installer checks the protocol before enabling a package. Crit Team records local origin for new `--local` installs and preserves them during updates. Keep your data in the plugin data directory. A rollback restores configuration pointers and leaves that data alone, so keep its format readable by the previous plugin.

## 2. Customize the overview

In `build(data, state)`, replace the `overview` entry inside `prologue` with this line, keeping its indentation.

```python
"overview": "Start with the tests and check the boundary cases.",
```

The template copies `base`, `head`, and `scope_fingerprint` into the result and groups `hunks` by `file_path`. Include every `file_path` and `old_start` pair in the `hunk_refs` of exactly one chapter. Give each chapter a unique ID. Crit renders your data in the current theme.

Keep the `story.build` handler in `OPERATIONS`. Return data from the function. The `runner.py` wrapper writes the JSON response. For errors, use `raise PluginError("invalid_input")`. Keep stdout clear and never log the diff or access keys.

## 3. Test the generator

```sh
crit-team plugins check --local
crit-team plugins list --local
crit-team plugins status
```

The checks cover the manifest, syntax, and operation list. Inspect the code before running it. A custom Story generator receives the diff and runs with your permissions. Install from the folder containing `plugins`. Then switch to a disposable test clone with changes against main. Replace the example path before running these commands. The grant covers all configured AI providers in that clone too. Revoke it after testing with `crit-team privacy deny .`. If you already use a generator, save its settings and disable it or use a separate test profile.

```sh
crit-team plugins enable --local my-guide
cd /absolute/path/to/test-clone &&
crit-team privacy allow . &&
crit-team open main
```

Open the private URL and look for the hint about boundary cases. If you see a previous guide, try a fresh commit range. Crit preserves saved chapters. After each edit, repeat `enable --local` from the directory containing `plugins`. The installer copies the code into your profile.

```sh
crit-team privacy deny .
crit-team plugins disable my-guide
```

Restore your previous generator if you disabled it.

## 4. Try another plugin type

Use `--kind source` for a card source with `reviews.list` and `reviews.open`. Use `--kind notifier` for an event log or `--kind sound` for audio. Both handle `events.notify`. Give each template a new name. Inbox and reaction UI packages have fixed names and file lists. The `new` command cannot create arbitrary screens.

## 5. Contribute to the catalog

Branch from `team-fork`. Add all three template files. In `plugins/catalog.go`, add `//go:embed my-guide/plugin.json my-guide/plugin.py my-guide/permissions.json` above `var catalog embed.FS`. Document the plugin in `plugins/README.md` and its enable command in `plugins/CATALOG.md`. See `docs/team-plugins.md` in the repository for the operation format.

Add a success case and an error case with fictional data in `test/team/catalog.py`. Run `make test-catalog`. Open a pull request against `team-fork`. Describe what the plugin reads, stores, and executes. Remove personal URLs, paths, tokens, and examples from real projects.

After merge, others can install from an updated checkout with `--local`. The plugin becomes available in the bundled catalog when they rebuild Crit Team.

[Back to the catalog](CATALOG.md)

## Interface language

For a browser plugin, use the host's language setting. Avoid checking the browser locale or translating rendered content. Translate labels where you create the controls. Keep action IDs, stored data, user text and provider payloads independent of the UI language.

```js
const t = window.crit.i18n?.t || (english => english);
const save = window.crit.teamUI.button(t('Save draft', 'Сохранить черновик'));
```

The first argument is the English fallback. The second is the Russian label. Use `window.crit.i18n?.language || 'en'` for date and number formatting. For plugin settings, give translated labels the same underlying values. Test both languages with a draft open and after a reload.
