"""Read-only GitHub.com assignments. Use only commits in the chosen clone."""
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime
import json
import os
import re
import subprocess
import time

SUPPORTS_WATCH = True
SHA = re.compile(r"[a-f0-9]{40}|[a-f0-9]{64}")


class Project:
    def __init__(self, state, name, repo, watch=None):
        self.watch = int(watch) if watch is not None else None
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
        timeout = 5
        if hasattr(self, "discussion_deadline"):
            timeout = min(timeout, self.discussion_deadline - time.monotonic())
            if timeout <= 0:
                raise PluginError("discussion_timeout")
        try:
            return json.loads(subprocess.check_output(
                ["gh", "api", "--hostname", "github.com", endpoint], cwd=self.state, timeout=timeout))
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

    def selected(self, row):
        if row["base"]["repo"]["id"] != self.project or row["state"] != "open" or row["draft"]:
            return False
        if self.watch is not None:
            return row["number"] == self.watch
        return (row["user"]["id"] != self.uid
                and any(person["id"] == self.uid for person in row["requested_reviewers"]))

    def reviews(self):
        if self.watch is not None:
            return [self.get(f"{self.endpoint}/pulls/{self.watch}")]
        return self.pages("pulls", "state=open&")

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
                "side": {"LEFT": "old", "RIGHT": "new"}.get(first.get("side"), "") if current else "",
                "line": first["line"] if current else 0,
                "url": f"https://github.com/{self.label}/pull/{number}#discussion_r{root}",
                "messages": [{"author": (note.get("user") or {}).get("login", ""), "body": note["body"]}
                             for note in notes],
            })
        return result

    def activity(self, number):
        for area in ("pulls", "issues"):
            for note in self.pages(f"{area}/{number}/comments"):
                if (note.get("user") or {}).get("id") != self.uid:
                    yield note["created_at"]


def listing(data, state, *args):
    started = time.monotonic()
    project = Project(state, *args)
    cards = [{"id": f"{project.project}-{row['number']}", "kind": "Watched PR" if project.watch else "Pull request",
              "title": f"#{row['number']} {row['title']}", "project": project.label,
              "files": row.get("changed_files") or 0, "lines": (row.get("additions") or 0) + (row.get("deletions") or 0),
              "head": row["head"]["sha"], "own": row["user"]["id"] == project.uid, "started_at": row["updated_at"]}
             for row in project.reviews()
             if project.selected(row) and SHA.fullmatch(row["head"]["sha"])]

    # Only inspect previously reviewed assignments. An unavailable discussion
    # must not suppress the assignment or fail the source listing.
    def check(card):
        since = data.get("followup", {}).get(card["id"])
        if not since:
            return

        def timestamp(value):
            # Python 3.9 requires exactly 3 or 6 fractional digits.
            value = re.sub(r"\.(\d+)", lambda m: "." + m[1][:6].ljust(6, "0"), value)
            return datetime.fromisoformat(value.replace("Z", "+00:00"))

        try:
            if timestamp(card["started_at"]) >= timestamp(since).replace(microsecond=0):
                number = int(card["id"].rsplit("-", 1)[1])
                latest = max(project.activity(number), key=timestamp, default=None)
                if latest:
                    card["activity_at"] = latest
        except (PluginError, KeyError, TypeError, ValueError, AttributeError):
            card["followup"] = "unknown"

    if data.get("followup") or data.get("size_hints"):
        # Leave time for the response inside the host's 12-second list budget.
        project.discussion_deadline = min(started + 10, time.monotonic() + 4)
        with ThreadPoolExecutor(max_workers=4) as pool:
            if data.get("followup"):
                list(pool.map(check, cards))

            def enrich(card):
                if card["files"]:
                    return
                try:
                    number = int(card["id"].rsplit("-", 1)[1])
                    row = project.get(f"{project.endpoint}/pulls/{number}")
                    if row["number"] == number and project.selected(row) and row["head"]["sha"] == card["head"]:
                        card.update(files=row["changed_files"], lines=row["additions"] + row["deletions"])
                except (PluginError, KeyError, TypeError, ValueError, AttributeError):
                    pass

            if data.get("size_hints"):
                list(pool.map(enrich, cards[:12]))
    return cards


def open_review(data, state, *args):
    project = Project(state, *args)
    match = re.fullmatch(str(project.project) + r"-([1-9][0-9]*)", data["id"])
    if not match:
        raise PluginError("wrong_target")
    number, head = int(match[1]), data["head"]
    if project.watch is not None and number != project.watch:
        raise PluginError("wrong_target")
    row = project.get(f"{project.endpoint}/pulls/{number}")
    base = row["base"]["sha"]
    if (row["number"] != number or not project.selected(row) or row["head"]["sha"] != head
            or not SHA.fullmatch(head) or not SHA.fullmatch(base)):
        raise PluginError("revision_changed")
    ancestor = project.git("merge-base", base, head, error="fetch_commits")
    if not SHA.fullmatch(ancestor):
        raise PluginError("fetch_commits")
    try:
        discussions = project.discussions(number, head)
    except (PluginError, KeyError, TypeError, ValueError, AttributeError):
        discussions = [{"notice": "GitHub comments could not be loaded. Check the original PR before approving."}]
    if data.get("followup"):
        try:
            for note in project.pages(f"issues/{number}/comments"):
                discussions.append({
                    "url": f"https://github.com/{project.label}/pull/{number}#issuecomment-{note['id']}",
                    "messages": [{"author": (note.get("user") or {}).get("login", ""), "body": note["body"]}],
                })
        except (PluginError, KeyError, TypeError, ValueError, AttributeError):
            discussions.append({"notice": "Check the original PR for conversation replies."})
    return {"own": row["user"]["id"] == project.uid, "repository": project.repo, "base": ancestor, "head": head, "project": project.label,
            "title": f"#{number} {row['title']}", "discussions": discussions}


OPERATIONS = {"reviews.list": listing, "reviews.open": open_review}
