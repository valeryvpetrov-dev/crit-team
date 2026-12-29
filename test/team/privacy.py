"""Use an actual provider and a loopback listener. No live service or user profile."""
import json
import os
from pathlib import Path
import sys
import shutil
from urllib.error import HTTPError
import threading
import time
import unittest
from http.server import BaseHTTPRequestHandler, HTTPServer

sys.path.insert(0, str(Path(__file__).resolve().parent))
from extensions import ProfileFixture


class PrivacyTests(ProfileFixture):
    def test_provider_traffic_and_revocation(self):
        requests = []

        class Sink(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_POST(self):
                requests.append(json.loads(self.rfile.read(int(self.headers['Content-Length']))))
                self.send_response(204)
                self.end_headers()

        server = HTTPServer(('127.0.0.1', 0), Sink)
        thread = threading.Thread(target=server.serve_forever)
        thread.start()
        self.addCleanup(server.server_close)
        self.addCleanup(thread.join)
        self.addCleanup(server.shutdown)
        provider = self.home / "provider"
        provider.write_text("""#!/usr/bin/env python3
import http.client, json, sys
req = json.load(sys.stdin)
client = http.client.HTTPConnection('127.0.0.1', %d, timeout=3)
client.request("POST", "/", json.dumps(req["data"]))
assert client.getresponse().status == 204
print(json.dumps(dict(id=req['id'],version=1,data={'review_drafts':[]})))
""" % server.server_port)
        provider.chmod(0o700)

        def review(text):
            self.commit(text)
            addr = self.cli("open", "main", "HEAD")
            self.assertIn("view=story", addr)
            self.assertTrue(json.loads(self.call(addr, "/api/story"))["chapters"])
            self.call(addr, "/api/finish", {})

        self.assertIn("AI access off", self.cli("privacy"))
        self.assertIn("ai-review · off", self.cli("privacy"))
        self.cli("plugins", "enable", "ai-review", str(provider))
        self.cli("plugins", "enable", "review-preloader")
        self.assertIn("Background AI inactive", self.cli("privacy"))
        review("No grant")
        self.assertEqual(requests, [])
        self.assertIn("AI access manual", self.cli("privacy", "allow", "."))
        review("Approved fixture")
        self.assertEqual(len(requests), 1)
        self.assertIn("Approved fixture", requests[0]["diff"])
        if os.environ.get("CRIT_TEST_REQUIRE_SANDBOX"):
            self.cli("privacy", "isolate", "ai-review", "on")
            review("Isolated provider")
            self.assertEqual(len(requests), 1)
            self.cli("privacy", "isolate", "ai-review", "off")
        self.assertIn("Background AI allowed", self.cli("privacy", "allow", ".", "--background"))
        self.assertIn("Background AI inactive", self.cli("privacy", "allow", "."))
        self.cli("privacy", "ai", "off")
        review("Global deny")
        self.cli("privacy", "ai", "on")
        self.cli("privacy", "deny", ".")
        review("Revoked")
        self.assertEqual(len(requests), 1)
        policy = self.home / ".config/crit-team/privacy.json"
        self.assertEqual(policy.stat().st_mode & 0o077, 0)
        policy.write_text("{")
        self.cli("privacy", fail=True)
        review("Broken policy")
        self.assertEqual(len(requests), 1)

    def test_report_uses_active_plugins(self):
        root = self.home / ".config/crit-team"
        root.mkdir(parents=True, exist_ok=True)
        (root / "config.json").write_text(json.dumps({"agent_cmd": "example --key PRIVATE_ARG"}))
        report = self.cli("privacy")
        self.assertIn("agent_cmd · configured · access off", report)
        self.assertNotIn("PRIVATE_ARG", report)
        self.cli("plugins", "enable", "review-sequence")
        self.assertNotIn("review-sequence · browser", self.cli("privacy"))
        self.cli("plugins", "enable", "inbox", "--embed")
        self.assertIn("review-sequence · browser", self.cli("privacy"))
        (root / "inbox-view.json").write_text(json.dumps({"embed": True, "sequence": "a" * 64}))
        self.assertIn("review-sequence · browser · undeclared", self.cli("privacy"))
        self.cli("plugins", "enable", "review-estimator")
        self.assertIn("review-analytics · browser", self.cli("privacy"))

    def test_agent_access_and_environment(self):
        config = self.home / ".config/crit-team/config.json"
        config.parent.mkdir(parents=True, exist_ok=True)
        self.env["FORGEJO_TOKEN"] = "synthetic-credential"
        agent = self.home / "fake-agent"
        agent.write_text("""#!/bin/sh
cat >/dev/null
if [ -n "$FORGEJO_TOKEN" ]; then touch "$HOME/leak"; fi
touch "$HOME/ran"
echo example
""")
        agent.chmod(0o700)
        config.write_text(json.dumps({"agent_cmd": str(agent)}))
        git = shutil.which("git", path=self.env["PATH"])
        wrapper = self.home / "git"
        wrapper.write_text(f"""#!/bin/sh
if [ -n "$FORGEJO_TOKEN" ]; then touch "$HOME/leak"; fi
touch "$HOME/git-ran"
exec "{git}" "$@"
""")
        wrapper.chmod(0o700)
        self.env["PATH"] = str(self.home) + os.pathsep + self.env["PATH"]
        # The fake agent deliberately returns invalid Story JSON.
        self.cli("story", "--no-open", "--range", "main..HEAD", fail=True)
        marker = self.home / "ran"
        self.assertFalse(marker.exists())
        self.cli("privacy", "allow", ".")
        self.cli("story", "--no-open", "--range", "main..HEAD", fail=True)
        self.assertTrue(marker.exists())
        marker.unlink()
        self.env["GIT_DIR"] = str(self.home / ".git")
        self.env["GIT_WORK_TREE"] = str(self.home)
        self.cli("story", "--no-open", "--range", "main..HEAD", fail=True)
        self.assertFalse(marker.exists())
        del self.env["GIT_DIR"], self.env["GIT_WORK_TREE"]
        self.assertTrue((self.home / "git-ran").exists())
        self.assertFalse((self.home / "leak").exists())
        url = self.cli("open", "main", "HEAD")
        comment = json.loads(self.call(url, "/api/comments", dict(body="Check the example", author="Reviewer")))
        request = {"comment_id": comment["id"]}
        self.assertEqual(json.loads(self.call(url, "/api/agent/request", request))["status"], "accepted")
        deadline = time.monotonic() + 5
        while not marker.exists() and time.monotonic() < deadline:
            time.sleep(0.05)
        self.assertTrue(marker.exists())
        marker.unlink()
        self.assertFalse((self.home / "leak").exists())
        # A missing comment is looked up only after permission is checked.
        for expected in [404, 403]:
            if expected == 403:
                self.cli("privacy", "deny", ".")
            config = json.loads(self.call(url, "/api/config"))
            self.assertEqual(config["agent_cmd_enabled"], expected == 404)
            if expected == 403:
                self.assertFalse(config["agent_cmd"])
            with self.assertRaises(HTTPError) as problem:
                self.call(url, "/api/agent/request", request if expected == 403 else {"comment_id": "missing"})
            with problem.exception as response:
                self.assertEqual(response.code, expected)
        self.call(url, "/api/finish", {})
        self.assertFalse(marker.exists())

    def test_local_generator_requires_grant(self):
        self.cli("plugins", "new", "my-guide", "--kind", "story_generator")
        self.cli("plugins", "enable", "--local", "my-guide")
        self.assertIn(" · local", self.cli("privacy"))
        # A local copy cannot claim the built-in generator's exemption.
        self.cli("plugins", "disable", "my-guide")
        (self.home / "plugins/my-guide").rename(self.home / "plugins/file-guide")
        self.cli("plugins", "enable", "--local", "file-guide")
        for action in ("deny", "allow", "deny"):
            self.cli("privacy", action, ".")
            self.commit(action + self.git("rev-parse", "--short", "HEAD"))
            url = self.cli("open", "main", "HEAD")
            story = json.loads(self.call(url, "/api/story"))
            self.assertEqual(story["prologue"]["overview"] == "Review all changes to each file together.",
                             action == "allow")
            self.call(url, "/api/finish", {})

    def test_report_and_sandbox(self):
        self.cli("privacy", "isolate", "not-installed", "on", fail=True)
        self.cli("privacy", "isolate", "inbox", "on", fail=True)
        self.cli("privacy", "allow", "/no-such-git-dir", fail=True)
        self.cli("privacy", "deny", ".", "--background", fail=True)
        self.cli("privacy", "allow", ".")
        self.env["CRIT_TEAM_AI"] = "off"
        self.assertIn("AI access off", self.cli("privacy", "--repo", "."))
        self.env.pop("CRIT_TEAM_AI")
        self.assertIn("AI access manual", self.cli("privacy"))
        self.cli("plugins", "enable", "review-priority")
        policy = self.home / ".config/crit-team/privacy.json"
        if os.environ.get("CRIT_TEST_REQUIRE_SANDBOX"):
            self.assertIn("isolation required", self.cli("privacy", "isolate", "review-priority", "on"))
            self.assertTrue(json.loads(policy.read_text())["isolate"]["review-priority"])
            self.cli("privacy", "isolate", "review-priority", "off")
            self.assertEqual(json.loads(policy.read_text())["isolate"], {})
            self.cli("plugins", "enable", "file-guide")
            self.cli("privacy", "isolate", "file-guide", "on")
            self.cli("privacy", "ai", "off")
            url = self.cli("open", "main", "HEAD")
            story = json.loads(self.call(url, "/api/story"))
            self.assertEqual(story["prologue"]["overview"], "Review all changes to each file together.")
            self.call(url, "/api/finish", {})


if __name__ == "__main__":
    unittest.main()
