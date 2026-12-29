"""Install explicitly selected catalog plugins into the Crit Team user profile."""
import argparse
import ast
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import runpy
import sys
import tempfile

ROOT = Path(__file__).resolve().parent
OPERATIONS = {
    "source": ["reviews.list", "reviews.open"],
    "story_generator": ["story.build"],
    "notifier": ["events.notify"],
    "sound": ["events.notify"],
}
UI_FILES = {
    "inbox": ("inbox.css", "inbox.js", "index.html", "theme.js"),
    "reactions": ("defaults.json", "reactions.js"),
}
EXTENSIONS = json.loads((ROOT / "extensions.json").read_text(encoding="utf-8"))
PERMISSION_LABELS = json.loads((ROOT / "permission-labels.json").read_text(encoding="utf-8"))


def operations(name, spec):
    if spec["kind"] == "extension":
        return EXTENSIONS[name]["operations"]
    return OPERATIONS[spec["kind"]]


def browser_extension(name):
    return EXTENSIONS.get(name, {}).get("browser", False)


WATCH_SOURCES = ("github", "gitlab", "forgejo")


NAME = re.compile(r"[a-z][a-z0-9-]{0,62}")


def profile():
    root = Path(os.environ.get("XDG_CONFIG_HOME", ""))
    return (root if root.is_absolute() else Path.home() / ".config") / "crit-team"


def check_protocol(spec):
    version = spec.get("protocol", 1)
    if type(version) is not int or version != 1:
        raise ValueError("This build supports plugin protocol 1 only")


def read_permissions(source, name):
    path = source / name / "permissions.json"
    if not path.is_symlink() and not path.exists():
        return None
    if path.is_symlink() or not path.is_file() or path.stat().st_size > 4096:
        raise ValueError(f"{name} has an invalid permissions.json")
    try:
        access = json.loads(path.read_text(encoding="utf-8"))
    except (ValueError, UnicodeError):
        raise ValueError(f"{name} has an invalid permissions.json") from None
    if (not isinstance(access, list) or not access
            or any(not isinstance(item, str) or item not in PERMISSION_LABELS for item in access)
            or len(set(access)) != len(access)):
        raise ValueError(f"{name} has an invalid permissions.json. Use distinct access categories from AUTHORING.md.")
    return access


def show_permissions(local, name, access):
    origin = "local" if local else "bundled"
    if access is None:
        print(f"  {name} ({origin}) has undeclared access. Actual access is unknown.", flush=True)
        return
    print(f"  {name} ({origin}) declares this access", flush=True)
    for category in access:
        print("    -", PERMISSION_LABELS[category], flush=True)


def explain_permissions():
    print("Access declarations describe expected behavior. Runtime access depends on the plugin and its isolation settings.",
          flush=True)


def save_permissions(dest, local, access, files):
    path = dest / "permissions.json"
    if not local or access is None:
        path.unlink(missing_ok=True)
        return
    pins = {filename: hashlib.sha256(content).hexdigest() for filename, content in files.items()}
    write(path, json.dumps({"access": access, "files": pins}).encode())


def mark_origin(dest, local, spec):
    marker = dest / "local.json"
    if local:
        write(marker, json.dumps({"protocol": spec.get("protocol", 1)}).encode())
    else:
        marker.unlink(missing_ok=True)


