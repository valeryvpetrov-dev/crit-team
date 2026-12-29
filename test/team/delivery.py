"""Install the delivery plugin in an empty profile. PATH contains only fake forge CLIs."""
from concurrent.futures import ThreadPoolExecutor
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch
import runpy

PLUGINS = Path(__file__).resolve().parents[2] / "plugins"
HEAD, BASE = "b" * 40, "a" * 40
GH = "repos/demo/library/pulls/7"
GL = "projects/42/merge_requests/7"
FAKE = r'''
import json
from pathlib import Path
import sys

home = Path.home()
fixture = json.loads((home / "fixture").read_text())
cli, command, host_flag, host, endpoint, *options = sys.argv
assert command == "api" and host_flag == "--hostname"
assert host == ("github.com" if Path(cli).name == "gh" else "gitlab.example.org")
if options:
    method = "PUT" if endpoint.endswith("/" + "d"*40) else "POST"
    assert options == ["--method", method, "--header", "Content-Type: application/json", "--input", "-"]
    with (home / "posts").open("a") as out:
        payload = json.load(sys.stdin)
        print(json.dumps([endpoint, payload]), file=out)
    if "/discussions/" in endpoint and endpoint.endswith("/notes"):
        notes = fixture[endpoint[:-6]]["notes"]
        notes.append({"id": 91, "body": payload["body"], "author": {"username": "reviewer"}})
        if fixture.get("race"):
            notes.append({"id": 92, "body": "Wait", "author": {"username": "author"}})
        (home / "fixture").write_text(json.dumps(fixture))
        print(json.dumps({"id": 91}))
    if fixture.get("advance_line") and endpoint.endswith("/discussions"):
        fixture[endpoint.rsplit("/", 1)[0]]["sha"] = "e" * 40
        (home / "fixture").write_text(json.dumps(fixture))
    if fixture.get("fail") == endpoint:
        sys.exit("Synthetic failure")
    if fixture.get("advance") and endpoint.endswith("/notes"):
        fixture[endpoint[:-6]]["sha"] = "e" * 40
        (home / "fixture").write_text(json.dumps(fixture))
else:
    print(json.dumps(fixture[endpoint]))
'''


