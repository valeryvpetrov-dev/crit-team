"""Summarize an exact earlier revision without guessing a verdict."""


def transform(data, state):
    guide = data["story"]
    previous = data.get("previous")
    if not previous:
        return guide
    summary = f"Changes since `{previous['head'][:12]}`."
    if previous["replayed"]:
        summary += " The previous patch was replayed on the current base."
    if previous["found"]:
        threads = data.get("threads") or []
        resolved = sum(1 for thread in threads if thread.get("resolved"))
        summary += f" Previous comments · {len(threads) - resolved} open, {resolved} resolved."
    else:
        summary += " No saved review matches that range."
    guide["prologue"]["overview"] += "\n\n" + summary
    return guide


def load(data, state):
    # Include review-level notes and earlier carried discussions even when
    # their original file is absent. Their old line numbers are not anchors.
    candidates = data["candidates"]
    selected, seen = [], set()
    for index, item in sorted(enumerate(candidates), key=lambda row: row[1]["path"]):
        identity = item["id"]
        if not identity or identity in seen:
            continue
        seen.add(identity)
        link = bool(item["path"] and item["side"] == "new" and item["start"] > 0
                    and not item["carried"] and not item["drifted"] and not item["resolved"])
        selected.append({"index": index, "id": identity, "link": link})
    return {"threads": selected}


OPERATIONS = {"guide.transform": transform, "history.load": load}