def catalog(root=ROOT):
    if root.is_symlink() or not root.is_dir():
        raise ValueError(f"Check catalog directory: {root}")
    for path in sorted(root.glob("*/plugin.json")):
        name = path.parent.name
        script = path.with_name("plugin.py")
        if (not NAME.fullmatch(name) or path.parent.is_symlink() or path.is_symlink()
                or script.is_symlink()):
            raise ValueError(f"Invalid plugin directory: {name}")
        spec = json.loads(path.read_text(encoding="utf-8"), object_pairs_hook=unique)
        check_protocol(spec)
        if (set(spec) - {"protocol"} != {"description", "kind", "arguments"} or (spec["kind"] not in OPERATIONS and spec["kind"] not in UI_FILES and spec["kind"] != "extension")
                or (spec["kind"] == "extension" and (name not in EXTENSIONS
                    or (operations(name, spec) and not script.is_file())
                    or spec["arguments"] != (["executable"] if name in ("visual-diff", "ai-review", "auto-review") else [])))
                or (name in EXTENSIONS and spec["kind"] != "extension")
                or (spec["kind"] in UI_FILES and (name != spec["kind"] or spec["arguments"]))
                or (spec["kind"] in OPERATIONS and (name in UI_FILES or not script.is_file()))
                or (spec["kind"] == "sound" and (spec["arguments"] or name == "off"))
                or (name == "sound" and spec["kind"] != "sound")
                or not isinstance(spec["description"], str) or not spec["description"].strip()
                or not isinstance(spec["arguments"], list)
                or any(arg not in ("directory", "host", "project_id", "repository", "executable", "url") for arg in spec["arguments"])):
            raise ValueError(f"Invalid plugin manifest: {name}")
        yield name, spec


def arguments(spec, values):
    if spec["kind"] == "sound":
        if (len(values) > 2 or (values and not re.fullmatch(r"[1-9][0-9]?|100", values[0]))
                or (len(values) == 2 and values[1] not in ("ready", "finished", "all"))):
            raise ValueError("Use sound [VOLUME 1–100] [ready|finished|all]")
        return list(values)
    if len(values) != len(spec["arguments"]):
        raise ValueError("Expected arguments: " + " ".join(spec["arguments"]))
    result = []
    for kind, value in zip(spec["arguments"], values):
        if kind == "executable":
            executable = Path(value).expanduser()
            if not executable.is_absolute() or not executable.is_file() or not os.access(executable, os.X_OK):
                raise ValueError("Provide the absolute path to a trusted executable")
            value = str(executable)
        elif kind == "directory":
            folder = Path(value).expanduser().resolve(strict=True)
            if not folder.is_dir():
                raise ValueError("Choose an existing directory")
            value = str(folder)
        elif kind == "host" and not re.fullmatch(r"[a-zA-Z0-9][a-zA-Z0-9.-]*", value):
            raise ValueError("Use a hostname without a scheme, port or path")
        elif kind == "url":
            try:
                value = runpy.run_path(str(ROOT / "forgejo" / "api.py"))["origin"](value)
            except ValueError:
                raise ValueError("Use an HTTPS origin or a loopback HTTP origin for Forgejo") from None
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
            or len(exports[0].keys) != len(operations(name, spec))
            or {k.value for k in exports[0].keys if isinstance(k, ast.Constant)} != set(operations(name, spec))
            or not all(isinstance(v, ast.Name) and v.id in functions for v in exports[0].values)):
        raise ValueError(f"{name}: declare OPERATIONS as a map from operation names to handler functions")


def supports_watch(name, code):
    # Keep the v1 JSON manifest readable by older managers. Read the capability
    # from the exact code being installed, without importing the plugin.
    if name not in WATCH_SOURCES:
        return False
    tree = ast.parse(code, filename=f"{name}/plugin.py")
    return any(isinstance(node, ast.Assign) and isinstance(node.value, ast.Constant)
               and node.value.value is True
               and any(isinstance(t, ast.Name) and t.id == "SUPPORTS_WATCH" for t in node.targets)
               for node in tree.body)


def reaction_labels(text):
    labels = json.loads(text, object_pairs_hook=unique)
    if (not isinstance(labels, dict) or len(labels) > 24 or
            any(not 1 <= len(k) <= 8 or not isinstance(v, str) or not 1 <= len(v) <= 80
                for k, v in labels.items())):
        raise ValueError("Expected up to 24 reaction symbols and their labels")
    return labels


def ui_settings(name, options):
    settings = {}
    if name == "inbox":
        if options.embed is not None:
            settings["inbox_embed"] = options.embed
        for key, value, low, high in (("inbox_port", options.port, 1, 65535),
                                      ("refresh_seconds", options.refresh, 2, 600)):
            if value is not None:
                if not low <= value <= high:
                    raise ValueError(f"{key} must be between {low} and {high}")
                settings[key] = value
    elif options.embed is not None:
        raise ValueError("--embed and --standalone require inbox")
    elif options.port is not None or options.refresh is not None:
        raise ValueError("--port and --refresh require inbox")
    if options.labels is not None:
        if name != "reactions":
            raise ValueError("--labels requires reactions")
        settings["reactions"] = None if options.labels == "default" else reaction_labels(options.labels)
    return settings


