"""Install explicitly selected catalog plugins into the Crit Team user profile."""
import argparse
import ast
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


def catalog(root=ROOT):
    if root.is_symlink() or not root.is_dir():
        raise ValueError(f"Check catalog directory: {root}")
    for path in sorted(root.glob("*/plugin.json")):
        name = path.parent.name
        script = path.with_name("plugin.py")
        if (not NAME.fullmatch(name) or path.parent.is_symlink() or path.is_symlink()
                or script.is_symlink() or not script.is_file()):
            raise ValueError(f"Invalid plugin directory: {name}")
        spec = json.loads(path.read_text(encoding="utf-8"), object_pairs_hook=unique)
        if (set(spec) != {"description", "kind", "arguments"} or spec["kind"] not in OPERATIONS
                or not isinstance(spec["description"], str) or not spec["description"].strip()
                or not isinstance(spec["arguments"], list)
                or any(arg not in ("directory", "host", "project_id", "repository") for arg in spec["arguments"])):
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
        elif kind == "repository" and (not re.fullmatch(r"[a-zA-Z0-9-]+/[a-zA-Z0-9_.-]+", value)
                                       or value.split("/")[1] in (".", "..")):
            raise ValueError("Use owner/repository")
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


def validate_entry(name, spec, code):
    # Check the literal registration without importing untrusted plugin code.
    tree = ast.parse(code, filename=f"{name}/plugin.py")
    compile(tree, "plugin.py", "exec")
    exports = [node.value for node in tree.body if isinstance(node, ast.Assign)
               and any(isinstance(t, ast.Name) and t.id == "OPERATIONS" for t in node.targets)]
    functions = {node.name for node in tree.body if isinstance(node, ast.FunctionDef)}
    if (len(exports) != 1 or not isinstance(exports[0], ast.Dict)
            or len(exports[0].keys) != len(OPERATIONS[spec["kind"]])
            or {k.value for k in exports[0].keys if isinstance(k, ast.Constant)} != set(OPERATIONS[spec["kind"]])
            or not all(isinstance(v, ast.Name) and v.id in functions for v in exports[0].values)):
        raise ValueError(f"{name}: declare OPERATIONS as a map from operation names to handler functions")


def supports_watch(name, code):
    # Keep the v1 JSON manifest readable by older managers. Read the capability
    # from the exact code being installed, without importing the plugin.
    if name not in ("github", "gitlab"):
        return False
    tree = ast.parse(code, filename=f"{name}/plugin.py")
    return any(isinstance(node, ast.Assign) and isinstance(node.value, ast.Constant)
               and node.value.value is True
               and any(isinstance(t, ast.Name) and t.id == "SUPPORTS_WATCH" for t in node.targets)
               for node in tree.body)


def install(folder, name, spec, args, old, source, watch):
    runner = (ROOT / "runner.py").read_bytes()
    code = (source / name / "plugin.py").read_bytes()
    validate_entry(name, spec, code)
    if watch is not None:
        if not supports_watch(name, code):
            raise ValueError(f"{name} does not support --watch. Update the plugin or omit the option.")
        args.append(watch)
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
    if name in ("gitlab", "github"):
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


def update(action, name, values, source=ROOT, watch=None):
    if watch is not None and (name not in ("github", "gitlab") or not re.fullmatch(r"[1-9][0-9]{0,9}", watch)):
        raise ValueError("Use --watch with a positive PR or MR number for github or gitlab")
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
            spec = dict(catalog(source)).get(name)
            if not spec:
                raise ValueError(f"Unknown plugin {name}. Run plugins list or use --local for ./plugins.")
            kind = spec["kind"]
            if kind != "source" and config.get(kind) not in (None, "", name):
                raise ValueError(f"Disable the current {kind} first")
            if old and old["operations"] != OPERATIONS[kind]:
                raise ValueError("Disable the old plugin before changing its kind")
            params = arguments(spec, values)
            plugins[name] = install(folder, name, spec, params, old, source, watch)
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


