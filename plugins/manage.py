"""Install explicitly selected catalog plugins into the Crit Team user profile."""
import argparse
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import sys
import tempfile

ROOT = Path(__file__).resolve().parent
OPERATIONS = {
    "source": ["reviews.list", "reviews.open"],
    "story_generator": ["story.build"],
    "notifier": ["events.notify"],
}
NAME = re.compile(r"[a-z][a-z0-9-]{0,62}")


def profile():
    root = Path(os.environ.get("XDG_CONFIG_HOME", ""))
    return (root if root.is_absolute() else Path.home() / ".config") / "crit-team"


def catalog():
    for path in sorted(ROOT.glob("*/plugin.json")):
        name = path.parent.name
        script = path.with_name("plugin.py")
        if (not NAME.fullmatch(name) or path.parent.is_symlink() or path.is_symlink()
                or script.is_symlink() or not script.is_file()):
            raise ValueError(f"Invalid plugin directory: {name}")
        spec = json.loads(path.read_text(encoding="utf-8"))
        if (set(spec) != {"description", "kind", "arguments"} or spec["kind"] not in OPERATIONS
                or not isinstance(spec["description"], str) or not spec["description"].strip()
                or not isinstance(spec["arguments"], list)
                or any(arg not in ("directory", "host", "project_id") for arg in spec["arguments"])):
            raise ValueError(f"Invalid plugin manifest: {name}")
        yield name, spec


def arguments(spec, values):
    if len(values) != len(spec["arguments"]):
        raise ValueError("Expected arguments: " + " ".join(spec["arguments"]))
    result = []
    for kind, value in zip(spec["arguments"], values):
        if kind == "directory":
            folder = Path(value).expanduser().resolve(strict=True)
            if not folder.is_dir():
                raise ValueError("Choose an existing directory")
            value = str(folder)
        elif kind == "host" and not re.fullmatch(r"[a-zA-Z0-9][a-zA-Z0-9.-]*", value):
            raise ValueError("Use a hostname without a scheme, port or path")
        elif kind == "project_id" and not re.fullmatch(r"[1-9][0-9]*", value):
            raise ValueError("Use a numeric project ID")
        result.append(value)
    return result


def write(path, data):
    with tempfile.TemporaryDirectory(dir=path.parent) as temp:
        dest = Path(temp) / path.name
        dest.write_bytes(data)
        dest.chmod(0o600)
        dest.replace(path)


def install(folder, name, spec, args, old):
    runner = (ROOT / "runner.py").read_bytes()
    code = (ROOT / name / "plugin.py").read_bytes()
    compile(code, "plugin.py", "exec")
    revision = hashlib.sha256(runner + b"\0" + code).hexdigest()
    dest = folder / revision
    if dest.is_symlink():
        raise ValueError("Unexpected symbolic link for plugin revision")
    dest.mkdir(mode=0o700, parents=True, exist_ok=True)
    data = folder / "data"
    data.mkdir(mode=0o700, exist_ok=True)
    write(dest / "runner.py", runner)
    write(dest / "plugin.py", code)
    command = dict(old or {})
    command.update(program=sys.executable, operations=OPERATIONS[spec["kind"]],
                   args=["-I", "-X", "utf8", str(dest / "runner.py"), str(data), *args])
    if name == "gitlab":
        environment = command.get("environment") or []
        if "XDG_CONFIG_HOME" not in environment:
            command["environment"] = [*environment, "XDG_CONFIG_HOME"]
        command.setdefault("timeout_seconds", 45)
        command["include_scope"] = True
    return command


def unique(pairs):
    obj = dict(pairs)
    if len(obj) != len(pairs):
        raise ValueError("Duplicate JSON keys in team.json")
    return obj


def update(action, name, values):
    root = profile()
    root.mkdir(mode=0o700, parents=True, exist_ok=True)
    with (root / ".catalog.lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        path = root / "team.json"
        if path.is_symlink():
            raise ValueError("Edit the linked team.json manually")
        config = json.loads(path.read_text(encoding="utf-8"), object_pairs_hook=unique) if path.exists() else {}
        if not isinstance(config, dict):
            raise ValueError("Expected a team.json object")
        keys = {"sources", "plugins", "story_generator", "notifier"}
        config = unique([(k.lower() if k.lower() in keys else k, v) for k, v in config.items()])
        if config.get("plugins") is None:
            config["plugins"] = {}
        plugins = config["plugins"]
        if config.get("sources") is None:
            config["sources"] = []
        sources = config.get("sources", [])
        if not isinstance(plugins, dict) or not isinstance(sources, list):
            raise ValueError("Check plugins and sources in team.json")
        folder = root / "catalog" / name
        if (root / "catalog").is_symlink() or folder.is_symlink() or (folder / "data").is_symlink():
            raise ValueError("Use a local catalog folder without symbolic links")
        old = plugins.get(name)
        if name in plugins:
            # Go matches command fields case-insensitively. Keep plugin IDs case-sensitive.
            old = unique([(key.lower(), value) for key, value in old.items()])
            args = old.get("args", [])
            if (len(args) < 5 or args[:3] != ["-I", "-X", "utf8"]
                    or Path(args[3]).parent.parent != folder or args[4] != str(folder / "data")):
                raise ValueError("A manual plugin already uses this name")
        if action == "enable":
            spec = dict(catalog())[name]
            kind = spec["kind"]
            if kind != "source" and config.get(kind) not in (None, "", name):
                raise ValueError(f"Disable the current {kind} first")
            if old and old["operations"] != OPERATIONS[kind]:
                raise ValueError("Disable the old plugin before changing its kind")
            plugins[name] = install(folder, name, spec, arguments(spec, values), old)
            if kind == "source":
                if name not in sources:
                    config["sources"] = sources + [name]
            else:
                config[kind] = name
        elif old:
            del plugins[name]
            if name in sources:
                config["sources"] = [s for s in sources if s != name]
            for kind in ("story_generator", "notifier"):
                if config.get(kind) == name:
                    del config[kind]
        else:
            raise ValueError("Plugin is not enabled")
        write(path, (json.dumps(config, indent=2, allow_nan=False) + "\n").encode())
    print(f"Updated {path}. Restart Inbox to apply the change.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="action", required=True)
    commands.add_parser("list")
    commands.add_parser("disable").add_argument("name")
    enable = commands.add_parser("enable")
    enable.add_argument("name")
    enable.add_argument("values", nargs="*")
    args = parser.parse_args()
    if args.action == "list":
        for name, spec in catalog():
            print(" ".join([name, *spec["arguments"]]), "—", spec["description"])
        return
    if not NAME.fullmatch(args.name):
        raise ValueError("Invalid plugin name")
    update(args.action, args.name, getattr(args, "values", []))


if __name__ == "__main__":
    os.umask(0o077)
    try:
        main()
    except (OSError, ValueError, SyntaxError, KeyError, TypeError, AttributeError) as error:
        sys.exit(f"Catalog error: {error}")
