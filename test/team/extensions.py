"""Run CRIT_TEAM_BINARY=/path/to/crit-team python3 -B test/team/extensions.py.
No external providers, accounts, browser, or user profile are used.
"""
import json
import os
from pathlib import Path
import signal
import subprocess as sp
import tempfile
import unittest
from urllib.parse import urlparse, parse_qs
from urllib.request import build_opener, ProxyHandler, Request

ROOT = Path(__file__).resolve().parents[2]


class Profiles(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        home = self.home = Path(tmp.name).resolve()
        self.binary = str(Path(os.environ["CRIT_TEAM_BINARY"]).resolve())
        self.env = dict(HOME=str(home), PATH=os.environ["PATH"], LANG="en_US.UTF-8",
                        GIT_CONFIG_NOSYSTEM="1", CRIT_NO_UPDATE_CHECK="1", CRIT_NO_INTEGRATION_CHECK="1")
        self.addCleanup(self.cli, "stop", "--all")
        self.git("init", "-q", "-b", "main")
        self.commit("First")
        self.git("switch", "-qc", "feature")
        self.commit("Second")

    def git(self, *args):
        return sp.check_output(["git", "-c", "user.name=Demo", "-c", "user.email=demo@example.invalid", *args],
                               env=self.env, cwd=self.home, text=True, timeout=20).strip()

    def commit(self, text):
        (self.home / "demo.py").write_text(f"value = '{text}'\n")
        self.git("add", "demo.py")
        self.git("commit", "-qm", text)

    def cli(self, *args, fail=False):
        result = sp.run([self.binary, *args], env=self.env, cwd=self.home, capture_output=True, timeout=40, text=True)
        self.assertEqual(result.returncode == 0, not fail, result.stderr)
        return result.stdout.strip()

    def call(self, url, route, data=None):
        address = urlparse(url)
        token = (parse_qs(address.query).get("key") or parse_qs(address.fragment)["key"])[0]
        request = Request(f"http://127.0.0.1:{address.port}" + route,
                          headers={"Authorization": "Bearer " + token, "Content-Type": "application/json"},
                          data=json.dumps(data).encode() if data is not None else None)
        with build_opener(ProxyHandler({})).open(request, timeout=20) as res:
            return res.read()

    def test_profiles_and_rounds(self):
        self.assertEqual(len(self.cli("plugins", "check").splitlines()), 22)
        registry = json.loads((ROOT / "plugins/extensions.json").read_text())
        provider = self.home / "example-provider"
        provider.write_text("""#!/usr/bin/env python3
import sys,json
req=json.load(sys.stdin)
key='review_drafts' if req['operation']=='review.suggest' else 'chapters'
print(json.dumps(dict(id=req['id'],version=1,data={key:[]})))
""")
        provider.chmod(0o700)
        for name in registry:
            args = [str(provider)] if name in ("visual-diff", "ai-review") else []
            self.cli("plugins", "enable", name, *args)
        self.cli("plugins", "profile", "minimal")
        self.cli("inbox", "--port", "0", fail=True)
        url = self.cli("open", "main", "HEAD")
        cfg = json.loads(self.call(url, "/api/team/config"))
        self.assertTrue(cfg["minimal"])
        self.assertFalse(cfg["can_guide"] or cfg["workflow"] or cfg.get("reactions") or cfg.get("packages"))
        self.assertEqual(self.call(url, "/api/team/guide", {}), b"")
        self.assertTrue(json.loads(self.call(url, "/api/finish", {}))["approved"])
        self.cli("plugins", "profile", "configured")
        self.commit("Third")
        url = self.cli("open", "main", "HEAD")
        self.assertIn("view=story", url)
        cfg = json.loads(self.call(url, "/api/team/config"))
        self.assertEqual(set(cfg["packages"]), {"review-shortcuts", "review-analytics"})
        for name in cfg["packages"]:
            self.assertTrue(self.call(url, "/api/team/extensions/" + name))
        self.assertTrue(self.call(url, "/api/team/activity", {"seconds": 9}))
        self.assertEqual(json.loads(self.cli("analytics"))["active_seconds"], 9)
        card = json.loads(self.call(url, "/api/team/card"))
        key = json.loads(self.cli("workflow", "start", "--session", card["id"]))["key"]

        def workflow(action, *args):
            return json.loads(self.cli("workflow", action, key, *args))

        self.assertEqual(workflow("pause")["status"], "paused")
        self.assertEqual(workflow("wait")["status"], "paused")
        self.assertEqual(workflow("resume")["status"], "waiting")
        self.assertEqual(workflow("wait", "--wait", "20ms")["status"], "waiting")
        self.call(url, "/api/comments", {"body": "Check the example", "author": "Reviewer"})
        self.assertFalse(json.loads(self.call(url, "/api/finish", {}))["approved"])
        receipt = workflow("wait")["receipt"]
        self.assertEqual(receipt["head"], card["head"])
        self.assertFalse(receipt["result"]["approved"])
        self.cli("plugins", "disable", "agent-workflow")
        self.cli("workflow", "status", key, fail=True)
        self.cli("plugins", "enable", "agent-workflow")
        self.assertEqual(workflow("status")["status"], "finished")
        self.commit("Fourth")
        self.assertGreaterEqual(json.loads(self.cli("analytics"))["finished"], 2)
        self.cli("plugins", "disable", "incremental-review")
        self.cli("open", "--since", card["head"], "main", "HEAD", fail=True)
        self.cli("plugins", "enable", "incremental-review")
        followup = self.cli("open", "--since", card["head"], "main", "HEAD")
        self.assertIn("Check the example", self.call(followup, "/api/comments").decode())
        self.assertGreaterEqual(len(json.loads(self.call(followup, "/api/story"))["chapters"]), 1)
        self.assertEqual(workflow("status")["receipt"], receipt)
        for name in registry:
            self.cli("plugins", "disable", name)
        self.cli("analytics", fail=True)
        self.cli("plugins", "enable", "review-analytics")
        self.assertEqual(json.loads(self.cli("analytics"))["active_seconds"], 9)

    def test_delivery_source_is_pinned_and_requires_confirmation(self):
        origin = "https://github.com/demo/library.git"
        self.git("remote", "add", "origin", origin)
        base = self.git("rev-parse", "main")
        head = self.git("rev-parse", "HEAD")
        # No network requests. Fail on any unrecognised API call.
        fake = self.home / "gh"
        fake.write_text("""#!/usr/bin/env python3
import json,sys
from pathlib import Path
assert sys.argv[1:4] == ['api', '--hostname', 'github.com']
endpoint = sys.argv[4]
home = Path.home()
if '--method' in sys.argv:
    assert endpoint == 'repos/demo/library/pulls/7/reviews'
    payload=json.load(sys.stdin)
    assert payload['commit_id'] == 'HEAD_SHA'
    assert not (home / 'sent').exists()
    (home / 'sent').write_text(json.dumps(payload))
    print('{"id":42}')
elif endpoint == 'user':
    print('{"id":2,"login":"reviewer"}')
elif endpoint == 'repos/demo/library':
    print('{"id":8,"full_name":"demo/library","ssh_url":"unused","clone_url":"URL_VALUE"}')
elif endpoint == 'repos/demo/library/pulls/7':
    print('{"number":7,"title":"Review","updated_at":"2026-01-01T10:00:00Z","user":{"id":3},"state":"open","draft":false,"base":{"sha":"BASE_SHA","repo":{"id":8,"full_name":"demo/library"}},"head":{"sha":"HEAD_SHA"}}')
else:
    assert '/files' in endpoint or '/comments' in endpoint
    print('[]')
""".replace("URL_VALUE", origin).replace("HEAD_SHA", head).replace("BASE_SHA", base))
        fake.chmod(0o700)
        self.env["PATH"] = str(self.home) + os.pathsep + os.environ["PATH"]
        self.cli("plugins", "enable", "github", "demo/library", str(self.home), "--watch", "7")
        self.cli("plugins", "enable", "review-delivery")
        inbox = sp.Popen([self.binary, "inbox", "--port", "0"], env=self.env, cwd=self.home, stdout=sp.PIPE, text=True)
        try:
            url = inbox.stdout.readline().strip()
            row = json.loads(self.call(url, "/api/reviews"))["reviews"][0]
            args = dict(plugin=row["plugin"], id=row["id"], head=row["head"], scope="layer")
            link = json.loads(self.call(url, "/api/open", args))["url"]
            self.assertIn("review-delivery", json.loads(self.call(link, "/api/team/config"))["packages"])
            self.call(link, "/api/comments", dict(body="Check output", author="Reviewer"))
            self.call(link, "/api/comments", dict(body="Internal draft", author="Reviewer", agent_only=True))
            payload = dict(event="comment", message="Review notes")
            plan = json.loads(self.call(link, "/api/team/delivery/delivery.preview", payload))
            self.assertNotIn("Internal draft", json.dumps(plan))
            self.assertFalse((self.home / "sent").exists())
            payload.update(confirmation=plan["confirmation"])
            sent = json.loads(self.call(link, "/api/team/delivery/delivery.send", payload))
            self.assertTrue(sent["sent"])
            self.assertIn("Check output", (self.home / "sent").read_text())
            self.assertNotIn("Internal draft", (self.home / "sent").read_text())
        finally:
            inbox.send_signal(signal.SIGINT)
            inbox.wait(timeout=10)
            inbox.stdout.close()

    def test_launcher_is_opt_in(self):
        launcher = self.home / "local launcher"
        launcher.write_text('#!/bin/sh\nprintf "%s" "$1"\n')
        launcher.chmod(0o700)
        self.cli("workflow", "launch", "demo", fail=True)
        self.cli("plugins", "enable", "agent-workflow", str(launcher))
        self.assertEqual(self.cli("workflow", "launch", "demo"), "demo")
        self.cli("plugins", "disable", "agent-workflow")
        self.cli("workflow", "launch", "demo", fail=True)

    def test_inbox_and_agent_guide(self):
        inbox = sp.Popen([self.binary, "inbox", "--port", "0"], env=self.env, cwd=self.home,
                         stdout=sp.PIPE, text=True)
        try:
            url = inbox.stdout.readline().strip()
            card = json.loads(self.cli("open", "--json", "main", "HEAD"))
            guide = ["team", "guide", "--session", card["id"]]
            draft = json.loads(self.cli(*guide, "--export"))
            draft["story"]["prologue"]["title"] = "Example"
            path = self.home / "guide.json"
            path.write_text(json.dumps({key: draft[key] for key in ("story", "revision")}))
            self.cli(*guide, "--apply", str(path))
            rows = json.loads(self.call(url, "/api/reviews"))["reviews"]
            row = next(item for item in rows if item["id"] == card["id"])
            self.assertEqual(row["agent_guide"], "ready")
            self.assertEqual(json.loads(self.call(row["url"], "/api/story"))["prologue"]["title"], "Example")
            self.assertTrue(json.loads(self.call(row["url"], "/api/finish", {}))["approved"])
        finally:
            inbox.send_signal(signal.SIGINT)
            inbox.wait(timeout=10)
            inbox.stdout.close()


if __name__ == "__main__":
    unittest.main()
