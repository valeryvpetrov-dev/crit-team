"""Surface regular text documents immediately inside the selected directory."""
from datetime import datetime, timezone
import hashlib
import os
from pathlib import Path
import stat

LIMIT = 8 << 20


def entries(folder):
    if not Path(folder).is_dir() or Path(folder).resolve() != Path(folder):
        raise PluginError("folder_changed")
    for path in sorted(Path(folder).iterdir()):
        if path.name.startswith(".") or path.suffix.lower() not in {".md", ".markdown", ".txt"}:
            continue
        if any(0xD800 <= ord(c) <= 0xDFFF for c in path.name):
            continue
        if not path.is_symlink() and path.is_file():
            yield hashlib.sha256(os.fsencode(path)).hexdigest(), path


def card(key, path):
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(fd, "rb") as stream:
        info = os.fstat(fd)
        if not stat.S_ISREG(info.st_mode) or info.st_size > LIMIT:
            return None
        raw = stream.read(LIMIT + 1)
    if len(raw) > LIMIT:
        return None
    raw.decode("utf-8")
    return {"id": key, "title": path.name, "kind": "Document", "project": path.parent.name,
            "head": hashlib.sha256(raw).hexdigest(),
            "started_at": datetime.fromtimestamp(info.st_mtime, timezone.utc).isoformat()}


def listing(data, state, folder):
    result = []
    for key, path in entries(folder):
        try:
            item = card(key, path)
        except (OSError, UnicodeError):
            continue
        if item:
            result.append(item)
    return result


def open_review(data, state, folder):
    for key, path in entries(folder):
        if key == data["id"]:
            item = card(key, path)
            if item and item["head"] == data["head"]:
                return {"document": str(path), "head": item["head"], "title": item["title"], "project": item["project"]}
    raise PluginError("revision_changed")


OPERATIONS = {"reviews.list": listing, "reviews.open": open_review}
