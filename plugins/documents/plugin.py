"""Surface regular text documents immediately inside the selected directory."""
from datetime import datetime, timezone
import hashlib
import json
import tempfile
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
    return {"id": key, "title": path.name, "kind": "Document", "own": True, "project": path.parent.name,
            "head": hashlib.sha256(raw).hexdigest(),
            "started_at": datetime.fromtimestamp(info.st_mtime, timezone.utc).isoformat()}


def listing(data, state, folder):
    # Only reuse a digest for the list. Open always rereads and verifies the
    # actual bytes, even on filesystems with coarse timestamps.
    # Local updates keep the data directory. Rebuild cached cards if the
    # installed plugin changed, even when the document itself did not.
    revision = hashlib.sha256(Path(__file__).read_bytes()).hexdigest()
    cache = state / "index.json"
    try:
        index = json.loads(cache.read_text(encoding="utf-8"))
        if not isinstance(index, dict):
            index = {}
    except (OSError, ValueError):
        index = {}
    current, result = {}, []
    for key, path in entries(folder):
        try:
            info = path.lstat()
            if not stat.S_ISREG(info.st_mode) or info.st_size > LIMIT:
                continue
            signature = [revision, info.st_dev, info.st_ino, info.st_size, info.st_mtime_ns, info.st_ctime_ns]
            cached = index.get(key)
            if isinstance(cached, dict) and cached.get("signature") == signature:
                item = cached.get("card")
            else:
                item = card(key, path)
        except (OSError, UnicodeError):
            continue
        if item:
            current[key] = {"signature": signature, "card": item}
            result.append(item)
    if current != index:
        try:
            with tempfile.TemporaryDirectory(dir=state) as temp:
                staged = Path(temp) / "index.json"
                staged.write_text(json.dumps(current), encoding="utf-8")
                staged.chmod(0o600)
                staged.replace(cache)
        except OSError:
            pass  # The index is optional.
    return result


def open_review(data, state, folder):
    for key, path in entries(folder):
        if key == data["id"]:
            item = card(key, path)
            if item and item["head"] == data["head"]:
                return {"own": True, "document": str(path), "head": item["head"], "title": item["title"], "project": item["project"]}
    raise PluginError("revision_changed")


OPERATIONS = {"reviews.list": listing, "reviews.open": open_review}
