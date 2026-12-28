"""Read assigned MRs with glab. Only open commits available in the selected clone."""
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime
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
        timeout = 5
        if hasattr(self, "discussion_deadline"):
            timeout = min(timeout, self.discussion_deadline - time.monotonic())
            if timeout <= 0:
                raise PluginError("discussion_timeout")
        try:
            return json.loads(subprocess.check_output(
                ["glab", "api", "--hostname", self.host, endpoint], cwd=self.state, timeout=timeout))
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
                "side": "new" if pos.get("new_line") else "old" if pos.get("old_line") else "",
                "line": pos.get("new_line") or pos.get("old_line") or 0,
                "resolved": bool(first.get("resolved")),
                "thread_id": thread.get("id", ""),
                "resolvable": first.get("resolvable") is True,
                "url": f"{row['web_url']}#note_{first['id']}",
                "messages": [{"author": note["author"]["username"], "body": note["body"]} for note in notes],
            })
        return result

    def activity(self, iid):
        for thread in self.pages(f"{self.endpoint}/merge_requests/{iid}/discussions"):
            for note in thread["notes"]:
                if not note.get("system") and note["author"]["id"] != self.uid:
                    yield note["created_at"]


def listing(data, state, *args):
    started = time.monotonic()
    project = Project(state, *args)
    rows = project.reviews()
    cards = [{"id": f"{project.prefix}-{row['iid']}", "kind": "Watched MR" if project.watch else "Merge request",
              "title": f"!{row['iid']} {row['title']}", "project": project.label,
              "head": row["sha"], "own": row["author"]["id"] == project.uid, "started_at": row["updated_at"],
              "files": int(str(row.get("changes_count") or "0").rstrip("+") or "0"),
              "has_stack": bool(project.stack(row, rows))} for row in rows]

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

            def enrich(row):
                try:
                    detail, _ = project.revision(row["iid"], row["sha"])
                    if all(row[k] == detail[k] for k in ("source_project_id", "source_branch", "target_branch")):
                        return detail
                except (PluginError, KeyError, TypeError, ValueError, AttributeError):
                    pass
                return row

            if data.get("size_hints"):
                details = list(pool.map(enrich, rows[:12])) + rows[12:]
                by_id = {row["iid"]: card for row, card in zip(rows, cards)}
                for row, card in zip(details, cards):
                    size = str(row.get("changes_count") or "").rstrip("+")
                    if size.isdigit():
                        card["files"] = int(size)
                    parents = project.stack(row, details)
                    if not parents:
                        continue
                    refs = row.get("diff_refs") or {}
                    parent = parents[0]
                    if (refs.get("head_sha") == row["sha"] and refs.get("base_sha") == parent["sha"]
                            and (parent.get("diff_refs") or {}).get("head_sha") == parent["sha"]):
                        blocker = by_id[parent["iid"]]
                        blocker["blocks"] = blocker.get("blocks", 0) + 1
                        card["parent_id"] = blocker["id"]
                        card["parent_head"] = blocker["head"]
    return cards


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
