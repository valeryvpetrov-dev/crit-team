"""Offline checks for recovery, settings migrations and pinned catalog packages."""
import json
import os
from pathlib import Path
import shutil
import sys
import tempfile
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "plugins"))
import manage
import migration
import transaction
import upgrade


class Update(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name).resolve()
        env = patch.dict(os.environ, {"HOME": str(self.root), "XDG_CONFIG_HOME": str(self.root),
                                     "CLAUDE_CONFIG_DIR": str(self.root / ".claude")})
        env.start()
        self.addCleanup(env.stop)
        self.profile = manage.profile()
        self.paths = upgrade.targets(self.profile)
        self.tx = transaction.Transaction(self.profile / ".updates", self.paths)
        self.settings = self.paths["team"]
        self.binary = self.paths["binary"]
        self.binary.parent.mkdir(parents=True)
        self.binary.write_bytes(b"old")
        self.binary.chmod(0o711)
        self.settings.write_bytes(b"{}")
        self.changes = {"team": (b"{}", b'{"minimal":true}'), "schema": (None, b'{"schema":1}'),
                        "binary": (b"old", b"new")}

    def original(self):
        self.assertEqual(self.settings.read_bytes(), b"{}")
        self.assertFalse(self.paths["schema"].exists())
        self.assertEqual(self.binary.read_bytes(), b"old")
        self.assertEqual(self.binary.stat().st_mode & 0o777, 0o711)
        self.assertFalse(self.tx.pending.exists())

    def test_null_arguments_are_valid_for_external_commands(self):
        raw = b'{"plugins":{"custom":{"program":"/bin/true","args":null}}}'
        self.settings.write_bytes(raw)
        changes = {}
        migration.migrate(self.paths, changes)
        self.assertEqual(changes["team"], (raw, raw))

    def test_only_the_last_backup_is_retained(self):
        self.tx.commit(self.changes, lambda: None)
        self.tx.commit({"binary": (b"new", b"next")}, lambda: None)
        self.assertEqual(len(list(self.tx.root.glob("backup-*"))), 1)
        self.tx.rollback()
        self.assertEqual(self.binary.read_bytes(), b"new")
        self.assertFalse(list(self.tx.root.glob("backup-*")))

    def test_backup_failure_removes_unpublished_copies(self):
        write = transaction.write

        def no_space(path, data, *args):
            if path.name == "binary":
                self.assertEqual((path.parent / "team").read_bytes(), b"{}")
                raise OSError("no space")
            write(path, data, *args)

        with patch.object(transaction, "write", no_space), self.assertRaisesRegex(OSError, "no space"):
            self.tx.commit(self.changes, self.fail)
        self.original()
        self.assertFalse(list(self.tx.root.glob("backup-*")))

    def test_write_failure(self):
        write = transaction.write

        def fail(path, data, *args):
            if path == self.binary and data == b"new":
                raise OSError("no space")
            write(path, data, *args)

        with patch.object(transaction, "write", fail), self.assertRaisesRegex(OSError, "no space"):
            self.tx.commit(self.changes, self.fail)
        self.original()

    def test_post_install_error(self):
        def fail():
            self.assertEqual(self.binary.read_bytes(), b"new")
            raise RuntimeError("doctor")
        with self.assertRaisesRegex(RuntimeError, "doctor"):
            self.tx.commit(self.changes, fail)
        self.original()

    def test_process_exit_and_retry(self):
        child = os.fork()
        if child == 0:
            try:
                self.tx.commit(self.changes, lambda: os._exit(47))
            finally:
                os._exit(2)
        self.assertEqual(os.waitpid(child, 0)[1], 47 << 8)
        self.assertTrue(self.tx.pending.is_file())
        self.assertTrue(transaction.Transaction(self.tx.root, self.paths).recover())
        self.original()

    def test_rollback_checks_every_file_before_writing(self):
        self.tx.commit(self.changes, lambda: None)
        self.binary.write_bytes(b"edited")
        with self.assertRaisesRegex(ValueError, "Save changes"):
            self.tx.rollback()
        self.assertEqual(self.binary.read_bytes(), b"edited")
        self.assertEqual(self.settings.read_bytes(), self.changes["team"][1])
        self.assertEqual(self.paths["schema"].read_bytes(), self.changes["schema"][1])
        self.binary.write_bytes(b"new")
        self.tx.rollback()
        self.original()

    def test_concurrent_update(self):
        lock = self.tx.root / "lock"
        with transaction.locked(lock), self.assertRaisesRegex(ValueError, "Another update"):
            with transaction.locked(lock):
                self.fail()

    def test_future_schema_and_ambiguous_keys(self):
        self.paths["schema"].write_bytes(b'{"schema":2}')
        with self.assertRaisesRegex(ValueError, "Unsupported settings"):
            migration.migrate(self.paths, {})
        self.paths["schema"].unlink()
        self.settings.write_bytes(b'{"Plugins":{}, "plugins":{}}')
        with self.assertRaisesRegex(ValueError, "Duplicate"):
            migration.migrate(self.paths, {})

    def test_local_plugin_contract(self):
        local = self.root / "plugins"
        shutil.copytree(ROOT / "plugins/file-guide", local / "file-guide")
        manage.update("enable", "file-guide", [], source=local)
        data = json.loads(self.settings.read_bytes())
        path = Path(data["plugins"]["file-guide"]["args"][3]).parent
        marker = path / "local.json"
        self.assertEqual(json.loads(marker.read_bytes()), {"protocol": 1})
        changes = {}
        migration.migrate(self.paths, changes)
        self.assertEqual(changes["team"][0], changes["team"][1])
        marker.write_text('{"protocol":2}')
        with self.assertRaisesRegex(ValueError, "protocol"):
            migration.migrate(self.paths, {})
        self.assertEqual(json.loads(self.settings.read_bytes()), data)
        manage.update("enable", "file-guide", [])
        self.assertFalse(marker.exists())

    def test_corrupt_backup_stops_rollback(self):
        self.tx.commit(self.changes, lambda: None)
        backup = json.loads(self.tx.previous.read_bytes())["backup"]
        (self.tx.root / backup / "binary").write_bytes(b"corrupt")
        with self.assertRaisesRegex(ValueError, "Damaged backup"):
            self.tx.rollback()
        self.assertEqual(self.binary.read_bytes(), b"new")

    def test_linked_target_is_never_replaced(self):
        self.settings.unlink()
        self.settings.symlink_to(self.binary)
        with self.assertRaisesRegex(ValueError, "regular file"):
            self.tx.commit(self.changes, self.fail)
        self.assertTrue(self.settings.is_symlink())
        self.assertEqual(self.binary.read_bytes(), b"old")


if __name__ == "__main__":
    unittest.main()
