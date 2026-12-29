"""Report mesheryctl commands and flags that a pull request leaves out of cmds.yml.

docs/data/mesheryctlcommands/cmds.yml is written by hand, while the pages under
docs/content/en/reference/mesheryctl/ are generated from the cobra command tree
by `make docs`. This script compares the generated pages with cmds.yml on the
base and on the head of a pull request and reports only the drift that the pull
request adds, so drift already on master does not warn on every pull request.

The check is advisory: it prints warnings and a job summary and always exits 0.
A `docs-drift-ok` label, or a line starting with `docs-drift-ok` in the pull
request body, silences it.

Usage:
  mesheryctl_docs_drift.py BASE_PAGES BASE_CMDS_JSON HEAD_PAGES HEAD_CMDS_JSON

BASE_PAGES and HEAD_PAGES are generated reference directories. The cmds files
are cmds.yml converted to JSON (`yq -o=json`), so this script needs only the
standard library.
"""

import json
import os
import re
import sys

CMDS_FILE = "docs/data/mesheryctlcommands/cmds.yml"
SILENCE = "docs-drift-ok"

HEADING = re.compile(r"^# (mesheryctl\b.*)$", re.M)
# Only the command's own flags. "Options inherited from parent commands" is a
# separate section and is documented on the parent.
OPTIONS = re.compile(r"^## Options\n(.*?)</pre>", re.M | re.S)
FLAG_LINE = re.compile(r"^\s+(?:-\w, )?(--[\w.-]+)")

MISSING_COMMAND = "missing command"
MISSING_FLAG = "missing flag"
STALE_COMMAND = "stale command"
STALE_FLAG = "stale flag"


def parse_page(text):
    """Return (command, flags) for one generated page, or None if it is not one."""
    heading = HEADING.search(text)
    if not heading:
        return None
    command = " ".join(heading.group(1).split()[1:])
    flags = set()
    options = OPTIONS.search(text)
    if options:
        for line in options.group(1).splitlines():
            match = FLAG_LINE.match(line)
            if match:
                flags.add(match.group(1))
    flags.discard("--help")
    return command, flags


def read_pages(root):
    pages = {}
    for directory, _, files in os.walk(root):
        for name in sorted(files):
            if not name.endswith(".md"):
                continue
            with open(os.path.join(directory, name), encoding="utf-8") as source:
                parsed = parse_page(source.read())
            if parsed:
                pages[parsed[0]] = parsed[1]
    return pages


def long_flags(entries):
    flags = set()
    for key, entry in (entries or {}).items():
        name = entry.get("name") if isinstance(entry, dict) else None
        for part in str(name or "--" + key).split(","):
            part = part.strip()
            if part.startswith("--") and part != "--help":
                flags.add(part)
    return flags


def documented(cmds):
    """Map each command in cmds.yml to the long flags it documents."""
    commands = {}
    for key, section in (cmds or {}).items():
        if not isinstance(section, dict):
            continue
        # The root command's page is written by hand, not generated.
        base = "" if key == "global" else str(section.get("name", key))
        if base:
            commands.setdefault(base, set()).update(long_flags(section.get("flags")))
        for sub_key, sub in (section.get("subcommands") or {}).items():
            if not isinstance(sub, dict):
                continue
            command = f"{base} {sub.get('name', sub_key)}".strip()
            commands.setdefault(command, set()).update(long_flags(sub.get("flags")))
    return commands


def drift(pages, docs):
    """Return every difference between the generated pages and cmds.yml."""
    items = set()
    for command in pages.keys() - docs.keys():
        items.add((MISSING_COMMAND, command, ""))
    for command in docs.keys() - pages.keys():
        items.add((STALE_COMMAND, command, ""))
    for command in pages.keys() & docs.keys():
        items.update((MISSING_FLAG, command, flag) for flag in pages[command] - docs[command])
        items.update((STALE_FLAG, command, flag) for flag in docs[command] - pages[command])
    return items


def describe(item):
    kind, command, flag = item
    if kind == MISSING_COMMAND:
        return f"`mesheryctl {command}` is not in {CMDS_FILE}."
    if kind == MISSING_FLAG:
        return f"`mesheryctl {command} {flag}` is not in {CMDS_FILE}."
    if kind == STALE_COMMAND:
        return f"{CMDS_FILE} documents `mesheryctl {command}`, which mesheryctl no longer offers."
    return f"{CMDS_FILE} documents `mesheryctl {command} {flag}`, which mesheryctl no longer offers."


def is_silenced(label_ok, body):
    if str(label_ok).lower() == "true":
        return True
    return any(line.strip().lower().startswith(SILENCE) for line in (body or "").splitlines())


def escape_data(text):
    return text.replace("%", "%25").replace("\r", "%0D").replace("\n", "%0A")


def annotate(item):
    return f"::warning file={CMDS_FILE},title=mesheryctl docs drift::{escape_data(describe(item))}"


def summarize(new, fixed, baseline):
    lines = ["## mesheryctl docs drift (advisory)", ""]
    if new:
        lines += [
            f"This pull request leaves {len(new)} item(s) out of sync with `{CMDS_FILE}`:",
            "",
            "| Kind | Command | Flag |",
            "| --- | --- | --- |",
        ]
        lines += [f"| {kind} | `mesheryctl {command}` | {f'`{flag}`' if flag else ''} |" for kind, command, flag in new]
        lines += [
            "",
            f"Update `{CMDS_FILE}`, or add the `{SILENCE}` label or a line starting with "
            f"`{SILENCE}` to the pull request description if this is intended.",
        ]
    else:
        lines.append(f"This pull request adds no drift between mesheryctl and `{CMDS_FILE}`.")
    if fixed:
        lines += ["", f"It also fixes {len(fixed)} item(s) of drift already on the base branch."]
    lines += ["", f"{baseline} item(s) of drift already on the base branch are not reported here."]
    return "\n".join(lines) + "\n"


def load_side(pages_dir, cmds_path):
    pages = read_pages(pages_dir)
    if not pages:
        raise ValueError(f"no generated reference pages found in {pages_dir}")
    with open(cmds_path, encoding="utf-8") as source:
        return drift(pages, documented(json.load(source)))


def main(argv, env):
    if len(argv) != 5:
        print(__doc__, file=sys.stderr)
        return 2
    if is_silenced(env.get("DOCS_DRIFT_OK_LABEL"), env.get("PR_BODY")):
        print(f"::notice title=mesheryctl docs drift::Silenced by {SILENCE}.")
        return 0
    try:
        base = load_side(argv[1], argv[2])
        head = load_side(argv[3], argv[4])
    except (OSError, ValueError) as error:
        print(f"::warning title=mesheryctl docs drift::Check skipped: {escape_data(str(error))}")
        return 0
    new = sorted(head - base)
    fixed = sorted(base - head)
    for item in new:
        print(annotate(item))
    summary = summarize(new, fixed, len(base & head))
    print(summary)
    if env.get("GITHUB_STEP_SUMMARY"):
        with open(env["GITHUB_STEP_SUMMARY"], "a", encoding="utf-8") as out:
            out.write(summary)
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv, os.environ))
