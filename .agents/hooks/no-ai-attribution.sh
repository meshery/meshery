#!/usr/bin/env bash
# Zero-tolerance AI-attribution blocker.
#
# Reads PreToolUse JSON from stdin and emits a deny decision if the
# payload contains forbidden material as defined in the PATTERNS array below.
# Payloads checked:
#   Bash       - the command, plus any message/body file it references
#                (git commit -F/--file, gh/gh-axi --body-file/-F)
#   Write      - content;  Edit/MultiEdit - new_string(s)
#   mcp__*git* - the whole tool_input (GitHub MCP: PRs, issues, comments,
#                create_or_update_file, push_files, ...)
# Pair it with `"attribution": {"commit": "", "pr": ""}` in .claude/settings.json,
# which stops Claude Code from adding trailers in the first place (this matters
# most in cloud sessions, which read only the repository's .claude/ settings).
# Canonical copy: ~/.agents/hooks/no-ai-attribution.sh on the maintainer's
# machines, where a global git commit-msg step also strips any trailer that
# reaches git anyway.
#
# Legitimate SDK references such as a bare `import anthropic`,
# `from anthropic import ...`, or the `@anthropic-ai/sdk` package
# identifier are NOT matched and remain usable.

if ! command -v jq >/dev/null 2>&1; then
  # Fail loudly, never silently: without jq no payload can be inspected.
  echo "no-ai-attribution: jq is not installed, so AI-attribution checks are NOT running. Install jq." >&2
  exit 1
fi

INPUT=$(cat)
[ -z "$INPUT" ] && exit 0

TOOL_NAME=$(printf '%s' "$INPUT" | jq -r '.tool_name // ""' 2>/dev/null)
PAYLOAD=""

case "$TOOL_NAME" in
  Bash)
    PAYLOAD=$(printf '%s' "$INPUT" | jq -r '.tool_input.command // ""' 2>/dev/null)
    # Message/body files: the hook cannot see their text in the command itself.
    if printf '%s' "$PAYLOAD" | grep -qE '(^|[^[:alnum:]_-])(git|gh|gh-axi|hub)[[:space:]]'; then
      CWD=$(printf '%s' "$INPUT" | jq -r '.cwd // ""' 2>/dev/null)
      while IFS= read -r F; do
        F=${F#\"}; F=${F%\"}; F=${F#\'}; F=${F%\'}; F=${F/#\~/$HOME}
        [ "$F" = "-" ] && continue
        case "$F" in /*) ;; *) [ -n "$CWD" ] && F="$CWD/$F" ;; esac
        [ -f "$F" ] && PAYLOAD="$PAYLOAD"$'\n'"$(head -c 200000 "$F")"
      done < <(printf '%s' "$PAYLOAD" | grep -oE '(--body-file|--file|-F)([[:space:]]+|=)[^[:space:];|&]+' | sed -E 's/^(--body-file|--file|-F)([[:space:]]+|=)//')
    fi
    ;;
  Write)
    PAYLOAD=$(printf '%s' "$INPUT" | jq -r '.tool_input.content // ""' 2>/dev/null)
    ;;
  Edit)
    PAYLOAD=$(printf '%s' "$INPUT" | jq -r '.tool_input.new_string // ""' 2>/dev/null)
    ;;
  MultiEdit)
    PAYLOAD=$(printf '%s' "$INPUT" | jq -r '[.tool_input.edits[]?.new_string // ""] | join("\n")' 2>/dev/null)
    ;;
  mcp__*[Gg]it*)
    PAYLOAD=$(printf '%s' "$INPUT" | jq -r '.tool_input // {} | tostring' 2>/dev/null)
    ;;
  *)
    exit 0
    ;;
esac

[ -z "$PAYLOAD" ] && exit 0

PATTERNS=(
  'Co-Authored-By:[[:space:]]*(Claude|Anthropic|noreply@anthropic)'
  'Co-authored-by:[[:space:]]*(Claude|Anthropic|noreply@anthropic)'

  '(Generated|Powered|Created|Built|Made|Written|Authored|Assisted|Produced|Crafted|Drafted)[[:space:]]+(with|by)[[:space:]]+(\[)?(Claude|Anthropic)'

  '\[Claude[[:space:]]+(Code|Design)\]'
  'Generated[[:space:]]+with[[:space:]]+\[Claude'

  '🤖[[:space:]]+Generated'

  'Claude-Session:'

  'claude\.ai/share/'
  'claude\.com/share/'

  '(https?://)?([a-zA-Z0-9-]+\.)*claude\.ai'
  '(https?://)?([a-zA-Z0-9-]+\.)*claude\.com'
  '(https?://)?([a-zA-Z0-9-]+\.)*anthropic\.com'

  '@anthropic\.com'
)

for P in "${PATTERNS[@]}"; do
  if printf '%s' "$PAYLOAD" | grep -iEq "$P"; then
    MATCH=$(printf '%s' "$PAYLOAD" | grep -iEo "$P" | head -1)
    jq -n --arg tool "$TOOL_NAME" --arg match "$MATCH" '{
      hookSpecificOutput: {
        hookEventName: "PreToolUse",
        permissionDecision: "deny",
        permissionDecisionReason: ("Blocked by no-ai-attribution policy. " + $tool + " contained forbidden content: \"" + $match + "\". Zero-tolerance policy: no attribution trailers, no vendor product names in markdown links, no vendor-owned domains, no session links, no co-authoring. Remove the content and retry.")
      }
    }'
    exit 0
  fi
done

exit 0