class Delivery(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        home = self.home = Path(temp.name).resolve()
        self.env = {"HOME": str(home), "PATH": str(home), "XDG_CONFIG_HOME": str(home / "config")}
        for cli in ("gh", "glab"):
            (home / cli).write_text(f"#!{sys.executable}\n" + FAKE)
            (home / cli).chmod(0o700)
        for file in ("runner.py", "manage.py", "extensions.json", "permission-labels.json"):
            shutil.copyfile(PLUGINS / file, home / file)
        shutil.copytree(PLUGINS / "review-delivery", home / "review-delivery")
        shutil.copytree(PLUGINS / "forgejo", home / "forgejo")
        subprocess.run([sys.executable, "-I", home / "manage.py", "enable", "review-delivery"],
                       check=True, capture_output=True, env=self.env, cwd=home)
        settings = json.loads((home / "config/crit-team/team.json").read_text())
        self.assertTrue(settings["extensions"]["review-delivery"])
        revision = settings["ui_plugins"]["review-delivery"]
        self.assertEqual((home / "config/crit-team/catalog/review-delivery" / revision / "plugin.js").read_bytes(),
                         (PLUGINS / "review-delivery/plugin.js").read_bytes())
        plugin = settings["plugins"]["review-delivery"]
        self.command = [plugin["program"], *plugin["args"]]
        self.state = Path(plugin["args"][4])
        self.assertEqual(set(plugin["operations"]), {"delivery.preview", "delivery.send"})
        self.fixture = {
            "user": {"id": 12, "login": "reviewer", "username": "reviewer"},
            GH: {"base": {"repo": {"id": 42, "full_name": "demo/library"}, "sha": BASE},
                 "head": {"sha": HEAD}, "number": 7, "state": "open", "draft": False, "user": {"id": 13}},
            GH + "/files?per_page=100": [{"filename": "book.go", "patch": "@@ -1,2 +1,3 @@\n first\n-second\n+new\n+last"}],
            GL: {"target_project_id": 42, "iid": 7, "state": "opened", "draft": False, "author": {"id": 13},
                 "sha": HEAD, "diff_refs": {"head_sha": HEAD, "base_sha": BASE, "start_sha": "c" * 40}},
            GL + "/draft_notes": [],
            GL + "/diffs?per_page=100": [{"old_path": "old.go", "new_path": "book.go",
                                          "diff": "@@ -1,2 +1,3 @@\n first\n-second\n+new\n+last"}],
        }
        self.data = {"event": "comment", "message": "Public summary", "review": {},
                     "target": dict(provider="github", host="github.com", project="demo/library", project_id=42,
                                    number=7, head=HEAD, base=BASE)}
        (home / "posts").touch()

    def gitlab(self):
        self.data["target"].update(provider="gitlab", host="gitlab.example.org", project="")

    def posts(self):
        return list(map(json.loads, (self.home / "posts").read_text().splitlines()))

    def request(self, operation):
        request = {"version": 1, "id": "test", "operation": "delivery." + operation, "data": self.data}
        return json.loads(subprocess.check_output(self.command, cwd=self.home, env=self.env,
                                                 input=json.dumps(request).encode()))

    def call(self, operation="preview", error=None):
        (self.home / "fixture").write_text(json.dumps(self.fixture))
        response = self.request(operation)
        self.assertEqual(response.get("error", {}).get("code"), error, response)
        if error is None and operation == "preview":
            self.data["confirmation"] = response["data"]["confirmation"]
        return response.get("data")

    def test_forgejo_local_deadline_vs_uncertain_send(self):
        handle = runpy.run_path(str(PLUGINS / "review-delivery/plugin.py"),
                                init_globals={"PluginError": ValueError})["handle"]
        state = self.home
        data = {"target": {}, "event": "approve", "review": {}}

        class Fake:
            key = "deadline"
            gitlab = False
            forgejo = True
            failure = "forgejo_timeout"

            def verify(self, _):
                return {"user_id": 1}

            def publish_forgejo(self, _):
                raise ValueError(self.failure)

        def compose(*_):
            return {"event": "approve"}, [], []

        data["target"]["provider"] = "forgejo"
        with patch.dict(handle.__globals__, Remote=lambda *_: Fake(), compose=compose):
            for error in ("forgejo_timeout", "delivery_uncertain"):
                Fake.failure = error
                data["confirmation"] = handle(data, state, False)["confirmation"]
                with self.assertRaisesRegex(ValueError, error):
                    handle(data, state, True)
            with self.assertRaisesRegex(ValueError, "delivery_uncertain"):
                handle(data, state, False)

    def test_local_attachment_is_never_delivered(self):
        image = "![Personal name](attachments/1b41aaab-12d1-4674-8ed4-4d8501c765cb.png)"
        for provider in ("github", "gitlab"):
            if provider == "gitlab":
                self.gitlab()
            self.data.update(event="comment", message=image, review={})
            self.call(error="local_attachment")
            self.data.update(message="Update", review={"files": {"book.go": {"comments": [
                {"body": image, "start_line": 2}]}}})
            self.call(error="local_attachment")
            self.data.update(review={"review_comments": [{"body": image, "agent_only": True}]})
            self.assertNotIn("Personal name", json.dumps(self.call()))
            self.assertEqual(self.posts(), [])

    def test_exact_github_review_and_single_use(self):
        line = {"start_line": 2, "end_line": 3, "body": "Public line", "replies": [{"body": "Private"}]}
        comments = [line, dict(line), dict(line, body="Removed", side="old", end_line=2),
                    dict(line, body="Outside", start_line=99, end_line=99)]
        for field in ("resolved", "agent_only", "dom_anchor", "drifted", "github_id", "gitlab_note_id"):
            comments.append(dict(line, body="Private", **{field: 1}))
        self.data["review"] = {"files": {"book.go": {"comments": comments}},
                               "review_comments": [{"body": "General"}, {"body": "Public summary"},
                                                   {"body": "Private", "agent_only": True}]}
        self.data["event"] = "request-changes"
        plan = self.call()
        self.assertEqual(self.posts(), [])
        self.assertNotIn("Private", json.dumps(plan))
        self.assertEqual(plan["body"], "Public summary\n\nGeneral\n\n`book.go:99`\n\nOutside")
        self.assertEqual(plan["inline"], [
            dict(path="book.go", body="Public line", line=3, start_line=2, side="RIGHT", start_side="RIGHT"),
            dict(path="book.go", body="Removed", line=2, side="LEFT")])
        self.call("send")
        self.call("send", "new_preview")
        self.data.update(event="comment", message="New note")
        next_plan = self.call()
        self.assertEqual(next_plan["body"], "New note")
        self.assertEqual(next_plan["inline"], [])
        self.assertEqual(self.posts(), [[GH + "/reviews", dict(event="REQUEST_CHANGES", commit_id=HEAD,
                                                               body=plan["body"], comments=plan["inline"])]])
        for file in self.state.iterdir():
            self.assertNotIn("Public summary", file.read_text())
            self.assertNotIn(plan["confirmation"], file.read_text())

    def test_recheck_before_send(self):
        self.call("send", "new_preview")
        self.call()
        self.data["event"] = "approve"
        self.call("send", "new_preview")
        self.call()
        self.fixture["user"]["id"] = 23
        self.call("send", "new_preview")
        self.call()
        self.data["review"]["review_comments"] = [{"body": "Added later"}]
        self.call("send", "new_preview")
        self.call()
        self.fixture[GH]["head"]["sha"] = "c" * 40
        self.call("send", "revision_changed")
        self.assertEqual(self.posts(), [])

    def test_concurrent_confirmation(self):
        self.data.update(event="approve", message="")
        self.call()
        with ThreadPoolExecutor(max_workers=2) as pool:
            replies = list(pool.map(self.request, ("send", "send")))
        self.assertEqual(sum(r.get("data", {}).get("sent", False) for r in replies), 1)
        self.call(error="already_sent")
        self.assertEqual(self.posts(), [[GH + "/reviews", {"event": "APPROVE", "commit_id": HEAD}]])

    def test_github_merge_base(self):
        self.fixture[GH]["base"]["sha"] = "c" * 40
        path = "repos/demo/library/compare/" + "c" * 40 + "..." + HEAD + "?per_page=1"
        self.fixture[path] = {"merge_base_commit": {"sha": BASE}}
        self.call()
        self.fixture[path]["merge_base_commit"]["sha"] = "d" * 40
        self.call("send", "revision_changed")
        self.assertEqual(self.posts(), [])

    def test_gitlab_comment_and_approval(self):
        self.gitlab()
        self.data["review"] = {"files": {"book.go": {"comments": [{"body": "Check", "start_line": 2}]}}}
        plan = self.call()
        self.assertEqual(plan["body"], "Public summary")
        position = dict(self.fixture[GL]["diff_refs"], position_type="text",
                        old_path="old.go", new_path="book.go", new_line=2)
        self.assertEqual(plan["inline"][0]["position"], position)
        self.call("send")
        self.call(error="no_new_comments")
        self.data["event"] = "approve"
        self.assertFalse(self.call()["body"])
        self.call("send")
        self.assertEqual(self.posts(), [[GL + "/discussions", {"body": "Check", "position": position}],
                                        [GL + "/notes", {"body": plan["body"]}], [GL + "/approve", {"sha": HEAD}]])

    def discussion(self):
        self.gitlab()
        tid = "d" * 40
        endpoint = GL + "/discussions/" + tid
        self.fixture[endpoint] = {"id": tid, "notes": [
            {"id": 13, "body": "Check hours", "author": {"username": "author"},
             "resolvable": True, "resolved": False}]}
        self.data["target"]["discussions"] = {tid: {
            "thread_id": tid, "resolvable": True, "url": "https://gitlab.example.org/demo/library/-/merge_requests/7#note_13",
            "messages": [{"author": "author", "body": "Check hours"}]}}
        self.data.update(message="", threads={tid: {"resolve": True, "reply": "Fixed"}})
        return tid, endpoint

    def test_gitlab_discussion(self):
        tid, endpoint = self.discussion()
        preview = self.call()
        self.assertEqual(preview["threads"][0]["id"], tid)
        self.assertTrue(preview["threads"][0]["resolve"])
        self.assertEqual(self.posts(), [])
        self.data["threads"][tid]["resolve"] = False
        self.call("send", "new_preview")
        self.data["threads"][tid]["resolve"] = True
        self.call()
        self.call("send")
        self.assertEqual(self.posts(), [[endpoint + "/notes", {"body": "Fixed"}], [endpoint, {"resolved": True}]])
        self.call(error="reply_sent")

    def test_gitlab_stale_discussion(self):
        tid, endpoint = self.discussion()
        self.call()
        self.fixture[endpoint]["notes"][0]["body"] = "Already checked"
        self.call("send", "discussion_changed")
        self.data["threads"]["f" * 40] = self.data["threads"].pop(tid)
        self.call(error="wrong_target")
        self.assertFalse(self.posts())

    def test_gitlab_resolution_without_reply(self):
        tid, endpoint = self.discussion()
        self.data["threads"][tid]["reply"] = ""
        self.call()
        self.call("send")
        self.call(error="discussion_changed")
        self.assertEqual(self.posts(), [[endpoint, {"resolved": True}]])

    def test_gitlab_reply_race(self):
        tid, endpoint = self.discussion()
        self.fixture["race"] = True
        self.call()
        self.call("send", "partial_delivery")
        self.call(error="reply_sent")
        self.assertEqual(self.posts(), [[endpoint + "/notes", {"body": "Fixed"}]])

    def test_gitlab_quick_action_in_reply(self):
        tid, _ = self.discussion()
        self.data["threads"][tid]["reply"] = "![File](attachments/file.png)"
        self.call(error="local_attachment")
        self.data["threads"][tid]["reply"] = "Sure\n /merge"
        self.call(error="quick_action")
        self.assertFalse(self.posts())

    def test_gitlab_line_edits(self):
        self.gitlab()
        self.data.update(message="", review={"files": {"book.go": {"comments": [
            {"body": "Old text", "side": "old", "start_line": 2},
            {"body": "Context", "start_line": 1},
            {"body": "Outside", "start_line": 9}]}}})
        preview = self.call()
        self.assertEqual(preview["body"], "`book.go:9`\n\nOutside")
        first, second = preview["inline"]
        self.assertNotIn("new_line", first["position"])
        self.assertEqual(first["position"]["old_line"], 2)
        self.assertEqual(second["position"]["new_line"], 1)
        self.assertEqual(second["position"]["old_line"], 1)
        key = preview["drafts"][0]["key"]
        self.data["edits"] = {key: "Edited"}
        self.call("send", "new_preview")
        self.data["edits"][key] = "![File](attachments/file.png)"
        self.call(error="local_attachment")
        self.data["edits"][key] = "/assign me"
        self.call(error="quick_action")
        self.data["edits"][key] = "Edited"
        self.assertEqual(self.call()["inline"][0]["body"], "Edited")
        self.call("send")
        self.assertEqual(self.posts()[0][1]["body"], "Edited")
        self.data["edits"] = {}
        self.call(error="no_new_comments")
        self.data["review"]["files"]["book.go"]["comments"][0]["body"] = "Edited"
        self.call(error="no_new_comments")

    def test_gitlab_edited_duplicates_in_either_order(self):
        self.gitlab()
        for first, second in [("A", "B"), ("B", "A")]:
            self.data.update(message="", edits={}, review={"review_comments": [{"body": first}, {"body": second}]})
            keys = {item["body"]: item["key"] for item in self.call()["drafts"]}
            self.data["edits"] = {keys["A"]: "B"}
            self.call(error="duplicate_edit")
            self.data["edits"][keys["B"]] = "C"
            self.assertEqual({d["body"] for d in self.call()["drafts"]}, {"B", "C"})
        self.assertFalse(self.posts())

    def test_gitlab_partial_line_batch(self):
        self.gitlab()
        self.fixture["advance_line"] = True
        self.data["review"] = {"files": {"book.go": {"comments": [{"body": "Check", "start_line": 2}]}}}
        self.call()
        self.call("send", "partial_delivery")
        self.assertEqual(self.call()["inline"], [])
        self.call("send")
        self.assertEqual([row[0] for row in self.posts()], [GL + "/discussions", GL + "/notes"])

    def test_gitlab_project_and_start(self):
        self.gitlab()
        self.data["target"]["project"] = "demo/library"
        self.fixture["projects/42"] = {"id": 42, "path_with_namespace": "another/library"}
        self.call(error="wrong_target")
        self.fixture["projects/42"]["path_with_namespace"] = "demo/library"
        self.call()
        self.fixture[GL]["diff_refs"]["start_sha"] = "d" * 40
        self.call("send", "new_preview")
        self.assertFalse(self.posts())

    def test_gitlab_drafts_and_quick_actions(self):
        self.gitlab()
        self.data.update(event="request-changes", message="Example\n /merge")
        self.call(error="quick_action")
        self.data["message"] = "Please add coverage"
        self.call()
        self.fixture[GL + "/draft_notes"] = [{"id": 1}]
        self.call("send", "drafts_present")
        self.assertEqual(self.posts(), [])
        self.fixture[GL + "/draft_notes"] = []
        self.call()
        self.call("send")
        self.assertEqual(self.posts(), [[GL + "/draft_notes/bulk_publish",
                                         {"reviewer_state": "requested_changes", "note": "Please add coverage"}]])

    def test_gitlab_partial_failure(self):
        self.gitlab()
        self.data["event"] = "approve"
        self.fixture["fail"] = GL + "/approve"
        self.call()
        self.call("send", "approval_uncertain")
        self.call("send", "delivery_uncertain")
        self.call(error="delivery_uncertain")
        self.assertEqual(self.posts(), [[GL + "/notes", {"body": "Public summary"}], [GL + "/approve", {"sha": HEAD}]])

    def test_gitlab_head_changes_after_note(self):
        self.gitlab()
        self.data["event"] = "approve"
        self.fixture["advance"] = True
        self.call()
        self.call("send", "note_sent_only")
        self.assertEqual(self.posts(), [[GL + "/notes", {"body": "Public summary"}]])

    def test_comment_scope_and_round(self):
        self.data.update(message="", review={"review_round": 3, "review_comments": [
            {"body": "Wrong file range", "focus_key": f"range:{'c' * 40}..{HEAD}"},
            {"body": "Old revision", "head_sha": "d" * 40},
            {"body": "Entire stack", "diff_scope": "full_stack"},
            {"body": "Current", "focus_key": f"range:{BASE}..{HEAD}", "head_sha": HEAD},
        ]})
        self.assertEqual(self.call()["body"], "Current")
        self.data["review"]["review_round"] = 4
        self.call("send", "new_preview")
        self.assertEqual(self.posts(), [])

    def test_replaced_and_expired_confirmations(self):
        first = self.call()
        second = self.call()
        self.assertNotEqual(first["confirmation"], second["confirmation"])
        self.data["confirmation"] = first["confirmation"]
        self.call("send", "new_preview")
        self.data["confirmation"] = second["confirmation"]
        receipt, = self.state.glob("*.json")
        record = json.loads(receipt.read_text())
        record["preview"]["time"] -= 601
        receipt.write_text(json.dumps(record))
        self.call("send", "new_preview")
        self.assertEqual(self.posts(), [])

    def test_unknown_github_outcome_blocks_replay(self):
        self.fixture["fail"] = GH + "/reviews"
        self.call()
        self.call("send", "delivery_uncertain")
        self.call(error="delivery_uncertain")
        self.assertEqual(self.posts(), [[GH + "/reviews", {
            "event": "COMMENT", "commit_id": HEAD, "body": "Public summary"}]])

    def test_gitlab_approval_after_note(self):
        self.gitlab()
        self.data["event"] = "approve"
        self.call()
        self.call("send")
        self.call(error="already_sent")
        self.assertEqual(self.posts(), [[GL + "/notes", {"body": "Public summary"}], [GL + "/approve", {"sha": HEAD}]])

    def test_empty_and_own(self):
        self.fixture[GH]["user"]["id"] = 12
        self.data.update(event="approve", message="")
        self.call(error="own_review")
        self.data.update(event="comment", review={"review_comments": [{"body": "Private", "agent_only": True}]})
        self.call(error="no_new_comments")
        self.assertEqual(self.posts(), [])


if __name__ == "__main__":
    unittest.main()