def ui_package(source, name):
    files = {}
    digest = hashlib.sha256()
    for filename in (("plugin.js",) if browser_extension(name) else UI_FILES[name]):
        path = source / name / filename
        if path.is_symlink() or not path.is_file() or not 0 < path.stat().st_size <= 2 << 20:
            raise ValueError(f"Check UI file {name}/{filename}")
        content = path.read_bytes()
        text = content.decode("utf-8")
        if filename == "defaults.json":
            reaction_labels(text)
        digest.update(f"{filename}:{len(content)}:".encode())
        digest.update(content)
        files[filename] = content
    return digest.hexdigest(), files


def install_ui(folder, source, name, access, local):
    revision, files = ui_package(source, name)
    dest = folder / revision
    if dest.is_symlink():
        raise ValueError("Unexpected symbolic link for UI revision")
    dest.mkdir(mode=0o700, parents=True, exist_ok=True)
    for filename, content in files.items():
        write(dest / filename, content)
    mark_origin(dest, local, {})
    save_permissions(dest, local, access, files)
    return revision


def command_package(source, name):
    files = {"runner.py": (ROOT / "runner.py").read_bytes(),
             "plugin.py": (source / name / "plugin.py").read_bytes()}
    if name == "forgejo" or (name == "review-delivery" and b"forgejo_api.py" in files["plugin.py"]):
        api = source / "forgejo" / "api.py"
        if api.is_symlink() or api.parent.is_symlink() or not api.is_file():
            raise ValueError("Check forgejo/api.py")
        files["forgejo_api.py"] = api.read_bytes()
        compile(files["forgejo_api.py"], "forgejo/api.py", "exec")
    return command_revision(files), files


def command_revision(files):
    return hashlib.sha256(b"\0".join(files.values())).hexdigest()


def install(folder, name, spec, args, old, source, watch, access, local):
    revision, files = command_package(source, name)
    code = files["plugin.py"]
    validate_entry(name, spec, code)
    if watch is not None:
        if not supports_watch(name, code):
            raise ValueError(f"{name} does not support --watch. Update the plugin or omit the option.")
        args.append(watch)
    dest = folder / revision
    if dest.is_symlink():
        raise ValueError("Unexpected symbolic link for plugin revision")
    dest.mkdir(mode=0o700, parents=True, exist_ok=True)
    data = folder / "data"
    data.mkdir(mode=0o700, exist_ok=True)
    for filename, content in files.items():
        write(dest / filename, content)
    mark_origin(dest, local, spec)
    save_permissions(dest, local, access, files)
    command = dict(old or {})
    command.update(program=sys.executable, operations=operations(name, spec),
                   args=["-I", "-X", "utf8", str(dest / "runner.py"), str(data), *args])
    if spec["kind"] == "sound":
        command["environment"] = ["XDG_RUNTIME_DIR", "PULSE_SERVER", "PIPEWIRE_REMOTE"]
    if name == "forgejo":
        command["environment"] = [] if local else ["FORGEJO_URL", "FORGEJO_TOKEN"]
        command.setdefault("timeout_seconds", 45)
        command["include_scope"] = True
    if name in ("gitlab", "github"):
        environment = command.get("environment") or []
        if "XDG_CONFIG_HOME" not in environment:
            command["environment"] = [*environment, "XDG_CONFIG_HOME"]
        command.setdefault("timeout_seconds", 45)
        command["include_scope"] = True
        command["queue_hints"] = True
    if spec["kind"] == "extension":
        command.setdefault("timeout_seconds", 120 if "guide.transform" in command["operations"] else 60)
        command["environment"] = ["XDG_CONFIG_HOME", "XDG_STATE_HOME"]
    return command


def unique(pairs):
    obj = dict(pairs)
    if len(obj) != len(pairs):
        raise ValueError("Duplicate JSON keys")
    return obj


