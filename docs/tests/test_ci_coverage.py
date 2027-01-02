"""Check that a workflow runs every test in docs/tests."""

import re
import shlex
import textwrap
import unittest
from pathlib import Path

import yaml

TESTS = Path(__file__).resolve().parent
WORKFLOWS = TESTS.parents[1] / ".github/workflows"
# Test file names the check looks for, in docs/tests and its subfolders.
PATTERNS = ("*.test.js", "*.spec.js", "test_*.py", "*_test.py")
DOCS_TEST = re.compile(r"docs/tests/([\w./-]+)$")


def docs_tests():
    """Return every docs test, as a path relative to docs/tests."""
    return {path.relative_to(TESTS).as_posix() for pattern in PATTERNS for path in TESTS.rglob(pattern)}


def run_steps(workflow):
    """Yield the run value of every step, as YAML decodes it."""
    data = yaml.safe_load(workflow) or {}
    for job in (data.get("jobs") or {}).values():
        for step in (job or {}).get("steps") or []:
            if isinstance(step, dict) and isinstance(step.get("run"), str):
                yield step["run"]


def commands(script):
    """Yield each shell command in a run value as a list of words."""
    for line in script.replace("\\\n", " ").splitlines():
        try:
            lexer = shlex.shlex(line, posix=True, punctuation_chars=True)
            lexer.whitespace_split = True
            tokens = list(lexer)
        except ValueError:
            continue
        command = []
        for token in tokens + [";"]:
            if token and set(token) <= set("&|;"):
                if command:
                    yield command
                command = []
            else:
                command.append(token)


def docs_test_paths(args):
    return {m.group(1) for arg in args if (m := DOCS_TEST.match(arg))}


def tests_executed(command):
    """Return the docs tests a command executes.

    python3 runs only its script, or the targets of -m unittest. -c and other
    modules such as py_compile do not run the test. node runs files with
    --test, and not when it only checks or evaluates code.
    """
    name, args = command[0], command[1:]
    if name in ("python3", "python"):
        for i, arg in enumerate(args):
            if arg.startswith("-m"):
                module = arg[2:] or (args[i + 1] if i + 1 < len(args) else "")
                start = i + 1 if arg[2:] else i + 2
                return docs_test_paths(args[start:]) if module == "unittest" else set()
            if arg.startswith("-c"):
                return set()
            if not arg.startswith("-"):
                return docs_test_paths([arg])
        return set()
    if name == "node" and "--test" in args:
        if any(arg in ("--check", "-c", "--eval", "-e", "--print", "-p") for arg in args):
            return set()
        return docs_test_paths(args)
    return set()


def tests_run_by(workflow):
    """Return the docs tests a workflow runs, as paths relative to docs/tests.

    Only step run values count: naming a test in a comment, a path filter, an
    env value or an echo does not run it.
    """
    run = set()
    for script in run_steps(workflow):
        for command in commands(script):
            run |= tests_executed(command)
    return run


def workflow_with_steps(steps):
    """Wrap YAML step lines in a minimal workflow."""
    return "jobs:\n  test:\n    steps:\n" + textwrap.indent(textwrap.dedent(steps), "      ")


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
        workflow = workflow_with_steps("""
        - run: node --test docs/tests/a.test.js docs/tests/b.test.js
        - run: python3 -m unittest docs/tests/test_c.py -v
        - run: |
            node --test \\
              docs/tests/d.test.js
        """)
        self.assertEqual({"a.test.js", "b.test.js", "test_c.py", "d.test.js"}, tests_run_by(workflow))

    def test_comments_and_path_filters_do_not_count(self):
        workflow = """
on:
  pull_request:
    paths:
      - "docs/tests/a.test.js"
jobs:
  test:
    steps:
      # - run: node --test docs/tests/b.test.js
      - run: |
          # node --test docs/tests/c.test.js
          echo ok
"""
        self.assertEqual(set(), tests_run_by(workflow))

    def test_trailing_comments_and_echo_do_not_count(self):
        workflow = workflow_with_steps("""
        - run: node --test docs/tests/a.test.js # docs/tests/b.test.js
        - run: echo "node --test docs/tests/c.test.js"
        - run: echo ok && printf 'python3 docs/tests/test_d.py'
        """)
        self.assertEqual({"a.test.js"}, tests_run_by(workflow))

    def test_commands_after_a_separator_count(self):
        workflow = workflow_with_steps("""
        - run: cd "$GITHUB_WORKSPACE" && node --test docs/tests/a.test.js; python3 docs/tests/test_b.py
        """)
        self.assertEqual({"a.test.js", "test_b.py"}, tests_run_by(workflow))

    def test_nested_tests_keep_their_folder(self):
        workflow = workflow_with_steps("""
        - run: node --test docs/tests/nested/a.test.js
        """)
        self.assertEqual({"nested/a.test.js"}, tests_run_by(workflow))

    def test_quoted_run_values_count(self):
        workflow = workflow_with_steps("""
        - run: "python3 docs/tests/test_a.py"
        - run: 'node --test docs/tests/b.test.js'
        """)
        self.assertEqual({"test_a.py", "b.test.js"}, tests_run_by(workflow))

    def test_env_values_do_not_count(self):
        workflow = """
env:
  SUITE: python3 docs/tests/test_a.py
jobs:
  test:
    env:
      SUITE: node --test docs/tests/b.test.js
    steps:
      - env:
          SUITE: |
            python3 docs/tests/test_c.py
        run: echo "$SUITE"
"""
        self.assertEqual(set(), tests_run_by(workflow))

    def test_only_commands_that_execute_the_test_count(self):
        workflow = workflow_with_steps("""
        - run: python3 -m py_compile docs/tests/test_a.py
        - run: python3 -c "print(1)" docs/tests/test_b.py
        - run: python3 tools/check.py docs/tests/test_c.py
        - run: node --test --check docs/tests/d.test.js
        - run: python3 -u docs/tests/test_e.py docs/tests/test_f.py
        - run: python3 -munittest docs/tests/test_g.py
        """)
        self.assertEqual({"test_e.py", "test_g.py"}, tests_run_by(workflow))


if __name__ == "__main__":
    unittest.main()
