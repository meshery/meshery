#!/usr/bin/env python3
"""Fail a pull request that carries the file patterns of known repo-hijacking malware.

The PolinRider / EtherHiding worm (late 2026) infects a developer's machine
and then pushes a loader into every repository it can reach, using that
developer's own credentials. Its loaders land as:

- editor task files under `.vscode/` that run when the folder is opened,
- a root `init` file, `conftest.py`, or `utils/session.py`,
- fake font files (for example `public/fonts/fa-solid.lkf`),
- code pushed far to the right behind long runs of leading tabs or spaces,
- new or changed npm install hooks in `package.json`.

This script reads only git objects (`git diff`, `git show`). It never runs,
imports or installs anything from the pull request.

Usage: supply_chain_guard.py BASE_REV HEAD_REV
Exit status: 0 when clean, 1 when a finding was reported, 2 on usage error.
"""

from __future__ import annotations

import json
import os
import re
import subprocess
import sys
from dataclasses import dataclass
from pathlib import PurePosixPath

# Leading whitespace at or above this length on an added line is a finding.
LEADING_WHITESPACE_LIMIT = 60

# Generated or data files that are deeply indented by design. The malware
# hides executable code, so skipping these does not open a gap it uses.
LEADING_WHITESPACE_SKIP_SUFFIXES = (
    ".yml",
    ".yaml",
    ".json",
    ".svg",
    ".xml",
    ".html",
    ".md",
    ".markdown",
    ".csv",
    ".golden",
    # Binary assets. Fonts are checked by signature instead.
    ".png", ".jpg", ".jpeg", ".gif", ".ico", ".webp", ".pdf",
    ".ttf", ".otf", ".woff", ".woff2", ".eot",
    ".zip", ".gz", ".tgz", ".wasm",
)

# npm runs these scripts on `npm install` / `npm ci` in the package itself.
NPM_INSTALL_HOOKS = (
    "preinstall",
    "install",
    "postinstall",
    "prepublish",
    "preprepare",
    "prepare",
    "postprepare",
    "prepublishOnly",
    "prepack",
    "postpack",
    # Runs whenever an npm command changes node_modules.
    "dependencies",
)

# The guard's own files. Any change to them, deletion included, is a finding,
# so that weakening or removing the guard needs a maintainer to merge over a
# failed check. Compared case-insensitively.
GUARD_FILES = (
    ".github/scripts/supply_chain_guard.py",
    ".github/scripts/supply_chain_guard_test.py",
    ".github/workflows/supply-chain-guard.yml",
)
# Set by the workflow when the base branch has no guard yet (the pull request
# that first adds it). Only then are changes to GUARD_FILES not findings.
BOOTSTRAP_ENV = "SUPPLY_CHAIN_GUARD_BOOTSTRAP"

FONT_MAGIC = {
    ".ttf": (b"\x00\x01\x00\x00", b"true"),
    ".otf": (b"OTTO",),
    ".woff": (b"wOFF",),
    ".woff2": (b"wOF2",),
}
# Non-font files that legitimately sit next to fonts.
FONT_DIR_COMPANION_SUFFIXES = (".css", ".scss", ".svg")
# License and readme files, with no extension or a plain-text one only, so
# that e.g. readme.js cannot pass as a companion.
FONT_DIR_COMPANION_NAMES = ("license", "licence", "readme", "ofl")
FONT_DIR_COMPANION_NAME_SUFFIXES = ("", ".txt", ".md")
FONT_DIR_NAMES = ("fonts", "webfonts")

BLOCKED_BASENAMES = {  # lowercase
    "conftest.py": "pytest loads conftest.py automatically; the malware uses it as a loader",
    "temp_auto_push.bat": "file name of the malware's git worm",
}


@dataclass(frozen=True)
class Finding:
    path: str
    message: str
    line: int | None = None


def git(*args: str) -> bytes:
    # --literal-pathspecs: a file named like ":(exclude)*" must not be read
    # as pathspec magic and drop other files from the scan.
    return subprocess.run(
        ["git", "--literal-pathspecs", *args], check=True, stdout=subprocess.PIPE
    ).stdout


def changed_paths(base: str, head: str) -> list[str]:
    """Paths added, copied, modified or renamed (new name) between base and head."""
    out = git(
        "diff", "--name-only", "-z", "--diff-filter=ACMRT", "--find-renames",
        base, head, "--",
    )
    return [p for p in out.decode("utf-8", "surrogateescape").split("\0") if p]


