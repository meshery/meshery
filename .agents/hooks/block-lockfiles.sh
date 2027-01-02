#!/usr/bin/env bash
# block-lockfiles.sh — Prevent direct edits to generated lock files
#
# Usage:
#   ./block-lockfiles.sh <file_path>
#   echo '<hook JSON>' | ./block-lockfiles.sh
#
# The path comes from the first argument, else $CLAUDE_FILE_PATH, else
# .tool_input.file_path in hook JSON on stdin (Claude Code's PreToolUse input;
# read with jq, or with sed when jq is not installed). Without any of them the
# edit is allowed.
#
# Exits 2 with the reason on stderr (blocks the edit) if the file is a lock file.
# Exits 0 (allows the edit) otherwise.
#
# Registered as a PreToolUse hook in .claude/settings.json; can be wired into
# any coding agent's pre-edit hook system.

set -euo pipefail

FILE="${1:-${CLAUDE_FILE_PATH:-}}"

if [[ -z "$FILE" && ! -t 0 ]]; then
  if command -v jq &>/dev/null; then
    FILE="$(jq -r '.tool_input.file_path // empty' 2>/dev/null || true)"
  else
    # Without jq, take the file_path string directly; only its basename matters here.
    FILE="$(sed -nE 's/.*"file_path"[[:space:]]*:[[:space:]]*"((\\.|[^"\\])*)".*/\1/p' | head -n 1 || true)"
  fi
fi

if [[ -z "$FILE" ]]; then
  exit 0
fi

BASENAME="${FILE##*[/\\]}"

case "$BASENAME" in
  go.sum|package-lock.json|yarn.lock|pnpm-lock.yaml|Gemfile.lock|composer.lock)
    echo "BLOCKED: Do not edit $BASENAME directly. Use the appropriate package manager instead." >&2
    exit 2
    ;;
esac

exit 0
