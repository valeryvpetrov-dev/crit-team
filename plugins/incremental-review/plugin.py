"""Make each previous open discussion accessible without duplicating diff hunks."""


def key(ref):
    return ref["file_path"], ref["old_start"]


def transform(data, state):
    guide = data["story"]
    evidence = {key(item["ref"]): item for item in data["details"]}
    followups, owners = [], {}
    for thread in data.get("threads") or []:
        if thread.get("resolved"):
            continue
        index = len(followups) + 1
        chapter = {"id": f"feedback-{index}", "title": f"Review feedback · {index}",
                   "thread_id": thread["id"], "hunk_refs": []}
        # Only the previous head's new-side lines are old-side coordinates
        # of this delta. Replay on a changed target invalidates that mapping.
        anchor = thread.get("anchor")
        if not anchor:
            chapter["summary"] = "No changed block can be linked to this comment with confidence."
        elif key(anchor) in owners:
            chapter["summary"] = f"This comment shares the changed block in Review feedback · {owners[key(anchor)]}."
        else:
            owners[key(anchor)] = index
            item = evidence[key(anchor)]
            chapter["hunk_refs"] = [anchor]
            chapter["summary"] = f"Changes at the previous comment · +{item['added']} / −{item['removed']}"
            if item.get("comparison"):
                chapter["comparison"] = item["comparison"]
        followups.append(chapter)
    if not followups:
        return guide
    for chapter in guide["chapters"]:
        refs = chapter["hunk_refs"]
        remaining = [ref for ref in refs if key(ref) not in owners]
        if not remaining:
            continue
        if len(refs) != len(remaining):
            chapter["hunk_refs"] = remaining
            chapter.pop("comparison", None)
            chapter["summary"] = "Additional changes outside the previous comments."
            if len(remaining) == 1 and evidence[key(remaining[0])].get("comparison"):
                chapter["comparison"] = evidence[key(remaining[0])]["comparison"]
        followups.append(chapter)
    guide["chapters"] = followups
    guide["prologue"]["key_changes"].insert(0, "Start with the open comments from the previous review.")
    return guide


OPERATIONS = {"guide.transform": transform}
