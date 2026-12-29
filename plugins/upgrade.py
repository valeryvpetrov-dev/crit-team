"""Crit Team source updates. Only an explicit update may build or install code."""
import argparse
import json
import signal
import os
import re
import subprocess
import sys
import tempfile
from pathlib import Path

import manage
from migration import migrate, encoded
from transaction import Transaction, digest, directory, locked, read, write

ORIGIN = "https://github.com/valeryvpetrov-dev/crit-team.git"
TAG = re.compile(r"team-([0-9]{1,6}\.[0-9]{1,6}\.[0-9]{1,6})-([0-9]{1,6})")
VERSION = re.compile(r"([0-9]+\.[0-9]+\.[0-9]+)-team\.([0-9]+)")


def number(version):
    match = VERSION.fullmatch(version)
    if not match:
        raise ValueError(f"Unrecognized Team version: {version}")
    return tuple(map(int, (*match[1].split("."), match[2])))


def current(binary):
    line = subprocess.check_output([binary, "--version"], text=True, timeout=15).splitlines()[0]
    if not line.startswith("crit "):
        raise ValueError("Not a Crit Team installation")
    version = line[5:]
    number(version)
    return version


def targets(profile):
    home = Path.home()
    claude = Path(os.environ.get("CLAUDE_CONFIG_DIR") or home / ".claude")
    if not claude.is_absolute():
        raise ValueError("CLAUDE_CONFIG_DIR must be absolute")
    return dict(team=profile / "team.json", view=profile / "inbox-view.json",
                schema=profile / "team-schema.json",
                claude=claude / "skills/crit-team/SKILL.md",
                codex=home / ".agents/skills/crit-team/SKILL.md",
                binary=home / ".local/bin/crit-team")


def skill(path, requested):
    for item in (path, *list(path.parents)[:3]):
        if item.is_symlink():
            if requested:
                raise ValueError(f"Refusing a linked skill at {item}")
            print(f"Preserved linked skill at {item}")
            return None
    original = read(path)
    if original is None:
        if not requested:
            return None
        if path.parent.exists() and any(path.parent.iterdir()):
            raise ValueError(f"Occupied skill folder at {path.parent}")
    else:
        body, sep, footer = original.rpartition(b"\n<!-- crit-team managed ")
        if not sep or footer != f"{digest(body)} -->\n".encode():
            print(f"Preserved edited skill at {path}. Merge changes manually.")
            return None
    return original, (manage.ROOT / "SKILL.md").read_bytes()


def doctor(binary, config=None):
    env = os.environ.copy()
    if config:
        env["XDG_CONFIG_HOME"] = str(config)
    result = subprocess.run([binary, "doctor"], env=env, stdout=subprocess.PIPE, timeout=40)
    if result.returncode:
        raise ValueError("Compatibility check failed. Run crit-team doctor and fix the reported settings.")


def apply(binary, version, agent, tx, expected):
    paths = tx.paths
    installed = paths["binary"]
    old = read(installed)
    if old is None:
        raise ValueError("Use sh install.sh for the first install")
    if expected and digest(old) != expected:
        raise ValueError("Installation changed during build. Run update again.")
    if number(current(installed)) > number(version):
        raise ValueError("Refusing to downgrade. Use crit-team rollback.")
    changes = {}
    migrate(paths, changes)
    for name in ("codex", "claude"):
        update = skill(paths[name], name == agent)
        if update:
            changes[name] = update
            if update[0] != update[1]:
                print(f"Updating {name} skill. Start a new agent chat after installation.")
    changes["binary"] = old, read(binary)
    if not changes["binary"][1]:
        raise ValueError("Missing update candidate")
    with tempfile.TemporaryDirectory() as tmp:
        shadow = Path(tmp) / "crit-team"
        directory(shadow)
        (shadow / "catalog").symlink_to(paths["team"].parent / "catalog")
        for key in ("team", "view"):
            if changes[key][1] is not None:
                write(shadow / paths[key].name, changes[key][1])
        doctor(binary, shadow.parent)

    def verify():
        if current(installed) != version:
            raise ValueError("Installed version does not match the candidate")
        doctor(installed)

    tx.commit(changes, verify)
    cache = paths["team"].parent / "available-update.json"
    try:
        if cache.exists() and number(json.loads(read(cache))["version"]) <= number(version):
            write(cache, None)
    except (OSError, ValueError, KeyError, TypeError):
        print("Could not clear the cached update notice.")
    print(f"Crit Team {version}. Restart Inbox to apply this version’s privacy rules. Open reviews retain their previous rules until restarted.")


