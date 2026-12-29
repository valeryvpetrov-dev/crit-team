"""Forgejo REST client restricted to the configured instance origin."""
import ipaddress
import json
import os
import re
import time
from urllib.parse import urlencode, urlsplit
from urllib.request import HTTPRedirectHandler, ProxyHandler, Request, build_opener


SHA = re.compile(r"[a-f0-9]{40}|[a-f0-9]{64}")
PROJECT = re.compile(r"[a-zA-Z0-9-]+/[a-zA-Z0-9_.-]+")
MAX_RESPONSE = 4 << 20


def origin(value):
    """Allow HTTPS origins and loopback HTTP for local Forgejo instances."""
    if not value.isascii() or re.search(r"[\\\s\x00-\x1f\x7f]", value):
        raise ValueError("Invalid origin")
    url = urlsplit(value)
    hostname, port = url.hostname, url.port
    if (not hostname or url.username is not None or url.password is not None
            or url.path not in ("", "/") or "?" in value or "#" in value):
        raise ValueError("Invalid origin")
    try:
        addr = ipaddress.ip_address(hostname)
    except ValueError:
        addr = None
        if not re.fullmatch(r"[a-z0-9][a-z0-9.-]*", hostname) or ".." in hostname:
            raise ValueError("Invalid origin") from None
    if url.scheme != "https" and not (url.scheme == "http" and addr and addr.is_loopback):
        raise ValueError("Invalid origin")
    host = f"[{hostname}]" if addr and addr.version == 6 else hostname
    if url.netloc.lower() != host + (f":{port}" if port is not None else ""):
        raise ValueError("Invalid origin")
    if port is None or port == (443 if url.scheme == "https" else 80):
        return f"{url.scheme}://{host}"
    if port == 0:
        raise ValueError("Invalid origin")
    return f"{url.scheme}://{host}:{port}"


def project(value):
    if not PROJECT.fullmatch(value) or value.split("/")[1] in (".", ".."):
        raise ValueError("Invalid repository")
    return value


def positive(value):
    return type(value) is int and value > 0


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None


