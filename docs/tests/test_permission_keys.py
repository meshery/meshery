"""Compare the generated Markdown reference with the synced permission keys."""

import csv
import re
import unittest
from pathlib import Path


class PermissionKeysTest(unittest.TestCase):
    def test_markdown_lists_each_key(self):
        docs = Path(__file__).resolve().parents[1]
        markdown = (docs / "public/reference/permissions/index.md").read_text()
        self.assertNotIn("<script", markdown)
        self.assertIn("| Category | Key Name | Description | Key ID |", markdown)

        def cell(value):
            # Match the Hugo table-cell partial's RE2 \s, which excludes vertical tabs and Unicode spaces.
            value = re.sub(r"[ \t\f\r\n]*\n[ \t\f\r\n]*", " ", value)
            return value.strip().replace("|", r"\|") or "-"

        with (docs / "static/excel/keys.csv").open(newline="") as source:
            next(source)  # The first row groups columns. The second names them.
            fields = ("Category", "Function", "Feature", "Key ID")
            expected = [
                "| " + " | ".join(cell(row[field]) for field in fields) + " |"
                for row in csv.DictReader(source) if row["Key ID"].strip()
            ]
        self.assertTrue(expected)
        rows = [line for line in markdown.split("\n") if line.startswith("| ")]
        self.assertCountEqual(rows[2:], expected)


if __name__ == "__main__":
    unittest.main()
