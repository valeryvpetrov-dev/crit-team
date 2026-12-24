"""Prefer follow-ups, then priority and age. The host verifies and snapshots commits."""


def update(data, state):
    waiting = []
    opened = {(card.get("plugin"), card.get("source_id"), card.get("head"))
              for card in data["reviews"] if card["state"] != "assigned" and not card.get("stack")}
    for index, card in enumerate(data["reviews"]):
        if (card["state"] != "assigned" or card.get("preparation") or card.get("own")
                or card.get("kind") == "Document"
                or (card["plugin"], card["id"], card["head"]) in opened):
            continue
        urgent = card.get("has_delta") or card.get("followup") in ("revision", "reply")
        waiting.append((not urgent, -card.get("priority", 0), card["started_at"], index))
    return {"items": [{"index": row[-1], "prepare": True} for row in sorted(waiting)[:2]]}


OPERATIONS = {"queue.update": update}
