#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""Run the updater against tiny disposable histories without network access."""
import os
from pathlib import Path
import tempfile
import unittest

import upstream as u


def save(**files):
    for name, content in files.items():
        f = Path(name)
        f.parent.mkdir(parents=True, exist_ok=True)
        if content is None:
            f.unlink()
        else:
            f.write_text(content + "\n")
    u.git("add", "-A")
    u.git("-c", "commit.gpgSign=false", "commit", "-qm", "fixture")
    return u.git("rev-parse", "HEAD")


class TestTracking(unittest.TestCase):
    def test_policy(self):
        self.assertEqual(u.classification("v0.35.1", "v0.35.2"), "patch")
        self.assertEqual(u.classification("v0.35.10", "v0.35.2"), "skip")
        self.assertEqual(u.classification("v0.35.1", "v0.35.1"), "skip")
        self.assertEqual(u.classification("v0.35.1", "v0.36.0"), "review")
        self.assertEqual(u.classification("v0.35.1", "v1.0.0"), "review")
        for invalid in ("v0.35.2-rc.0", "0.35.2", "v01.0.0", "v0.35.2\nBAD=1", "../main"):
            with self.assertRaises(ValueError):
                u.classification("v0.35.1", invalid)

    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.addCleanup(os.chdir, os.getcwd())
        os.chdir(directory.name)
        u.git("init", "-q", "-b", "main")
        u.git("config", "user.name", "CI")
        u.git("config", "user.email", "ci@example.invalid")
        self.old = save(**{"VERSION": "0.35.1", "a": "upstream", ".github/workflows/u.yml": "initial"})
        self.head = save(**{"a": "custom", "ng/UPSTREAM": f"v0.35.1 {self.old}", "ng/VERSION": "0.1.9",
                            ".github/workflows/u.yml": None, "ng/upstream-workflows/u.yml": "initial",
                            ".github/workflows/ci.yml": "trusted"})
        u.git("checkout", "-q", "--detach", self.old)

    def test_clean_rebase(self):
        new = save(**{"b": "new", "VERSION": "0.35.2", ".github/workflows/u.yml": "changed",
                      ".github/workflows/ci.yml": "untrusted"})
        u.git("checkout", "-q", "main")
        tree, bad = u.replay(self.old, self.head, new, "v0.35.2", "0.1.9")
        self.assertEqual(bad, [])
        candidate = u.commit(tree, self.head, new, "test")
        for name, expected in {"a": "custom", "b": "new", "ng/VERSION": "0.1.10",
                               "ng/UPSTREAM": f"v0.35.2 {new}", ".github/workflows/ci.yml": "trusted",
                               "ng/upstream-workflows/u.yml": "changed",
                               "ng/upstream-workflows/ci.yml": "untrusted"}.items():
            self.assertEqual(u.git("show", f"{candidate}:{name}"), expected)
        self.assertEqual(u.git("ls-tree", "--name-only", candidate + ":.github/workflows"), "ci.yml")
        self.assertEqual(u.git("show", "-s", "--format=%P", candidate), f"{self.head} {new}")
        self.assertEqual(u.git("status", "--porcelain"), "")
        self.assertEqual(u.git("rev-parse", "HEAD"), self.head)

    def test_conflict_never_writes_branch(self):
        new = save(a="different")
        u.git("checkout", "-q", "main")
        self.assertEqual(u.replay(self.old, self.head, new, "v0.35.2", "0.1.9"), (None, ["a"]))
        self.assertEqual(u.git("status", "--porcelain"), "")
        self.assertEqual(u.git("rev-parse", "HEAD"), self.head)


if __name__ == "__main__":
    unittest.main()
