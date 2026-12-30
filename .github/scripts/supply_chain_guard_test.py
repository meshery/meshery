#!/usr/bin/env python3
"""Behavior tests for the supply-chain guard, run against throwaway git repos."""

from __future__ import annotations

import json
import os
import re
import subprocess
import tempfile
import unittest
from pathlib import Path

import supply_chain_guard as guard

TTF = b"\x00\x01\x00\x00" + b"\x00" * 60
WOFF2 = b"wOF2" + b"\x00" * 60


class RepoCase(unittest.TestCase):
    def setUp(self):
        self._tmp = tempfile.TemporaryDirectory()
        self.repo = Path(self._tmp.name)
        self._cwd = os.getcwd()
        os.chdir(self.repo)
        self.run_git("init", "-q", "-b", "master")
        self.run_git("config", "user.email", "test@example.com")
        self.run_git("config", "user.name", "test")
        self.write("README.md", b"hello\n")
        self.write("ui/package.json", json.dumps({
            "name": "ui", "scripts": {"build": "next build", "postinstall": "patch-package"},
        }).encode())
        self.base = self.commit("base")

    def tearDown(self):
        os.chdir(self._cwd)
        self._tmp.cleanup()

    def run_git(self, *args):
        subprocess.run(["git", *args], check=True, stdout=subprocess.DEVNULL)

    def write(self, path, data: bytes):
        target = self.repo / path
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(data)

    def commit(self, msg):
        self.run_git("add", "-A", "-f")
        self.run_git("commit", "-q", "-m", msg)
        return subprocess.run(
            ["git", "rev-parse", "HEAD"], check=True, stdout=subprocess.PIPE
        ).stdout.decode().strip()

    def findings_after(self, files: dict[str, bytes]):
        for path, data in files.items():
            self.write(path, data)
        head = self.commit("change")
        return guard.scan(self.base, head)

    def assertFlags(self, files, path):
        found = self.findings_after(files)
        self.assertTrue(any(f.path == path for f in found), f"expected a finding on {path}, got {found}")

    def assertClean(self, files):
        self.assertEqual(self.findings_after(files), [])


class PathTests(RepoCase):
    def test_vscode_files_anywhere(self):
        self.assertFlags({".vscode/tasks.json": b"{}"}, ".vscode/tasks.json")

    def test_vscode_symlink(self):
        self.write("editor-config/tasks.json", b"{}")
        os.symlink("editor-config", self.repo / ".vscode")
        self.assertFlags({}, ".vscode")

    def test_vscode_plain_file(self):
        self.assertFlags({"ui/.VSCode": b"x"}, "ui/.VSCode")

    def test_nested_vscode_and_extensionless_loader(self):
        self.assertFlags({"ui/.vscode/inq": b"x"}, "ui/.vscode/inq")

    def test_root_init_only(self):
        self.assertFlags({"init": b"x"}, "init")

    def test_nested_init_is_allowed(self):
        self.assertClean({"server/init": b"package init\n"})

    def test_conftest_and_session(self):
        self.assertFlags({"tests/conftest.py": b"x"}, "tests/conftest.py")
        self.assertFlags({"utils/session.py": b"x"}, "utils/session.py")

    def test_ordinary_change_is_clean(self):
        self.assertClean({"server/main.go": b"package main\n\tfunc main() {}\n"})


class FontTests(RepoCase):
    def test_real_fonts_pass(self):
        self.assertClean({
            "ui/public/fonts/a.ttf": TTF,
            "ui/public/fonts/a.woff2": WOFF2,
            "ui/public/fonts/a.css": b"@font-face {}\n",
            "ui/public/fonts/LICENSE": b"OFL\n",
        })

    def test_fake_ttf(self):
        self.assertFlags({"public/fonts/fa-solid-500.ttf": b"var a=1;"}, "public/fonts/fa-solid-500.ttf")

    def test_companion_name_cannot_hide_script(self):
        found = self.findings_after({"public/fonts/readme.js": b"x", "public/fonts/LICENSE.exe": b"x"})
        self.assertEqual(sorted(f.path for f in found), ["public/fonts/LICENSE.exe", "public/fonts/readme.js"])

    def test_text_companions_pass(self):
        self.assertClean({"public/fonts/README.md": b"fonts\n", "public/fonts/OFL.txt": b"ofl\n"})

    def test_lkf_and_script_in_font_dir(self):
        self.assertFlags({"public/fonts/fa-solid.lkf": b"\x12\x34"}, "public/fonts/fa-solid.lkf")
        self.assertFlags({"public/fonts/load.js": b"x"}, "public/fonts/load.js")


class PackageJsonTests(RepoCase):
    def pkg(self, scripts):
        return json.dumps({"name": "ui", "scripts": scripts}).encode()

    def test_unchanged_hooks_pass(self):
        self.assertClean({"ui/package.json": self.pkg(
            {"build": "next build --debug", "postinstall": "patch-package"})})

    def test_changed_hook(self):
        self.assertFlags({"ui/package.json": self.pkg(
            {"build": "next build", "postinstall": "node api.js"})}, "ui/package.json")

    def test_new_package_with_hook(self):
        self.assertFlags({"tools/package.json": self.pkg({"preinstall": "node x"})}, "tools/package.json")

    def test_invalid_json(self):
        self.assertFlags({"ui/package.json": b"{not json"}, "ui/package.json")


