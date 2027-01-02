#!/usr/bin/env python3
"""Exercise make verify-dco with a fork whose origin/master is behind upstream."""

import os
import subprocess
import tempfile
import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parents[2]


class VerifyDcoTest(unittest.TestCase):
    def test_stale_fork_base(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        # Keep the fixture independent of the caller's Git repo, signing config
        # and any VERIFY_BASE override inherited from a parent make.
        env = {"PATH": os.environ["PATH"], "HOME": tmp.name, "GIT_CONFIG_NOSYSTEM": "1"}

        def git(*args):
            subprocess.run(["git", *args], cwd=tmp.name, env=env, check=True)

        def verify(*args):
            # Use the real target and its includes, but run git in the fixture.
            return subprocess.run(
                ["make", "-I", ROOT, "-f", ROOT / "Makefile", "verify-dco", *args],
                cwd=tmp.name, env=env, text=True, stdout=subprocess.PIPE,
                stderr=subprocess.STDOUT,
            )

        git("init", "-q")
        git("config", "user.name", "Test Contributor")
        git("config", "user.email", "contributor@example.invalid")
        git("commit", "-q", "--allow-empty", "-s", "-m", "Common history")
        git("update-ref", "refs/remotes/origin/master", "HEAD")
        git("commit", "-q", "--allow-empty", "-m", "Upstream only")
        git("update-ref", "refs/remotes/upstream/master", "HEAD")
        git("commit", "-q", "--allow-empty", "-s", "-m", "Signed PR change")

        default = verify()
        self.assertNotEqual(default.returncode, 0, default.stdout)
        self.assertIn("Upstream only", default.stdout)
        self.assertNotIn("Signed PR change", default.stdout)

        override = verify("VERIFY_BASE=upstream/master")
        self.assertEqual(override.returncode, 0, override.stdout)

        git("commit", "-q", "--allow-empty", "-m", "Unsigned PR change")
        unsigned = verify("VERIFY_BASE=upstream/master")
        self.assertNotEqual(unsigned.returncode, 0, unsigned.stdout)
        self.assertIn("Unsigned PR change", unsigned.stdout)
        self.assertNotIn("Upstream only", unsigned.stdout)
        self.assertNotIn("Signed PR change", unsigned.stdout)


if __name__ == "__main__":
    unittest.main()