class Forgejo:
    def __init__(self, host, name, deadline=25):
        try:
            self.origin = origin(host)
            self.name = project(name)
            authorized = origin(os.environ.get("FORGEJO_URL", ""))
        except (ValueError, TypeError):
            raise PluginError("check_forgejo") from None
        token = os.environ.get("FORGEJO_TOKEN", "")
        if authorized != self.origin or not re.fullmatch(r"[!-~]{1,2048}", token):
            raise PluginError("check_forgejo")
        # No proxy environment or redirects. Never use absolute endpoints from
        # pagination, clone metadata, discussions or the browser.
        self.opener = build_opener(ProxyHandler({}), NoRedirect())
        self.headers = {"Authorization": "token " + token, "Accept": "application/json"}
        self.endpoint = "repos/" + self.name
        self.deadline = time.monotonic() + deadline

    def request(self, path, payload=None, raw=False):
        if not re.fullmatch(r"[a-zA-Z0-9_./?=&%-]+", path) or ".." in path.split("/"):
            raise PluginError("wrong_target")
        timeout = min(5, self.deadline - time.monotonic())
        if timeout <= 0:
            raise PluginError("forgejo_timeout")
        headers = dict(self.headers)
        body = None
        if payload is not None:
            headers["Content-Type"] = "application/json"
            body = json.dumps(payload).encode()
        elif raw:
            headers["Accept"] = "text/plain"
        request = Request(self.origin + "/api/v1/" + path, data=body, headers=headers)
        try:
            with self.opener.open(request, timeout=timeout) as response:
                data = response.read(MAX_RESPONSE + 1)
                if len(data) > MAX_RESPONSE:
                    raise ValueError("Response exceeds limit")
                value = data.decode("utf-8") if raw else json.loads(data)
                return value, response.headers
        except (OSError, ValueError):
            raise PluginError("check_forgejo" if payload is None else "delivery_uncertain") from None

    def get(self, path, raw=False):
        value, _ = self.request(path, raw=raw)
        return value

    def pages(self, path, **params):
        count = 0
        for page in range(1, 21):
            rows, headers = self.request(path + "?" + urlencode(dict(params, page=page, limit=30)))
            if not isinstance(rows, list):
                raise PluginError("check_forgejo")
            yield from rows
            count += len(rows)
            total = headers.get("X-Total-Count", "")
            more = bool(re.search(r'rel="?next\b', headers.get("Link", ""), re.I))
            # Forgejo filters other users' drafts after pagination. A page
            # can be empty even when later pages contain our own drafts.
            if more:
                continue
            if total.isdecimal():
                if count >= int(total) or page * 30 >= int(total):
                    return
            elif len(rows) < 30:
                return
        raise PluginError("too_many_results")

    def pull(self, number):
        return f"{self.endpoint}/pulls/{number}"

    def issue(self, number):
        return f"{self.endpoint}/issues/{number}"

    def validate_pull(self, row, pid, number):
        base = row.get("base") or {}
        repo = base.get("repo") or {}
        if (row.get("number") != number or not positive(number) or not positive(pid)
                or base.get("repo_id") != pid or repo.get("id") != pid
                or repo.get("full_name", "").lower() != self.name.lower()
                or row.get("state") != "open" or row.get("draft") is not False or row.get("merged")):
            raise PluginError("revision_changed")

    def link(self, number, anchor):
        return f"{self.origin}/{self.name}/pulls/{number}#{anchor}"

    def discussion(self, number, head, kind, note, review=None):
        target = note.get("id")
        if not positive(target):
            raise PluginError("check_forgejo")
        provenance = f"{kind}-{target}"
        if kind == "code":
            if note.get("pull_request_review_id") != review or not positive(review):
                raise PluginError("check_forgejo")
            provenance = f"code-{review}-{target}"
        url = self.link(number, f"issuecomment-{target}")
        if kind == "review":
            # The review ID and its associated timeline comment ID are distinct.
            url = f"{self.origin}/{self.name}/pulls/{number}"
            review_url = note.get("html_url") or ""
            if re.fullmatch(re.escape(url) + r"#issuecomment-[1-9][0-9]*", review_url):
                url = review_url
        message = {"body": note["body"]}
        author = (note.get("user") or {}).get("login")
        if author:
            message["author"] = author
        result = {"thread_id": provenance, "url": url, "messages": [message]}
        if kind == "code":
            if note.get("resolver"):
                result["resolved"] = True
            if note.get("path"):
                result["path"] = note["path"]
            # Forgejo positions can refer to an older blame commit.
            # Keep the file without guessing a line on the current diff.
            if note.get("commit_id") == head:
                line, side = note.get("position"), "new"
                if not positive(line):
                    line, side = note.get("original_position"), "old"
                if note.get("path") and positive(line):
                    result.update(path=note["path"], line=line, side=side)
        return result

    def read_thread(self, number, head, thread_id):
        match = re.fullmatch(r"(review|note)-([1-9][0-9]{0,18})", thread_id)
        code = re.fullmatch(r"code-([1-9][0-9]{0,18})-([1-9][0-9]{0,18})", thread_id)
        if code:
            review, comment = map(int, code.groups())
            rows = self.get(f"{self.pull(number)}/reviews/{review}/comments")
            row = next((row for row in rows if row.get("id") == comment), {})
            result = self.discussion(number, head, "code", row, review)
        elif match:
            kind, target = match.groups()
            if kind == "note":
                # The single-comment endpoint is also repository-wide on
                # Forgejo. Match the ID in the PR's own public conversation.
                row = next((row for row in self.get(self.issue(number) + "/comments")
                            if row.get("id") == int(target)), {})
            else:
                row = self.get(f"{self.pull(number)}/reviews/{target}")
            result = self.discussion(number, head, kind, row)
        else:
            raise PluginError("wrong_target")
        if result["thread_id"] != thread_id:
            raise PluginError("discussion_changed")
        return result
