"""Run CRIT_TEAM_BINARY=/path/to/crit-team python3 -B test/team/extensions.py.
No external providers, accounts, browser, or user profile are used.
"""
import json
import os
from pathlib import Path
import signal
import subprocess as sp
import tempfile
import time
import unittest
from urllib.error import HTTPError
from urllib.parse import urlparse, parse_qs
from urllib.request import build_opener, ProxyHandler, Request

ROOT = Path(__file__).resolve().parents[2]


class ProfileFixture(unittest.TestCase):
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

    def call(self, url, route, data=None, method=None):
        address = urlparse(url)
        token = (parse_qs(address.query).get("key") or parse_qs(address.fragment)["key"])[0]
        request = Request(f"http://127.0.0.1:{address.port}" + route,
                          headers={"Authorization": "Bearer " + token, "Content-Type": "application/json"}, method=method,
                          data=json.dumps(data).encode() if data is not None else None)
        with build_opener(ProxyHandler({})).open(request, timeout=20) as res:
            return res.read()


class Profiles(ProfileFixture):
    def test_profiles_and_rounds(self):
        checked = {row.split()[1] for row in self.cli("plugins", "check").splitlines() if row.startswith("OK ")}
        self.assertEqual(checked, {p.parent.name for p in (ROOT / "plugins").glob("*/plugin.json")})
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
            args = [str(provider)] if name in ("visual-diff", "ai-review", "auto-review") else []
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
        self.assertEqual(set(cfg["packages"]), {"review-shortcuts", "review-analytics", "review-editor"})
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
elif '/comments' in endpoint:
    print(json.dumps([dict(id=11, body='<img src="bad"> Check the old value', path='demo.py',
                           line=1, side='LEFT', commit_id='HEAD_SHA', user=dict(login='author'))]))
