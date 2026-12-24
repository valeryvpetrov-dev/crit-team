"""Local counters only. No project names, comment contents or browser addresses."""
import hashlib
import sqlite3


def database(state):
    db = sqlite3.connect(state / "activity.sqlite3", timeout=1)
    db.execute("""CREATE TABLE IF NOT EXISTS activity (
               key TEXT PRIMARY KEY, seconds INTEGER DEFAULT 0, verdict TEXT)""")
    return db


def key(data):
    identity = f"{data.get('session') or data['id']}:{data['generation']}:{data['round']}"
    return hashlib.sha256(identity.encode()).hexdigest()


def record(data, state):
    seconds = data["seconds"]
    if type(seconds) is not int or not 1 <= seconds <= 30:
        raise PluginError("invalid_seconds")
    with database(state) as db:
        db.execute("""INSERT INTO activity(key,seconds) VALUES (?,?)
                      ON CONFLICT(key) DO UPDATE SET seconds=seconds+excluded.seconds""",
                   (key(data), seconds))
    return {}


def summary(db):
    row = db.execute("""SELECT coalesce(sum(seconds),0), count(*), count(verdict),
                      count(case when verdict='approved' then 1 end),
                      count(case when verdict='changes_requested' then 1 end),
                      count(case when verdict='discussed' then 1 end)
                      FROM activity""").fetchone()
    return dict(zip(("active_seconds", "sessions", "finished", "approved", "changes_requested", "discussed"), row))


def report(data, state):
    with database(state) as db:
        return summary(db)


def update(data, state):
    items = []
    with database(state) as db:
        for index, card in enumerate(data["reviews"]):
            if card["state"] == "assigned" or not card.get("generation") or not card.get("round"):
                continue
            identity = key(card)
            if card["state"] == "finished":
                db.execute("INSERT OR IGNORE INTO activity(key) VALUES (?)", (identity,))
                db.execute("UPDATE activity SET verdict=? WHERE key=? AND verdict IS NULL",
                           (card.get("verdict", "unknown"), identity))
            row = db.execute("SELECT seconds FROM activity WHERE key=?", (identity,)).fetchone()
            if row and row[0]:
                items.append({"index": index, "seconds": row[0]})
        return {"items": items, "analytics": summary(db)}


OPERATIONS = {"queue.update": update, "activity.record": record, "activity.report": report}
