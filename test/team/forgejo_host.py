"""Exercise the installed Forgejo source and delivery through a local HTTP fixture."""
from contextlib import contextmanager
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
from pathlib import Path
import signal
import subprocess
import sys
import threading
import unittest
from urllib.error import HTTPError
from urllib.parse import urlsplit

sys.path.insert(0, str(Path(__file__).resolve().parent))
import extensions


@contextmanager
def forgejo(routes, token):
    requests, writes = [], []

    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *_):
            pass

        def respond(self, status, data, **headers):
            self.send_response(status)
            for key, value in headers.items():
                self.send_header(key, value)
            self.end_headers()
            self.wfile.write(data if isinstance(data, bytes) else json.dumps(data).encode())

        def do_GET(self):
            requests.append((self.path, self.headers.get("Authorization")))
            if self.headers.get("Authorization") != "token " + token:
                self.respond(401, {})
                return
            path = urlsplit(self.path).path.removeprefix("/api/v1/")
            value = routes.get(path)
            if value is None:
                self.respond(404, {})
            elif callable(value):
                data, headers = value(self.path)
                self.respond(200, data, **headers)
            elif isinstance(value, tuple):
                location, = value
                self.respond(302, {}, Location=location)
            else:
                self.respond(200, value)

        def do_POST(self):
            if (self.path != "/api/v1/repos/orchard/ledger/pulls/7/reviews"
                    or self.headers.get("Authorization") != "token " + token):
                self.respond(404, {})
                return
            data = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
            writes.append(data)
            self.respond(201, {"id": 81, "state": data["event"], "commit_id": data["commit_id"]})

    with ThreadingHTTPServer(("127.0.0.1", 0), Handler) as server:
        thread = threading.Thread(target=server.serve_forever)
        thread.start()
        try:
            yield f"http://127.0.0.1:{server.server_port}", requests, writes
        finally:
            server.shutdown()
            thread.join(timeout=5)