def scaffold(name, kind):
    example = {"source": "documents", "notifier": "finish-board", "story_generator": "file-guide"}[kind]
    local = Path.cwd() / "plugins"
    if local.is_symlink() or name in dict(catalog()):
        raise ValueError("Choose a local directory and an unused plugin name")
    local.mkdir(exist_ok=True)
    spec = dict(catalog())[example]
    spec["description"] = f"Local {kind} plugin {name}"
    code = (ROOT / example / "plugin.py").read_bytes()
    target = local / name
    target.mkdir()
    write(target / "plugin.json", (json.dumps(spec, indent=2) + "\n").encode())
    write(target / "plugin.py", code)
    print(f"Created {target}. Edit both files, then run crit-team plugins check --local.")
    if kind != "notifier":
        print("Crit renders your JSON with the active theme. See plugins/README.md for UI examples.")


def status():
    path = profile() / "team.json"
    cfg = json.loads(path.read_text(encoding="utf-8"), object_pairs_hook=unique) if path.exists() else {}
    cfg = unique([(key.lower(), v) for key, v in cfg.items()])
    print("Profile", path)
    for name in cfg.get("sources") or []:
        print("Source", name)
    print("Guide", cfg.get("story_generator") or "built-in")
    print("Notifier", cfg.get("notifier") or "off")
    for name, plugin in (cfg.get("plugins") or {}).items():
        fields = {k.lower(): v for k, v in plugin.items()}
        program = fields.get("program", "")
        args = fields.get("args") or []
        ready = bool(program) and os.access(program, os.X_OK)
        if args[:3] == ["-I", "-X", "utf8"] and len(args) >= 5:
            ready = ready and Path(args[3]).is_file() and Path(args[3]).with_name("plugin.py").is_file()
        print(name, "· installed" if ready else "· check program or enable again")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="action", required=True)
    commands.add_parser("status")
    commands.add_parser("disable").add_argument("name")
    new = commands.add_parser("new")
    new.add_argument("name")
    new.add_argument("--kind", choices=list(OPERATIONS), default="story_generator")
    for action in ("list", "check", "enable"):
        sub = commands.add_parser(action)
        sub.add_argument("--local", action="store_true", help="use plugins under the current directory")
        if action == "enable":
            sub.add_argument("--watch", metavar="NUMBER",
                             help="show only this open GitHub PR or GitLab MR instead of assignments")
            sub.add_argument("name")
            sub.add_argument("values", nargs="*")
    args = parser.parse_args()
    source = Path.cwd() / "plugins" if getattr(args, "local", False) else ROOT
    if args.action == "status":
        return status()
    if args.action in ("list", "check"):
        specs = dict(catalog(source))
        if not specs:
            raise ValueError("No plugins found")
        for name, spec in specs.items():
            if args.action == "check":
                validate_entry(name, spec, (source / name / "plugin.py").read_bytes())
                print("OK", name, "·", ", ".join(OPERATIONS[spec["kind"]]))
            else:
                suffix = []
                if name in ("github", "gitlab"):
                    try:
                        if supports_watch(name, (source / name / "plugin.py").read_bytes()):
                            suffix = ["[--watch NUMBER]"]
                    except (OSError, SyntaxError, ValueError):
                        # Keep listing manifests while editing. check and enable report errors.
                        pass
                print(" ".join([name, *spec["arguments"], *suffix]), "—", spec["description"])
        return
    if not NAME.fullmatch(args.name):
        raise ValueError("Invalid plugin name")
    if args.action == "new":
        return scaffold(args.name, args.kind)
    update(args.action, args.name, getattr(args, "values", []), source, getattr(args, "watch", None))


if __name__ == "__main__":
    if sys.version_info < (3, 9):
        sys.exit("Install Python 3.9 or newer to manage plugins.")
    os.umask(0o077)
    try:
        main()
    except (OSError, ValueError, SyntaxError, KeyError, TypeError, AttributeError) as error:
        sys.exit(f"Catalog error: {error}")
