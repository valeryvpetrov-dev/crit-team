#!/usr/bin/env python3
"""Package a local Crit Team binary and the corresponding licence notices."""
from pathlib import Path
import json
import os
import subprocess
from tempfile import TemporaryDirectory
import zipfile


ROOT = Path(__file__).resolve().parents[1]
NOTICE_NAMES = ("license", "licence", "notice", "copying", "copyright")


def command(*args, cwd=ROOT):
    return subprocess.check_output(args, cwd=cwd, text=True).strip()


def add_file(archive, name, source, executable=False):
    add_bytes(archive, name, source.read_bytes(), executable)


def add_bytes(archive, name, data, executable=False):
    entry = zipfile.ZipInfo(name)
    entry.create_system = 3
    entry.external_attr = (0o100755 if executable else 0o100644) << 16
    archive.writestr(entry, data, compress_type=zipfile.ZIP_DEFLATED)


def add_notices(archive, group, name, folder):
    files = sorted(path for path in folder.iterdir()
                   if path.is_file() and path.name.lower().startswith(NOTICE_NAMES))
    if not files:
        for readme in sorted(folder.glob("[Rr][Ee][Aa][Dd][Mm][Ee]*")):
            if not readme.is_file():
                continue
            text = readme.read_text(encoding="utf-8", errors="replace").lower()
            if "copyright" in text and (
                "permission is hereby granted" in text or "redistribution and use" in text
            ):
                files.append(readme)
                break
    if not files:
        raise SystemExit(f"No licence notice found for {group} package {name}")
    for path in files:
        add_file(archive, f"licenses/{group}/{name}/{path.name}", path)


def npm_packages():
    root = ROOT / "node_modules"
    manifest = json.loads((ROOT / "package.json").read_text())
    locked = json.loads((ROOT / "package-lock.json").read_text())["packages"]
    todo = [(ROOT, name) for name in manifest["dependencies"]]
    todo.extend((ROOT, name) for name in ("shiki", "@shikijs/themes"))
    visited = set()
    while todo:
        search, name = todo.pop()
        for parent in (search, *search.parents):
            if parent != ROOT and ROOT not in parent.parents:
                continue
            folder = parent / "node_modules" / name
            if (folder / "package.json").is_file():
                break
        else:
            raise SystemExit(f"Run npm ci --ignore-scripts first. Missing {name}")
        if folder in visited:
            continue
        visited.add(folder)
        data = json.loads((folder / "package.json").read_text())
        locked_path = folder.relative_to(ROOT).as_posix()
        if locked.get(locked_path, {}).get("version") != data["version"]:
            raise SystemExit(f"Dependency {name} differs from package-lock.json. Run npm ci --ignore-scripts.")
        yield f"{name}@{data['version']}", folder.relative_to(root)
        todo.extend((folder, dependency) for dependency in data.get("dependencies", {}))


def main():
    # Build and enumerate exactly the same module graph, independent of an
    # enclosing go.work, Go defaults or a developer's local file overlays.
    os.environ.update(GOWORK="off", GOENV="off", GOFLAGS="", CGO_ENABLED="0")
    if command("git", "status", "--porcelain", "--untracked-files=normal"):
        raise SystemExit("Package from a clean Git checkout")
    # Compile a pinned Git export. A clean status alone does not exclude
    # ignored sources, build hooks or assets matched by go:embed.
    tree = command("git", "rev-parse", "HEAD^{tree}")
    destination = ROOT / "dist"
    destination.mkdir(exist_ok=True)
    with TemporaryDirectory(prefix="crit-team-source-", dir=destination) as folder:
        source = Path(folder)
        snapshot = source / "source.tar"
        subprocess.run(["git", "archive", "--format=tar", "-o", snapshot, tree], cwd=ROOT, check=True)
        subprocess.run(["tar", "-xf", snapshot], cwd=source, check=True)
        snapshot.unlink()
        subprocess.run(["make", "team"], cwd=source, check=True)
        binary = source / "dist" / "crit-team"
        package(binary, tree, destination, source)
        binary.replace(destination / "crit-team")


def package(binary, tree, output, source):
    destination = output / ("crit-team-" + command("go", "env", "GOOS", "GOARCH", cwd=source).replace("\n", "-") + ".zip")
    modules = command("go", "list", "-deps", "-f",
                      "{{with .Module}}{{if not .Main}}{{.Path}}@{{.Version}}\t{{.Dir}}{{end}}{{end}}",
                      "./cmd/crit", cwd=source)
    module_paths = dict(line.split("\t", 1) for line in modules.splitlines() if "\t" in line)
    npm_paths = dict(npm_packages())
    # Write the archive only after finding the dependency list. A missing
    # notice must not leave a partial distribution under the final name.
    with TemporaryDirectory(prefix="crit-team-package-", dir=destination.parent) as temp:
        temporary = Path(temp) / destination.name
        with zipfile.ZipFile(temporary, "w") as archive:
            add_file(archive, binary.name, binary, executable=True)
            # Read docs and plugins from one committed tree.
            entries = command("git", "ls-tree", "-rz", tree, "--", "plugins", "README.md", "LICENSE", "install.sh",
                              "ASSETS-PROVENANCE.txt", "docs/team-plugins.md", "examples/team-plugin/notify.py",
                              "docs/frontend-js.md", "docs/images/team-guide.png", "docs/team-guide.md")
            for entry in entries.rstrip("\0").split("\0"):
                metadata, name = entry.split("\t", 1)
                mode, kind, oid = metadata.split()
                if name.startswith("plugins/"):
                    path = Path(name)
                    if name not in ("plugins/README.md", "plugins/AUTHORING.md", "plugins/manage.py",
                                    "plugins/runner.py", "plugins/permission-labels.json",
                                    "plugins/forgejo/api.py", "plugins/forgejo/README.md") and not (
                            len(path.parts) == 3 and path.name in ("plugin.json", "plugin.py", "permissions.json")):
                        continue
                if kind != "blob" or mode not in ("100644", "100755"):
                    raise SystemExit(f"Expected a regular file: {name}")
                add_bytes(archive, name, subprocess.check_output(["git", "cat-file", "blob", oid], cwd=ROOT), name == "install.sh")
            add_file(archive, "licenses/go/stdlib/LICENSE", Path(command("go", "env", "GOROOT", cwd=source)) / "LICENSE")
            add_file(archive, "licenses/fonts/LICENSES.txt", ROOT / "web/fonts/excalidraw/LICENSES.txt")
            for name, folder in sorted(module_paths.items()):
                add_notices(archive, "go", name, Path(folder))
            for name, folder in sorted(npm_paths.items()):
                add_notices(archive, "npm", name, ROOT / "node_modules" / folder)
        temporary.replace(destination)
    print(destination.relative_to(ROOT))


if __name__ == "__main__":
    main()
