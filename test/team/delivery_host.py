"""Offline GitLab round trip. Set CRIT_TEAM_BINARY to the test build."""
import json
import os
import signal
import subprocess
import unittest
import sys
from pathlib import Path
from urllib.error import HTTPError

sys.path.insert(0, str(Path(__file__).resolve().parent))
import extensions


class GitLabDelivery(extensions.ProfileFixture):
    def commit(self, text):
        end = 18 if text == "First" else 20
        (self.home / "demo.py").write_text(
            "def is_open(hour, weekend):\n    if weekend:\n        return 10 <= hour < 16\n"
            f"    return 9 <= hour < {end}\n")
        self.git("add", "demo.py")
        self.git("commit", "-qm", "Update weekday hours")

    def test_gitlab_publication(self):
        origin = "git@gitlab.example.org:demo/library.git"
        self.git("remote", "add", "origin", origin)
        base, head = self.git("rev-parse", "main"), self.git("rev-parse", "HEAD")
        mr = "projects/42/merge_requests/7"
        tid = "d" * 40
        thread = dict(id=tid, notes=[dict(id=13, author=dict(username="author"), resolvable=True,
                                          body="Do we still close at 16:00 on Sundays?",
                                          position=dict(base_sha=base, head_sha=head, new_path="demo.py",
                                                        old_path="demo.py", new_line=4))])
        fixtures = {
            "user": dict(id=2, username="reviewer"),
            "projects/42": dict(id=42, path_with_namespace="demo/library", default_branch="main",
                                ssh_url_to_repo=origin, http_url_to_repo="https://gitlab.example.org/demo/library.git"),
            mr: dict(iid=7, target_project_id=42, source_project_id=42, state="opened", draft=False,
                     author={"id": 1}, reviewers=[{"id": 2}], sha=head, title="Extend weekday opening hours",
                     web_url="https://gitlab.example.org/demo/library/-/merge_requests/7",
                     source_branch="feature", target_branch="main", updated_at="2026-01-01T10:00:00Z",
                     diff_refs=dict(base_sha=base, head_sha=head, start_sha=base)),
            mr + "/discussions?per_page=100&page=1": [thread],
            mr + "/discussions/" + tid: thread,
        }
        (self.home / "fixtures").write_text(json.dumps(fixtures))
        glab = self.home / "glab"
        glab.write_text("""#!/usr/bin/env python3
import json, sys
from pathlib import Path
assert sys.argv[1:4] == ['api', '--hostname', 'gitlab.example.org']
home = Path.home()
if '--method' in sys.argv:
    with (home / 'posts').open('a') as log:
        print(json.dumps([sys.argv[4], json.load(sys.stdin)]), file=log)
    print('{"id":91}')
else:
    print(json.dumps(json.loads((home / 'fixtures').read_text())[sys.argv[4]]))
""")
        glab.chmod(0o700)
        self.env["PATH"] = str(self.home) + os.pathsep + os.environ["PATH"]
        self.cli("plugins", "enable", "gitlab", "gitlab.example.org", "42", str(self.home), "--watch", "7")
        self.cli("plugins", "enable", "review-delivery")
        self.cli("plugins", "enable", "review-editor")
        self.cli("plugins", "disable", "guided-review")
        provider = self.home / "prepare"
        provider.write_text("""#!/usr/bin/env python3
import sys, json
request = json.load(sys.stdin)
assert request["operation"] == "review.prepare"
data = dict(overview="The library stays open two hours longer on weekdays.", review_drafts=[], chapters=[dict(
    title="Weekday hours", summary="Weekends keep their shorter schedule.",
    before="Close at 18:00", after="Close at 20:00", blocks=[0])])
print(json.dumps(dict(id=request["id"], version=1, data=data)))
""")
        provider.chmod(0o700)
        self.cli("plugins", "enable", "auto-review", str(provider))
        self.cli("privacy", "allow", str(self.home))
        local = self.cli("open", "main", "HEAD")
        self.assertFalse(json.loads(self.call(local, "/api/team/config"))["can_guide"])
        self.assertEqual(self.call(local, "/api/team/guide", {}), b"")
        self.call(local, "/api/finish", {})
        inbox = subprocess.Popen([self.binary, "inbox", "--port", "0"], env=self.env, cwd=self.home,
                                 stdout=subprocess.PIPE, text=True)
        try:
            url = inbox.stdout.readline().strip()
            rows = json.loads(self.call(url, "/api/reviews"))["reviews"]
            row, = [item for item in rows if item.get("plugin") == "gitlab"]
            args = dict(plugin=row["plugin"], id=row["id"], head=head, scope="layer")
            link = json.loads(self.call(url, "/api/open", args))["url"]
            self.assertTrue(json.loads(self.call(link, "/api/team/config"))["can_guide"])
            self.call(link, "/api/team/guide", {})
            self.assertEqual(json.loads(self.call(link, "/api/story"))["prologue"]["overview"], "The library stays open two hours longer on weekdays.")
            discussion, = json.loads(self.call(link, "/api/team/discussions"))
            self.assertTrue(discussion["resolvable"])
            self.assertEqual(discussion["thread_id"], tid)
            self.assertEqual((discussion["line"], discussion["side"]), (4, "new"))
            if os.environ.get("CRIT_TEAM_DELIVERY_UI") == "1":
                script = Path(__file__).with_name("delivery-ui.mjs")
                subprocess.run(["node", str(script)], input=link, text=True, timeout=90, check=True)
                posts = [json.loads(row) for row in (self.home / "posts").read_text().splitlines()]
                self.assertEqual(posts, [[mr + "/discussions/" + tid + "/notes",
                                          {"body": "Yes, weekend hours stay the same."}],
                                         [mr + "/notes", {"body": "Please add a boundary test for 20:00."}]])
                return
            self.call(link, "/api/comments", dict(body="Public", author="Reviewer"))
            self.call(link, "/api/comments", dict(body="Private", author="Reviewer", agent_only=True))
            payload = dict(event="comment", threads={tid: dict(reply="Checked")})
            route = "/api/team/delivery/delivery."
            plan = json.loads(self.call(link, route + "preview", payload))
            self.assertNotIn("Private", json.dumps(plan))
            draft, = plan["drafts"]
            payload.update(edits={draft["key"]: "Edited"}, confirmation=plan["confirmation"])
            with self.assertRaises(HTTPError) as error:
                self.call(link, route + "send", payload)
            with error.exception as response:
                self.assertEqual(response.read().strip(), b"new_preview")
            plan = json.loads(self.call(link, route + "preview", payload))
            self.assertFalse((self.home / "posts").exists())
            payload.update(confirmation=plan["confirmation"])
            self.assertTrue(json.loads(self.call(link, route + "send", payload))["sent"])
            posts = [json.loads(row) for row in (self.home / "posts").read_text().splitlines()]
            self.assertEqual(posts, [[mr + "/discussions/" + tid + "/notes", {"body": "Checked"}],
                                     [mr + "/notes", {"body": "Edited"}]])
            self.assertIn(b"Public", self.call(link, "/api/comments"))
        finally:
            inbox.send_signal(signal.SIGINT)
            inbox.wait(timeout=10)
            inbox.stdout.close()


if __name__ == "__main__":
    unittest.main(defaultTest="GitLabDelivery.test_gitlab_publication")
