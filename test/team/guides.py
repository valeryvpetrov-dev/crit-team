"""Offline behavior checks for guide extensions and trusted providers."""
from pathlib import Path
import runpy
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2] / "plugins"
RUNNER = runpy.run_path(str(ROOT / "runner.py"))


def transform(name, data):
    return runpy.run_path(str(ROOT / name / "plugin.py"))["OPERATIONS"]["guide.transform"](data, None)


def detail(path, start, added=0, removed=0):
    return {"ref": {"file_path": path, "old_start": start}, "added": added, "removed": removed}


class Guides(unittest.TestCase):
    def test_grouping(self):
        items = [detail("README.md", 2), detail("src/hours.py", 0, 5), detail("src/hours.py", 15, 0, 3),
                 detail("src/test_hours.py", 4), detail("build.gradle.kts", 9), detail("src/note.py", 1, 1, 1)]
        items[-1]["comparison"] = {"before": "14", "after": "16"}
        data = {"story": {}, "context": {"title": "Sunday"}, "details": items}
        guide = transform("guided-review", data)
        self.assertIn("+6 / −4", guide["prologue"]["overview"])
        data["threads"] = [{"id": "early", "anchor": items[-1]["ref"]}]
        guide = transform("incremental-review", data)
        chapters = guide["chapters"]
        self.assertEqual(len(chapters), 5)
        for chapter, role in zip(chapters, ["Review feedback", "Code", "Build & configuration", "Tests", "Documentation"]):
            self.assertTrue(chapter["title"].startswith(role))
        self.assertEqual(chapters[0]["comparison"], items[-1]["comparison"])
        self.assertNotIn("comparison", chapters[1])
        self.assertCountEqual([ref for chapter in chapters for ref in chapter["hunk_refs"]],
                              [item["ref"] for item in items])

    def test_titles_and_markdown(self):
        long = "資料" * 64
        guide = transform("guided-review", {"story": {}, "context": {"title": long},
                                            "details": [detail(long + "/a`[link](file).go", 1)]})
        self.assertLessEqual(len(guide["prologue"]["title"]), 48)
        self.assertLessEqual(len(guide["chapters"][0]["title"]), 48)
        self.assertEqual(guide["chapters"][0]["summary"].count("`"), 2)

    def test_provider_bounded_and_correlated(self):
        with tempfile.TemporaryDirectory() as work:
            program = Path(work) / "provider with spaces"
            for reason, source, timeout in [
                ("invalid_provider_response", "print('{\"version\":1,\"id\":\"stale\",\"data\":{}}')", 5),
                ("provider_too_large", "print('x' * (9 << 20))", 5),
                ("provider_timeout", "import time; time.sleep(20)", 0.3),
                ("provider_timeout", "import subprocess; subprocess.Popen(['sleep', '20'])", 0.3),
            ]:
                program.write_text("#!/usr/bin/env python3\n" + source + "\n")
                program.chmod(0o700)
                with self.assertRaisesRegex(RUNNER["PluginError"], reason):
                    RUNNER["call_provider"](str(program), "review.suggest", {}, timeout=timeout)

    def test_no_guessing_on_shared_hunks(self):
        item = detail("src/main.py", 3, 1, 1)
        data = {"story": {}, "context": {"title": "Calendar"}, "details": [item]}
        transform("guided-review", data)
        data["threads"] = [{"id": "one", "anchor": item["ref"]}, {"id": "two", "anchor": item["ref"]},
                           {"id": "closed", "resolved": True}, {"id": "lost"}]
        chapters = transform("incremental-review", data)["chapters"]
        self.assertEqual([ch["thread_id"] for ch in chapters], ["one", "two", "lost"])
        self.assertEqual([len(ch["hunk_refs"]) for ch in chapters], [1, 0, 0])
        self.assertIn("Review feedback · 1", chapters[1]["summary"])
        self.assertIn("No changed block", chapters[2]["summary"])


if __name__ == "__main__":
    unittest.main()
