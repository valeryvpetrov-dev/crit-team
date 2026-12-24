"""Durable per-round bookmarks. Only the host may verify a Finish."""
import fcntl
import hashlib
import json
from pathlib import Path
import re
import tempfile


def token(identity):
    return hashlib.sha256(json.dumps(identity, sort_keys=True).encode()).hexdigest()[:32]


def run(data, state, launcher=None):
    action = data["action"]
    if action == "start":
        identity = data["identity"]
        if not identity.get("generation") or not identity.get("id") or not identity.get("round"):
            raise PluginError("invalid_round")
        key = token(identity)
    else:
        key = data["key"]
        if not re.fullmatch("[0-9a-f]{32}", key):
            raise PluginError("invalid_key")
    path = state / (key + ".json")
    with (state / ".lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        if path.is_file():
            record = json.loads(path.read_text())
            if token(record["identity"]) != key:
                raise PluginError("invalid_bookmark")
        elif action == "start":
            record = {"identity": identity, "key": key, "status": "waiting"}
        else:
            raise PluginError("unknown_bookmark")
        if action in ("read", "status"):
            return record
        if action not in ("start", "pause", "resume"):
            raise PluginError("unknown_action")
        if action in ("pause", "resume"):
            if data.get("identity") != record["identity"]:
                raise PluginError("round_changed")
            record["status"] = "paused" if action == "pause" else "waiting"
        with tempfile.TemporaryDirectory(dir=state) as folder:
            temp = Path(folder) / "record"
            temp.write_text(json.dumps(record))
            temp.chmod(0o600)
            temp.replace(path)
        return record


OPERATIONS = {"workflow.run": run}
