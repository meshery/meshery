#!/usr/bin/env bash
# hooks_test.sh — Run the edit hooks against crafted input and check what they do
#
# Usage:
#   .agents/hooks/tests/hooks_test.sh
#
# Feeds block-lockfiles.sh and format-frontend.sh the hook JSON Claude Code sends,
# and positional paths, with and without jq on PATH. The formatter runs against a
# stub npx, so no real Prettier or network is needed.
#
# Exits 0 if every case passes, 1 otherwise.

set -euo pipefail

HOOKS_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BLOCK="$HOOKS_DIR/block-lockfiles.sh"
FORMAT="$HOOKS_DIR/format-frontend.sh"

# The hooks read this before stdin; a value inherited from an agent session would
# mask the input under test.
unset CLAUDE_FILE_PATH

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

# A PATH with only what the hooks need, and no jq or npx.
BASE_BIN="$WORK/base-bin"
mkdir -p "$BASE_BIN"
for tool in bash cat head sed; do
  ln -s "$(command -v "$tool")" "$BASE_BIN/$tool"
done

# A stub npx that records whether the file it was handed exists where it runs.
STUB_BIN="$WORK/stub-bin"
mkdir -p "$STUB_BIN"
cat >"$STUB_BIN/npx" <<'EOF'
#!/usr/bin/env bash
file="${!#}"
if [[ -f "$file" ]]; then
  echo "found" >>"$NPX_LOG"
else
  echo "missing: $file from $PWD" >>"$NPX_LOG"
fi
exit "${NPX_EXIT:-0}"
EOF
chmod +x "$STUB_BIN/npx"

FAILURES=0

# run <script> [args...]: runs script with $INPUT on stdin; sets STATUS and ERR.
run() {
  local script="$1"
  shift
  set +e
  ERR="$(printf '%s' "${INPUT:-}" | "$script" "$@" 2>&1 >/dev/null)"
  STATUS=$?
  set -e
}

# expect <case> <condition...>: records the case as passed if the condition holds.
expect() {
  local name="$1"
  shift
  if "$@"; then
    echo "ok   $name"
  else
    echo "FAIL $name (exit $STATUS, stderr: ${ERR:-<none>})"
    FAILURES=$((FAILURES + 1))
  fi
}

hook_json() {
  printf '{"tool_name":"Write","tool_input":{"file_path":"%s","content":"%s"}}' "$1" "${2:-x}"
}

# --- block-lockfiles.sh ---

INPUT="$(hook_json /repo/server/go.sum)"
run "$BLOCK"
expect "blocks a lock file named in hook JSON" test "$STATUS" -eq 2 -a -n "$ERR"
expect "names the lock file in the reason" grep -q "go.sum" <<<"$ERR"

INPUT=""
run "$BLOCK" ui/package-lock.json
expect "blocks a lock file given as an argument" test "$STATUS" -eq 2

INPUT="$(hook_json /repo/server/main.go)"
run "$BLOCK"
expect "allows an ordinary file silently" test "$STATUS" -eq 0 -a -z "$ERR"

INPUT="$(hook_json /repo/ui/package-lock.json)"
PATH="$BASE_BIN" run "$BLOCK"
expect "still blocks a lock file without jq" test "$STATUS" -eq 2

INPUT="$(hook_json 'C:\\Users\\dev\\meshery\\ui\\package-lock.json')"
run "$BLOCK"
expect "blocks a lock file given as a Windows path" test "$STATUS" -eq 2

PATH="$BASE_BIN" run "$BLOCK"
expect "blocks a lock file given as a Windows path without jq" test "$STATUS" -eq 2

INPUT="$(hook_json /repo/server/main.go)"
PATH="$BASE_BIN" run "$BLOCK"
expect "allows an ordinary file silently without jq" test "$STATUS" -eq 0 -a -z "$ERR"

INPUT="$(hook_json /repo/notes.md '{\"file_path\": \"go.sum\"}')"
PATH="$BASE_BIN" run "$BLOCK"
expect "ignores a lock-file path inside written content without jq" test "$STATUS" -eq 0

# --- format-frontend.sh ---

REPO="$WORK/repo"
mkdir -p "$REPO/ui/src" "$REPO/server"
touch "$REPO/ui/src/App.tsx" "$REPO/server/main.go"
export NPX_LOG="$WORK/npx.log"
cd "$REPO"

: >"$NPX_LOG"
INPUT=""
PATH="$STUB_BIN:$BASE_BIN" run "$FORMAT" ui/src/App.tsx
expect "formats a relative ui/ path it was given" test "$STATUS" -eq 0 -a "$(cat "$NPX_LOG")" = "found"

: >"$NPX_LOG"
INPUT="$(hook_json "$REPO/ui/src/App.tsx")"
PATH="$STUB_BIN:$BASE_BIN" run "$FORMAT"
expect "formats a ui/ file named in hook JSON without jq" test "$STATUS" -eq 0 -a "$(cat "$NPX_LOG")" = "found"

: >"$NPX_LOG"
INPUT="$(hook_json "$REPO/server/main.go")"
PATH="$STUB_BIN:$BASE_BIN" run "$FORMAT"
expect "leaves files outside ui/ alone" test "$STATUS" -eq 0 -a ! -s "$NPX_LOG"

: >"$NPX_LOG"
INPUT="$(hook_json "$REPO/ui/src/App.tsx")"
NPX_EXIT=1 PATH="$STUB_BIN:$BASE_BIN" run "$FORMAT"
expect "exits 0 when Prettier fails" test "$STATUS" -eq 0 -a "$(cat "$NPX_LOG")" = "found"

if ((FAILURES > 0)); then
  echo "$FAILURES case(s) failed"
  exit 1
fi
echo "all cases passed"
