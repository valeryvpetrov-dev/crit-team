"""Offline catalog checks using an isolated user profile and synthetic GitHub and GitLab data."""
from concurrent.futures import ThreadPoolExecutor
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import time
import unittest
from unittest.mock import patch
import runpy

ROOT = Path(__file__).resolve().parents[2]


class Catalog(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.home = Path(temp.name).resolve()
        self.env = {"HOME": str(self.home), "PATH": str(self.home) + os.pathsep + os.environ["PATH"],
                    "XDG_CONFIG_HOME": str(self.home / "test config"), "GIT_CONFIG_NOSYSTEM": "1"}
        self.config = self.home / "test config/crit-team/team.json"
        self.catalog = self.home / "plugins"
        shutil.copytree(ROOT / "plugins", self.catalog)

    def manage(self, *args, fail=False):
        result = subprocess.run([sys.executable, "-I", self.catalog / "manage.py", *args],
                                env=self.env, cwd=self.home, capture_output=True, text=True)
        self.assertEqual(result.returncode == 0, not fail, result.stderr)
        return result.stdout

    def settings(self):
        return json.loads(self.config.read_text())

    def call(self, name, operation, data, error=None):
        command = self.settings()["plugins"][name]
        self.assertIn(operation, command["operations"])
        request = {"version": 1, "id": "test", "operation": operation, "data": data}
        result = json.loads(subprocess.check_output([command["program"], *command["args"]],
                                                   input=json.dumps(request).encode(), env=self.env, stderr=subprocess.PIPE))
        self.assertEqual((result["version"], result["id"]), (1, "test"))
        self.assertEqual(result.get("error", {}).get("code"), error)
        return result.get("data")

    def test_profile_names_and_previous_plugin_ids_do_not_collide(self):
        self.config.parent.mkdir(parents=True)
        manual = {"minimal": {"program": "/example/app", "operations": ["events.notify"]}}
        self.config.write_text(json.dumps({"plugins": manual}))
        self.manage("profile", "minimal")
        self.assertTrue(self.settings()["minimal"])
        self.manage("profile", "configured")
        self.assertEqual(self.settings()["plugins"], manual)
        self.manage("enable", "finish-board")
        cfg = self.settings()
        old = cfg["plugins"].pop("finish-board")
        old["args"] = [s.replace("finish-board", "review-analytics") for s in old["args"]]
        cfg["notifier"] = "review-analytics"
        cfg["plugins"]["review-analytics"] = old
        self.config.write_text(json.dumps(cfg))
        self.manage("enable", "review-analytics", fail=True)
        self.assertEqual(self.settings(), cfg)
        self.manage("disable", "review-analytics")
        self.assertNotIn("notifier", self.settings())
        self.assertEqual(self.settings()["plugins"], manual)

    def test_ui_packages_are_independent_and_pinned(self):
        self.config.parent.mkdir(parents=True)
        self.config.write_text('{"reactions":{"⭐":"Great"},"refresh_seconds":5,"browser_notifications":true}')
        self.assertIn("Sound browser", self.manage("status"))
        self.manage("disable", "sound")
        self.manage("disable", "inbox")
        self.manage("enable", "reactions")
        state = self.settings()
        self.assertEqual(state["sound"], "off")
        self.assertEqual(state["ui_plugins"]["inbox"], "off")
        self.assertTrue(state["browser_notifications"])
        revision = state["ui_plugins"]["reactions"]
        self.assertEqual(len(revision), 64)
        self.manage("enable", "inbox")
        self.manage("disable", "reactions")
        self.assertEqual(self.settings()["reactions"], {"⭐": "Great"})
        self.assertEqual(self.settings()["refresh_seconds"], 5)
        self.assertIn("inbox · installed", self.manage("status"))
        local = self.catalog / "reactions/reactions.js"
        local.write_text(local.read_text() + "\n// custom reaction")
        self.manage("enable", "--local", "reactions")
        self.assertNotEqual(self.settings()["ui_plugins"]["reactions"], revision)
        self.assertNotIn("custom reaction", (self.config.parent / "catalog/reactions" / revision / local.name).read_text())
        previous = self.config.read_bytes()
        local.unlink()
        local.symlink_to(self.config)
        self.manage("check", "--local", fail=True)
        self.manage("enable", "--local", "reactions", fail=True)
        self.assertEqual(previous, self.config.read_bytes())

    def test_ui_arguments(self):
        self.manage("enable", "inbox", "--port", "47800", "--refresh", "9")
        self.manage("enable", "reactions", "--labels", '{"👍":"Helpful"}')
        self.assertEqual(self.settings()["inbox_port"], 47800)
        self.assertEqual(self.settings()["refresh_seconds"], 9)
        self.assertEqual(self.settings()["reactions"], {"👍": "Helpful"})
        before = self.config.read_bytes()
        for args in [("inbox", "--port", "0"), ("inbox", "--refresh", "1"),
                     ("reactions", "--labels", '{"?":""}'), ("sound", "--labels", "{}"),
                     ("reactions", "--port", "9000")]:
            self.manage("enable", *args, fail=True)
            self.assertEqual(before, self.config.read_bytes())
        self.manage("enable", "reactions", "--labels", "default")
        self.assertNotIn("reactions", self.settings())

    def test_legacy_plugin_names_and_role_changes(self):
        for name in ("inbox", "reactions", "sound"):
            # Earlier catalogs allowed custom commands with these names.
            self.manage("enable", "finish-board")
            cfg = self.settings()
            plugin = cfg["plugins"].pop("finish-board")
            plugin["args"] = [arg.replace("/finish-board/", "/" + name + "/") for arg in plugin["args"]]
            cfg["plugins"][name] = plugin
            cfg["notifier"] = name
            self.config.write_text(json.dumps(cfg))
            before = self.config.read_bytes()
            if name == "sound":
                self.manage("enable", name, fail=True)
                self.assertEqual(self.config.read_bytes(), before)
            else:
                self.manage("enable", name)
            self.manage("disable", name)
            state = self.settings()
            self.assertEqual(state["plugins"], cfg["plugins"])
            self.assertEqual(state["notifier"], name)
            self.assertEqual(state["sound"] if name == "sound" else state["ui_plugins"][name], "off")
            self.config.unlink()

        self.manage("new", "custom", "--kind", "notifier")
        self.manage("enable", "--local", "custom")
        manifest = self.catalog / "custom/plugin.json"
        for kind in ("sound", "notifier"):
            before = self.config.read_bytes()
            spec = json.loads(manifest.read_text())
            spec["kind"] = kind
            manifest.write_text(json.dumps(spec))
            self.manage("enable", "--local", "custom", fail=True)
            self.assertEqual(self.config.read_bytes(), before)
            self.manage("disable", "custom")
            self.manage("enable", "--local", "custom")

    def test_off_can_still_be_a_notifier_name(self):
        self.manage("new", "off", "--kind", "notifier")
        self.manage("enable", "--local", "off")
        self.manage("enable", "sound")
        self.manage("disable", "sound")
        self.assertEqual(self.settings()["notifier"], "off")
        if os.environ.get("CRIT_TEAM_BINARY"):
            cli = Path(os.environ["CRIT_TEAM_BINARY"]).resolve()
            subprocess.run([cli, "team", "list"], env=self.env, cwd=self.home, check=True, capture_output=True)

    def test_native_sound_and_notifier_work_together(self):
        self.manage("enable", "finish-board")
        self.manage("disable", "inbox")
        self.manage("enable", "sound", "45", "finished")
        self.assertEqual(self.settings()["notifier"], "finish-board")
        old = self.config.read_bytes()
        for values in [("0",), ("101",), ("45", "other")]:
            self.manage("enable", "sound", *values, fail=True)
            self.assertEqual(old, self.config.read_bytes())
        wav = self.home / "sample.wav"
        for name in ("afplay", "pw-play", "paplay", "aplay"):
            player = self.home / name
            player.write_text('#!/bin/sh\ncp "$1" "$HOME/sample.wav"\n')
            player.chmod(0o700)
        self.call("sound", "events.notify", {"kind": "review.ready"})
        self.assertFalse(wav.exists())
        self.call("sound", "events.notify", {"kind": "review.finished"})
        self.assertEqual(wav.read_bytes()[:4], b"RIFF")
        self.manage("enable", "sound", "20")
        wav.unlink()
        self.call("sound", "events.notify", {"kind": "reviews.updated"})
        self.assertEqual(wav.read_bytes()[8:12], b"WAVE")
        self.manage("disable", "sound")
        self.assertEqual(self.settings()["sound"], "off")
        self.assertEqual(self.settings()["notifier"], "finish-board")
        self.manage("new", "my-tone", "--kind", "sound")
        self.manage("enable", "--local", "my-tone")
        self.assertEqual(self.settings()["sound"], "my-tone")

    def test_optional_viewer(self):
        self.manage("enable", "inbox", "--embed")
        self.manage("enable", "review-sequence")
        self.assertNotIn("inbox_embed", self.settings())
        self.assertNotIn("review-sequence", self.settings()["ui_plugins"])
        self.assertIn("Inbox view embedded", self.manage("status"))
        self.assertTrue(self.settings()["extensions"]["review-sequence"])
        self.manage("enable", "inbox", "--refresh", "9")
        self.assertIn("Inbox view embedded", self.manage("status"))
        self.manage("disable", "review-sequence")
        self.assertFalse(self.settings()["extensions"]["review-sequence"])
        self.assertNotIn("inbox_embed", self.settings())
        self.assertNotIn("review-sequence", self.settings()["ui_plugins"])
        self.assertIn("Inbox view embedded", self.manage("status"))
        self.manage("enable", "inbox", "--standalone")
        self.assertNotIn("inbox_embed", self.settings())
        self.assertIn("Inbox view standalone", self.manage("status"))
        self.manage("enable", "reactions", "--embed", fail=True)

    @unittest.skipUnless(os.environ.get("CRIT_TEAM_BINARY"), "requires a built team binary")
    def test_ready_sound_without_inbox(self):
        binary = Path(os.environ["CRIT_TEAM_BINARY"]).resolve()

        def run(*args):
            return subprocess.run([binary, *args], env=self.env, cwd=self.home, text=True,
                                  capture_output=True, check=True, timeout=30)

        for name in ("afplay", "pw-play", "paplay", "aplay"):
            player = self.home / name
            player.write_text('#!/bin/sh\ncp "$1" "$HOME/ready.wav"\n')
            player.chmod(0o700)
        run("plugins", "disable", "inbox")
        run("plugins", "disable", "reactions")
        run("plugins", "enable", "finish-board")
        run("plugins", "enable", "sound", "25", "ready")
        try:
            run("demo")
            wav = self.home / "ready.wav"
            board = self.config.parent / "catalog/finish-board/data"
            for _ in range(60):
                if wav.exists() and wav.stat().st_size > 44 and list(board.glob("ready-*.json")):
                    break
                time.sleep(0.1)
            self.assertEqual(wav.read_bytes()[:4], b"RIFF")
            self.assertEqual(self.settings()["notifier"], "finish-board")
            ready, = board.glob("ready-*.json")
            event = json.loads(ready.read_text())
            self.assertEqual(event["kind"], "review.ready")
            self.assertTrue(event["card"]["id"])
            self.assertGreaterEqual(event["card"]["round"], 1)
        finally:
            run("stop", "--all")

    def test_permission_declarations_and_legacy_packages(self):
        for command in ("list", "check"):
            output = self.manage(command)
            self.assertIn("github (bundled) declares this access", output)
            self.assertIn("Read the selected Git repository", output)
            self.assertIn("User-configured external executable", output)
        self.assertFalse(self.config.exists())

        self.manage("new", "custom-guide")
        guide = self.catalog / "custom-guide"
        manifest = guide / "permissions.json"
        self.assertEqual(json.loads(manifest.read_text()), ["review_content"])
        manifest.write_text('["configured_files", "review_content"]')
        code = guide / "plugin.py"
        code.write_text("raise RuntimeError('plugin execution')\n" + code.read_text())
        for command in ("list", "check"):
            output = self.manage(command, "--local")
            self.assertIn("custom-guide (local) declares this access", output)
            self.assertIn("Files in a user-selected folder", output)
        output = self.manage("enable", "--local", "custom-guide")
        self.assertLess(output.index("Files in a user-selected folder"), output.index("Updated"))
        revision = Path(self.settings()["plugins"]["custom-guide"]["args"][3]).parent
        snapshot = json.loads((revision / "permissions.json").read_text())
        self.assertEqual(snapshot["access"], ["configured_files", "review_content"])
        self.assertEqual(set(snapshot["files"]), {"runner.py", "plugin.py"})

        manifest.unlink()
        self.assertIn("custom-guide (local) has undeclared access", self.manage("check", "--local"))
        self.assertIn("Actual access is unknown", self.manage("enable", "--local", "custom-guide"))
        self.assertFalse((revision / "permissions.json").exists())
        self.assertEqual(self.settings()["story_generator"], "custom-guide")

    def test_forgejo_local_copy_and_helper_validation(self):
        args = ("forgejo", "https://forge.example.org", "orchard/ledger", str(self.home))
        self.manage("enable", *args)
        self.assertIn("FORGEJO_TOKEN", self.settings()["plugins"]["forgejo"]["environment"])
        (self.catalog / "forgejo/permissions.json").unlink()
        self.manage("enable", "--local", *args)
        self.assertEqual(self.settings()["plugins"]["forgejo"]["environment"], [])
        before = self.config.read_bytes()
        (self.catalog / "forgejo/api.py").write_text("def broken(")
        self.manage("check", "--local", fail=True)
        self.manage("enable", "--local", *args, fail=True)
        self.manage("enable", "--local", "review-delivery", fail=True)
        self.assertEqual(self.config.read_bytes(), before)

    def test_invalid_permissions_leave_configuration_intact(self):
        self.manage("enable", "finish-board")
        before = self.config.read_bytes()
        manifest = self.catalog / "finish-board/permissions.json"
        for invalid in ('null', '[]', '{}', '["review_content", "review_content"]',
                        '["/example/private.repo"]', '["\\u001b[0m"]', '[true]'):
            manifest.write_text(invalid)
            for args in (("list",), ("check",), ("enable", "finish-board")):
                self.manage(args[0], "--local", *args[1:], fail=True)
            self.assertEqual(before, self.config.read_bytes())
        manifest.unlink()
        manifest.symlink_to(self.config)
        self.manage("enable", "--local", "finish-board", fail=True)
        self.assertEqual(before, self.config.read_bytes())

    def test_scaffold_and_check_without_execution(self):
        for kind in ("story_generator", "source", "notifier"):
            name = "custom-" + kind.replace("_", "-")
            created = self.manage("new", name, "--kind", kind)
            self.assertEqual("Crit renders your JSON" in created, kind != "notifier")
            self.manage("new", name, "--kind", kind, fail=True)
            self.assertIn(name, self.manage("check", "--local"))
        self.manage("enable", "--local", "custom-story-generator")
        self.assertIn("custom-story-generator", self.manage("status"))
        code = self.catalog / "custom-source" / "plugin.py"
        code.write_text("OPERATIONS = {}")
        self.manage("check", fail=True)

    def test_local_plugin_upgrades_on_explicit_enable(self):
        docs = self.home / "Notes"
        docs.mkdir()
        (docs / "hours.md").write_text("# Hours")
        self.manage("new", "my-docs", "--kind", "source")
        args = ("enable", "--local", "my-docs", docs)
        self.manage(*args)
        source = self.catalog / "my-docs" / "plugin.py"
        source.write_text(source.read_text().replace('"Document"', '"Reading list"'))
        self.assertEqual(self.call("my-docs", "reviews.list", {})[0]["kind"], "Document")
        self.manage(*args)
        self.assertEqual(self.call("my-docs", "reviews.list", {})[0]["kind"], "Reading list")
        self.assertEqual(self.settings()["sources"], ["my-docs"])
        self.manage(*args, "--watch", "3", fail=True)

    def test_old_local_sources_do_not_replace_working_profiles(self):
        for name, args in [("github", ["demo/library", self.home]), ("gitlab", ["gitlab.example.org", "42", self.home])]:
            self.manage("enable", name, *args)
            before = self.config.read_bytes()
            code = self.catalog / name / "plugin.py"
            code.write_text(code.read_text().replace("SUPPORTS_WATCH = True", ""))
            row = next(s for s in self.manage("list", "--local").splitlines() if s.startswith(name + " "))
            self.assertNotIn("--watch", row)
            self.manage("enable", "--local", name, *args, "--watch", "9", fail=True)
            self.assertEqual(self.config.read_bytes(), before)

    def test_list_during_local_edit(self):
        (self.catalog / "github" / "plugin.py").write_text("def unfinished(")
        lines = self.manage("list", "--local").splitlines()
        self.assertNotIn("--watch", next(row for row in lines if row.startswith("github ")))
        self.assertIn("--watch", next(row for row in lines if row.startswith("gitlab ")))
        self.manage("check", "--local", fail=True)
        self.manage("enable", "--local", "github", "demo/library", self.home, fail=True)
        self.assertFalse(self.config.exists())

    def test_discovery_and_conflicts(self):
        self.config.parent.mkdir(parents=True)
        self.config.write_text('{"reactions":{},"inbox_port":49100,"plugins":null,"sources":null}')
        custom = self.catalog / "my-guide"
        shutil.copytree(self.catalog / "file-guide", custom)
        (custom / "plugin.py").write_text('raise RuntimeError("only on invocation")\n' + (custom / "plugin.py").read_text())
        self.assertIn("my-guide", self.manage("list"))
        self.manage("enable", "my-guide")
        before = self.config.read_bytes()
        self.manage("enable", "file-guide", fail=True)
        self.manage("enable", "../documents", fail=True)
        self.manage("enable", "documents", self.home / "missing", fail=True)
        self.assertEqual(self.config.read_bytes(), before)
        self.manage("disable", "my-guide")
        self.manage("enable", "file-guide")
        self.assertEqual(self.settings()["story_generator"], "file-guide")
        self.assertEqual(self.settings()["reactions"], {})
        self.assertEqual(self.settings()["inbox_port"], 49100)
        self.assertEqual(self.config.stat().st_mode & 0o777, 0o600)
        self.config.write_text('{"plugins":{"documents":{"program":"/bin/false"}}}')
        before = self.config.read_bytes()
        self.manage("enable", "documents", self.home, fail=True)
        self.manage("disable", "documents", fail=True)
        self.assertEqual(self.config.read_bytes(), before)

    def test_profile_preserves_plugin_names_and_rejects_ambiguous_keys(self):
        self.config.parent.mkdir(parents=True)
        self.config.write_text('{"Sources":null,"Plugins":{"Other":{"program":"/bin/false","operations":["events.notify"]}},"Notifier":"Other"}')
        self.manage("enable", "documents", self.home)
        config = self.settings()
        self.assertEqual(config["sources"], ["documents"])
        self.assertIn("Other", config["plugins"])
        self.assertEqual(config["notifier"], "Other")
        self.assertNotIn("Sources", config)
        self.config.write_text('{"Sources":null,"sources":[]}')
        before = self.config.read_bytes()
        self.manage("enable", "documents", self.home, fail=True)
        self.assertEqual(self.config.read_bytes(), before)

    def test_documents_and_profile(self):
        docs = self.home / "Reading list"
        docs.mkdir()
        doc = docs / "hours.md"
        doc.write_text("Sunday")
        (docs / ".hidden.md").write_text("ok")
        (docs / "binary.txt").write_bytes(b"\xff")
        (docs / "link.txt").symlink_to(doc)
        self.manage("enable", "documents", docs)
        config = self.settings()
        config["plugins"]["documents"].update(timeout_seconds=19, environment=["DEMO_FLAG"])
        self.config.write_text(json.dumps(config))
        self.manage("enable", "documents", docs)
        self.assertEqual(self.settings()["plugins"]["documents"], config["plugins"]["documents"])
        self.assertEqual(self.settings()["sources"], ["documents"])
        shutil.rmtree(self.catalog)
        item, = self.call("documents", "reviews.list", {})
        ref = {"id": item["id"], "head": item["head"]}
        target = self.call("documents", "reviews.open", ref)
        self.assertTrue(item["own"] and target["own"])
        self.assertEqual(target["document"], str(doc))
        doc.write_text("Monday")
        self.call("documents", "reviews.open", ref, "revision_changed")

    def test_document_index_reuses_hashes_only_for_listing(self):
        docs = self.home / "Large docs"
        docs.mkdir()
        doc = docs / "spec.md"
        doc.write_bytes(b"a" * (2 << 20))
        handlers = runpy.run_path(str(self.catalog / "documents/plugin.py"), init_globals={"PluginError": ValueError})
        with patch("os.open", wraps=os.open) as opened:
            listing = handlers["listing"]
            item, = listing({}, self.home, str(docs))
            self.assertTrue(any(c.args[0] == doc for c in opened.call_args_list))
            opened.reset_mock()
            self.assertEqual(listing({}, self.home, str(docs)), [item])
            self.assertFalse(any(c.args[0] == doc for c in opened.call_args_list))
        doc.write_text("changed")
        self.assertNotEqual(listing({}, self.home, str(docs))[0]["head"], item["head"])
        with self.assertRaisesRegex(ValueError, "revision_changed"):
            handlers["open_review"](item, self.home, str(docs))

    def test_board_and_guide(self):
        with ThreadPoolExecutor(max_workers=2) as pool:
            list(pool.map(lambda name: self.manage("enable", name), ["finish-board", "file-guide"]))
        hunks = [{"file_path": path, "old_start": i} for i, path in enumerate(["a", "b", "a"])]
        guide = self.call("file-guide", "story.build", {
            "hunks": hunks, "base": "a"*40, "head": "b"*40, "scope_fingerprint": "scope", "title": "Demo"})
        self.assertEqual([c["hunk_refs"] for c in guide["chapters"]], [[hunks[0], hunks[2]], [hunks[1]]])
        event = {"card": {"id": "demo", "generation": "one", "round": 1, "title": "Hours\n[link](url)"},
                 "kind": "review.ready"}
        self.call("finish-board", "events.notify", event)
        event.update(kind="review.finished", verdict="approved")
        for _ in range(2):
            self.call("finish-board", "events.notify", event)
        state = self.config.parent / "catalog/finish-board/data"
        self.assertEqual(len(list(state.glob("*.json"))), 2)
        self.assertEqual((state / "decisions.md").read_text().count("approved"), 1)
        for generation, number in [("two", 1), ("one", 2)]:
            event["card"].update(generation=generation, round=number)
            self.call("finish-board", "events.notify", event)
        self.assertEqual((state / "decisions.md").read_text().count("approved"), 3)
        self.manage("disable", "finish-board")
        self.assertNotIn("notifier", self.settings())
        self.assertTrue((state / "decisions.md").exists())

    def test_github(self):
        repo = self.home / "Library"
        repo.mkdir()

        def git(*args):
            return subprocess.check_output(["git", *args], cwd=repo, env=self.env, text=True).strip()

        git("init", "--quiet", "--template=")
        git("remote", "add", "origin", "git@github.com:demo/library.git")
        for i in range(2):
            git("-c", "user.name=Demo", "-c", "user.email=demo@example.invalid", "commit", "-q",
                "--allow-empty", "-m", f"Demo {i}")
        info = dict(full_name="demo/library", id=33, ssh_url="git@github.com:demo/library.git",
                    clone_url="https://github.com/demo/library.git")
        row = dict(number=7, base=dict(repo=info, sha=git("rev-parse", "HEAD^")),
                   head=dict(sha=git("rev-parse", "HEAD")), state="open", user=dict(id=9), draft=False,
                   requested_reviewers=[dict(id=2)], title="Sunday hours", updated_at="2025-01-01T10:00:00Z")
        root = dict(id=45, body="Which day?", path="hours.py", line=3, side="LEFT", user=dict(login="reader"),
                    commit_id=row["head"]["sha"])
        responses = {"user": dict(id=2), "repos/demo/library": info, "repos/demo/library/pulls/7": row,
                     "repos/demo/library/pulls?state=open&per_page=100&page=1":
                         [row, dict(row, requested_reviewers=[]), dict(row, draft=True), dict(row, user=dict(id=2))],
                     "repos/demo/library/pulls/7/comments?per_page=100&page=1":
                         [dict(root, id=48, in_reply_to_id=45, body="Sunday"), root,
                          dict(root, id=49, commit_id="a"*40)]}
        fake = self.home / "gh"
        fake.write_text(f"#!{sys.executable}\n" + """
import sys, json, pathlib
assert sys.argv[1:4] == ['api', '--hostname', 'github.com'] and len(sys.argv) == 5
print(json.dumps(json.loads(pathlib.Path(__file__).with_suffix('.json').read_text())[sys.argv[4]]))
""")
        fake.chmod(0o700)
        fake.with_suffix(".json").write_text(json.dumps(responses))
        self.manage("enable", "github", "demo/..", repo, fail=True)
        self.manage("enable", "github", "demo/library", repo)
        card, = self.call("github", "reviews.list", {})
        self.assertEqual(card["id"], "33-7")
        target = self.call("github", "reviews.open", card)
        self.assertEqual(target["base"], row["base"]["sha"])
        thread, stale = target["discussions"]
        self.assertEqual((thread["side"], stale["side"]), ("old", ""))
        self.assertEqual([m["body"] for m in thread["messages"]], ["Which day?", "Sunday"])
        self.assertEqual((thread["line"], stale["line"]), (3, 0))
        self.call("github", "reviews.open", dict(card, id="42-7"), "wrong_target")
        self.call("github", "reviews.open", dict(card, head="b"*40), "revision_changed")
        cmd = ("enable", "github", "demo/library", repo)
        for value in ["0", "-1", "3?x", "1/2", "12345678901"]:
            self.manage(*cmd, "--watch", value, fail=True)
        detail = "repos/demo/library/pulls/7"
        own = dict(row, requested_reviewers=[], user=dict(id=2))
        responses[detail] = own
        fake.with_suffix(".json").write_text(json.dumps(responses))
        self.call("github", "reviews.open", card, "revision_changed")
        self.manage(*cmd, "--watch", "7")
        responses[detail] = dict(row, requested_reviewers=[])
        fake.with_suffix(".json").write_text(json.dumps(responses))
        other, = self.call("github", "reviews.list", {})
        self.assertFalse(other["own"])
        self.assertFalse(self.call("github", "reviews.open", other)["own"])
        responses[detail] = own
        fake.with_suffix(".json").write_text(json.dumps(responses))
        watched, = self.call("github", "reviews.list", {})
        self.assertEqual(watched["kind"], "Watched PR")
        self.assertFalse(card["own"])
        self.assertTrue(watched["own"])
        self.assertEqual(self.call("github", "reviews.open", watched), dict(target, own=True))
        self.call("github", "reviews.open", dict(watched, id="33-8"), "wrong_target")
        self.call("github", "reviews.open", dict(watched, head="b"*40), "revision_changed")
        for change in [dict(draft=True), dict(state="closed"), dict(number=8), dict(base=dict(repo=dict(id=55), sha="a"*40))]:
            responses[detail] = dict(own, **change)
            fake.with_suffix(".json").write_text(json.dumps(responses))
            self.assertEqual(self.call("github", "reviews.list", {}), [])
            self.call("github", "reviews.open", watched, "revision_changed")
        self.manage(*cmd)
        responses[detail] = row
        del responses["repos/demo/library/pulls/7/comments?per_page=100&page=1"]
        fake.with_suffix(".json").write_text(json.dumps(responses))
        fallback = self.call("github", "reviews.open", card)
        self.assertEqual(fallback["head"], card["head"])
        self.assertIn("notice", fallback["discussions"][0])
        row["base"]["sha"] = "b"*40
        fake.with_suffix(".json").write_text(json.dumps(responses))
        self.call("github", "reviews.open", card, "fetch_commits")
        git("remote", "set-url", "origin", "git@github.com:demo/other.git")
        self.call("github", "reviews.list", {}, "project_mismatch")

    def test_gitlab(self):
        origin = "git@gitlab.example.org:demo/library.git"
        repo = self.home / "library"
        subprocess.check_call(["git", "init", "-q", repo], env=self.env)
        subprocess.check_call(["git", "-C", repo, "remote", "add", "origin", origin], env=self.env)
        fake = self.home / "glab"
        fake.write_text("""#!/usr/bin/env python3
import sys, json, os
from pathlib import Path
assert os.environ["XDG_CONFIG_HOME"] == str(Path.home() / "test config")
assert sys.argv[1:4] == ['api', '--hostname', 'gitlab.example.org'] and len(sys.argv) == 5
print(json.dumps(json.loads((Path.home() / 'api.json').read_text())[sys.argv[4]]))
""")
        fake.chmod(0o700)
        row = dict(target_project_id=42, source_project_id=42, state="opened", draft=False,
                   author={"id": 2}, reviewers=[{"id": 1}], title="Sunday", updated_at="2026-01-01T10:00:00Z",
                   web_url="https://gitlab.example.org/demo/library/-/merge_requests/2")
        parent = dict(row, iid=1, source_branch="hours", target_branch="main", sha="b"*40)
        child = dict(row, iid=2, source_branch="sunday", target_branch="hours", sha="c"*40)
        path = "projects/42/merge_requests"
        api = {
            "user": {"id": 1},
            "projects/42": {"id": 42, "default_branch": "main", "ssh_url_to_repo": origin, "http_url_to_repo": "", "path_with_namespace": "demo/library"},
            path + "?state=opened&scope=all&reviewer_id=1&per_page=100&page=1": [
                parent, child, dict(child, draft=True), dict(child, reviewers=[]), dict(child, author={"id": 1})],
            path + "/1": dict(parent, diff_refs={"base_sha": "a"*40, "head_sha": "b"*40}),
            path + "/2": dict(child, diff_refs={"base_sha": "b"*40, "head_sha": "c"*40}),
            path + "/2/discussions?per_page=100&page=1": [
                {"notes": [{"id": note_id, "body": "Check hours", "author": {"username": "reviewer"},
                            "position": {"head_sha": sha, "base_sha": "b"*40,
                                         "new_line": 6, "new_path": "hours.md"}}]}
                for note_id, sha in [(8, "d"*40), (9, "c"*40)]],
        }
        fixture = self.home / "api.json"
        fixture.write_text(json.dumps(api))
        self.manage("enable", "gitlab", "gitlab.example.org", "42", repo)
        self.assertTrue(self.settings()["plugins"]["gitlab"]["include_scope"])
        self.assertIn("XDG_CONFIG_HOME", self.settings()["plugins"]["gitlab"]["environment"])
        previous = self.settings()
        plugin = previous["plugins"]["gitlab"]
        del plugin["include_scope"]
        del plugin["environment"], plugin["timeout_seconds"]
        plugin.update(Environment=["DEMO_FLAG"], Timeout_Seconds=28)
        self.config.write_text(json.dumps(previous))
        self.manage("enable", "gitlab", "gitlab.example.org", "42", repo)
        upgraded = self.settings()["plugins"]["gitlab"]
        self.assertEqual(upgraded["environment"], ["DEMO_FLAG", "XDG_CONFIG_HOME"])
        self.assertEqual(upgraded["timeout_seconds"], 28)
        self.assertNotIn("Environment", upgraded)
        self.assertNotIn("Timeout_Seconds", upgraded)
        self.assertTrue(upgraded["include_scope"])
        cmd = ("enable", "gitlab", "gitlab.example.org", "42", repo)
        self.manage(*cmd, "--watch", "2")
        detail = path + "/2"
        original = api[detail]
        api[detail] = dict(original, reviewers=[], author={"id": 2})
        fixture.write_text(json.dumps(api))
        other, = self.call("gitlab", "reviews.list", {})
        self.assertFalse(other["own"])
        self.assertFalse(self.call("gitlab", "reviews.open", other)["own"])
        api[detail] = dict(original, reviewers=[], author={"id": 1})
        fixture.write_text(json.dumps(api))
        watched, = self.call("gitlab", "reviews.list", {})
        self.assertFalse(watched["has_stack"])
        self.assertEqual(watched["kind"], "Watched MR")
        self.assertTrue(watched["own"])
        opened = self.call("gitlab", "reviews.open", watched)
        self.assertTrue(opened["own"])
        self.assertEqual(opened["title"], watched["title"])
        self.assertEqual(opened["base"], "b"*40)
        self.call("gitlab", "reviews.open", dict(watched, id=watched["id"][:-1]+"1"), "wrong_target")
        self.call("gitlab", "reviews.open", dict(watched, scope="stack"), "stack_changed")
        self.call("gitlab", "reviews.open", dict(watched, head="a"*40), "revision_changed")
        for change in [dict(iid=1), dict(draft=True), dict(state="merged"), dict(target_project_id=43)]:
            api[detail] = dict(original, **change)
            fixture.write_text(json.dumps(api))
            self.assertEqual(self.call("gitlab", "reviews.list", {}), [])
            self.call("gitlab", "reviews.open", watched, "revision_changed")
        api[detail] = original
        fixture.write_text(json.dumps(api))
        self.manage(*cmd)
        first, second = self.call("gitlab", "reviews.list", {})
        if os.environ.get("CRIT_TEAM_BINARY"):
            cli = Path(os.environ["CRIT_TEAM_BINARY"]).resolve()
            result = json.loads(subprocess.check_output([cli, "team", "list"], env=self.env, cwd=repo))
            self.assertEqual({card["id"] for card in result["reviews"]}, {first["id"], second["id"]})
        self.assertFalse(first["has_stack"])
        self.assertTrue(second["has_stack"])
        enriched = self.call("gitlab", "reviews.list", {"size_hints": True})
        self.assertEqual(enriched[1]["parent_id"], first["id"])
        self.assertEqual(enriched[1]["parent_head"], first["head"])
        second["scope"] = "stack"
        target = self.call("gitlab", "reviews.open", second)
        self.assertEqual((target["base"], target["full_base"]), ("b"*40, "a"*40))
        self.assertEqual(target["discussions"][0]["messages"][0]["body"], "Check hours")
        self.call("gitlab", "reviews.open", dict(second, head="d"*40), "revision_changed")
        stale, current = target["discussions"]
        self.assertEqual((stale["side"], current["side"]), ("", "new"))
        self.assertEqual((stale["path"], stale["line"]), ("", 0))
        self.assertTrue(stale["url"].endswith("#note_8"))
        self.assertEqual((current["path"], current["line"]), ("hours.md", 6))
        api[path + "/1"]["sha"] = "e"*40
        fixture.write_text(json.dumps(api))
        self.assertNotIn("parent_id", self.call("gitlab", "reviews.list", {"size_hints": True})[1])
        self.call("gitlab", "reviews.open", second, "stack_changed")
        layer = dict(second, scope="layer")
        self.assertEqual(self.call("gitlab", "reviews.open", layer)["base"], "b"*40)
        api[path + "/1"]["sha"] = "b"*40
        child["diff_refs"] = {"base_sha": "d"*40}
        fixture.write_text(json.dumps(api))
        self.assertFalse(self.call("gitlab", "reviews.list", {})[1]["has_stack"])
        child["diff_refs"] = {"base_sha": "b"*40}
        del api[path + "/2/discussions?per_page=100&page=1"]
        fixture.write_text(json.dumps(api))
        self.assertTrue(self.call("gitlab", "reviews.list", {})[1]["has_stack"])
        fallback = self.call("gitlab", "reviews.open", second)
        self.assertEqual(fallback["full_base"], "a"*40)
        self.assertIn("notice", fallback["discussions"][0])
        parent["target_branch"] = "not-assigned"
        fixture.write_text(json.dumps(api))
        self.assertFalse(self.call("gitlab", "reviews.list", {})[1]["has_stack"])
        self.call("gitlab", "reviews.open", second, "stack_changed")
        api[path + "/2"]["diff_refs"]["head_sha"] = "f"*40
        fixture.write_text(json.dumps(api))
        self.call("gitlab", "reviews.open", layer, "revision_changed")
        api[path + "/2"]["diff_refs"]["head_sha"] = "c"*40
        api[path + "/2"]["reviewers"] = []
        fixture.write_text(json.dumps(api))
        self.call("gitlab", "reviews.open", second, "revision_changed")
        api["projects/42"]["ssh_url_to_repo"] = "other"
        fixture.write_text(json.dumps(api))
        self.call("gitlab", "reviews.list", {}, "project_mismatch")


if __name__ == "__main__":
    unittest.main()
