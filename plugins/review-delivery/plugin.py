"""Publish only the reviewed snapshot. Never run a general-purpose sync or retry a POST."""
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import subprocess
import tempfile
import time


EVENTS = {"comment": "COMMENT", "approve": "APPROVE", "request-changes": "REQUEST_CHANGES"}
SHA = re.compile(r"[a-f0-9]{40}|[a-f0-9]{64}")


def digest(value):
    return hashlib.sha256(json.dumps(value, sort_keys=True).encode()).hexdigest()


def save(path, record):
    # Commit the pending marker before attempting a write, even if the host
    # later cancels this process while the CLI is still sending the request.
    with tempfile.TemporaryDirectory(dir=path.parent) as temp:
        stage = Path(temp) / path.name
        with stage.open("x", encoding="utf-8") as file:
            stage.chmod(0o600)
            json.dump(record, file)
            file.flush()
            os.fsync(file.fileno())
        stage.replace(path)


class Remote:
    def __init__(self, state, target):
        self.state = state
        self.host = target["host"].lower()
        self.head, self.base = target["head"], target["base"]
        self.project = target.get("project", "")
        self.pid, self.number = target["project_id"], target["number"]
        if (not SHA.fullmatch(self.head) or not SHA.fullmatch(self.base)
                or any(type(n) is not int or n <= 0 for n in (self.pid, self.number))):
            raise PluginError("wrong_target")
        self.github = target["provider"] == "github"
        if self.github:
            if (self.host != "github.com" or not re.fullmatch(r"[a-zA-Z0-9-]+/[a-zA-Z0-9_.-]+", self.project)
                    or self.project.split("/")[1] in (".", "..")):
                raise PluginError("wrong_target")
            self.repo = "repos/" + self.project
            self.path = f"{self.repo}/pulls/{self.number}"
        elif target["provider"] == "gitlab" and re.fullmatch(r"[a-z0-9][a-z0-9.-]*", self.host):
            self.repo = f"projects/{self.pid}"
            self.path = f"{self.repo}/merge_requests/{self.number}"
        else:
            raise PluginError("wrong_target")
        self.key = digest([target["provider"], self.host, self.pid, self.number, self.head])

    def api(self, endpoint, payload=None):
        cli = "gh" if self.github else "glab"
        args = [cli, "api", "--hostname", self.host, endpoint]
        body = b""
        if payload is not None:
            args += ["--method", "POST", "--header", "Content-Type: application/json", "--input", "-"]
            body = json.dumps(payload).encode()
        try:
            result = subprocess.check_output(args, cwd=self.state, timeout=5, input=body,
                                             stderr=subprocess.DEVNULL)
            if payload is None:
                return json.loads(result)
        except (OSError, ValueError, subprocess.SubprocessError):
            raise PluginError("check_" + cli if payload is None else "delivery_uncertain")

    def verify(self, event):
        user = self.api("user")
        row = self.api(self.path)
        if self.github:
            repo = row["base"]["repo"]
            if (repo["id"] != self.pid or repo["full_name"].lower() != self.project.lower()
                    or row["number"] != self.number or row["state"] != "open" or row["draft"]
                    or row["head"]["sha"] != self.head):
                raise PluginError("revision_changed")
            base = row["base"]["sha"]
            if not SHA.fullmatch(base):
                raise PluginError("revision_changed")
            if base != self.base:
                comparison = self.api(f"{self.repo}/compare/{base}...{self.head}?per_page=1")
                if comparison["merge_base_commit"]["sha"] != self.base:
                    raise PluginError("revision_changed")
            owner, account = row["user"]["id"], user["login"]
            label = f"{self.project} #{self.number}"
        else:
            refs = row.get("diff_refs") or {}
            if (row["target_project_id"] != self.pid or row["iid"] != self.number
                    or row["state"] != "opened" or row["draft"] or row["sha"] != self.head
                    or refs.get("head_sha") != self.head or refs.get("base_sha") != self.base):
                raise PluginError("revision_changed")
            owner, account = row["author"]["id"], user["username"]
            label = f"{self.project or self.repo} !{self.number}"
            if self.project:
                label += f" (project {self.pid})"
            if event == "request-changes" and self.api(self.path + "/draft_notes") != []:
                raise PluginError("drafts_present")
        if event != "comment" and owner == user["id"]:
            raise PluginError("own_review")
        return {"account": account, "user_id": user["id"], "target": f"{self.host}/{label}",
                "head": self.head, "base": self.base}

    def publish(self, event, body, inline):
        if self.github:
            payload = {"event": EVENTS[event], "commit_id": self.head}
            if body:
                payload["body"] = body
            if inline:
                payload["comments"] = inline
            self.api(self.path + "/reviews", payload)
        elif event == "request-changes":
            self.api(self.path + "/draft_notes/bulk_publish",
                     {"reviewer_state": "requested_changes", "note": body})
        elif body:
            self.api(self.path + "/notes", {"body": body})
        else:
            self.api(self.path + "/approve", {"sha": self.head})


def diff_lines(files):
    # Only use lines actually present on the given side of one GitHub hunk.
    # Missing, truncated and later-page patches use the review body instead.
    result = {}
    for file in files:
        hunk = 0
        lines = {}
        for line in (file.get("patch") or "").split("\n"):
            match = re.match(r"^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@", line)
            if match:
                old, new = map(int, match.groups())
                hunk += 1
            elif hunk and line:
                if line[0] in " -":
                    if line[0] == "-":
                        lines["LEFT", old] = hunk
                    old += 1
                if line[0] in " +":
                    lines["RIGHT", new] = hunk
                    new += 1
        result[file["filename"]] = lines
    return result