def all_changed_paths(base: str, head: str) -> list[str]:
    """Every path touched between base and head, deletions and old rename names included."""
    out = git("diff", "--name-only", "-z", "--no-renames", base, head, "--")
    return [p for p in out.decode("utf-8", "surrogateescape").split("\0") if p]


def check_guard_files(base: str, head: str) -> list[Finding]:
    if os.environ.get(BOOTSTRAP_ENV) == "1":
        return []
    guarded = {g.lower() for g in GUARD_FILES}
    return [
        Finding(path, "changes or deletes one of the supply-chain guard's own files; "
                "a maintainer must review it and merge over this check")
        for path in all_changed_paths(base, head)
        if path.lower() in guarded
    ]


def blob(rev: str, path: str) -> bytes | None:
    proc = subprocess.run(
        ["git", "--literal-pathspecs", "show", f"{rev}:{path}"],
        stdout=subprocess.PIPE,
        stderr=subprocess.DEVNULL,
    )
    return proc.stdout if proc.returncode == 0 else None


def check_path(path: str) -> list[Finding]:
    """Findings that depend on the path alone."""
    # Lowercase: on case-insensitive filesystems (default macOS and Windows)
    # `.VSCODE/tasks.json` or `Conftest.py` land in the same place.
    p = PurePosixPath(path.lower())
    parts = p.parts
    findings = []
    # The entry itself counts too: a `.vscode` symlink to another directory
    # exposes that directory's tasks.json without any path under `.vscode/`.
    if ".vscode" in parts:
        findings.append(Finding(
            path,
            "adds or changes a .vscode entry; editor task files can run code "
            "when the folder is opened, and .vscode/ is gitignored here",
        ))
    if str(p) == "init":
        findings.append(Finding(path, "adds a root `init` file, a known malware loader name"))
    if p.name in BLOCKED_BASENAMES:
        findings.append(Finding(path, BLOCKED_BASENAMES[p.name]))
    if len(parts) >= 2 and parts[-2:] == ("utils", "session.py"):
        findings.append(Finding(path, "utils/session.py is a known malware loader path"))
    if p.suffix.lower() == ".lkf":
        findings.append(Finding(path, ".lkf is the malware's fake font extension"))
    return findings


def in_font_dir(path: str) -> bool:
    return any(part.lower() in FONT_DIR_NAMES for part in PurePosixPath(path).parts[:-1])


def check_font(path: str, content: bytes) -> list[Finding]:
    """A file that claims to be a font must start with that font's signature."""
    p = PurePosixPath(path)
    suffix = p.suffix.lower()
    if suffix in FONT_MAGIC:
        if not content.startswith(FONT_MAGIC[suffix]):
            return [Finding(path, f"is named {suffix} but is not a {suffix} font")]
        return []
    if suffix == ".eot":
        # Embedded OpenType carries the magic number 0x504C at offset 34.
        if content[34:36] != b"LP":
            return [Finding(path, "is named .eot but is not an Embedded OpenType font")]
        return []
    if in_font_dir(path):
        if suffix in FONT_DIR_COMPANION_SUFFIXES:
            return []
        if p.stem.lower() in FONT_DIR_COMPANION_NAMES and suffix in FONT_DIR_COMPANION_NAME_SUFFIXES:
            return []
        return [Finding(path, "is in a fonts directory but is neither a font nor a stylesheet")]
    return []


def install_hooks(text: bytes | None) -> dict[str, str]:
    if text is None:
        return {}
    data = json.loads(text)
    scripts = data.get("scripts") if isinstance(data, dict) else None
    if not isinstance(scripts, dict):
        return {}
    return {k: scripts[k] for k in NPM_INSTALL_HOOKS if k in scripts}


def check_package_json(path: str, base: str, head: str) -> list[Finding]:
    try:
        after = install_hooks(blob(head, path))
    except (json.JSONDecodeError, UnicodeDecodeError):
        return [Finding(path, "is not valid JSON, so its install hooks cannot be checked")]
    try:
        before = install_hooks(blob(base, path))
    except (json.JSONDecodeError, UnicodeDecodeError):
        before = {}
    findings = []
    for hook in NPM_INSTALL_HOOKS:
        if before.get(hook) != after.get(hook):
            findings.append(Finding(
                path,
                f"changes the npm `{hook}` script, which runs on npm install "
                f"(was {before.get(hook)!r}, now {after.get(hook)!r})",
            ))
    return findings


HUNK_RE = re.compile(rb"^@@ -\d+(?:,\d+)? \+(\d+)(?:,\d+)? @@")
LEADING_RE = re.compile(rb"^[\t ]{%d,}" % LEADING_WHITESPACE_LIMIT)


