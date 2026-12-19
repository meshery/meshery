#!/bin/bash

# Script to fetch the latest meeting minutes from Discourse meetings tag
# and save them to .github/meetings/archive

set -e

# DISCOURSE_URL should be provided as an environment variable
DISCOURSE_URL="${DISCOURSE_URL:-https://discuss.meshery.io}"
# Strip trailing slashes so path joins never produce double slashes (e.g. //t/...).
while [[ "$DISCOURSE_URL" == */ ]]; do
    DISCOURSE_URL="${DISCOURSE_URL%/}"
done
TAG="meetings"
ARCHIVE_DIR=".github/meetings/archive"

CURL_OPTS=(--silent --show-error --location --fail --retry 3 --retry-delay 5 --max-time 30)

# Responses are written to a file and only read once curl succeeds, so data from
# failed retry attempts can never leak into the captured body.
TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

fetch_json() {
    local url="$1"
    local output="$TMP_DIR/response.json"
    rm -f "$output"
    if curl "${CURL_OPTS[@]}" --output "$output" "$url" 2>/dev/null; then
        cat "$output"
    else
        return 1
    fi
}

# Ensure archive directory exists
mkdir -p "$ARCHIVE_DIR"

echo "Fetching latest posts from $DISCOURSE_URL tag: $TAG"

# Fetch the meetings tag JSON
# Discourse API: /tag/{tag}.json
TAG_JSON=$(fetch_json "${DISCOURSE_URL}/tag/${TAG}.json" || echo "")

if [ -z "$TAG_JSON" ]; then
    echo "Warning: Could not fetch tag JSON, trying alternate URL format"
    TAG_JSON=$(fetch_json "${DISCOURSE_URL}/tags/${TAG}.json" || echo "")
fi

# Check if we have valid JSON
if [ -z "$TAG_JSON" ]; then
    echo "Warning: Could not fetch tag data from Discourse. This may be expected in restricted environments."
    echo "The workflow will succeed in production with proper network access."
    exit 0
fi

if ! echo "$TAG_JSON" | jq -e '.topic_list.topics | type == "array"' >/dev/null 2>&1; then
    echo "Warning: Discourse tag response did not contain a valid .topic_list.topics array"
    exit 0
fi

echo "Tag data fetched successfully"

# Select the newest non-pinned topic by created_at (Discourse tag feeds sort by
# recent reply/bumped_at, which can put older threads ahead of new meetings).
LATEST_TOPIC=$(echo "$TAG_JSON" | jq -c '
  [ .topic_list.topics[]? | select(.pinned != true) ] as $unpinned
  | (if ($unpinned | length) > 0 then $unpinned else .topic_list.topics end)
  | sort_by(.created_at // "")
  | last // empty
' 2>/dev/null || echo "")

if [ -z "$LATEST_TOPIC" ] || [ "$LATEST_TOPIC" = "null" ]; then
    echo "No topics found with the meetings tag"
    exit 0
fi

# Extract and validate topic details
TOPIC_ID=$(echo "$LATEST_TOPIC" | jq -r '.id // empty')
TOPIC_SLUG=$(echo "$LATEST_TOPIC" | jq -r '.slug // empty')
TOPIC_TITLE=$(echo "$LATEST_TOPIC" | jq -r '.title // empty')
TOPIC_DATE=$(echo "$LATEST_TOPIC" | jq -r '.created_at // empty' | cut -d'T' -f1)

if ! [[ "$TOPIC_ID" =~ ^[0-9]+$ ]]; then
    echo "Warning: Invalid or missing topic ID: $TOPIC_ID"
    exit 0
fi

if ! [[ "$TOPIC_SLUG" =~ ^[A-Za-z0-9._-]+$ ]]; then
    echo "Warning: Invalid or missing topic slug: $TOPIC_SLUG"
    exit 0
fi

if [ -z "$TOPIC_TITLE" ]; then
    echo "Warning: Missing topic title for topic ID $TOPIC_ID"
    exit 0
fi

if ! [[ "$TOPIC_DATE" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}$ ]]; then
    echo "Warning: Invalid or missing topic date for topic ID $TOPIC_ID: $TOPIC_DATE"
    exit 0
fi

echo "Found meeting topic: $TOPIC_TITLE (ID: $TOPIC_ID)"

# Fetch the full topic content
TOPIC_URL="${DISCOURSE_URL}/t/${TOPIC_SLUG}/${TOPIC_ID}.json"
TOPIC_DATA=$(fetch_json "$TOPIC_URL" || echo "")

if [ -z "$TOPIC_DATA" ]; then
    echo "Warning: Could not fetch topic data from $TOPIC_URL"
    exit 0
fi

if ! echo "$TOPIC_DATA" | jq -e '.post_stream.posts | type == "array"' >/dev/null 2>&1; then
    echo "Warning: Discourse topic response from $TOPIC_URL did not contain a valid .post_stream.posts array"
    exit 0
fi

# Extract the first post (the main content)
POST_CONTENT=$(echo "$TOPIC_DATA" | jq -r '.post_stream.posts[0].cooked // empty' 2>/dev/null || echo "")

if [ -z "$POST_CONTENT" ] || [ "$POST_CONTENT" = "null" ]; then
    echo "Warning: Could not extract post content from topic"
    exit 0
fi

# Create a markdown file for the meeting minutes
# Use topic ID in filename to ensure uniqueness
FILENAME="${ARCHIVE_DIR}/${TOPIC_DATE}-${TOPIC_ID}.md"

# Render the current minutes so edits to the same topic are detected.
MINUTES=$(cat << EOF
# ${TOPIC_TITLE}

**Date:** ${TOPIC_DATE}
**Source:** ${DISCOURSE_URL}/t/${TOPIC_SLUG}/${TOPIC_ID}

---

${POST_CONTENT}
EOF
)

if [ -f "$FILENAME" ] && cmp -s "$FILENAME" <(printf '%s\n' "$MINUTES"); then
    echo "Meeting minutes already exist and are up to date: $FILENAME"
    exit 0
fi

printf '%s\n' "$MINUTES" > "$FILENAME"

echo "Meeting minutes saved to: $FILENAME"
echo "Title: $TOPIC_TITLE"
echo "Date: $TOPIC_DATE"
echo "URL: ${DISCOURSE_URL}/t/${TOPIC_SLUG}/${TOPIC_ID}"
