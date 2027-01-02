"""Tests for the Import Keys workflow."""

import csv
import io
import unittest

from validate_permission_keys import validate


HEADER = ",,,Keys\nCategory,Function,Feature,Key ID\n"


class PermissionKeysTest(unittest.TestCase):
    def test_quoted_description_and_spacers(self):
        validate(io.StringIO(HEADER + '\n,,,\n,Share,"Share, then\nopen",abc\n'))

    def test_rejects_invalid_downloads(self):
        for data in (
            "",
            "<html>Sign in</html>",
            HEADER,
            HEADER + "Catalog,Share,Description,  \n",
            HEADER.replace("Feature", "Key ID") + "Catalog,Share,Description,abc\n",
            HEADER + "Catalog,Share,Description,abc\nCatalog,Edit",
            HEADER + 'Catalog,Share,"unfinished',
        ):
            with self.subTest(data=data), self.assertRaises((ValueError, csv.Error)):
                validate(io.StringIO(data))


if __name__ == "__main__":
    unittest.main()