def viewer_settings(root):
    # Older running daemons reject unknown team.json fields and UI packages.
    path = root / "inbox-view.json"
    if path.is_symlink():
        raise ValueError("Edit the linked inbox-view.json manually")
    return json.loads(path.read_text(encoding="utf-8"), object_pairs_hook=unique) if path.exists() else {}


def update(action, name, values, source=ROOT, watch=None, settings=None, local=False):
    if watch is not None and (name not in WATCH_SOURCES or not re.fullmatch(r"[1-9][0-9]{0,9}", watch)):
        raise ValueError("Use --watch with a positive PR or MR number for github, gitlab or forgejo")
    if action == "enable":
        local = local or source != ROOT
        spec = dict(catalog(source)).get(name)
        if not spec:
            raise ValueError(f"Unknown plugin {name}. Run plugins list or use --local for ./plugins.")
        access = read_permissions(source, name)
        explain_permissions()
        show_permissions(local, name, access)
        if name in ("ai-review", "auto-review"):
            print("  Allow a provider for a repository with crit-team privacy allow /path/to/repo.")
            print("  Background analysis requires the explicit --background option.", flush=True)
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
        keys = {"extensions", "minimal", "reactions", "refresh_seconds", "inbox_port", "sources", "plugins", "story_generator", "notifier", "ui_plugins", "sound", "browser_notifications"}
        config = unique([(k.lower() if k.lower() in keys else k, v) for k, v in config.items()])
        if action == "profile":
            config["minimal"] = name == "minimal"
            write(path, (json.dumps(config, indent=2, allow_nan=False) + "\n").encode())
            print(f"Updated {path}. Reload review pages and restart any running Inbox.")
            return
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
        viewer = {}
        old = plugins.get(name)
        # These names were available to custom commands in older catalogs.
        # Disabling the UI or browser tone must never unregister those commands.
        legacy_sound = name == "sound" and config.get("sound") != name
        if name in plugins and name not in UI_FILES and not legacy_sound:
            # Go matches command fields case-insensitively. Keep plugin IDs case-sensitive.
            old = unique([(key.lower(), value) for key, value in old.items()])
            args = old.get("args", [])
            if (len(args) < 5 or args[:3] != ["-I", "-X", "utf8"]
                    or Path(args[3]).parent.parent != folder or args[4] != str(folder / "data")):
                raise ValueError("A manual plugin already uses this name")
        # A previous catalog could install a source or notifier with a
        # now-reserved name. It must remain removable without overwriting it.
        legacy = old and name not in (config.get("extensions") or {})
        if name in EXTENSIONS and not (legacy and action == "disable"):
            enabled = action == "enable"
            extensions = config.setdefault("extensions", {})
            if old and name not in extensions:
                raise ValueError("Existing plugin has the same name")
            if enabled:
                if spec["kind"] != "extension":
                    raise ValueError("Missing extension package")
                if name == "agent-workflow" and values:
                    params = arguments({"kind": "extension", "arguments": ["executable"]}, values)
                elif name == "agent-workflow" and old:
                    params = old["args"][5:]
                else:
                    params = arguments(spec, values)
                if operations(name, spec):
                    plugins[name] = install(folder, name, spec, params, old, source, watch, access, local)
                if browser_extension(name):
                    revision = install_ui(folder, source, name, access, local)
                    if name == "review-sequence":
                        viewer["sequence"] = revision
                    else:
                        config.setdefault("ui_plugins", {})[name] = revision
            extensions[name] = enabled
        elif name in UI_FILES:
            if config.get("ui_plugins") is None:
                config["ui_plugins"] = {}
            ui = config["ui_plugins"]
            if action == "enable":
                if spec["kind"] != name or values:
                    raise ValueError(f"Expected a {name} UI package without arguments")
                ui[name] = install_ui(folder, source, name, access, local)
                for key, value in (settings or {}).items():
                    if key == "inbox_embed":
                        viewer["embed"] = value
                    elif value is None:
                        config.pop(key, None)
                    else:
                        config[key] = value
            else:
                ui[name] = "off"
        elif legacy_sound and name in plugins:
            if action == "enable" or config.get("sound") not in (None, "", "off"):
                raise ValueError("A different command already uses sound. Rename it in team.json first.")
            config["sound"] = "off"
        elif action == "enable":
            kind = spec["kind"]
            # A notifier and a sound player both implement events.notify.
            # Comparing only operations would allow overwriting the other role.
            if ((kind == "sound" and config.get("notifier") == name) or
                    (kind == "notifier" and name != "off" and config.get("sound") == name)):
                raise ValueError("Disable the old plugin before changing its kind")
            if kind == "sound" and config.get("sound") == "off":
                del config["sound"]
            if kind != "source" and config.get(kind) not in (None, "", name):
                raise ValueError(f"Disable the current {kind} first")
            if old and old["operations"] != OPERATIONS[kind]:
                raise ValueError("Disable the old plugin before changing its kind")
            params = arguments(spec, values)
            plugins[name] = install(folder, name, spec, params, old, source, watch, access, local)
            if kind == "source":
                if name not in sources:
                    config["sources"] = sources + [name]
            else:
                config[kind] = name
        elif old:
            del plugins[name]
            if config.get("sound") == name:
                config["sound"] = "off"
            if name in sources:
                config["sources"] = [s for s in sources if s != name]
            for kind in ("story_generator", "notifier"):
                if config.get(kind) == name:
                    del config[kind]
        elif name == "sound" and not config.get("sound") and config.get("browser_notifications"):
            config["sound"] = "off"
        else:
            raise ValueError("Plugin is not enabled")
        if viewer:
            updated = {**viewer_settings(root), **viewer}
            write(root / "inbox-view.json", (json.dumps(updated, indent=2) + "\n").encode())
        write(path, (json.dumps(config, indent=2, allow_nan=False) + "\n").encode())
    print(f"Updated {path}. Reload review pages and restart any running Inbox.")


