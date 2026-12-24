"""Group visible changes using only evidence from the current diff."""
from pathlib import PurePosixPath

CODE, CONFIG, TESTS, DOCS = range(4)
LABELS = ["Code", "Build & configuration", "Tests", "Documentation"]


def category(path):
    name = path.name.lower()
    stem = path.stem.lower()
    folders = {p.lower() for p in path.parent.parts}
    if (folders & {"test", "tests", "__tests__", "androidtest"} or name.startswith("test_")
            or stem.endswith(("_test", ".test", ".spec")) or path.name.endswith(("Test.kt", "Test.java"))):
        return TESTS
    if "docs" in folders or name.endswith((".md", ".rst")):
        return DOCS
    if (name in {"go.mod", "go.sum", "makefile", "dockerfile", "package.json", "package-lock.json"}
            or ".gradle" in name or name.endswith((".lock", ".yml", ".yaml", ".toml"))):
        return CONFIG
    return CODE


def title(value):
    clean = " ".join(value.split())
    return clean if len(clean) <= 48 else clean[:14] + "…" + clean[-33:]


def code(value):
    return "`" + title(value.replace("`", "′")) + "`"


def count(number, noun):
    return f"{number} {noun}" + ("" if number == 1 else "s")


def transform(data, state):
    groups = {}
    files = set()
    added = removed = 0
    for item in data["details"]:
        path = PurePosixPath(item["ref"]["file_path"])
        groups.setdefault((category(path), str(path.parent)), []).append(item)
        files.add(path)
        added += item["added"]
        removed += item["removed"]

    chapters, changes, risks = [], [], []
    for (kind, folder), items in sorted(groups.items()):
        paths = list(dict.fromkeys(i["ref"]["file_path"] for i in items))
        names = [code(PurePosixPath(p).name) for p in paths[:3]]
        if len(paths) > 3:
            names.append(f"and {len(paths) - 3} more")
        where = paths[0] if len(paths) == 1 else folder
        label = LABELS[kind] + (" · " + where if where != "." else "")
        plus = sum(i["added"] for i in items)
        minus = sum(i["removed"] for i in items)
        chapter = {"id": f"chapter-{len(chapters) + 1}", "title": title(label),
                   "summary": f"{', '.join(names)} · +{plus} / −{minus}",
                   "hunk_refs": [i["ref"] for i in items]}
        # A pair is present only for a single adjacent replacement.
        if len(items) == 1 and items[0].get("comparison"):
            pair = chapter["comparison"] = items[0]["comparison"]
            if max(map(len, pair.values())) <= 48 and len(changes) < 3:
                changes.append(f"{code(pair['before'])} → {code(pair['after'])} in {names[0]}")
        chapters.append(chapter)

    kinds = {key[0] for key in groups}
    if TESTS in kinds:
        risks.append("Check that the tests fail on the old behavior and cover boundary cases.")
    elif CODE in kinds:
        risks.append("No test files were identified in this diff. Check existing coverage.")
    if CONFIG in kinds:
        risks.append("Check defaults and upgrades for existing installations.")
    if not risks:
        risks.append("Verify the examples and instructions against the current behavior.")
    if not changes:
        biggest = max(chapters, key=lambda ch: len(ch["hunk_refs"]))
        changes.append(f"{count(len(biggest['hunk_refs']), 'changed block')} in {code(biggest['title'])}")
    guide = data["story"]
    guide["chapters"] = chapters
    guide["prologue"] = {
        "title": title(data["context"]["title"]) or "Review changes",
        "overview": f"{count(len(files), 'file')} · +{added} / −{removed} lines",
        "key_changes": changes, "risks": risks,
    }
    return guide


OPERATIONS = {"guide.transform": transform}
