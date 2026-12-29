"""One reversible installation. Session data is never part of a transaction."""
import fcntl
import hashlib
import json
import os
import stat
import tempfile
from contextlib import contextmanager
from pathlib import Path


def digest(data):
    return None if data is None else hashlib.sha256(data).hexdigest()


def read(path):
    if path.is_symlink() or (path.exists() and not path.is_file()):
        raise ValueError(f"Expected a regular file at {path}")
    return path.read_bytes() if path.exists() else None


def directory(path):
    if path.is_symlink():
        raise ValueError(f"Refusing a linked directory at {path}")
    if not path.exists():
        directory(path.parent)
        path.mkdir(mode=0o700, exist_ok=True)
    if not path.is_dir():
        raise ValueError(f"Expected a directory at {path}")


def sync_dir(path):
    fd = os.open(path, os.O_RDONLY)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def write(path, data, mode=0o600):
    directory(path.parent)
    if data is None:
        path.unlink(missing_ok=True)
    else:
        fd, tmp = tempfile.mkstemp(dir=path.parent, prefix=".crit-update-")
        try:
            with os.fdopen(fd, "wb") as stream:
                stream.write(data)
                os.fchmod(fd, mode)
                stream.flush()
                os.fsync(fd)
            os.replace(tmp, path)
        finally:
            Path(tmp).unlink(missing_ok=True)
    sync_dir(path.parent)


@contextmanager
def locked(path):
    directory(path.parent)
    with os.fdopen(os.open(path, os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o600), "r+") as stream:
        try:
            fcntl.flock(stream, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError as exc:
            raise ValueError("Another update or catalog change is running. Try again.") from exc
        yield


class Transaction:
    """Only allow fixed installation targets, never paths supplied by a journal."""

    def __init__(self, root, paths):
        self.root = root
        self.paths = paths
        self.pending = root / "pending.json"
        self.previous = root / "previous.json"
        directory(root)

    def discard(self, raw):
        # A previous backup can be retired only after the new journal is durable.
        # Leave unexpected files and manually modified backups alone.
        if not raw:
            return
        try:
            record = json.loads(raw)
            folder = self.root / record["backup"]
            if folder.parent != self.root or not folder.name.startswith("backup-") or folder.is_symlink():
                return
            files = record["files"]
            if not set(files).issubset(self.paths):
                return
            for key, entry in files.items():
                target = folder / key
                if entry["before"] and digest(read(target)) == entry["before"]:
                    target.unlink()
            folder.rmdir()
        except (OSError, ValueError, KeyError, TypeError):
            print("Kept a modified or inaccessible backup.")

    def rollback(self, interrupted=False):
        journal = self.pending if interrupted else self.previous
        raw = read(journal)
        if not raw:
            raise ValueError("No previous installation to restore")
        record = json.loads(raw)
        folder = self.root / record["backup"]
        if folder.parent != self.root or not folder.name.startswith("backup-") or folder.is_symlink():
            raise ValueError("Invalid backup directory")
        restore = []
        # Check every target first. Never overwrite edits made after the update.
        for key, entry in record["files"].items():
            path = self.paths[key]
            if str(path) != entry["path"]:
                raise ValueError(f"Use the original installation environment for {key}")
            current = digest(read(path))
            if current not in (entry["before"], entry["after"]):
                raise ValueError(f"Save changes to {path} before restoring from {folder}")
            data = read(folder / key)
            if digest(data) != entry["before"]:
                raise ValueError(f"Damaged backup for {key}")
            if current != entry["before"]:
                restore.append((path, data, entry["mode"]))
        if not interrupted:
            os.replace(self.previous, self.pending)
            sync_dir(self.root)
        for path, data, mode in restore:
            write(path, data, mode)
        write(self.pending, None)
        self.discard(raw)
        print("Restored previous installation. Existing reviews were left running.")

    def recover(self):
        if read(self.pending) is not None:
            self.rollback(interrupted=True)
            return True
        return False

    def commit(self, changes, validate):
        files = {}
        # The executable goes last so ordinary failures leave the old CLI available.
        for key, (before, after) in changes.items():
            path = self.paths[key]
            if read(path) != before:
                raise ValueError(f"{path} changed during update")
            if before != after:
                mode = stat.S_IMODE(path.stat().st_mode) if before is not None else 0o600
                files[key] = dict(path=str(path), before=digest(before), after=digest(after), mode=mode)
        if not files:
            print("Already up to date.")
            return
        superseded = read(self.previous)
        backup = Path(tempfile.mkdtemp(dir=self.root, prefix="backup-"))
        journal = json.dumps(dict(backup=backup.name, files=files)).encode()
        try:
            for key in files:
                if changes[key][0] is not None:
                    write(backup / key, changes[key][0])
            write(self.pending, journal)
        except BaseException:
            # A failed directory sync may already have published the journal.
            if not self.pending.exists():
                self.discard(journal)
            raise
        try:
            for key, entry in files.items():
                path = self.paths[key]
                if digest(read(path)) != entry["before"]:
                    raise ValueError(f"{path} changed during update")
                write(path, changes[key][1], 0o755 if key == "binary" else 0o600)
            validate()
            os.replace(self.pending, self.previous)
        except BaseException:
            if self.pending.exists():
                self.recover()
            raise
        sync_dir(self.root)
        self.discard(superseded)
        print(f"Backup: {backup}\nRun crit-team rollback to undo this update.")
