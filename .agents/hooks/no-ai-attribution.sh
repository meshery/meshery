#!/usr/bin/env bash
# Blocks AI self-attribution in git and GitHub activity, and nothing else.
#
# Reads PreToolUse JSON from stdin and emits a deny decision when the text of a
# commit, pull request, issue or comment credits an AI tool. Text checked:
#   Bash       - commands that write such text (git commit/tag/merge/..., gh
#                pr/issue create/edit/comment/..., gh api with fields), plus any
#                message/body file they reference (-F/--file/--body-file/--input)
#   mcp__*git* - the title, body and message fields of GitHub MCP calls
# File edits are never checked, and neither is file content sent through the
# GitHub MCP server: source, docs and site pages may mention or link to any
# vendor. A plain vendor link in a pull request is fine too; only attribution
# (trailers, "generated with" footers, session links) is blocked.
#
# Pair it with `"attribution": {"commit": "", "pr": ""}` in .claude/settings.json,
# which stops Claude Code from adding trailers in the first place (this matters
# most in cloud sessions, which read only the repository's .claude/ settings).
# Canonical copy: ~/.agents/hooks/no-ai-attribution.sh on the maintainer's
# machines, where a global git commit-msg step also strips any trailer that
# reaches git anyway.

if ! command -v jq >/dev/null 2>&1; then
  # Fail loudly, never silently: without jq no payload can be inspected.
  echo "no-ai-attribution: jq is not installed, so AI-attribution checks are NOT running. Install jq." >&2
  exit 1
fi

INPUT=$(cat)
[ -z "$INPUT" ] && exit 0

TOOL_NAME=$(printf '%s' "$INPUT" | jq -r '.tool_name // ""' 2>/dev/null)
PAYLOAD=""

# Commands that write commit, pull request, issue or comment text. OPTS allows
# global options before the subcommand (git -C <dir> commit, gh -R <repo> pr ...).
START='(^|[^[:alnum:]_.-])'
OPTS='([[:space:]]+-[^[:space:]]+([[:space:]]+[^-[:space:]][^[:space:]]*)?)*[[:space:]]+'
GIT_WRITE="${START}git${OPTS}(commit|commit-tree|tag|merge|notes|revert|cherry-pick|am|rebase)([^[:alnum:]_-]|\$)"
GH_WRITE="${START}(gh|gh-axi|hub)${OPTS}(pr|issue)${OPTS}(create|new|edit|update|comment|review|merge|close|reopen)([^[:alnum:]_-]|\$)"
GH_API="${START}(gh|gh-axi)${OPTS}api[[:space:]].*(-f|-F|--field|--raw-field|--input)([[:space:]=]|\$)"

case "$TOOL_NAME" in
  Bash)
    COMMAND=$(printf '%s' "$INPUT" | jq -r '.tool_input.command // ""' 2>/dev/null)
    # Join continued lines so a command split with backslashes is seen whole.
    JOINED=$(printf '%s' "$COMMAND" | awk '{ if (sub(/\\$/, "")) printf "%s ", $0; else print }')
    printf '%s' "$JOINED" | grep -qE -e "$GIT_WRITE" -e "$GH_WRITE" -e "$GH_API" || exit 0
    PAYLOAD=$COMMAND
    # Message/body files: the hook cannot see their text in the command itself.
    CWD=$(printf '%s' "$INPUT" | jq -r '.cwd // ""' 2>/dev/null)
    while IFS= read -r F; do
      F=${F#\"}; F=${F%\"}; F=${F#\'}; F=${F%\'}
      case "$F" in *=@*) F=${F#*=@} ;; esac   # gh api -F body=@file
      F=${F/#\~/$HOME}
      [ "$F" = "-" ] && continue
      case "$F" in /*) ;; *) [ -n "$CWD" ] && F="$CWD/$F" ;; esac
      [ -f "$F" ] && PAYLOAD="$PAYLOAD"$'\n'"$(head -c 200000 "$F")"
    done < <(printf '%s' "$JOINED" \
      | grep -oE -e "(--body-file|--file|--input|-F)([[:space:]]+|=)(\"[^\"]*\"|'[^']*'|[^[:space:];|&]+)" \
      | sed -E 's/^(--body-file|--file|--input|-F)([[:space:]]+|=)//')
    ;;
  mcp__*[Gg]it*)
    # Only the prose fields, at any depth; never file content (push_files etc.).
    PAYLOAD=$(printf '%s' "$INPUT" | jq -r '
      [.tool_input // {} | .. | objects | to_entries[]
       | select(.key | test("^(title|body|message|description|commit_?title|commit_?message)$"; "i"))
       | .value | strings] | join("\n")' 2>/dev/null)
    ;;
  *)
    exit 0
    ;;
esac

[ -z "$PAYLOAD" ] && exit 0

# Written with [-] and [.] so that this file does not match its own patterns.
PATTERNS=(
  'Co-Authored-By:[[:space:]]*(Claude|Anthropic)'
  'noreply@anthropic[.]com'
  '(Generated|Created|Built|Made|Written|Authored|Assisted|Produced|Crafted|Drafted)[[:space:]]+(with|by)[[:space:]]+\[?(Claude|Anthropic)'
  '🤖[[:space:]]*Generated'
  'Claude[-]Session:'
  'claude[.](ai|com)/(code/session|share/|chat/)'
)

for P in "${PATTERNS[@]}"; do
  MATCH=$(printf '%s' "$PAYLOAD" | grep -iEo -e "$P" | head -1)
  if [ -n "$MATCH" ]; then
    jq -n --arg tool "$TOOL_NAME" --arg match "$MATCH" '{
      hookSpecificOutput: {
        hookEventName: "PreToolUse",
        permissionDecision: "deny",
        permissionDecisionReason: ("Blocked by the no-ai-attribution policy: this " + $tool + " call writes commit, pull request, issue or comment text containing \"" + $match + "\". Remove the attribution (co-author trailer, generated-with footer or session link) and retry. File contents and ordinary vendor links are not restricted.")
      }
    }'
    exit 0
  fi
done

exit 0
