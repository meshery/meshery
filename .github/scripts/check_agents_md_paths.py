#!/usr/bin/env python3
"""Verify that repository-relative links and paths cited in AGENTS.md exist.

AGENTS.md points coding agents and contributors at source files and guides
across the repository. A stale path wastes their time on a missing file, and
for generated inputs (for example the GraphQL schema) it can tempt an agent to
create a new file where the build never reads it.

This check validates:

* relative Markdown links (``[text](./path/to/file.md)``), including titled
  and angle-delimited destinations, and
* inline-code repository paths (`` `server/models/providers.go` ``) whose
  first segment is one of ``REPO_PATH_PREFIXES``.

Root-level inline references (for example `` `LICENSE` `` or `` `Makefile` ``),
globs, placeholders, ``node_modules``, and generated files are not checked.

Usage:
    python3 .github/scripts/check_agents_md_paths.py [AGENTS.md]

Exits 0 when every referenced path exists, 1 otherwise.
"""

from __future__ import annotations

import argparse
from dataclasses import dataclass
from pathlib import Path
import re
import sys
from urllib.parse import unquote

REPO_ROOT = Path(__file__).resolve().parents[2]
DEFAULT_DOCUMENT = "AGENTS.md"

# Backticked paths whose first segment is one of these directories are treated
# as repository paths. Shorthands relative to a component (for example
# ``helpers/component_info.json``) and globs are deliberately excluded.
REPO_PATH_PREFIXES = (
    ".agents/",
    ".claude/",
    ".github/",
    "docs/",
    "install/",
    "mesheryctl/",
    "models/",
    "provider-ui/",
    "server/",
    "ui/",
)

# Import-style references (for example `ui/rtk-query/utils`) resolve to a file
# with one of these extensions.
MODULE_EXTENSIONS = (
    ".ts",
    ".tsx",
    ".js",
    ".jsx",
    ".mjs",
    ".cjs",
    ".go",
    ".py",
)

# Paths that are intentionally absent from a clean checkout.
IGNORED_PATHS = frozenset(
    (
        # Generated build info; AGENTS.md tells contributors never to commit it.
        "ui/tsconfig.tsbuildinfo",
    )
)

_MARKDOWN_LINK = re.compile(
    r"\]\(\s*(<[^<>\n]+>|[^)\s]+)(?:\s+(?:\"[^\"]*\"|'[^']*'|\([^)]*\)))?\s*\)"
)
_INLINE_CODE = re.compile(r"`([^`\n]+)`")
_GLOB_CHARS = frozenset("*?{}[]<>")


@dataclass(frozen=True)
class Reference:
    """A repository path found in the document."""

    path: str
    line: int
    kind: str


def _is_repo_code_path(token: str) -> bool:
    if not token.startswith(REPO_PATH_PREFIXES):
        return False
    if any(character.isspace() for character in token):
        return False
    if any(character in _GLOB_CHARS for character in token) or "..." in token:
        return False
    if "node_modules" in Path(token).parts:
        return False
    if token in IGNORED_PATHS:
        return False
    return True


def _normalize_link(target: str) -> str | None:
    target = target.strip()
    if target.startswith("<") and target.endswith(">"):
        target = target[1:-1].strip()
    if target.startswith(("#", "mailto:", "http://", "https://", "data:")):
        return None
    path = target.split("#", 1)[0].split("?", 1)[0]
    path = unquote(path).strip()
    if not path or path.startswith("/"):
        return None
    if path.startswith("./"):
        path = path[2:]
    if not path or ".." in Path(path).parts:
        return None
    return path


def collect_references(text: str) -> list[Reference]:
    """Return every repository path referenced by the Markdown document."""
    references: list[Reference] = []
    for line_number, line in enumerate(text.splitlines(), start=1):
        for match in _MARKDOWN_LINK.finditer(line):
            path = _normalize_link(match.group(1))
            if path is not None:
                references.append(Reference(path, line_number, "link"))
        for match in _INLINE_CODE.finditer(line):
            token = match.group(1).strip()
            if _is_repo_code_path(token):
                references.append(Reference(token, line_number, "code"))
    return references


def _exists(root: Path, reference: Reference) -> bool:
    path = reference.path
    trailing_slash = path.endswith("/")
    candidate = root / path.rstrip("/")
    if candidate.is_dir():
        return True
    if trailing_slash:
        return False
    if candidate.is_file():
        return True
    if reference.kind != "code":
        return False
    # Allow TypeScript/JavaScript/Python module specifiers without an extension.
    if not candidate.suffix:
        if any(candidate.with_suffix(ext).is_file() for ext in MODULE_EXTENSIONS):
            return True
        if any(
            (candidate / f"index{ext}").is_file() for ext in MODULE_EXTENSIONS
        ):
            return True
    return False


def missing_references(text: str, root: Path) -> list[Reference]:
    """Return references in ``text`` that do not resolve under ``root``."""
    return [
        reference
        for reference in collect_references(text)
        if not _exists(root, reference)
    ]


def check_document(document: Path, root: Path) -> list[Reference]:
    """Check a Markdown document and return its missing references."""
    return missing_references(document.read_text(encoding="utf-8"), root)


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "document",
        nargs="?",
        default=DEFAULT_DOCUMENT,
        help="Markdown file to check (default: %(default)s)",
    )
    parser.add_argument(
        "--root",
        type=Path,
        default=REPO_ROOT,
        help="Repository root (default: inferred from this script's location)",
    )
    args = parser.parse_args(argv)

    root = args.root.resolve()
    document = Path(args.document)
    if not document.is_absolute():
        document = root / document
    if not document.is_file():
        print(f"{document}: file not found", file=sys.stderr)
        return 2

    missing = check_document(document, root)
    if missing:
        name = document.name
        print(
            f"{name} references paths that do not exist:",
            file=sys.stderr,
        )
        for reference in missing:
            print(
                f"  {name}:{reference.line}: {reference.path} ({reference.kind})",
                file=sys.stderr,
            )
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
