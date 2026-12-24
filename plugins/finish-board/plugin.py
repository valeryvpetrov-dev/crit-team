"""Save one record per event and render finished rounds as plain text in Markdown."""
from datetime import datetime, timezone
import fcntl
import hashlib
import json
from pathlib import Path
import tempfile


def save(path, text):
    with tempfile.TemporaryDirectory(dir=path.parent) as temp:
        stage = Path(temp) / path.name
        stage.write_text(text, encoding="utf-8")
        stage.chmod(0o600)
        stage.replace(path)


def render(state):
    lines = ["# Review decisions", ""]
    for path in sorted(state.glob("finished-*.json"), key=lambda p: p.stat().st_mtime_ns, reverse=True):
        try:
            event = json.loads(path.read_text(encoding="utf-8"))
            card = event["card"]
            title = " ".join(card["title"].split())
            project = " ".join(card.get("project", "").split())
            stamp = datetime.fromtimestamp(path.stat().st_mtime, timezone.utc).strftime("%Y-%m-%d %H:%M UTC")
            lines.append(f"    {stamp}  {event['verdict']}  {project}  {card.get('head', '')[:12]}  round {card['round']}  {title}")
        except (OSError, ValueError, KeyError, TypeError, AttributeError):
            lines.append("    Unreadable receipt. Check the local event files.")
    save(state / "decisions.md", "\n".join(lines) + "\n")


def notify(event, state):
    if event["kind"] not in ("review.ready", "review.finished"):
        raise PluginError("unsupported_event")
    card = event["card"]
    key = json.dumps([card["id"], card["generation"], card["round"]]).encode()
    kind = event["kind"].split(".")[1]
    path = state / f"{kind}-{hashlib.sha256(key).hexdigest()}.json"
    with (state / ".lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        if not path.exists():
            save(path, json.dumps(event, ensure_ascii=False) + "\n")
        if kind == "finished":
            render(state)
    return {}


OPERATIONS = {"events.notify": notify}
