"""Check the permission spreadsheet before publishing it to the server and docs."""

import csv
import sys


def validate(source):
    rows = csv.reader(source, strict=True)
    next(rows, None)  # The first row groups columns.
    header = next(rows, [])
    for column in ("Category", "Function", "Feature", "Key ID"):
        if header.count(column) != 1:
            raise ValueError(f"Expected one {column!r} column in the second row")

    key_id = header.index("Key ID")
    has_keys = False
    for row in rows:
        if not any(cell.strip() for cell in row):
            continue
        if len(row) != len(header):
            raise ValueError(f"Unexpected column count on line {rows.line_num}")
        if row[key_id].strip():
            has_keys = True

    if not has_keys:
        raise ValueError("No permission keys found")


if __name__ == "__main__":
    try:
        with open(sys.argv[1], encoding="utf-8-sig", newline="") as source:
            validate(source)
    except (ValueError, csv.Error) as error:
        sys.exit(f"Invalid permission spreadsheet: {error}")
