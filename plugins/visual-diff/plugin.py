"""Attach only real pairs to existing chapters. The provider never receives discussion bodies."""


def transform(data, state, executable):
    guide = data["story"]
    chapters = {c["id"]: c for c in guide["chapters"] if c.get("hunk_refs")}
    if not chapters:
        return guide
    request = {key: data["context"][key] for key in ("base", "head", "scope_fingerprint")}
    request["chapters"] = [{"id": name, "hunk_refs": ch["hunk_refs"]} for name, ch in chapters.items()]
    result = call_provider(executable, "visual.compare", request)
    pairs = result["chapters"]
    if not isinstance(pairs, list):
        raise PluginError("invalid_visuals")
    for pair in pairs:
        if (not isinstance(pair, dict) or set(pair) != {"id", "comparison", "screenshots"}
                or pair["id"] not in chapters or not isinstance(pair["screenshots"], dict)
                or not isinstance(pair["comparison"], dict)):
            raise PluginError("invalid_visuals")
        chapter = chapters.pop(pair["id"])
        chapter["comparison"] = pair["comparison"]
        chapter["screenshots"] = pair["screenshots"]
    return guide


OPERATIONS = {"guide.transform": transform}