def entries(review):
    for comment in review.get("review_comments") or []:
        yield "", comment
    for path, file in sorted((review.get("files") or {}).items()):
        for comment in file.get("comments") or []:
            yield path, comment


def check_attachments(text):
    # Crit puts the original filename in the Markdown alt text. Reject the
    # whole message before preview rather than guessing which text is safe.
    if re.search(r"(?i)(?:^|[\s(<])(?:\.?/)?(?:api/)?attachments/", text):
        raise PluginError("local_attachment")


def compose(data, remote, sent):
    event, message = data["event"], data.get("message", "").strip()
    if event not in EVENTS:
        raise PluginError("invalid_event")
    notes, inline, keys = [], [], set()
    patches = None
    skipped = 0
    focus = f"range:{remote.base}..{remote.head}"
    message_key = digest(["message", message])
    if message and message_key not in sent:
        check_attachments(message)
        notes.append(message)
        keys.add(message_key)
    for path, c in entries(data["review"]):
        skipped += len(c.get("replies") or [])
        if (any(c.get(k) for k in ("agent_only", "resolved", "github_id", "gitlab_note_id",
                                   "gitlab_discussion_id", "dom_anchor", "live", "drifted", "carried_forward"))
                or c.get("head_sha") not in (None, "", remote.head)
                or c.get("focus_key") not in (None, "", focus)
                or c.get("diff_scope") == "full_stack" or not c.get("body", "").strip()):
            skipped += 1
            continue
        if path and (path.startswith("/") or ".." in path.split("/") or re.search(r"[\x00-\x1f`]", path)):
            raise PluginError("invalid_path")
        body = c["body"].strip()
        check_attachments(body)
        start = c.get("start_line") or c.get("end_line", 0)
        end = c.get("end_line") or start
        side = "LEFT" if c.get("side") in ("old", "LEFT") else "RIGHT"
        key = digest([path, start, end, side, body] if path else ["message", body])
        if key in sent or key in keys:
            skipped += 1
            continue
        keys.add(key)
        label = path
        if path and c.get("scope") != "file" and 0 < start <= end:
            label += f":{start}" + (f"-{end}" if start != end else "") + (" (old)" if side == "LEFT" else "")
            if remote.github:
                if patches is None:
                    patches = diff_lines(remote.api(remote.path + "/files?per_page=100"))
                lines = patches.get(path, {})
                if (side, start) in lines and lines[side, start] == lines.get((side, end)):
                    item = {"path": path, "line": end, "side": side, "body": body}
                    if start != end:
                        item.update(start_line=start, start_side=side)
                    inline.append(item)
                    continue
        notes.append((f"`{label}`\n\n" if label else "") + body)
    body = "\n\n".join(notes)
    if not remote.github and re.search(r"(?m)^\s*/[a-zA-Z]", body):
        raise PluginError("quick_action")
    if event != "approve" and not body:
        if not inline:
            raise PluginError("no_new_comments")
        if event == "request-changes":
            raise PluginError("message_required")
    return {"event": event, "body": body, "inline": inline, "skipped": skipped,
            "message_sent": bool(message and message_key in sent)}, sorted(keys)


def handle(data, state, sending):
    remote = Remote(state, data["target"])
    path = state / (remote.key + ".json")
    with (state / (remote.key + ".lock")).open("a") as lock:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise PluginError("busy")
        record = json.loads(path.read_text(encoding="utf-8")) if path.exists() else {"sent": []}
        if record.get("pending"):
            raise PluginError("delivery_uncertain")
        previous = record.pop("preview", {})
        if sending:
            confirmation = data.get("confirmation")
            if (not confirmation or previous.get("token") != digest(confirmation)
                    or not 0 <= time.time() - previous["time"] <= 600):
                raise PluginError("new_preview")
            save(path, record)  # Consume the nonce before doing any remote work.
        plan, keys = compose(data, remote, record["sent"])
        event = plan["event"]
        if event != "comment" and record.get("decision") == event:
            raise PluginError("already_sent")
        plan.update(remote.verify(event))
        plan["provider"] = data["target"]["provider"]
        fingerprint = digest([plan, keys, data["review"].get("review_round"), data.get("message", "")])
        if not sending:
            token = secrets.token_urlsafe(32)
            record["preview"] = {"token": digest(token), "plan": fingerprint, "time": time.time()}
            save(path, record)
            return dict(plan, confirmation=token)
        if previous["plan"] != fingerprint:
            raise PluginError("new_preview")

        record["pending"] = fingerprint
        save(path, record)
        remote.publish(event, plan["body"], plan["inline"])
        record["sent"].extend(keys)
        # GitLab notes and approval are separate requests. Never replay a
        # published note if approval fails or the head changes between them.
        if not remote.github and event == "approve" and plan["body"]:
            record.pop("pending")
            save(path, record)
            try:
                identity = remote.verify(event)
                if any(plan[k] != value for k, value in identity.items()):
                    raise PluginError("new_preview")
            except (PluginError, KeyError, TypeError, ValueError, AttributeError):
                raise PluginError("note_sent_only") from None
            record["pending"] = fingerprint
            save(path, record)
            try:
                remote.publish(event, "", [])
            except PluginError:
                raise PluginError("approval_uncertain")
        if event != "comment":
            record["decision"] = event
        record.pop("pending")
        save(path, record)
        return {"sent": True}


def preview(data, state):
    return handle(data, state, False)


def send(data, state):
    return handle(data, state, True)


OPERATIONS = {"delivery.preview": preview, "delivery.send": send}
