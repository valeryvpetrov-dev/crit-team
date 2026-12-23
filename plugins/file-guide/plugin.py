"""A local guide generator and small starting point for a new Story plugin."""


def build(data, state):
    files = {}
    for hunk in data["hunks"]:
        files.setdefault(hunk["file_path"], []).append(hunk)
    chapters = [
        {"id": f"file-{index}", "title": path if len(path) <= 48 else "…" + path[-47:],
         "hunk_refs": hunks}
        for index, (path, hunks) in enumerate(files.items(), 1)
    ]
    return {
        "base_sha": data["base"], "head_sha": data["head"],
        "scope_fingerprint": data["scope_fingerprint"],
        "prologue": {"title": data["title"] or "File review",
                     "overview": "Review all changes to each file together.",
                     "key_changes": [f"Files changed: {len(files)}"], "risks": ["Check dependencies across files."]},
        "chapters": chapters,
    }


OPERATIONS = {"story.build": build}
