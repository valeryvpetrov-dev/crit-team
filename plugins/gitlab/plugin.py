"""Read assigned MRs with glab. Only open commits available in the selected clone."""
from concurrent.futures import ThreadPoolExecutor
import hashlib
import json
import re
import subprocess
import time

SUPPORTS_WATCH = True
SHA = re.compile(r"[a-f0-9]{40}|[a-f0-9]{64}")


class Project:
    def __init__(self, state, host, project, repo, watch=None):
        self.watch = int(watch) if watch is not None else None
        self.state, self.host, self.project, self.repo = state, host, int(project), repo
        self.endpoint = f"projects/{self.project}"
        self.prefix = hashlib.sha256(f"{host}/{project}".encode()).hexdigest()[:24]
        try:
            origin = subprocess.check_output(["git", "remote", "get-url", "origin"], cwd=repo,
                                             text=True, timeout=3).strip()
        except (OSError, subprocess.SubprocessError):
            raise PluginError("project_mismatch")
        with ThreadPoolExecutor(max_workers=2) as pool:
            info, user = pool.map(self.get, [self.endpoint, "user"])
        if info["id"] != self.project or origin not in (info["ssh_url_to_repo"], info["http_url_to_repo"]):
            raise PluginError("project_mismatch")
        self.label = info["path_with_namespace"]
        self.uid = user["id"]
        self.root = info.get("default_branch")

    def get(self, endpoint):
        try:
            return json.loads(subprocess.check_output(
                ["glab", "api", "--hostname", self.host, endpoint], cwd=self.state, timeout=5))
        except (OSError, ValueError, subprocess.SubprocessError):
            raise PluginError("check_glab")

    def pages(self, endpoint):
        joiner = "&" if "?" in endpoint else "?"
        started = time.monotonic()
        for page in range(1, 21):
            if time.monotonic() - started > 8:
                raise PluginError("too_many_results")
            rows = self.get(f"{endpoint}{joiner}per_page=100&page={page}")
            yield from rows
            if len(rows) < 100:
                return
        raise PluginError("too_many_results")

    def selected(self, row):
        if row["target_project_id"] != self.project or row["state"] != "opened" or row["draft"]:
            return False
        if self.watch is not None:
            return row["iid"] == self.watch
        return (row["author"]["id"] != self.uid
                and any(person["id"] == self.uid for person in row["reviewers"]))

    def reviews(self):
        path = f"{self.endpoint}/merge_requests?state=opened&scope=all&reviewer_id={self.uid}"
        rows = (self.pages(path) if self.watch is None
                else [self.get(f"{self.endpoint}/merge_requests/{self.watch}")])
        return [row for row in rows if self.selected(row) and SHA.fullmatch(row.get("sha") or "")]

    def stack(self, row, rows):
        if self.watch is not None:
            return []
        parents = []
        seen = {row["iid"]}
        while row["source_project_id"] == self.project:
            if row["target_branch"] == self.root:
                return parents
            matches = [item for item in rows if item["source_project_id"] == self.project
                       and item["source_branch"] == row["target_branch"]]
            if len(matches) != 1 or matches[0]["iid"] in seen:
                return []
            refs = row.get("diff_refs") or {}
            if refs.get("base_sha") and refs["base_sha"] != matches[0]["sha"]:
                return []
            row = matches[0]
            seen.add(row["iid"])
            parents.append(row)
        return []

    def revision(self, iid, head):
        if self.watch is not None and iid != self.watch:
            raise PluginError("wrong_target")
        row = self.get(f"{self.endpoint}/merge_requests/{iid}")
        refs = row.get("diff_refs") or {}
        if (row["iid"] != iid or not self.selected(row) or row["sha"] != head
                or refs.get("head_sha") != head or not SHA.fullmatch(head)
                or not SHA.fullmatch(refs.get("base_sha") or "")):
            raise PluginError("revision_changed")
        return row, refs["base_sha"]

    def discussions(self, row):
        result = []
        for thread in self.pages(f"{self.endpoint}/merge_requests/{row['iid']}/discussions"):
            notes = [note for note in thread["notes"] if not note.get("system")]
            if not notes:
                continue
            first = notes[0]
            pos = first.get("position") or {}
            if (pos.get("head_sha") != row["sha"]
                    or pos.get("base_sha") != row["diff_refs"]["base_sha"]):
                pos = {}
            result.append({
                "path": pos.get("new_path") or pos.get("old_path") or "",
                "line": pos.get("new_line") or pos.get("old_line") or 0,
                "resolved": bool(first.get("resolved")),
                "url": f"{row['web_url']}#note_{first['id']}",
                "messages": [{"author": note["author"]["username"], "body": note["body"]} for note in notes],
            })
        return result


def listing(data, state, *args):
    project = Project(state, *args)
    rows = project.reviews()
    return [{"id": f"{project.prefix}-{row['iid']}", "kind": "Watched MR" if project.watch else "Merge request",
             "title": f"!{row['iid']} {row['title']}", "project": project.label,
             "head": row["sha"], "own": row["author"]["id"] == project.uid, "started_at": row["updated_at"],
             "has_stack": bool(project.stack(row, rows))} for row in rows]


def open_review(data, state, *args):
    project = Project(state, *args)
    match = re.fullmatch(project.prefix + r"-([1-9][0-9]*)", data["id"])
    if not match:
        raise PluginError("wrong_target")
    row, base = project.revision(int(match[1]), data["head"])
    try:
        discussions = project.discussions(row)
    except (PluginError, KeyError, TypeError, ValueError, AttributeError):
        discussions = [{"notice": "GitLab discussions could not be loaded. Check the original MR before approving."}]
    target = {"own": row["author"]["id"] == project.uid, "repository": project.repo, "base": base, "head": data["head"],
              "project": project.label, "title": f"!{row['iid']} {row['title']}", "discussions": discussions}
    if data.get("scope") in ("layer", "delta"):
        return target
    parents = project.stack(row, project.reviews())
    if not parents and data.get("scope") == "stack":
        raise PluginError("stack_changed")
    if parents:
        current = base
        for parent in parents:
            if current != parent["sha"]:
                raise PluginError("stack_changed")
            try:
                verified, current = project.revision(parent["iid"], current)
            except PluginError as error:
                if str(error) == "revision_changed":
                    raise PluginError("stack_changed")
                raise
            if any(verified[k] != parent[k] for k in ("source_project_id", "source_branch", "target_branch")):
                raise PluginError("stack_changed")
        else:
            target["full_base"] = current
    return target


OPERATIONS = {"reviews.list": listing, "reviews.open": open_review}
