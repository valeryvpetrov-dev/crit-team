"""Build real release tags and keep an old review open across update and rollback."""
import fcntl
import json
import os
from pathlib import Path
import re
import subprocess as sp
import tempfile
import time
import signal
import urllib.parse as url
import urllib.request as http

ROOT = Path(__file__).resolve().parents[2]


def exercise(work, release):
    home = work / "home"
    home.mkdir()
    repo = work / "source"
    binary = home / ".local/bin/crit-team"
    cfg = home / ".config/crit-team/team.json"
    env = dict(HOME=str(home), TMPDIR=str(work), PATH=f"{home}/bin:" + os.environ["PATH"],
               GIT_CONFIG_NOSYSTEM="1", CRIT_NO_UPDATE_CHECK="1", CRIT_NO_INTEGRATION_CHECK="1",
               GIT_TERMINAL_PROMPT="0", GOWORK="off", GOFLAGS="-modcacherw")
    for key in ["GOCACHE", "GOMODCACHE", "GOPATH"]:
        env[key] = sp.check_output(["go", "env", key], text=True).strip()

    def run(*cmd, fail=False, cwd=repo):
        result = sp.run(cmd, env=env, cwd=cwd, text=True, capture_output=True, timeout=360)
        if bool(result.returncode) != fail:
            raise AssertionError(f"{cmd[0]} returned {result.returncode}: {result.stderr[-500:]}")
        return result.stdout.strip()

    def team(*args, **kwargs):
        return run(binary, *args, **kwargs)

    def git(*args):
        return run("git", *args)

    run("git", "clone", "-q", "--no-local", ROOT, repo, cwd=work)
    tip = git("rev-parse", "HEAD")
    git("switch", "--detach", f"team-0.25.1-{release}")
    run("sh", "install.sh", "codex")
    old = binary.read_bytes()
    team("setup", "claude")
    skill = home / ".claude/skills/crit-team/SKILL.md"
    skill.write_bytes(skill.read_bytes() + b"\nPersonal workflow\n")
    edited = skill.read_bytes()
    team("plugins", "enable", "inbox", "--port", "47821", "--refresh", "47")
    team("plugins", "disable", "reactions")
    team("plugins", "enable", "review-delivery")
    (home / "bin").mkdir()
    gh = home / "bin/gh"
    gh.write_text("#!/bin/sh\nexit 1\n")
    gh.chmod(0o700)
    team("plugins", "enable", "github", "example/library", str(repo), "--watch", "83")
    # Keep a third-party plugin with its own catalog files across both transitions.
    team("plugins", "new", "private-notes", "--kind", "notifier", cwd=home)
    team("plugins", "enable", "--local", "private-notes", cwd=home)
    config = json.loads(cfg.read_bytes())
    command = config["plugins"]["github"]
    command["operations"].reverse()
    command["timeout_seconds"] = 37
    command["environment"] = ["MY_REVIEW_FLAG", "XDG_CONFIG_HOME"]
    private = config["plugins"]["private-notes"]
    if release < 21:
        config["Plugins"] = config.pop("plugins")
    cfg.write_text(json.dumps(config))
    original = cfg.read_bytes()
    try:
        addr = url.urlparse(team("demo").splitlines()[-1])
        assert addr.hostname.endswith(".localhost")
        key = url.parse_qs(addr.query)["key"][0]
        opener = http.build_opener(http.ProxyHandler({}))

        def api(path, payload=None):
            data = None if payload is None else json.dumps(payload).encode()
            request = http.Request(f"http://127.0.0.1:{addr.port}/api/{path}", data=data,
                                   headers={"Host": addr.netloc, "Authorization": "Bearer " + key,
                                            "Content-Type": "application/json", "Origin": "http://" + addr.netloc})
            return json.load(opener.open(request, timeout=8))

        for _ in range(60):
            try:
                story = api("story")
                break
            except http.HTTPError as error:
                if error.code != 503:
                    raise
                time.sleep(0.2)
        assert len(story["chapters"]) == 3
        api("comments", {"body": "Keep the earlier opening slot."})
        comments = api("comments")
        assert comments
        git("switch", "--detach", tip)
        run("sh", "install.sh")
        version = team("--version").splitlines()[0]
        assert version == "crit 0.25.1-team.23"
        new = json.loads(cfg.read_bytes())
        assert new["inbox_port"] == 47821 and new["refresh_seconds"] == 47
        assert new["ui_plugins"]["reactions"] == "off"
        if release < 21:
            assert new["ui_plugins"]["inbox"] != config["ui_plugins"]["inbox"]
        changed = new["ui_plugins"]["review-delivery"] != config["ui_plugins"]["review-delivery"]
        assert changed == (release < 22)
        assert Path(new["plugins"]["review-delivery"]["args"][3]).with_name("forgejo_api.py").is_file()
        if release == 18:
            assert new["plugins"]["github"]["args"][3] != command["args"][3]
        for field in ("environment", "timeout_seconds", "operations"):
            assert new["plugins"]["github"][field] == command[field]
        assert new["plugins"]["github"]["args"][4:] == command["args"][4:]
        assert new["plugins"]["private-notes"] == private
        assert skill.read_bytes() == edited
        team("setup", "codex", "--check")
        team("doctor")
        assert api("story") == story and api("comments") == comments
        assert "Already up to date" in run("sh", "install.sh")
        team("rollback")
        assert binary.read_bytes() == old and cfg.read_bytes() == original
        assert api("comments") == comments and api("story") == story
        team("setup", "codex", "--check")
        print(f".{release} → .23 → .{release}: profile, skills, live story and comments retained", flush=True)
        if release == 22:
            run("sh", "install.sh")
            check_opt_in(env, binary, home)
            future_release(repo, git, team, binary, cfg)
            assert api("comments") == comments
    finally:
        team("stop", "--all")


