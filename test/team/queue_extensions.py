"""Offline protocol tests for Inbox extensions and synthetic source replies."""
import json
from pathlib import Path
import runpy
import shutil
import subprocess
import sys
import tempfile
import unittest

CATALOG = Path(__file__).resolve().parents[2] / "plugins"
FINISH = "2026-03-02T10:00:00Z"
REPLY = "2026-03-02T11:00:00Z"
REVIEW = dict(id="sample", state="assigned", plugin="demo", started_at=REPLY, head="b" * 40)
ROUND = dict(id="0123456789ab", source_id="sample", state="finished", plugin="demo", started_at=FINISH,
             generation="2026-03-02T09:00:00Z", round=1, verdict="approved", head="b" * 40)


class TestQueue(unittest.TestCase):
    def setUp(self):
        root = tempfile.TemporaryDirectory()
        self.addCleanup(root.cleanup)
        self.root = Path(root.name)

    def call(self, name, request, operation="queue.update", error=None):
        folder = self.root / name
        folder.mkdir(exist_ok=True)
        for file in ("runner.py", "plugin.py"):
            src = CATALOG if file == "runner.py" else CATALOG / ("review-" + name)
            shutil.copyfile(src / file, folder / file)
        envelope = dict(version=1, id="case", operation=operation, data=request)
        response = json.loads(subprocess.check_output(
            [sys.executable, "-I", "-B", str(folder / "runner.py"), str(folder)],
            input=json.dumps(envelope).encode(), cwd=folder, timeout=5))
        self.assertEqual(response.get("error", {}).get("code"), error)
        return response.get("data")

    def test_followup(self):
        for card, reason in [
            (REVIEW, "quiet"), (dict(REVIEW, activity_at=FINISH), "quiet"),
            (dict(REVIEW, activity_at=REPLY), "reply"), (dict(REVIEW, head="c"*40), "revision"),
            (dict(REVIEW, followup="unknown"), "unknown"),
        ]:
            with self.subTest(reason=reason):
                result = self.call("followup", {"reviews": [ROUND, card]})
                self.assertEqual(result["items"], [{"index": 1, "followup": reason}])
        for prior in (dict(ROUND, plugin="other"), dict(ROUND, stack=True), dict(ROUND, source_id="other")):
            self.assertEqual(self.call("followup", {"reviews": [prior, REVIEW]})["items"], [])

    def test_priority_and_preloader(self):
        rows = [dict(ROUND, head="a"*40), dict(REVIEW, manual=True), dict(REVIEW, followup="reply"),
                dict(REVIEW, priority=1), dict(REVIEW, has_delta=True), dict(REVIEW, own=True),
                dict(REVIEW, preparation="ready", priority=3)]
        updates = self.call("priority", {"reviews": rows})["items"]
        self.assertEqual(updates, [{"index": 2, "reason": "reply", "priority": 3},
                                   {"index": 4, "reason": "revision", "priority": 2}])
        jobs = self.call("preloader", {"reviews": rows})["items"]
        self.assertEqual(jobs, [dict(index=2, prepare=True), dict(index=4, prepare=True)])
        self.assertEqual(self.call("preloader", {"reviews": [ROUND, REVIEW]})["items"], [])

    def test_verified_dependency_and_short_review(self):
        module = runpy.run_path(str(CATALOG / "gitlab/plugin.py"), init_globals={"PluginError": RuntimeError})
        project = module["Project"]
        project.__init__ = lambda self, *args: None
        project.project, project.prefix, project.uid = 42, "42", 1
        project.label, project.watch, project.root = "demo", None, "main"
        def change(iid, source, target, head, base):
            return dict(iid=iid, source_project_id=42, source_branch=source, target_branch=target,
                        sha=head, diff_refs=dict(head_sha=head, base_sha=base), title="Example",
                        updated_at="2099-01-01T10:00:00Z", author={"id": 2}, changes_count="2")
        parent = change(1, "first", "main", "b"*40, "a"*40)
        child = change(2, "second", "first", "c"*40, "b"*40)
        project.reviews = lambda self: [parent, child]
        project.revision = lambda self, iid, sha: ([parent, child][iid-1], "a"*40)
        rows = module["listing"]({"size_hints": True}, self.root)
        self.assertEqual(rows[0]["blocks"], 1)
        for card in rows:
            card["state"] = "assigned"
        rows.append(dict(rows[1], estimate_minutes=20))
        reasons = [item["reason"] for item in self.call("priority", {"reviews": rows})["items"]]
        self.assertEqual(reasons, ["blocking", "quick", "assigned"])
        child["diff_refs"] = {}
        self.assertNotIn("blocks", module["listing"]({"size_hints": True}, self.root)[0])

    def test_analytics_idempotent(self):
        for number in [1, 2]:
            event = dict(session=ROUND["id"], generation=ROUND["generation"], round=number, seconds=17)
            self.call("analytics", event, "activity.record")
        for _ in range(2):
            result = self.call("analytics", {"reviews": [ROUND, REVIEW]})
            self.assertEqual(result["items"], [{"index": 0, "seconds": 17}])
        report = self.call("analytics", {}, "activity.report")
        self.assertEqual(report, dict(active_seconds=34, sessions=2, finished=1,
                                      approved=1, changes_requested=0, discussed=0))
        self.call("analytics", dict(event, seconds=31), "activity.record", "invalid_seconds")

    def test_estimator_per_profile(self):
        request = {"reviews": [REVIEW, dict(REVIEW, files=25, lines=1000)]}
        normal, large = self.call("estimator", request)["items"]
        self.assertLess(normal["minutes"], large["minutes"])
        for number in range(1, 6):
            event = dict(session=ROUND["id"], generation=ROUND["generation"], round=number, seconds=30)
            self.call("estimator", event, "activity.record")
        done = [dict(ROUND, round=number) for number in range(1, 6)]
        estimate, = self.call("estimator", {"reviews": done + [REVIEW]})["items"]
        self.assertLess(estimate["minutes"], normal["minutes"])
        self.root = self.root / "second"
        self.root.mkdir()
        self.assertEqual(self.call("estimator", request)["items"][0], normal)

    @unittest.skipUnless(shutil.which("node"), "requires Node")
    def test_sampler_ignores_background_and_stops_at_finish(self):
        script = """
        const assert = require('node:assert/strict');
        const vm = require('node:vm');
        const fs = require('node:fs');
        const window = new EventTarget();
        let now = 0, tick = null, seconds = 0;
        let focused=true;
        const document = {hidden:false, hasFocus:() => focused};
        window.setInterval = fn => { tick = fn; return 42; };
        window.clearInterval = id => { assert.equal(id, 42); tick = null; };
        window.critExtension = (operation, payload) => {
          assert.equal(operation, 'activity');
          assert.deepEqual(Object.keys(payload), ['seconds']);
          seconds += payload.seconds;
          return Promise.resolve();
        };
        vm.runInNewContext(fs.readFileSync(process.argv[1], 'utf8'),
            {window, document, AbortController, performance:{now: () => now}});
        function advance(n) { for (let i=0; i<n; i++) { now += 1000; tick?.(); } }
        advance(90);
        assert.equal(seconds, 60);
        window.dispatchEvent(new Event('keydown'));
        focused=false;
        window.dispatchEvent(new Event('blur'));
        advance(20);
        assert.equal(seconds, 60);
        focused=true;
        document.hidden=true;
        window.dispatchEvent(new Event('visibilitychange'));
        advance(20);
        assert.equal(seconds, 60);
        document.hidden=false;
        window.dispatchEvent(new Event('focus'));
        advance(7);
        window.dispatchEvent(new Event('crit-team-finished'));
        assert.equal(seconds, 67);
        assert.equal(tick, null);
        window.dispatchEvent(new Event('focus'));
        advance(90);
        window.dispatchEvent(new Event('blur'));
        assert.equal(seconds, 67);
        window.dispatchEvent(new Event('crit-team-round-started'));
        advance(15);
        assert.equal(seconds, 82);
        window.dispatchEvent(new Event('crit-team-finished'));
        advance(30);
        assert.equal(seconds, 82);
        """
        subprocess.run(["node", "-e", script, str(CATALOG / "review-analytics" / "plugin.js")],
                       check=True, timeout=5, cwd=self.root)

    def test_source_activity_requires_prior_and_other_author(self):
        for name in ("github", "gitlab"):
            with self.subTest(name=name):
                plugin = runpy.run_path(str(CATALOG / name / "plugin.py"), init_globals={"PluginError": RuntimeError})
                project = plugin["Project"]
                project.__init__ = lambda self, *args: None
                project.project, project.prefix, project.uid = 42, "42", 1
                project.label, project.watch, project.endpoint = "demo", 2, "projects/42"
                head = "b" * 40
                project.reviews = lambda self: [dict(
                    number=2, iid=2, draft=False, state="open", title="Example", updated_at=REPLY,
                    base={"repo": {"id": 42}}, head={"sha": head}, user={"id": 2}, author={"id": 2}, sha=head)]
                project.selected = lambda self, row: True
                project.pages = lambda *_: self.fail("unexpected discussion request")
                listing = plugin["listing"]
                self.assertNotIn("activity_at", listing({}, self.root)[0])
                since = {"followup": {"42-2": FINISH}}
                def note(uid):
                    return {"created_at": REPLY, "user": {"id": uid}, "author": {"id": uid}}
                for user in [1, 2]:
                    project.pages = lambda *_: [note(user)] if name == "github" else [{"notes": [note(user)]}]
                    row, = listing(since, self.root)
                    self.assertEqual(row.get("activity_at"), REPLY if user == 2 else None)
                def unavailable(*args):
                    raise RuntimeError("unavailable")
                project.pages = unavailable
                self.assertEqual(listing(since, self.root)[0]["followup"], "unknown")


if __name__ == "__main__":
    unittest.main()
