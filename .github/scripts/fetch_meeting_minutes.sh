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

# Ensure archive directory exists
mkdir -p "$ARCHIVE_DIR"

echo "Fetching latest posts from $DISCOURSE_URL tag: $TAG"

# Try both Discourse tag routes. An unavailable feed is not an empty feed.
if ! TAG_JSON=$(curl -fsSL "${DISCOURSE_URL}/tag/${TAG}.json"); then
    TAG_JSON=$(curl -fsSL "${DISCOURSE_URL}/tags/${TAG}.json")
fi

# Community posts can push the minutes off page one. Discourse orders by
# activity, so compare creation times across pages, even after finding a match.
declare -A seen_pages=()
LATEST_TOPIC=null
while true; do
    # Return null for a valid page without matches. Let jq errors stop the job.
    LATEST_TOPIC=$(jq -cs --argjson previous "$LATEST_TOPIC" '
        # jq fromdateiso8601 accepts whole UTC seconds only. Keep the
        # fraction as a separate sort key and convert numeric offsets to UTC.
        def created:
            .created_at
            | (capture("^(?<time>[0-9-]+T[0-9:]+)(?<fraction>\\.[0-9]+)?(?<zone>Z|[+-][0-9]{2}:[0-9]{2})$")
               // error("Invalid meeting timestamp")) as $ts
            | ($ts.zone | if . == "Z" then 0 else
                (if startswith("-") then -1 else 1 end) *
                ((.[1:3] | tonumber) * 3600 + (.[4:] | tonumber) * 60)
              end) as $offset
            | [(($ts.time + "Z" | fromdateiso8601) - $offset), ("0" + ($ts.fraction // "") | tonumber)];

        def nonblank: type == "string" and test("\\S");
        def valid_topic:
            type == "object" and (.title | nonblank) and (.created_at | nonblank)
            and (.slug | nonblank) and (.id | type == "number" and . > 0 and . == floor);

        def meeting_title:
            "(january|february|march|april|may|june|july|august|september|october|november|december)" as $month
            | test(
                "^(\\[recap\\][[:space:]-]+)?meshery[[:space:]]+" +
                "((development|dev)[[:space:]]+meet(ing)?|" +
                "build[[:space:]]+(and|&)[[:space:]]+release([[:space:]]+(call[[:space:]]+meeting|meeting|call))?)" +
                "([[:space:]]+minutes([[:space:][:punct:]]|$)|[[:space:]]*[|(:–—-]|[[:space:]]+(\($month)[[:space:]]+)?[0-9])";
                "i"
            );

        if length != 1 or (.[0].topic_list.topics | type) != "array" then
            error("Expected a Discourse topic_list.topics array")
        elif any(.[0].topic_list.topics[]; valid_topic | not) then
            error("Invalid Discourse topic record")
        else
            [($previous // empty), (.[0].topic_list.topics[] | select(.title | meeting_title))]
            | max_by(created)
        end
    ' <<< "$TAG_JSON")

    NEXT=$(jq -r '.topic_list.more_topics_url // empty' <<< "$TAG_JSON")
    [[ -n "$NEXT" ]] || break
    # Discourse returns a relative HTML path. Keep its query on the JSON route.
    if [[ ! "$NEXT" =~ ^/tags?/$TAG(\.json)?\? ]] || [[ -n "${seen_pages[$NEXT]:-}" ]]; then
        echo "Unexpected or repeated meetings page: $NEXT" >&2
        exit 1
    fi
    seen_pages[$NEXT]=1
    PAGE_PATH=${NEXT%%\?*}
    TAG_JSON=$(curl -fsSL "${DISCOURSE_URL}${PAGE_PATH%.json}.json?${NEXT#*\?}")
done

if [[ "$LATEST_TOPIC" == null ]]; then
    echo "No Meshery development or Build & Release meeting notes found in the meetings tag"
    exit 0
fi

# Extract topic details
TOPIC_ID=$(echo "$LATEST_TOPIC" | jq -r '.id')
TOPIC_SLUG=$(echo "$LATEST_TOPIC" | jq -r '.slug')
TOPIC_TITLE=$(echo "$LATEST_TOPIC" | jq -r '.title')
TOPIC_DATE=$(echo "$LATEST_TOPIC" | jq -r '.created_at' | cut -d'T' -f1)

echo "Found meeting topic: $TOPIC_TITLE (ID: $TOPIC_ID)"

# Fetch the full topic content
TOPIC_URL="${DISCOURSE_URL}/t/${TOPIC_SLUG}/${TOPIC_ID}.json"
TOPIC_DATA=$(curl -fsSL "$TOPIC_URL")

POST_CONTENT=$(jq -er '.post_stream.posts[0].cooked | select(type == "string" and length > 0)' <<< "$TOPIC_DATA")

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
