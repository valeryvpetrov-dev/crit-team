"""Explain each suggestion. Explicit priorities and pinned reviews win."""
import re
from datetime import datetime, timezone


def update(data, state):
    now = datetime.now(timezone.utc)
    items = []
    for index, card in enumerate(data["reviews"]):
        if card["state"] == "finished" or card.get("priority") or card.get("manual"):
            continue
        if card.get("blocks", 0) > 0:
            priority, reason = 3, "blocking"
        elif card.get("followup") == "reply":
            priority, reason = 3, "reply"
        elif card.get("has_delta") or card.get("round", 0) > 1 or card.get("followup") == "revision":
            priority, reason = 2, "revision"
        elif card["state"] == "assigned" and not card.get("own"):
            stamp = datetime.fromisoformat(re.sub(r"\.\d+", "", card["started_at"]).replace("Z", "+00:00"))
            if stamp.year > 1 and (now - stamp).days >= 1:
                priority, reason = 3, "waiting"
            elif (0 < card.get("estimate_minutes", 0) <= 3 or
                  (not card.get("estimate_minutes") and 0 < card.get("files", 0) <= 2 and card.get("lines", 0) <= 60)):
                priority, reason = 3, "quick"
            else:
                priority, reason = 2, "assigned"
        else:
            continue
        items.append({"index": index, "priority": priority, "reason": reason})
    return {"items": items}


OPERATIONS = {"queue.update": update}