def check_opt_in(env, binary, home):
    # Only the release checker uses git ls-remote in this empty profile.
    scratch = home / "opt-in"
    scratch.mkdir()
    log = scratch / "requests"
    fake = scratch / "git"
    fake.write_text("""#!/bin/sh
case " $* " in
    *" ls-remote "*) echo $$ >> "$REQUESTS"; exec sleep 60 ;;
    *) exec "$REAL_GIT" "$@" ;;
esac
""")
    fake.chmod(0o700)
    env = dict(env, HOME=str(scratch), PATH=str(scratch) + ":" + env["PATH"],
               REQUESTS=str(log), REAL_GIT=sp.check_output(["which", "git"], text=True).strip())
    for enabled in (False, True):
        flags = ["--check-updates"] if enabled else []
        with sp.Popen([binary, "inbox", "--port", "0", *flags], cwd=scratch, env=env,
                      text=True, stdout=sp.PIPE) as process:
            try:
                addr = url.urlparse(process.stdout.readline().strip())
                request = http.Request(f"http://127.0.0.1:{addr.port}/api/reviews",
                                       headers={"Authorization": "Bearer " + addr.fragment.split("=")[1]})
                for _ in range(2):
                    with http.build_opener(http.ProxyHandler({})).open(request, timeout=5) as response:
                        assert response.status == 200
                for _ in range(50 if enabled else 8):
                    if log.exists():
                        break
                    time.sleep(.05)
                assert log.exists() == enabled
                if enabled:
                    assert len(log.read_text().splitlines()) == 1
            finally:
                process.send_signal(signal.SIGINT)
                try:
                    process.wait(timeout=8)
                except sp.TimeoutExpired:
                    process.kill()
                    raise
        if enabled:
            group = int(log.read_text().strip())
            try:
                os.killpg(group, 0)
            except ProcessLookupError:
                pass
            else:
                os.killpg(group, signal.SIGKILL)
                raise AssertionError("Inbox left the checker running")
            with (scratch / ".local/bin/.crit-team-update.lock").open() as lock:
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
    assert not list(Path(env["TMPDIR"]).glob("crit-catalog-*"))


def future_release(repo, git, team, binary, cfg):
    # Synthetic local origin. Never push, or use a live user's remote.
    old = binary.read_bytes()
    settings = cfg.read_bytes()
    script = repo / "scripts/build-team.sh"
    script.write_text(script.read_text().replace("team.23", "team.24"))
    (repo / "CHANGELOG.md").write_text("## 0.25.1-team.24\n\nImproved search.\n")
    git("add", "scripts/build-team.sh", "CHANGELOG.md")
    git("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "Fixture")
    git("tag", "team-0.25.1-24")
    args = ("--source", str(repo))
    assert "same --source" in team("update", "--check", *args)
    assert binary.read_bytes() == old
    notice = json.loads(cfg.with_name("available-update.json").read_bytes())
    assert notice["local"] and notice["notes"] == "Improved search."
    team("update", *args)
    assert "0.25.1-team.24" in team("--version")
    assert not cfg.with_name("available-update.json").exists()
    assert "Already up to date" in team("update", *args)
    team("rollback")
    assert binary.read_bytes() == old and cfg.read_bytes() == settings
    git("tag", "team-0.25.1-25")
    team("update", *args, fail=True)
    assert binary.read_bytes() == old and cfg.read_bytes() == settings
    print("Source update, notice, no-op, rollback and tag mismatch passed.", flush=True)


if __name__ == "__main__":
    for release in (18, 19, 20, 21, 22):
        with tempfile.TemporaryDirectory(prefix="team-upgrade-") as tmp:
            exercise(Path(tmp).resolve(), release)
