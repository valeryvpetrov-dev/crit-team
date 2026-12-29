"""Print the official catalog history for the selected, trusted release tags."""
import hashlib
import json
import re
import subprocess
import sys
from pathlib import Path

history = {}
for tag in sys.argv[1:]:
    if not re.fullmatch(r"team-\d+\.\d+\.\d+-\d+", tag):
        raise SystemExit("Pass one or more stable team tags")
    def contents(path):
        return subprocess.check_output(["git", "show", f"{tag}:plugins/{path}"])

    names = subprocess.check_output(["git", "ls-tree", "-r", "--name-only", tag, "plugins"], text=True)
    for path in names.splitlines():
        if not path.endswith("/plugin.json"):
            continue
        name = Path(path).parent.name
        files = set(names.splitlines())
        package = history.setdefault(name, {})
        if f"plugins/{name}/plugin.py" in files:
            data = [contents("runner.py"), contents(f"{name}/plugin.py")]
            if name in ("forgejo", "review-delivery") and "plugins/forgejo/api.py" in files:
                data.append(contents("forgejo/api.py"))
            package.setdefault("command", set()).add(hashlib.sha256(b"\0".join(data)).hexdigest())
        ui = {"inbox": ["inbox.css", "inbox.js", "index.html", "theme.js"],
              "reactions": ["defaults.json", "reactions.js"]}.get(name, ["plugin.js"])
        if all(f"plugins/{name}/{file}" in files for file in ui):
            digest = hashlib.sha256()
            for file in ui:
                data = contents(f"{name}/{file}")
                digest.update(f"{file}:{len(data)}:".encode() + data)
            package.setdefault("ui", set()).add(digest.hexdigest())
if not history:
    raise SystemExit("Pass one or more stable team tags")
print(json.dumps(history, default=sorted, indent=2, sort_keys=True))
