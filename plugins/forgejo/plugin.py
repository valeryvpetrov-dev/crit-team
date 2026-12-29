"""Open a Forgejo pull request using the pinned commits in a local clone."""
from concurrent.futures import ThreadPoolExecutor
import hashlib
import os
from pathlib import Path
import re
import runpy
import subprocess
import time


SUPPORTS_WATCH = True

API_FILE = Path(__file__).with_name("forgejo_api.py")
if not API_FILE.is_file():
    API_FILE = Path(__file__).with_name("api.py")
API = runpy.run_path(str(API_FILE), init_globals={"PluginError": PluginError})
Forgejo = API["Forgejo"]
SHA = API["SHA"]
positive = API["positive"]


class Project:
    def __init__(self, url, name, repo, watch=None, deadline=22):
        self.api = Forgejo(url, name, deadline)
        self.repo = repo
        if watch is not None and not re.fullmatch(r"[1-9][0-9]{0,9}", watch):
            raise PluginError("wrong_target")
        self.watch = int(watch) if watch is not None else None
        with ThreadPoolExecutor(max_workers=2) as pool:
            info, user = pool.map(self.api.get, (self.api.endpoint, "user"))
        self.pid, self.uid, self.name = info["id"], user["id"], info["full_name"]
        key = f"{self.api.origin}/{self.name.lower()}"
        self.prefix = hashlib.sha256(key.encode()).hexdigest()[:24] + f".{self.pid}"
        origin = self.git("remote", "get-url", "origin", error="project_mismatch")
        if (not positive(self.pid) or not positive(self.uid) or self.name.lower() != name.lower()
                or origin not in (info["ssh_url"], info["clone_url"])):
            raise PluginError("project_mismatch")

    def git(self, *args, error):
        # The token belongs to the API client. Git receives only a minimal
        # environment and cannot retrieve missing objects through a remote.
        env = {k: os.environ[k] for k in ("PATH", "HOME", "LANG") if k in os.environ}
        env.update(GIT_NO_LAZY_FETCH="1", GIT_ALLOW_PROTOCOL="", GIT_TERMINAL_PROMPT="0",
                   GIT_NO_REPLACE_OBJECTS="1", GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull)
        try:
            return subprocess.check_output(["git", *args], cwd=self.repo, timeout=4, text=True,
                                           stderr=subprocess.DEVNULL, env=env).strip()
        except (OSError, subprocess.SubprocessError):
            raise PluginError(error) from None

    def selected(self, row, number):
        try:
            self.api.validate_pull(row, self.pid, number)
        except PluginError:
            return False
        if self.watch is not None:
            return number == self.watch
        return (row["user"]["id"] != self.uid
                and any(person["id"] == self.uid for person in (row.get("requested_reviewers") or [])))

    def reviews(self):
        if self.watch is not None:
            row = self.api.get(self.api.pull(self.watch))
            return [(self.watch, row)]
        return ((row["number"], row) for row in self.api.pages(self.api.endpoint + "/pulls", state="open"))

    def discussions(self, number, head):
        # Keep each review note addressable, including older comments that
        # cannot safely be anchored in the pinned diff.
        for review in self.api.pages(self.api.pull(number) + "/reviews"):
            if review["state"] in ("PENDING", "REQUEST_REVIEW"):
                continue
            if review.get("body"):
                yield self.api.discussion(number, head, "review", review)
            if review.get("comments_count") and positive(review.get("id")):
                path = f"{self.api.pull(number)}/reviews/{review['id']}/comments"
                for note in self.api.get(path):
                    yield self.api.discussion(number, head, "code", note, review["id"])
        for note in self.api.get(self.api.issue(number) + "/comments"):
            yield self.api.discussion(number, head, "note", note)


def listing(data, state, *args):
    project = Project(*args, deadline=10)
    result = []
    for number, row in project.reviews():
        if not project.selected(row, number):
            continue
        head = (row.get("head") or {}).get("sha") or ""
        if not SHA.fullmatch(head):
            continue
        result.append({"id": f"{project.prefix}-{number}", "kind": "Watched PR" if project.watch else "Pull request",
                       "title": f"#{number} {row['title']}", "project": project.name, "head": head,
                       "files": row.get("changed_files") or 0, "lines": (row.get("additions") or 0) + (row.get("deletions") or 0),
                       "own": row["user"]["id"] == project.uid, "started_at": row["updated_at"]})
    return result


def open_review(data, state, *args):
    project = Project(*args)
    match = re.fullmatch(re.escape(project.prefix) + r"-([1-9][0-9]{0,18})", data["id"])
    if not match or (project.watch is not None and int(match[1]) != project.watch):
        raise PluginError("wrong_target")
    number, head = int(match[1]), data["head"]
    row = project.api.get(project.api.pull(number))
    base = (row.get("base") or {}).get("sha") or ""
    merge_base = row.get("merge_base") or ""
    if (not project.selected(row, number) or (row.get("head") or {}).get("sha") != head
            or not all(SHA.fullmatch(sha) for sha in (head, base, merge_base))):
        raise PluginError("revision_changed")
    if project.git("merge-base", base, head, error="fetch_commits") != merge_base:
        raise PluginError("revision_changed")
    discussions = []
    project.api.deadline = min(project.api.deadline, time.monotonic() + 10)
    try:
        for thread in project.discussions(number, head):
            if len(discussions) >= 300:
                raise PluginError("too_many_results")
            discussions.append(thread)
    except (PluginError, KeyError, TypeError, ValueError, AttributeError):
        discussions.append({"notice": "Some Forgejo discussions could not be loaded. Check the original PR before approving."})
    return {"own": row["user"]["id"] == project.uid, "repository": project.repo, "base": merge_base, "head": head,
            "project": project.name, "title": f"#{number} {row['title']}", "discussions": discussions}


OPERATIONS = {"reviews.list": listing, "reviews.open": open_review}