def scaffold(name, kind):
    example = {"source": "documents", "notifier": "finish-board", "story_generator": "file-guide", "sound": "sound"}[kind]
    local = Path.cwd() / "plugins"
    if local.is_symlink() or name in dict(catalog()) or (kind == "sound" and name == "off"):
        raise ValueError("Choose a local directory and an unused plugin name")
    local.mkdir(exist_ok=True)
    spec = dict(catalog())[example]
    spec["description"] = f"Local {kind} plugin {name}"
    code = (ROOT / example / "plugin.py").read_bytes()
    target = local / name
    target.mkdir()
    write(target / "plugin.json", (json.dumps(spec, indent=2) + "\n").encode())
    write(target / "plugin.py", code)
    access = read_permissions(ROOT, example)
    if access is not None:
        write(target / "permissions.json", (json.dumps(access, indent=2) + "\n").encode())
    print(f"Created {target}. Edit the plugin and its access declaration, then run crit-team plugins check --local.")
    if kind not in ("notifier", "sound"):
        print("Crit renders your JSON with the active theme. See plugins/README.md for UI examples.")


def status():
    path = profile() / "team.json"
    cfg = json.loads(path.read_text(encoding="utf-8"), object_pairs_hook=unique) if path.exists() else {}
    cfg = unique([(key.lower(), v) for key, v in cfg.items()])
    print("Profile", path)
    if cfg.get("minimal"):
        print("Minimal profile · all plugins off")
        return
    for name, spec in EXTENSIONS.items():
        enabled = (cfg.get("extensions") or {}).get(name)
        if enabled is None and spec.get("default"):
            print(name, "· bundled")
        elif not enabled:
            print(name, "· off")
        elif not spec["operations"]:
            print(name, "· installed")
    for name in UI_FILES:
        revision = (cfg.get("ui_plugins") or {}).get(name)
        state = "bundled"
        if revision == "off":
            state = "off"
        elif revision:
            state = "installed" if (isinstance(revision, str) and re.fullmatch("[a-f0-9]{64}", revision)
                                    and all((path.parent / "catalog" / name / revision / f).is_file()
                                            for f in UI_FILES[name])) else "check files"
        print(name, "·", state)
    print("Inbox view", "embedded" if viewer_settings(path.parent).get("embed") else "standalone")
    print("Sound", cfg.get("sound") or ("browser" if cfg.get("browser_notifications") else "off"))
    for name in cfg.get("sources") or []:
        print("Source", name)
    guide = "guided-review" if (cfg.get("extensions") or {}).get("guided-review", True) else "off"
    print("Guide", cfg.get("story_generator") or guide)
    print("Notifier", cfg.get("notifier") or "off")
    for name, plugin in (cfg.get("plugins") or {}).items():
        if (cfg.get("extensions") or {}).get(name) is False:
            continue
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
    commands.add_parser("profile").add_argument("name", choices=("minimal", "configured"))
    commands.add_parser("disable").add_argument("name")
    new = commands.add_parser("new")
    new.add_argument("name")
    new.add_argument("--kind", choices=list(OPERATIONS), default="story_generator")
    for action in ("list", "check", "enable"):
        sub = commands.add_parser(action)
        sub.add_argument("--local", action="store_true", help="use plugins under the current directory")
        if action == "enable":
            view = sub.add_mutually_exclusive_group()
            view.add_argument("--embed", action="store_true", default=None, help="open reviews inside Inbox")
            view.add_argument("--standalone", dest="embed", action="store_false", default=None, help="open reviews directly")
            sub.add_argument("--port", type=int, help="Inbox port (1–65535)")
            sub.add_argument("--refresh", type=int, help="Inbox refresh interval in seconds (2–600)")
            sub.add_argument("--labels", help='reaction JSON, e.g. {"👍":"Helpful"}, or default')
            sub.add_argument("--watch", metavar="NUMBER",
                             help="show only this open PR or MR instead of assignments")
            sub.add_argument("name")
            sub.add_argument("values", nargs="*")
    args = parser.parse_args()
    local = getattr(args, "local", False)
    source = Path.cwd() / "plugins" if local else ROOT
    if args.action == "status":
        return status()
    if args.action in ("list", "check"):
        specs = dict(catalog(source))
        if not specs:
            raise ValueError("No plugins found")
        explain_permissions()
        for name, spec in specs.items():
            access = read_permissions(source, name)
            if args.action == "check":
                is_ui = spec["kind"] in UI_FILES
                relevant_operations = [] if is_ui else operations(name, spec)
                if is_ui or browser_extension(name):
                    ui_package(source, name)
                if relevant_operations:
                    _, files = command_package(source, name)
                    validate_entry(name, spec, files["plugin.py"])
                print("OK", name, "·", ", ".join(relevant_operations) or "UI package")
            else:
                suffix = ["[VOLUME] [ready|finished|all]"] if spec["kind"] == "sound" else []
                if name == "agent-workflow":
                    suffix = ["[LOCAL_LAUNCHER]"]
                if name == "inbox":
                    suffix = ["[--port PORT] [--refresh SECONDS] [--embed | --standalone]"]
                if name == "reactions":
                    suffix = ["[--labels JSON|default]"]
                if name in WATCH_SOURCES:
                    try:
                        if supports_watch(name, (source / name / "plugin.py").read_bytes()):
                            suffix = ["[--watch NUMBER]"]
                    except (OSError, SyntaxError, ValueError):
                        # Keep listing manifests while editing. check and enable report errors.
                        pass
                print(" ".join([name, *spec["arguments"], *suffix]), "—", spec["description"])
            show_permissions(local, name, access)
        return
    if not NAME.fullmatch(args.name):
        raise ValueError("Invalid plugin name")
    if args.action == "new":
        return scaffold(args.name, args.kind)
    settings = ui_settings(args.name, args) if args.action == "enable" else {}
    update(args.action, args.name, getattr(args, "values", []), source, getattr(args, "watch", None), settings, local=local)


if __name__ == "__main__":
    if sys.version_info < (3, 9):
        sys.exit("Install Python 3.9 or newer to manage plugins.")
    os.umask(0o077)
    try:
        main()
    except (OSError, ValueError, SyntaxError, KeyError, TypeError, AttributeError) as error:
        sys.exit(f"Catalog error: {error}")
