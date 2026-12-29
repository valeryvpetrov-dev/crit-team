"""Migrate pointers, never run plugin code or overwrite installed revisions."""
import hashlib
import json
import re
import tempfile
from pathlib import Path

import manage
from transaction import directory, read, write

SCHEMA = 1
HISTORY = json.loads((manage.ROOT / "revisions.json").read_text())
SPECS = dict(manage.catalog())


def load(raw):
    obj = json.loads(raw if raw is not None else b"{}", object_pairs_hook=manage.unique)
    if not isinstance(obj, dict):
        raise ValueError("Expected a JSON object in Crit Team settings")
    return obj


def encoded(obj):
    return (json.dumps(obj, ensure_ascii=False, indent=2, allow_nan=False) + "\n").encode()


def revision(folder, name, key):
    if not manage.NAME.fullmatch(name) or not re.fullmatch("[a-f0-9]{64}", key):
        raise ValueError("Invalid catalog name or revision")
    path = folder / name / key
    if any(p.is_symlink() for p in (folder, folder / name, path)):
        raise ValueError(f"Linked catalog directory for {name}")
    return path


def local(path):
    metadata = read(path / "local.json")
    if metadata is None:
        return False
    manage.check_protocol(load(metadata))
    return True


def publish(dest, files):
    if dest.exists():
        if any(read(dest / file) != data for file, data in files.items()):
            raise ValueError(f"Modified target revision for {dest.parent.name}. Back up local edits first.")
        return
    directory(dest.parent)
    with tempfile.TemporaryDirectory(dir=dest.parent) as tmp:
        package = Path(tmp) / "package"
        for file, data in files.items():
            write(package / file, data)
        package.rename(dest)


def command(folder, name, config):
    fields = manage.unique([(k.lower(), v) for k, v in config.items()])
    args = fields.get("args") or []
    if len(args) < 5 or args[:3] != ["-I", "-X", "utf8"]:
        return "external"
    path = Path(args[3]).parent
    if path.parent != folder / name or Path(args[3]).name != "runner.py":
        return "external"
    path = revision(folder, name, path.name)
    if local(path) or path.name not in HISTORY.get(name, {}).get("command", []):
        return "local"
    operations = fields.get("operations")
    if (not isinstance(operations, list) or not all(isinstance(op, str) for op in operations)
            or sorted(operations) != sorted(manage.operations(name, SPECS[name]))):
        raise ValueError(f"Unsupported operations for {name}. Check the plugin contract.")
    runner, code = read(path / "runner.py"), read(path / "plugin.py")
    if not runner or not code:
        raise ValueError(f"Incomplete catalog installation for {name}")
    files = {"runner.py": runner, "plugin.py": code}
    api = read(path / "forgejo_api.py")
    if api is not None:
        files["forgejo_api.py"] = api
    if manage.command_revision(files) != path.name:
        return "edited"
    key, files = manage.command_package(manage.ROOT, name)
    if key == path.name:
        return "current"
    dest = revision(folder, name, key)
    publish(dest, files)
    # Keep executable, data, watch selectors, environment, operation policy and timeouts.
    args[3] = str(dest / "runner.py")
    return "updated"


def browser(folder, name, key):
    path = revision(folder, name, key)
    if local(path) or key not in HISTORY.get(name, {}).get("ui", []):
        return key, "local"
    target, files = manage.ui_package(manage.ROOT, name)
    checksum = hashlib.sha256()
    for file in files:
        data = read(path / file)
        if data is None:
            raise ValueError(f"Missing UI asset for {name}")
        checksum.update(f"{file}:{len(data)}:".encode() + data)
    if checksum.hexdigest() != key:
        raise ValueError(f"Edited or invalid UI files for {name}. Install your copy with --local.")
    if target == key:
        return key, "current"
    publish(revision(folder, name, target), files)
    return target, "updated"


def migrate(paths, changes):
    # v0 used just the two JSON files. Keep them readable by open v0 sessions.
    raw = read(paths["schema"])
    schema = load(raw).get("schema") if raw is not None else 0
    if type(schema) is not int or schema not in (0, SCHEMA):
        raise ValueError("Unsupported settings version. Use a newer Crit Team.")
    if schema == 0:
        changes["schema"] = raw, encoded({"schema": SCHEMA})
    settings = read(paths["team"])
    view = read(paths["view"])
    cfg, viewer = load(settings), load(view)
    fields = manage.unique([(k.lower(), v) for k, v in cfg.items()])
    if schema == 0:
        # The Go reader accepted mixed-case keys that older catalog tools missed.
        # Never fold plugin IDs, environment variables or user reaction labels.
        cfg = fields
        for name, plugin in (cfg.get("plugins") or {}).items():
            cfg["plugins"][name] = manage.unique([(k.lower(), v) for k, v in plugin.items()])
    folder = paths["team"].parent / "catalog"
    active = fields.get("extensions") or {}
    for name, plugin in (fields.get("plugins") or {}).items():
        if active.get(name, True):
            print(f"{name} command: {command(folder, name, plugin)}")
    for name, key in (fields.get("ui_plugins") or {}).items():
        if key != "off" and active.get(name, True):
            new, status = browser(folder, name, key)
            fields["ui_plugins"][name] = new
            print(f"{name} interface: {status}")
    if viewer.get("sequence") and active.get("review-sequence"):
        viewer["sequence"], status = browser(folder, "review-sequence", viewer["sequence"])
        print(f"review-sequence interface: {status}")
    for key, original, data in [("team", settings, cfg), ("view", view, viewer)]:
        changes[key] = original, encoded(data) if data != load(original) else original