else:
    assert '/files' in endpoint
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
            if os.environ.get("CRIT_TEAM_DELIVERY_UI") == "1":
                script = Path(__file__).with_name("delivery-ui.mjs")
                sp.run(["node", str(script), "github"], input=link, text=True, timeout=90, check=True)
                self.assertIn("Check output", (self.home / "sent").read_text())
                self.assertNotIn("Internal draft", (self.home / "sent").read_text())
                return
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

    def test_gitlab_disconnect_during_review_and_recovery(self):
        origin = "git@gitlab.example.org:demo/library.git"
        self.git("remote", "add", "origin", origin)
        base, head = self.git("rev-parse", "main"), self.git("rev-parse", "HEAD")
        # A local glab substitute supports read-only calls. Dropping every call
        # also exercises errors from the two concurrent project checks.
        glab = self.home / "glab"
        glab.write_text("""#!/usr/bin/env python3
import json, sys
from pathlib import Path
assert sys.argv[1:4] == ['api', '--hostname', 'gitlab.example.org'] and len(sys.argv) == 5
home = Path.home()
if (home / 'offline').exists():
    sys.exit(1)
print(json.dumps(json.loads((home / 'responses.json').read_text())[sys.argv[4]]))
""")
        glab.chmod(0o700)
        self.env["PATH"] = str(self.home) + os.pathsep + os.environ["PATH"]
        responses = {
            "user": {"id": 2},
            "projects/42": dict(id=42, path_with_namespace="demo/library", default_branch="main",
                                ssh_url_to_repo=origin, http_url_to_repo="https://gitlab.example.org/demo/library.git"),
            "projects/42/merge_requests/17": dict(
                iid=17, target_project_id=42, source_project_id=42, state="opened", draft=False,
                author={"id": 1}, reviewers=[{"id": 2}], sha=head, title="Hours",
                source_branch="feature", target_branch="main", updated_at="2026-01-01T10:00:00Z",
                diff_refs=dict(base_sha=base, head_sha=head)),
            "projects/42/merge_requests/17/discussions?per_page=100&page=1": [],
        }

        def serve():
            (self.home / "responses.json").write_text(json.dumps(responses))

        serve()
        self.cli("plugins", "enable", "gitlab", "gitlab.example.org", "42", str(self.home), "--watch", "17")

        def start():
            proc = sp.Popen([self.binary, "inbox", "--port", "0"], env=self.env, cwd=self.home,
                            stdout=sp.PIPE, text=True)
            return proc, proc.stdout.readline().strip()

        def stop(proc):
            proc.send_signal(signal.SIGINT)
            proc.wait(timeout=10)
            proc.stdout.close()

        inbox, url = start()
        try:
            row, = json.loads(self.call(url, "/api/reviews"))["reviews"]
            args = dict(plugin=row["plugin"], id=row["id"], head=head, scope="layer")
            link = json.loads(self.call(url, "/api/open", args))["url"]
            card = json.loads(self.call(link, "/api/team/card"))
            key = json.loads(self.cli("workflow", "start", "--session", card["id"]))["key"]
            (self.home / "offline").touch()
            self.call(link, "/api/comments", dict(body="Cover closing time", author="Reviewer"))
            stop(inbox)
            inbox, url = start()
            listed = json.loads(self.call(url, "/api/reviews"))
            self.assertIn("check_glab", str(listed.get("errors")))
            item, = [r for r in listed["reviews"] if r["id"] == card["id"]]
            self.assertEqual(item["head"], head)
            self.assertIn("Cover closing time", self.call(item["url"], "/api/comments").decode())
            self.assertEqual(json.loads(self.cli("workflow", "wait", key, "--wait", "20ms"))["status"], "waiting")
            self.assertFalse(json.loads(self.call(link, "/api/finish", {}))["approved"])
            receipt = json.loads(self.cli("workflow", "wait", key))["receipt"]
            self.assertEqual(receipt["head"], head)
            self.assertIn("Cover closing time", json.dumps(receipt["result"]["comments"]))
            (self.home / "offline").unlink()
            self.commit("Third")
            mr = responses["projects/42/merge_requests/17"]
            mr["sha"] = mr["diff_refs"]["head_sha"] = self.git("rev-parse", "HEAD")
            serve()
            listed = json.loads(self.call(url, "/api/reviews"))
            self.assertFalse(listed.get("errors"))
            self.assertTrue(any(r.get("head") == mr["sha"] for r in listed["reviews"]))
            with self.assertRaises(HTTPError) as error:
                self.call(url, "/api/open", args)
            with error.exception as response:
                self.assertEqual(response.code, 409)
                self.assertIn("revision_changed", response.read().decode())
            self.assertEqual(json.loads(self.cli("workflow", "status", key))["receipt"], receipt)
        finally:
            stop(inbox)

    def test_story_question_and_accepted_answer(self):
        agent = self.home / "answer"
        agent.write_text("#!/bin/sh\ngrep -q 'Why this value?' || exit 1\necho 'The value is Second.'\n")
        agent.chmod(0o700)
        config = self.home / ".config/crit-team/config.json"
        config.parent.mkdir(parents=True, exist_ok=True)
        config.write_text(json.dumps({"agent_cmd": str(agent)}))
        link = self.cli("open", "main", "HEAD")
        first = json.loads(self.call(link, "/api/team/card"))
        note = json.loads(self.call(link, "/api/comments", dict(body="Why this value?", story_ref="overview")))
        question = dict(id=note["id"], body=note["body"], round=first["round"], last="")
        def rejected(route, data, status):
            with self.assertRaises(HTTPError) as error:
                self.call(link, route, data)
            with error.exception as response:
                self.assertEqual(response.code, status)
        def private():
            entry, = json.loads(self.call(link, "/api/comments"))
            return entry.get("agent_only", False)
        rejected("/api/team/ask", question, 403)
        self.assertFalse(private())
        self.cli("privacy", "allow", ".")
        self.cli("stop", "--all")
        link = self.cli("open", "main", "HEAD")
        self.assertTrue(json.loads(self.call(link, "/api/team/config"))["ask_agent"])
        key = json.loads(self.cli("workflow", "start", "--session", first["id"]))["key"]
        command = agent.read_text()
        agent.write_text("#!/bin/sh\nexit 1\n")
        def wait_question(expected):
            for _ in range(250):
                card = json.loads(self.call(link, "/api/team/card"))
                if card.get("agent_job") == expected:
                    return card
                time.sleep(.02)
            self.fail(f"Question status did not reach {expected}")
        self.call(link, "/api/team/ask", question)
        wait_question("retry")
        self.assertTrue(private())
        self.cli("stop", "--all")
        link = self.cli("open", "main", "HEAD")
        self.assertTrue(private())
        self.assertEqual(json.loads(self.call(link, "/api/team/card")).get("agent_turns", 0), 0)
        # No client is connected while the command waits on this file.
        agent.write_text(command.replace("grep -q", 'while [ ! -e "$HOME/release" ]; do sleep .02; done\ngrep -q'))
        self.call(link, "/api/team/ask", question)
        wait_question("pending")
        self.assertTrue(private())
        rejected("/api/team/ask", question, 409)
        rejected("/api/finish", {}, 409)
        (self.home / "release").touch()
        self.assertEqual(wait_question(None)["agent_turns"], 1)
        self.cli("stop", "--all")
        link = self.cli("open", "main", "HEAD")
        self.assertEqual(json.loads(self.call(link, "/api/session"))["agent_turns"], 1)
        self.assertEqual(json.loads(self.cli("workflow", "wait", key, "--wait", "20ms"))["status"], "waiting")
        rejected("/api/team/ask", question, 409)
        route = "/api/review-comment/" + note["id"]
        self.call(link, route + "/resolve", dict(resolved=True), method="PUT")
        rejected(route + "/replies", dict(body="Reworded"), 404)
        saved, = json.loads(self.call(link, "/api/comments"))
        answer, = saved["replies"]
        self.assertTrue(answer["agent_answer"] and saved["agent_only"] and saved["resolved"])
        self.assertEqual(answer["agent_turns"], 1)
        self.assertEqual(answer["body"], "The value is Second.")
        file_route = "/api/file/comments?path=demo.py"
        for private in (False, True):
            line = json.loads(self.call(link, file_route, dict(body=note["body"], start_line=1, end_line=1,
                                                              agent_only=private)))
            payload = dict(question, path="demo.py", id=line["id"], agent_turns=1)
            if not private:
                rejected("/api/team/ask", payload, 409)
                continue
            rejected("/api/team/ask", dict(payload, agent_turns=0), 409)
            self.call(link, "/api/team/ask", payload)
            self.assertEqual(wait_question(None)["agent_turns"], 2)
            entry = next(t for t in json.loads(self.call(link, file_route)) if t["id"] == line["id"])
            self.assertTrue(entry["replies"][0]["agent_answer"])
        self.call(link, "/api/comments", dict(body="A separate outstanding question"))
        self.call(link, "/api/finish", {})
        receipt = json.loads(self.cli("workflow", "wait", key, "--wait", "1s"))["receipt"]
        self.assertEqual(receipt["round"], first["round"])
        self.assertEqual(receipt["agent_turns"], 2)
        closed = json.loads(self.call(link, "/api/team/config"))
        self.assertFalse(closed["ask_agent"])
        self.assertEqual(closed["ask_closed_round"], first["round"])
        self.cli("stop", "--all")
        self.commit("Third")
        link = self.cli("open", "--since", first["head"], "main", "HEAD")
        def thread():
            return next(t for t in json.loads(self.call(link, "/api/comments")) if t["id"] == saved["id"])
        self.assertTrue(thread()["resolved"])
        self.assertEqual(thread()["replies"][0]["body"], answer["body"])
        card = json.loads(self.call(link, "/api/team/card"))
        guide = ["team", "guide", "--session", card["id"]]
        draft = json.loads(self.cli(*guide, "--export"))
        update = dict(thread_id=saved["id"], reply_id=answer["id"], from_head=first["head"],
                      path="demo.py", diff_line="+value = 'Third'", claim="value is Second",
                      reason="The assignment now uses Third.", body="The value is Third.")
        path = self.home / "draft.json"
        for change in (dict(from_head="stale"), dict(path="other.py"), dict(diff_line="+unrelated"),
                       dict(diff_line="-value = 'Third'"), dict(diff_line="+value = 'Second'"),
                       dict(claim="never said"), dict(body=answer["body"]), dict(reason=""), dict(reply_id="wrong")):
            path.write_text(json.dumps(dict(draft, reply_updates=[dict(update, **change)])))
            self.cli(*guide, "--apply", str(path), fail=True)
            self.assertTrue(thread()["resolved"])
        path.write_text(json.dumps(dict(draft, reply_updates=[update, update])))
        self.cli(*guide, "--apply", str(path), fail=True)
        self.assertTrue(thread()["resolved"])
        path.write_text(json.dumps(dict(draft, reply_updates=[update])))
        self.cli(*guide, "--apply", str(path))
        self.assertFalse(thread().get("resolved", False))
        self.assertEqual(json.loads(self.call(link, "/api/team/card")).get("agent_turns", 0), 0)
        self.assertEqual([r["body"] for r in thread()["replies"]], [answer["body"], update["body"]])
        self.call(link, route + "/resolve", dict(resolved=True), method="PUT")
        self.cli("stop", "--all")
        link = self.cli("open", "--since", first["head"], "main", "HEAD")
        self.assertTrue(thread()["resolved"])
        self.assertEqual(len(thread()["replies"]), 2)

    def test_agent_restart_keeps_open_discussion_and_separates_finished_round(self):
        def card(url):
            return json.loads(self.call(url, "/api/team/card"))

        def identity(item):
            return tuple(item[k] for k in ("id", "generation", "round", "base", "head"))

        link = self.cli("open", "main", "HEAD")
        first = card(link)
        key = json.loads(self.cli("workflow", "start", "--session", first["id"]))["key"]
        self.call(link, "/api/comments", dict(body="Keep the existing thread", author="Reviewer"))
        self.cli("stop", "--all")
        restored = self.cli("open", "main", "HEAD")
        self.assertEqual(identity(card(restored)), identity(first))
        self.assertIn("Keep the existing thread", self.call(restored, "/api/comments").decode())
        self.assertEqual(json.loads(self.cli("workflow", "wait", key, "--wait", "20ms"))["status"], "waiting")
        self.assertFalse(json.loads(self.call(restored, "/api/finish", {}))["approved"])
        self.cli("stop", "--all")
        receipt = json.loads(self.cli("workflow", "wait", key))["receipt"]
        self.assertEqual(receipt["generation"], first["generation"])
        self.assertFalse(receipt["result"]["approved"])
        self.commit("Corrected")
        following = self.cli("open", "--since", first["head"], "main", "HEAD")
        second = card(following)
        self.assertNotEqual(identity(second), identity(first))
        self.assertEqual(second["head"], self.git("rev-parse", "HEAD"))
        self.assertIn("Keep the existing thread", self.call(following, "/api/comments").decode())
        self.assertEqual(json.loads(self.cli("workflow", "status", key))["receipt"], receipt)

    def test_second_round_same_range_keeps_its_own_key_after_restart(self):
        link = self.cli("open", "main", "HEAD")
        first = json.loads(self.call(link, "/api/team/card"))
        key = json.loads(self.cli("workflow", "start", "--session", first["id"]))["key"]
        self.call(link, "/api/comments", dict(body="Check the condition", author="Reviewer"))
        self.call(link, "/api/finish", {})
        receipt = json.loads(self.cli("workflow", "wait", key))["receipt"]
        self.cli("stop", "--all")

        # Continue the finished range, then interrupt the new round before Finish.
        command = receipt["result"]["next_command"].split()
        self.assertEqual(command[:3], ["crit-team", "--session", first["id"]])
        proc = sp.Popen([self.binary, *command[1:], "--no-open"], env=self.env, cwd=self.home,
                        stdout=sp.DEVNULL, stderr=sp.DEVNULL)
        try:
            deadline = time.monotonic() + 15
            while time.monotonic() < deadline:
                rows = json.loads(self.cli("team", "list"))["reviews"]
                second = next((row for row in rows if row["id"] == first["id"]
                               and row["round"] == first["round"] + 1), None)
                if second:
                    break
                time.sleep(0.1)
            else:
                self.fail("second round did not start")
            self.assertNotEqual(second["generation"], first["generation"])
            second_key = json.loads(self.cli("workflow", "start", "--session", first["id"]))["key"]
            self.cli("stop", "--all")
        finally:
            if proc.poll() is None:
                proc.terminate()
            proc.wait(timeout=10)

        restored = self.cli("open", "main", "HEAD")
        current = json.loads(self.call(restored, "/api/team/card"))
        for field in ("id", "round", "generation", "base", "head"):
            self.assertEqual(current[field], second[field], field)
        waiting = json.loads(self.cli("workflow", "wait", second_key, "--wait", "20ms"))
        self.assertEqual(waiting["status"], "waiting")
        self.assertNotIn("receipt", waiting)
        self.call(restored, "/api/finish", {})
        saved = json.loads(self.cli("workflow", "wait", second_key, "--wait", "2s"))["receipt"]
        self.assertEqual(saved["round"], second["round"])
        self.assertEqual(saved["generation"], second["generation"])
        self.assertEqual(json.loads(self.cli("workflow", "status", key))["receipt"], receipt)

    def test_restored_round_cannot_finish_another_range(self):
        middle = self.git("rev-parse", "HEAD")
        self.commit("Third")
        self.cli("open", "main", "HEAD")
        self.cli("stop", "--all")
        restored = self.cli("open", "main", "HEAD")
        card = json.loads(self.call(restored, "/api/team/card"))
        key = json.loads(self.cli("workflow", "start", "--session", card["id"]))["key"]

        def focus(base, head):
            self.call(restored, "/api/focus", dict(kind="range", base_sha=base, head_sha=head))

        def reject_other_range(base, head):
            focus(base, head)
            self.cli("workflow", "start", "--session", card["id"], fail=True)
            with self.assertRaises(HTTPError) as error:
                self.call(restored, "/api/finish?feedback=chat", {})
            with error.exception as response:
                self.assertEqual(response.code, 409)
                self.assertIn("original commit range", json.load(response)["error"])

        reject_other_range(card["base"], middle)
        focus(card["base"], card["head"])
        self.assertEqual(json.loads(self.cli("workflow", "wait", key, "--wait", "20ms"))["status"], "waiting")
        self.call(restored, "/api/finish?feedback=chat", {})
        receipt = json.loads(self.cli("workflow", "wait", key, "--wait", "2s"))["receipt"]
        for base, head in [(card["base"], middle), (middle, card["head"])]:
            reject_other_range(base, head)
            self.assertEqual(json.loads(self.cli("workflow", "status", key))["receipt"], receipt)
            self.assertEqual(len(list(self.home.rglob("team-finish/" + card["id"] + "/*.json"))), 1)
        self.cli("stop", "--all")
        reopened = self.cli("open", "main", "HEAD")
        finished = json.loads(self.call(reopened, "/api/team/card"))
        self.assertEqual(finished["state"], "finished")
        self.assertEqual(finished["generation"], receipt["generation"])
        self.assertEqual(finished["head"], receipt["head"])

    def test_state_directory_symlink_preserves_open_round(self):
        state = self.home / "state"
        state.mkdir()
        link = self.home / "state-link"
        link.symlink_to(state, target_is_directory=True)
        self.env["XDG_STATE_HOME"] = str(link)
        first = json.loads(self.cli("open", "--json", "main", "HEAD"))
        key = json.loads(self.cli("workflow", "start", "--session", first["id"]))["key"]
        self.cli("stop", "--all")
        restored = self.cli("open", "main", "HEAD")
        self.assertEqual(json.loads(self.cli("workflow", "wait", key, "--wait", "20ms"))["status"], "waiting")
        self.call(restored, "/api/finish", {})
        receipt = json.loads(self.cli("workflow", "wait", key, "--wait", "2s"))["receipt"]
        self.assertEqual(receipt["generation"], first["generation"])

    def test_failed_finish_write_keeps_open_key(self):
        url = self.cli("open", "main", "HEAD")
        card = json.loads(self.call(url, "/api/team/card"))
        key = json.loads(self.cli("workflow", "start", "--session", card["id"]))["key"]
        manifest, = self.home.rglob("reviews/" + card["id"] + "/review.json")
        receipts = manifest.parents[2] / "team-finish" / card["id"]
        receipts.mkdir(parents=True, exist_ok=True)
        receipts.chmod(0o500)
        try:
            if os.access(receipts, os.W_OK):
                self.skipTest("current user bypasses directory write restrictions")
            with self.assertRaises(HTTPError) as error:
                self.call(url, "/api/finish", {})
            with error.exception as response:
                self.assertEqual(response.code, 500)
                self.assertIn(b"Could not save this review result", response.read())
        finally:
            receipts.chmod(0o700)
        self.cli("stop", "--all")
        restored = self.cli("open", "main", "HEAD")
        self.assertEqual(json.loads(self.cli("workflow", "wait", key, "--wait", "20ms"))["status"], "waiting")
        self.call(restored, "/api/finish", {})
        result = json.loads(self.cli("workflow", "wait", key, "--wait", "2s"))["receipt"]
        self.assertEqual(result["generation"], card["generation"])
        self.assertEqual(result["head"], card["head"])

    def test_pruned_finish_does_not_rebind_an_old_key(self):
        url = self.cli("open", "main", "HEAD")
        first = json.loads(self.call(url, "/api/team/card"))
        key = json.loads(self.cli("workflow", "start", "--session", first["id"]))["key"]
        self.call(url, "/api/finish", {})
        self.cli("stop", "--all")
        path, = self.home.rglob("team-finish/" + first["id"] + "/*.json")
        expired = time.time() - 3 * 86400
        os.utime(path, (expired, expired))
        removed = json.loads(self.cli("team", "cleanup", "--days", "1", "--force"))
        self.assertEqual(removed["receipts"], 1)
        new_url = self.cli("open", "main", "HEAD")
        fresh = json.loads(self.call(new_url, "/api/team/card"))
        self.assertEqual(first["id"], fresh["id"])
        self.assertNotEqual(first["generation"], fresh["generation"])
        self.call(new_url, "/api/finish", {})
        self.assertNotIn("receipt", json.loads(self.cli("workflow", "status", key)))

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
            key = json.loads(self.cli("workflow", "start", "--session", card["id"]))["key"]
            self.cli("stop", "--all")
            reopened = json.loads(self.cli("open", "--json", "main", "HEAD"))
            self.assertEqual(reopened, card)
            rows = json.loads(self.call(url, "/api/reviews"))["reviews"]
            row, = [r for r in rows if r["id"] == card["id"]]
            self.assertEqual(row["agent_guide"], "ready")
            self.assertEqual(json.loads(self.call(row["url"], "/api/story"))["prologue"]["title"], "Example")
            self.assertTrue(json.loads(self.call(row["url"], "/api/finish", {}))["approved"])
            reply = json.loads(self.cli("workflow", "wait", key, "--wait", "1s"))
            self.assertEqual(reply["receipt"]["generation"], card["generation"])
            self.assertTrue(reply["receipt"]["result"]["approved"])
        finally:
            inbox.send_signal(signal.SIGINT)
            inbox.wait(timeout=10)
            inbox.stdout.close()


if __name__ == "__main__":
    unittest.main()