class ForgejoDelivery(extensions.ProfileFixture):
    def setUp(self):
        super().setUp()
        self.token = "synthetic-token-for-offline-test"
        self.env["FORGEJO_TOKEN"] = self.token

    @contextmanager
    def inbox(self):
        process = subprocess.Popen([self.binary, "inbox", "--port", "0"], env=self.env, cwd=self.home,
                                   stdout=subprocess.PIPE, text=True)
        try:
            yield process.stdout.readline().strip()
        finally:
            process.send_signal(signal.SIGINT)
            process.wait(timeout=10)
            process.stdout.close()

    def rows(self, inbox):
        return json.loads(self.call(inbox, "/api/reviews"))

    def test_round_trip(self):
        base, head = self.git("rev-parse", "main"), self.git("rev-parse", "HEAD")
        path = "repos/orchard/ledger"
        pull = path + "/pulls/7"
        note = {"id": 51, "body": "Is the change intentional?", "user": {"id": 3, "login": "author"},
                "position": 1, "path": "demo.py", "commit_id": head, "pull_request_review_id": 41}
        repo = {"id": 19, "full_name": "orchard/ledger", "ssh_url": "git@forge.example.org:orchard/ledger.git"}
        row = dict(number=7, state="open", title="Update the demo", draft=False,
                   merge_base=base, head={"sha": head}, base={"repo_id": 19, "repo": repo, "sha": base},
                   user={"id": 3}, requested_reviewers=[{"id": 2}], changed_files=1, additions=1, deletions=1,
                   updated_at="2026-01-01T10:00:00Z")
        diff = ("diff --git a/demo.py b/demo.py\n--- a/demo.py\n+++ b/demo.py\n"
                "@@ -1 +1 @@\n-value = 'First'\n+value = 'Second'\n").encode()
        routes = {"user": {"id": 2, "login": "reviewer"}, path: repo, pull: row, path + "/pulls": [row],
                  pull + "/reviews": [{"id": 41, "state": "COMMENT", "comments_count": 1}],
                  pull + "/reviews/41/comments": [note],
                  path + "/issues/7/comments": [{"id": 61, "user": {"login": "author"}, "body": "Ready"}],
                  pull + ".diff": diff}
        with forgejo(routes, self.token) as (origin, requests, writes):
            self.env["FORGEJO_URL"] = origin + "/"
            repo["clone_url"] = origin + "/orchard/ledger.git"
            self.git("remote", "add", "origin", repo["clone_url"])
            self.cli("plugins", "enable", "forgejo", origin, "orchard/ledger", str(self.home))
            self.cli("plugins", "enable", "review-delivery")
            self.assertIn(f'forgejo · origin "{origin}"', self.cli("privacy"))
            config = self.home / ".config/crit-team/team.json"
            self.assertNotIn(self.token, config.read_text())
            with self.inbox() as inbox:
                card, = [c for c in self.rows(inbox)["reviews"] if c.get("plugin") == "forgejo"]
                self.assertEqual((card["files"], card["lines"], card["head"]), (1, 2, head))
                args = dict(plugin="forgejo", id=card["id"], head=head, scope="layer")
                link = json.loads(self.call(inbox, "/api/open", args))["url"]
                self.assertIn(b"review-delivery", self.call(link, "/api/team/config"))
                self.assertIn(b"Forgejo", self.call(link, "/api/team/extensions/review-delivery"))
                code, general = json.loads(self.call(link, "/api/team/discussions"))
                self.assertEqual((code["thread_id"], code["line"], code["side"]), ("code-41-51", 1, "new"))
                self.assertEqual(general["thread_id"], "note-61")
                self.call(link, "/api/file/comments?path=demo.py",
                          dict(body="Add an example", author="Reviewer", start_line=1, end_line=1, side="new"))
                self.call(link, "/api/comments", dict(body="Private", author="Reviewer", agent_only=True))
                route = "/api/team/delivery/delivery."
                payload = dict(event="request-changes", message="Please revise.",
                               threads={code["thread_id"]: dict(reply="Yes, the example should match.")})

                def error(code, action, data):
                    with self.assertRaises(HTTPError) as problem:
                        self.call(link, route + action, data)
                    with problem.exception as response:
                        self.assertEqual(response.read().strip().decode(), code)

                error("new_preview", "send", payload)
                reviews = routes[pull + "/reviews"]
                reviews.append({"state": "PENDING", "user": {"id": 3}})
                pending = {"state": "PENDING", "user": {"id": 2}}
                approved = json.loads(self.call(link, route + "preview", payload))
                def pages(url):
                    if "page=1&" in url:
                        return [], {"X-Total-Count": "31", "Link": '<ignored>; rel="next"'}
                    return [pending], {"X-Total-Count": "31"}
                routes[pull + "/reviews"] = pages
                error("forgejo_drafts", "send", dict(payload, confirmation=approved["confirmation"]))
                for event in ("approve", "comment", "request-changes"):
                    error("forgejo_drafts", "preview", dict(payload, event=event))
                self.assertFalse(writes)
                routes[pull + "/reviews"] = reviews
                preview = json.loads(self.call(link, route + "preview", payload))

                def add_draft(_):
                    reviews.append(pending)
                    return diff, {}

                routes[pull + ".diff"] = add_draft
                error("forgejo_drafts", "send", dict(payload, confirmation=preview["confirmation"]))
                self.assertFalse(writes)
                routes[pull + ".diff"] = diff
                reviews.remove(pending)
                plan = json.loads(self.call(link, route + "preview", payload))
                self.assertEqual((plan["provider"], plan["head"], plan["base"]), ("forgejo", head, base))
                self.assertNotIn("Private", json.dumps(plan))
                self.assertEqual(plan["threads"][0]["reply"], "Yes, the example should match.")
                note["body"] = "Do we need an example?"
                error("discussion_changed", "send", dict(payload, confirmation=plan["confirmation"]))
                note["body"] = "Is the change intentional?"
                plan = json.loads(self.call(link, route + "preview", payload))
                row["head"]["sha"] = "c" * 40
                error("revision_changed", "send", dict(payload, confirmation=plan["confirmation"]))
                self.assertFalse(writes)
                row["head"]["sha"] = head
                plan = json.loads(self.call(link, route + "preview", payload))
                row["merge_base"] = "e" * 40
                error("revision_changed", "send", dict(payload, confirmation=plan["confirmation"]))
                self.assertFalse(writes)
                row["merge_base"] = base
                plan = json.loads(self.call(link, route + "preview", payload))
                self.assertEqual(plan["inline"], [{"path": "demo.py", "line": 1, "side": "RIGHT", "body": "Add an example"}])
                confirmed = dict(payload, confirmation=plan["confirmation"])
                self.assertTrue(json.loads(self.call(link, route + "send", confirmed))["sent"])
                error("new_preview", "send", confirmed)
                self.assertEqual(len(writes), 1)
                sent = writes[0]
                self.assertEqual((sent["event"], sent["commit_id"]), ("REQUEST_CHANGES", head))
                self.assertIn(code["url"], sent["body"])
                self.assertIn("Yes, the example should match.", sent["body"])
                self.assertEqual(sent["comments"], [{"path": "demo.py", "old_position": 0, "new_position": 1,
                                                     "body": "Add an example"}])
                for event, expected in (("approve", "APPROVED"), ("comment", "COMMENT")):
                    data = dict(event=event, message="One more point" if event == "comment" else "")
                    plan = json.loads(self.call(link, route + "preview", data))
                    self.assertTrue(json.loads(self.call(link, route + "send", dict(data, confirmation=plan["confirmation"])))["sent"])
                    self.assertEqual(writes[-1]["event"], expected)
                self.call(link, "/api/finish", {})

            row["requested_reviewers"] = []
            with self.inbox() as inbox:
                self.assertFalse(any(c.get("plugin") == "forgejo" for c in self.rows(inbox)["reviews"]
                                     if c.get("state") == "assigned"))
            self.cli("plugins", "enable", "forgejo", origin, "orchard/ledger", str(self.home), "--watch", "7")
            with self.inbox() as inbox:
                watched, = [c for c in self.rows(inbox)["reviews"] if c.get("kind") == "Watched PR"]
                self.assertEqual(watched["head"], head)
            self.assertTrue(all(header == "token " + self.token for _, header in requests))
            # Keep the original command and environment list. A changed
            # handler must lose its credentials even after installation.
            runner = Path(json.loads(config.read_text())["plugins"]["forgejo"]["args"][3])
            handler = runner.with_name("plugin.py")
            handler.write_text(handler.read_text() + "\n# local edit\n")
            previous = len(requests)
            with self.inbox() as inbox:
                self.assertTrue(self.rows(inbox)["errors"])
            self.assertEqual(len(requests), previous)

    def test_token_stays_on_configured_origin(self):
        with forgejo({}, self.token) as (other, other_requests, other_writes):
            routes = {"user": (other + "/api/v1/user",), "repos/orchard/ledger": {}}
            with forgejo(routes, self.token) as (origin, requests, writes):
                self.env["FORGEJO_URL"] = origin
                self.cli("plugins", "enable", "forgejo", other, "orchard/ledger", str(self.home))
                with self.inbox() as inbox:
                    self.assertTrue(self.rows(inbox)["errors"])
                    self.assertFalse(other_requests)
                self.cli("plugins", "enable", "forgejo", origin, "orchard/ledger", str(self.home))
                with self.inbox() as inbox:
                    self.assertTrue(self.rows(inbox)["errors"])
                    self.assertFalse(other_requests)
                self.assertTrue(requests)
                self.assertFalse(other_writes or writes)


if __name__ == "__main__":
    unittest.main()