def added_lines(base: str, head: str, path: str):
    """Yield (line_number, content) for each line the change adds to path.

    One file per diff, so file headers can only appear before the first
    hunk; a content line such as "++ /dev/null" (shown as "+++ /dev/null")
    is never mistaken for a header. --text and --no-textconv stop
    pull-request-controlled .gitattributes from hiding lines as binary.
    """
    diff = git(
        "diff", "-U0", "--no-color", "--no-ext-diff", "--text", "--no-textconv",
        "--no-renames", base, head, "--", path,
    )
    in_hunks = False
    line_no = 0
    for raw in diff.split(b"\n"):
        m = HUNK_RE.match(raw)
        if m:
            in_hunks = True
            line_no = int(m.group(1))
            continue
        if not in_hunks:
            continue
        if raw.startswith(b"+"):
            yield line_no, raw[1:]
            line_no += 1


def check_leading_whitespace(base: str, head: str, paths: list[str]) -> list[Finding]:
    findings = []
    for path in paths:
        if path.lower().endswith(LEADING_WHITESPACE_SKIP_SUFFIXES):
            continue
        for line_no, content in added_lines(base, head, path):
            # Any non-blank content after the run counts, even past other
            # whitespace such as a vertical tab or form feed.
            if LEADING_RE.match(content) and content.strip():
                findings.append(Finding(
                    path,
                    f"has a line with {LEADING_WHITESPACE_LIMIT} or more leading tabs or spaces; "
                    "the malware hides code past the right edge of the editor this way",
                    line_no,
                ))
    return findings


def scan(base: str, head: str) -> list[Finding]:
    paths = changed_paths(base, head)
    findings: list[Finding] = []
    for path in paths:
        findings += check_path(path)
        p = PurePosixPath(path)
        if p.suffix.lower() in FONT_MAGIC or p.suffix.lower() == ".eot" or in_font_dir(path):
            content = blob(head, path)
            if content is not None:
                findings += check_font(path, content)
        if p.name.lower() == "package.json":
            findings += check_package_json(path, base, head)
    findings += check_leading_whitespace(base, head, paths)
    findings += check_guard_files(base, head)
    return findings


def escape_data(value: str) -> str:
    """Escape a workflow command's message so a path cannot start a new command."""
    return value.replace("%", "%25").replace("\r", "%0D").replace("\n", "%0A")


def escape_property(value: str) -> str:
    return escape_data(value).replace(":", "%3A").replace(",", "%2C")


def safe_path(path: str) -> str:
    """A path for the Markdown summary: control characters and backticks escaped."""
    return "".join(
        c if c.isprintable() and c != "`" else f"\\x{ord(c):02x}" if ord(c) < 256 else f"\\u{ord(c):04x}"
        for c in path
    )


def md_text(text: str) -> str:
    """Inert Markdown for the summary: every ASCII punctuation mark is
    backslash-escaped and control characters are spelled out, so values copied
    from the PR (npm hook commands) cannot render as links, HTML or formatting."""
    out = []
    for c in text:
        if not c.isprintable():
            out.append(f"\\x{ord(c):02x}" if ord(c) < 256 else f"\\u{ord(c):04x}")
        elif c.isascii() and not c.isalnum() and c != " ":
            out.append("\\" + c)
        else:
            out.append(c)
    return "".join(out)


def annotate(f: Finding) -> str:
    loc = f"file={escape_property(f.path)}" + (f",line={f.line}" if f.line else "")
    return f"::error {loc},title=Supply-chain guard::{escape_data(f.path + ' ' + f.message)}"


def main(argv: list[str]) -> int:
    if len(argv) != 3:
        print(__doc__, file=sys.stderr)
        return 2
    findings = scan(argv[1], argv[2])
    for f in findings:
        print(annotate(f))
    summary = os.environ.get("GITHUB_STEP_SUMMARY")
    if summary:
        with open(summary, "a", encoding="utf-8") as fh:
            if findings:
                fh.write("## Supply-chain guard: findings\n\n")
                for f in findings:
                    where = f"{safe_path(f.path)}:{f.line}" if f.line else safe_path(f.path)
                    fh.write(f"- `{where}` {md_text(f.message)}\n")
                fh.write(
                    "\nDo not check this branch out locally or open it in an editor. "
                    "See https://github.com/meshery/meshery/issues/24312.\n"
                )
            else:
                fh.write("## Supply-chain guard: no findings\n")
    if findings:
        print(f"{len(findings)} finding(s).", file=sys.stderr)
        return 1
    print("No findings.")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
