"""Accept suggestions only. Crit checks paths, sides and line numbers before saving."""


def transform(data, state, executable):
    guide = data["story"]
    result = call_provider(executable, "review.suggest", data["context"])
    drafts = result["review_drafts"]
    if (not isinstance(drafts, list) or len(drafts) > 200 or
            any(not isinstance(d, dict) or set(d) != {"path", "side", "line", "body"} for d in drafts)):
        raise PluginError("invalid_drafts")
    if drafts:
        guide["prologue"].setdefault("review_drafts", []).extend(drafts)
    return guide


OPERATIONS = {"guide.transform": transform}
