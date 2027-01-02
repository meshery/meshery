#!/usr/bin/env bash
# format-frontend.sh — Auto-format JS/TS/JSX/TSX files in ui/ with Prettier
#
# Usage:
#   ./format-frontend.sh <file_path>
#   echo '<hook JSON>' | ./format-frontend.sh
#
# This script checks if the given file is a frontend source file inside ui/
# and runs Prettier on it. Exit 0 always (formatting is best-effort).
#
# The path comes from the first argument, else $CLAUDE_FILE_PATH, else
# .tool_input.file_path in hook JSON on stdin (Claude Code's PostToolUse input;
# read with jq, or with sed when jq is not installed).
#
# Registered as a PostToolUse hook in .claude/settings.json; can be wired into
# any coding agent's post-edit hook system, or run manually / from a pre-commit hook.

set -euo pipefail

FILE="${1:-${CLAUDE_FILE_PATH:-}}"

if [[ -z "$FILE" && ! -t 0 ]]; then
  if command -v jq &>/dev/null; then
    FILE="$(jq -r '.tool_input.file_path // empty' 2>/dev/null || true)"
  else
    FILE="$(sed -nE 's/.*"file_path"[[:space:]]*:[[:space:]]*"((\\.|[^"\\])*)".*/\1/p' | head -n 1 || true)"
  fi
fi

if [[ -z "$FILE" ]]; then
  exit 0
fi

# Resolve a relative path now, so it still names the file after the npx
# fallback below changes into ui/.
if [[ "$FILE" != /* ]]; then
  FILE="$PWD/$FILE"
fi

# Only format frontend files in ui/
if [[ "$FILE" != */ui/* ]]; then
  exit 0
fi

# Only format JS/TS files
if [[ ! "$FILE" =~ \.(js|jsx|ts|tsx)$ ]]; then
  exit 0
fi

# Find the ui directory relative to the file
UI_DIR="${FILE%ui/*}ui"

if [[ -d "$UI_DIR" ]] && [[ -f "$UI_DIR/node_modules/.bin/prettier" ]]; then
  "$UI_DIR/node_modules/.bin/prettier" --write "$FILE" 2>/dev/null || true
elif command -v npx &>/dev/null; then
  cd "$UI_DIR" && npx prettier --write "$FILE" 2>/dev/null || true
fi

exit 0
