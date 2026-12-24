"""Match a source's most recent single-review Finish, never an unrelated stack."""
import re
from datetime import datetime


def stamp(value):
    value = re.sub(r"\.(\d+)", lambda m: "." + m[1][:6].ljust(6, "0"), value)
    return datetime.fromisoformat(value.replace("Z", "+00:00"))


def update(data, state):
    recent = {}
    for card in data["reviews"]:
        if card["state"] != "finished" or not card.get("source_id") or card.get("stack"):
            continue
        key = card["plugin"], card["source_id"]
        if key not in recent or stamp(card["started_at"]) > stamp(recent[key]["started_at"]):
            recent[key] = card
    items = []
    for index, card in enumerate(data["reviews"]):
        if card["state"] != "assigned":
            continue
        last = recent.get((card["plugin"], card["id"]))
        if not last:
            continue
        if card["head"] != last.get("head"):
            reason = "revision"
        elif card.get("activity_at") and stamp(card["activity_at"]) > stamp(last["started_at"]):
            reason = "reply"
        elif card.get("followup") == "unknown":
            reason = "unknown"
        elif card.get("has_stack") or card.get("has_delta"):
            continue  # Keep the action to inspect a separate range.
        else:
            reason = "quiet"
        items.append({"index": index, "followup": reason})
    return {"items": items}


OPERATIONS = {"queue.update": update}
