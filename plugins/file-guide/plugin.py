"""A local guide generator and small starting point for a new Story plugin."""


def build(data, state):
    files = {}
    for hunk in data["hunks"]:
        files.setdefault(hunk["file_path"], []).append(hunk)
    chapters = []
    for index, (path, hunks) in enumerate(files.items(), 1):
        count = len(hunks)
        summary = "New file" if count == 1 and hunks[0]["old_start"] == 0 else (
            "One changed block" if count == 1 else f"{count} changed blocks")
        chapters.append({"id": f"file-{index}", "title": path if len(path) <= 48 else "…" + path[-47:],
                         "summary": summary, "hunk_refs": hunks})
    return {
        "base_sha": data["base"], "head_sha": data["head"],
        "scope_fingerprint": data["scope_fingerprint"],
        "prologue": {"title": data["title"] or "File review",
                     "overview": "Review all changes to each file together.",
                     "key_changes": [f"Files changed: {len(files)}", f"Changed blocks: {len(data['hunks'])}"],
                     "risks": ["Check callers and tests when a file changes a public interface."]},
        "chapters": chapters,
    }


OPERATIONS = {"story.build": build}
