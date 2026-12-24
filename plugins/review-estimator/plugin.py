"""Calibrate a change-size estimate using this local profile's recent active time."""
import hashlib
import math
import sqlite3
import statistics


def database(state):
    db = sqlite3.connect(state / "pace.sqlite3", timeout=1)
    db.execute("""CREATE TABLE IF NOT EXISTS pace (
                  key TEXT PRIMARY KEY, seconds INTEGER DEFAULT 0, baseline INTEGER,
                  finished TEXT)""")
    return db


def key(data):
    identity = f"{data.get('session') or data['id']}:{data['generation']}:{data['round']}"
    return hashlib.sha256(identity.encode()).hexdigest()


def record(data, state):
    seconds = data["seconds"]
    if type(seconds) is not int or not 1 <= seconds <= 30:
        raise PluginError("invalid_seconds")
    with database(state) as db:
        db.execute("""INSERT INTO pace(key,seconds) VALUES (?,?)
                      ON CONFLICT(key) DO UPDATE SET seconds=seconds+excluded.seconds""",
                   (key(data), seconds))
    return {}


def baseline(card):
    files, lines = max(card.get("files", 0), 0), max(card.get("lines", 0), 0)
    if not files and not lines:
        return 180 if card.get("kind") in ("files", "Document") else 300
    return min(14400, 60 + files * (25 if lines else 70) + lines * 2)


def update(data, state):
    with database(state) as db:
        for card in data["reviews"]:
            if card["state"] == "assigned" or not card.get("generation") or not card.get("round"):
                continue
            identity = key(card)
            if card["state"] == "finished":
                db.execute("""UPDATE pace SET finished=?, baseline=coalesce(baseline,?)
                              WHERE key=? AND finished IS NULL""",
                           (card["started_at"], baseline(card), identity))
            else:
                db.execute("""INSERT INTO pace(key,baseline) VALUES (?,?)
                              ON CONFLICT(key) DO UPDATE SET baseline=excluded.baseline""",
                           (identity, baseline(card)))
        # Ignore accidental opens, bound outliers and ease into calibration.
        ratios = [min(4, max(0.25, seconds / expected)) for seconds, expected in db.execute(
            """SELECT seconds,baseline FROM pace WHERE seconds >= 20 AND finished IS NOT NULL
               ORDER BY finished DESC LIMIT 30""")]
        weight = min(len(ratios) / 5, 1)
        pace = 1 + weight * (statistics.median(ratios) - 1) if ratios else 1
        db.execute("""DELETE FROM pace WHERE finished IS NOT NULL AND key NOT IN
                      (SELECT key FROM pace WHERE finished IS NOT NULL ORDER BY finished DESC LIMIT 100)""")
    return {"items": [{"index": index, "minutes": max(1, math.ceil(baseline(card) * pace / 60))}
                      for index, card in enumerate(data["reviews"]) if card["state"] != "finished"]}


OPERATIONS = {"queue.update": update, "activity.record": record}