def fetch(source, work, running, check, cache):
    # Stay out of the repository under review. Do not use its remotes or hooks.
    env = {k: v for k, v in os.environ.items() if not k.startswith("GIT_")}
    env.update(GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull, GIT_TERMINAL_PROMPT="0")
    def git(*args):
        cmd = ["git", "-c", "core.hooksPath=/dev/null", *args]
        with subprocess.Popen(cmd, cwd=work, env=env, start_new_session=True,
                              stdout=subprocess.PIPE, text=True) as process:
            try:
                output, _ = process.communicate(timeout=90)
            except BaseException:
                try:
                    os.killpg(process.pid, signal.SIGKILL)
                except ProcessLookupError:
                    pass
                raise
            if process.returncode:
                raise subprocess.CalledProcessError(process.returncode, cmd)
            return output.strip()

    tags = {}
    for line in git("ls-remote", "--refs", "--tags", source, "team-*").splitlines():
        sha, ref = line.split()
        match = TAG.fullmatch(ref.removeprefix("refs/tags/"))
        if match:
            release = f"{match[1]}-team.{match[2]}"
            tags[number(release)] = (release, sha, ref)
    if not tags:
        raise ValueError("No stable Crit Team tags found")
    version, sha, ref = tags[max(tags)]
    if number(version) <= number(running):
        write(cache, None)
        print(f"Already up to date ({running}).")
        return
    git("init", "--quiet")
    git("fetch", "--quiet", "--depth=1", "--no-tags", "--no-recurse-submodules", source, ref + ":" + ref)
    if git("rev-parse", ref) != sha:
        raise ValueError("The tag moved during download. Check the release before retrying.")
    if check:
        changes = git("log", "-1", "--format=%s", ref)
        if "CHANGELOG.md" in git("ls-tree", "--name-only", ref).splitlines():
            text = git("show", ref + ":CHANGELOG.md")
            section = text.partition("## " + version + "\n")[2].split("\n## ", 1)[0].strip()
            changes = section or changes
        local = source != ORIGIN
        write(cache, encoded(dict(current=running, version=version, notes=changes[:1200], local=local)))
        hint = " with the same --source path" if local else ""
        print(f"Crit Team {version} available. Run crit-team update{hint}.")
        return
    git("checkout", "--quiet", "--detach", ref)
    env.update(GOWORK="off", GOFLAGS="", GOENV="off")
    subprocess.run(["sh", "scripts/build-team.sh"], cwd=work, env=env, check=True, timeout=900)
    candidate = work / "dist/crit-team"
    if current(candidate) != version:
        raise ValueError("The built version does not match its tag")
    return candidate


def main():
    binary, version, command, *args = sys.argv[1:]
    parser = argparse.ArgumentParser(prog=f"crit-team {command}")
    if command == "update":
        parser.add_argument("--check", action="store_true")
        parser.add_argument("--source", type=Path)
    if command == "install-update":
        parser.add_argument("agent", nargs="?", choices=("codex", "claude"))
        parser.add_argument("--expected")
    options = parser.parse_args(args)
    profile = manage.profile()
    paths = targets(profile)
    root = profile / ".updates"
    directory(profile)
    if paths["binary"].is_symlink() or paths["binary"].parent.is_symlink():
        raise ValueError("Refusing a linked installation directory")
    cache = profile / "available-update.json"
    with locked(paths["binary"].parent / ".crit-team-update.lock"):
        tx = Transaction(root, paths)
        if command == "update" and options.check:
            source = str(options.source.resolve(strict=True)) if options.source else ORIGIN
            with tempfile.TemporaryDirectory() as tmp:
                fetch(source, Path(tmp), version, True, cache)
            return
        with locked(profile / ".catalog.lock"):
            if tx.recover():
                print("Run the command again to continue.")
                return
            if command == "rollback":
                tx.rollback()
                return
            if command == "install-update":
                apply(Path(binary), version, options.agent, tx, options.expected)
                return
            if Path(binary).resolve() != paths["binary"].resolve() or paths["binary"].is_symlink():
                raise ValueError("Run the regular ~/.local/bin/crit-team installation to update it")
            expected = digest(read(paths["binary"]))
        # The candidate owns the migration rules for its release. Its apply step
        # takes both locks and rechecks the old executable after the build.
        source = str(options.source.resolve(strict=True)) if options.source else ORIGIN
        work = tempfile.TemporaryDirectory()
        try:
            candidate = fetch(source, Path(work.name), version, False, cache)
        except BaseException:
            work.cleanup()
            raise
    try:
        if candidate:
            subprocess.run([candidate, "install-update", "--expected", expected], check=True)
    finally:
        work.cleanup()


if __name__ == "__main__":
    try:
        main()
    except KeyboardInterrupt:
        sys.exit(130)
    except (OSError, ValueError, KeyError, TypeError, AttributeError, subprocess.SubprocessError) as exc:
        sys.exit(f"Update failed: {exc}")
