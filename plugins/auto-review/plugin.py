"""Generate an explanation for exactly the visible incoming range. No delivery."""


def text(value, limit=4000):
    if not isinstance(value, str) or not value.strip() or len(value) > limit:
        raise PluginError("invalid_explanation")
    return value.strip()


def transform(data, state, executable):
    context = data["context"]
    result = call_provider(executable, "review.prepare", context)
    if not isinstance(result, dict) or set(result) != {"overview", "chapters", "review_drafts"}:
        raise PluginError("invalid_review")
    guide = data["story"]
    prologue = guide["prologue"]
    prologue["overview"] = text(result["overview"])
    # Assign IDs locally. Providers can group visible blocks, but cannot
    # supply paths, revisions, screenshots, thread IDs or accepted comments.
    refs = context["hunks"]
    remaining = set(range(len(refs)))
    chapters = []
    if not isinstance(result["chapters"], list):
        raise PluginError("invalid_chapters")
    for item in result["chapters"]:
        if not isinstance(item, dict) or set(item) != {"title", "summary", "before", "after", "blocks"}:
            raise PluginError("invalid_chapter")
        if not isinstance(item["blocks"], list) or not item["blocks"]:
            raise PluginError("missing_blocks")
        selected = []
        for index in item["blocks"]:
            if type(index) is not int or index not in remaining:
                raise PluginError("invalid_block")
            remaining.remove(index)
            selected.append(refs[index])
        chapter = dict(id=f"change-{len(chapters) + 1}", title=text(item["title"], 48),
                       summary=text(item["summary"], 160), hunk_refs=selected)
        chapter["comparison"] = dict(before=text(item["before"], 300), after=text(item["after"], 300))
        chapters.append(chapter)
    if remaining or not chapters:
        raise PluginError("incomplete_coverage")
    guide["chapters"] = chapters
    drafts = result["review_drafts"]
    if not isinstance(drafts, list) or len(drafts) > 200:
        raise PluginError("invalid_drafts")
    for draft in drafts:
        if (not isinstance(draft, dict) or set(draft) != {"path", "side", "line", "body"}
                or draft["side"] not in ("old", "new") or type(draft["line"]) is not int
                or draft["line"] < 1 or not isinstance(draft["path"], str)):
            raise PluginError("invalid_drafts")
        text(draft["body"], 16384)
    if drafts:
        prologue["review_drafts"] = drafts
    return guide


OPERATIONS = {"guide.transform": transform}
