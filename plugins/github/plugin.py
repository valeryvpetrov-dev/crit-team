"""Read-only GitHub.com assignments. Use only commits in the chosen clone."""
from concurrent.futures import ThreadPoolExecutor
import json
import os
import re
import subprocess
import time

SHA = re.compile(r"[a-f0-9]{40}|[a-f0-9]{64}")


class Project:
    def __init__(self, state, name, repo):
        self.state, self.repo = state, repo
        if not re.fullmatch(r"[a-zA-Z0-9-]+/[a-zA-Z0-9_.-]+", name) or name.split("/")[1] in (".", ".."):
            raise PluginError("project_mismatch")
        self.endpoint = "repos/" + name
        with ThreadPoolExecutor(max_workers=2) as pool:
            info, user = pool.map(self.get, [self.endpoint, "user"])
        origin = self.git("remote", "get-url", "origin", error="project_mismatch")
        if name.lower() != info["full_name"].lower() or origin not in (info["ssh_url"], info["clone_url"]):
            raise PluginError("project_mismatch")
        self.label = info["full_name"]
        self.uid, self.project = user["id"], info["id"]

    def git(self, *args, error):
        try:
            return subprocess.check_output(["git", *args], cwd=self.repo, timeout=5, text=True, stderr=subprocess.DEVNULL,
                                           env=dict(os.environ, GIT_NO_LAZY_FETCH="1", GIT_ALLOW_PROTOCOL="",
                                                    GIT_TERMINAL_PROMPT="0", GIT_NO_REPLACE_OBJECTS="1")).strip()
        except (OSError, subprocess.SubprocessError):
            raise PluginError(error)

    def get(self, endpoint):
        try:
            return json.loads(subprocess.check_output(
                ["gh", "api", "--hostname", "github.com", endpoint], cwd=self.state, timeout=5))
        except (OSError, ValueError, subprocess.SubprocessError):
            raise PluginError("check_gh")

    def pages(self, path, query=""):
        started = time.monotonic()
        for page in range(1, 21):
            if time.monotonic() - started > 8:
                raise PluginError("too_many_results")
            rows = self.get(f"{self.endpoint}/{path}?{query}per_page=100&page={page}")
            yield from rows
            if len(rows) < 100:
                return
        raise PluginError("too_many_results")

    def assigned(self, row):
        return (row["base"]["repo"]["id"] == self.project and row["state"] == "open"
                and not row["draft"] and row["user"]["id"] != self.uid
                and any(person["id"] == self.uid for person in row["requested_reviewers"]))

    def discussions(self, number, head):
        comments = list(self.pages(f"pulls/{number}/comments"))
        groups = {}
        for note in comments:
            groups.setdefault(note.get("in_reply_to_id") or note["id"], []).append(note)
        result = []
        for root, notes in groups.items():
            notes.sort(key=lambda note: (note["id"] != root, note["id"]))
            first = notes[0]
            current = first["id"] == root and first.get("commit_id") == head and first.get("line")
            result.append({
                "path": first["path"] if current else "",
                "line": first["line"] if current else 0,
                "url": f"https://github.com/{self.label}/pull/{number}#discussion_r{root}",
                "messages": [{"author": (note.get("user") or {}).get("login", ""), "body": note["body"]}
                             for note in notes],
            })
        return result


def listing(data, state, *args):
    project = Project(state, *args)
    return [{"id": f"{project.project}-{row['number']}", "kind": "Pull request",
             "title": f"#{row['number']} {row['title']}", "project": project.label,
             "head": row["head"]["sha"], "started_at": row["updated_at"]}
            for row in project.pages("pulls", "state=open&")
            if project.assigned(row) and SHA.fullmatch(row["head"]["sha"])]


def open_review(data, state, *args):
    project = Project(state, *args)
    match = re.fullmatch(str(project.project) + r"-([1-9][0-9]*)", data["id"])
    if not match:
        raise PluginError("wrong_target")
    number, head = int(match[1]), data["head"]
    row = project.get(f"{project.endpoint}/pulls/{number}")
    base = row["base"]["sha"]
    if (row["number"] != number or not project.assigned(row) or row["head"]["sha"] != head
            or not SHA.fullmatch(head) or not SHA.fullmatch(base)):
        raise PluginError("revision_changed")
    ancestor = project.git("merge-base", base, head, error="fetch_commits")
    if not SHA.fullmatch(ancestor):
        raise PluginError("fetch_commits")
    try:
        discussions = project.discussions(number, head)
    except (PluginError, KeyError, TypeError, ValueError, AttributeError):
        discussions = [{"notice": "GitHub comments could not be loaded. Check the original PR before approving."}]
    return {"repository": project.repo, "base": ancestor, "head": head, "project": project.label,
            "title": f"#{number} {row['title']}", "discussions": discussions}


OPERATIONS = {"reviews.list": listing, "reviews.open": open_review}
