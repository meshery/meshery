"""Check that a workflow runs every test in docs/tests."""

import re
import unittest
from pathlib import Path

TESTS = Path(__file__).resolve().parent
WORKFLOWS = TESTS.parents[1] / ".github/workflows"


def tests_run_by(workflow):
    """Return the docs tests a workflow runs.

    Naming a test in a comment or a path filter does not run it, so only
    node --test and python3 commands count.
    """
    text = re.sub(r"^\s*#.*$", "", workflow, flags=re.MULTILINE).replace("\\\n", " ")
    commands = re.findall(r"\b(?:node --test|python3)\b.*", text)
    return set(re.findall(r"docs/tests/([\w.-]+)", " ".join(commands)))


class CICoverageTest(unittest.TestCase):
    def test_every_docs_test_runs_in_a_workflow(self):
        tests = {path.name for pattern in ("*.test.js", "test_*.py") for path in TESTS.glob(pattern)}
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


if __name__ == "__main__":
    unittest.main()
