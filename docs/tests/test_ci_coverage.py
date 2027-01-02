"""Check that a workflow runs every test in docs/tests."""

import re
import shlex
import unittest
from pathlib import Path

TESTS = Path(__file__).resolve().parent
WORKFLOWS = TESTS.parents[1] / ".github/workflows"
# Test file names the check looks for, in docs/tests and its subfolders.
PATTERNS = ("*.test.js", "*.spec.js", "test_*.py", "*_test.py")


def docs_tests():
    """Return every docs test, as a path relative to docs/tests."""
    return {path.relative_to(TESTS).as_posix() for pattern in PATTERNS for path in TESTS.rglob(pattern)}


def tests_run_by(workflow):
    """Return the docs tests a workflow runs, as paths relative to docs/tests.

    Naming a test in a comment, a path filter or an echo does not run it, so
    only the arguments of node --test and python3 commands count.
    """
    text = re.sub(r"^\s*#.*$", "", workflow, flags=re.MULTILINE).replace("\\\n", " ")
    run = set()
    for line in text.splitlines():
        line = re.sub(r"^\s*(?:-\s*)?run:\s*", "", line)
        try:
            lexer = shlex.shlex(line, posix=True, punctuation_chars=True)
            lexer.whitespace_split = True
            tokens = list(lexer)
        except ValueError:
            continue
        command = []
        for token in tokens + [";"]:
            if token and set(token) <= set("&|;"):
                if command[:1] == ["python3"] or (command[:1] == ["node"] and "--test" in command):
                    run |= {m.group(1) for arg in command[1:] if (m := re.match(r"docs/tests/([\w./-]+)$", arg))}
                command = []
            else:
                command.append(token)
    return run


class CICoverageTest(unittest.TestCase):
    def test_every_docs_test_runs_in_a_workflow(self):
        tests = docs_tests()
        run = set()
        for path in WORKFLOWS.glob("*.y*ml"):
            run |= tests_run_by(path.read_text(encoding="utf-8"))
        self.assertTrue(tests, "no docs tests found")
        self.assertEqual(
            [],
            sorted(tests - run),
            "no workflow runs these docs tests; add each one to a step, "
            "such as in .github/workflows/docs-regression-tests.yml",
        )

    def test_commands_count_as_running_a_test(self):
        workflow = """
        run: node --test docs/tests/a.test.js docs/tests/b.test.js
        run: python3 -m unittest docs/tests/test_c.py -v
        run: |
          node --test \\
            docs/tests/d.test.js
        """
        self.assertEqual({"a.test.js", "b.test.js", "test_c.py", "d.test.js"}, tests_run_by(workflow))

    def test_comments_and_path_filters_do_not_count(self):
        workflow = """
        paths:
          - "docs/tests/a.test.js"
        # run: node --test docs/tests/b.test.js
        """
        self.assertEqual(set(), tests_run_by(workflow))

    def test_trailing_comments_and_echo_do_not_count(self):
        workflow = """
        run: node --test docs/tests/a.test.js # docs/tests/b.test.js
        run: echo "node --test docs/tests/c.test.js"
        run: echo ok && printf 'python3 docs/tests/test_d.py'
        """
        self.assertEqual({"a.test.js"}, tests_run_by(workflow))

    def test_commands_after_a_separator_count(self):
        workflow = """
        run: cd "$GITHUB_WORKSPACE" && node --test docs/tests/a.test.js; python3 docs/tests/test_b.py
        """
        self.assertEqual({"a.test.js", "test_b.py"}, tests_run_by(workflow))

    def test_nested_tests_keep_their_folder(self):
        workflow = """
        run: node --test docs/tests/nested/a.test.js
        """
        self.assertEqual({"nested/a.test.js"}, tests_run_by(workflow))


if __name__ == "__main__":
    unittest.main()