class WhitespaceTests(RepoCase):
    def test_hidden_code_after_tabs(self):
        found = self.findings_after({"jest.config.js": b"module.exports = {};\n" + b"\t" * 262 + b"eval(x)\n"})
        self.assertEqual([(f.path, f.line) for f in found], [("jest.config.js", 2)])

    def test_normal_indentation_passes(self):
        self.assertClean({"ui/a.js": b"function a() {\n" + b"  " * 10 + b"return 1;\n}\n"})

    def test_content_line_that_looks_like_a_header(self):
        found = self.findings_after({"a.js": b"x\n++ /dev/null\n" + b" " * 70 + b"eval(x)\n"})
        self.assertEqual([(f.path, f.line) for f in found], [("a.js", 3)])

    def test_gitattributes_cannot_hide_lines(self):
        found = self.findings_after({
            ".gitattributes": b"payload.js -diff\n",
            "payload.js": b"\x00\n" + b" " * 70 + b"eval(x)\n",
        })
        self.assertIn(("payload.js", 2), [(f.path, f.line) for f in found])

    def test_pathspec_magic_filename(self):
        found = self.findings_after({":(exclude)*": b"x\n", "payload.js": b" " * 70 + b"eval(x)\n"})
        self.assertIn("payload.js", [f.path for f in found])

    def test_other_whitespace_after_the_run(self):
        found = self.findings_after({"a.js": b" " * 70 + b"\x0beval(x)\n" + b" " * 70 + b"\x0cnext()\n"})
        self.assertEqual([(f.path, f.line) for f in found], [("a.js", 1), ("a.js", 2)])

    def test_whitespace_only_line_passes(self):
        self.assertClean({"a.js": b"x\n" + b" " * 80 + b"\n"})

    def test_markdown_is_skipped(self):
        self.assertClean({"notes.markdown": b"x\n" + b" " * 80 + b"code\n"})

    def test_yaml_is_skipped(self):
        self.assertClean({"docs/data/openapi.yml": b"a:\n" + b" " * 80 + b"b: 1\n"})


class CaseTests(RepoCase):
    def test_uppercase_variants(self):
        found = self.findings_after({
            ".VSCODE/tasks.json": b"{}",
            "Conftest.py": b"x",
            "INIT": b"x",
            "Utils/Session.py": b"x",
        })
        self.assertEqual(sorted(f.path for f in found),
                         sorted([".VSCODE/tasks.json", "Conftest.py", "INIT", "Utils/Session.py"]))

    def test_uppercase_package_json_hook(self):
        self.assertFlags({"tools/Package.json": json.dumps({"scripts": {"postinstall": "node x"}}).encode()},
                         "tools/Package.json")


class GuardFileTests(RepoCase):
    def setUp(self):
        super().setUp()
        os.environ.pop(guard.BOOTSTRAP_ENV, None)
        for g in guard.GUARD_FILES:
            self.write(g, b"original\n")
        self.base = self.commit("guard installed")

    def tearDown(self):
        os.environ.pop(guard.BOOTSTRAP_ENV, None)
        super().tearDown()

    def test_modifying_guard_is_a_finding(self):
        self.assertFlags({".github/scripts/supply_chain_guard.py": b"weakened\n"},
                         ".github/scripts/supply_chain_guard.py")

    def test_deleting_guard_is_a_finding(self):
        (self.repo / ".github/workflows/supply-chain-guard.yml").unlink()
        head = self.commit("delete")
        found = guard.scan(self.base, head)
        self.assertIn(".github/workflows/supply-chain-guard.yml", [f.path for f in found])

    def test_bootstrap_allows_adding_guard(self):
        os.environ[guard.BOOTSTRAP_ENV] = "1"
        self.assertClean({".github/scripts/supply_chain_guard_test.py": b"changed\n"})


class EscapingTests(unittest.TestCase):
    def test_annotation_cannot_inject_commands(self):
        line = guard.annotate(guard.Finding("a\n::warning::x,y:z%.js", "msg"))
        self.assertNotIn("\n", line)
        self.assertIn("file=a%0A%3A%3Awarning%3A%3Ax%2Cy%3Az%25.js", line)

    def test_summary_path_is_escaped(self):
        self.assertEqual(guard.safe_path("a\n`b"), "a\\x0a\\x60b")

    def test_summary_message_is_inert(self):
        rendered = guard.md_text("now '[click](https://x.test) <img src=x> **b**\u202e'")
        # Every Markdown-significant character is backslash-escaped.
        self.assertIsNone(re.search(r"(?<!\\)[\[\]()<>*]", rendered), rendered)
        self.assertIn("\\[click\\]", rendered)
        self.assertIn("\\u202e", rendered)


class AmbiguousNameTests(RepoCase):
    def test_root_file_named_head(self):
        self.write("HEAD", b"x\n")
        self.write("payload.js", b" " * 70 + b"eval(x)\n")
        self.commit("change")
        found = guard.scan("HEAD^1", "HEAD")
        self.assertIn("payload.js", [f.path for f in found])


class MainTests(RepoCase):
    def test_exit_codes(self):
        head = self.commit_with({".vscode/tasks.json": b"{}"})
        self.assertEqual(guard.main(["guard", self.base, head]), 1)
        self.assertEqual(guard.main(["guard", self.base, self.base]), 0)
        self.assertEqual(guard.main(["guard"]), 2)

    def commit_with(self, files):
        for path, data in files.items():
            self.write(path, data)
        return self.commit("change")


if __name__ == "__main__":
    unittest.main()
