# Meeting Minutes Archive

This directory contains archived meeting minutes from the Meshery community.

## Overview

The daily GitHub Actions workflow reads the Discourse `meetings` feed and archives the newest topic whose title matches the Meshery Development or Build & Release meeting naming conventions. The tag also covers general community posts. Keep the meeting name and date in the topic title when posting notes. If the feed has no matching topic, the archive is left alone.

## Structure

- `archive/` - Contains meeting minutes in Markdown format
  - Files are named using the pattern: `YYYY-MM-DD-<topic-id>.md`
  - Each file includes:
    - Meeting title
    - Date
    - Link to the original Discourse post
    - Full meeting content

## Automation

The meeting minutes are updated automatically through the GitHub Actions workflow:
- **Workflow**: `.github/workflows/meeting-minutes-update.yml`
- **Script**: `.github/scripts/fetch_meeting_minutes.sh`
- **Schedule**: Daily at midnight UTC
- **Trigger**: Can also be manually triggered via workflow_dispatch

### Required Secrets

The workflow requires the following GitHub secrets to be configured:
- `DISCOURSE_URL`: The base URL of the Discourse forum (e.g., `https://discuss.meshery.io/`)
- `MESHERY_CI`: GitHub token for committing changes

## Manual Updates

To manually fetch the latest meeting minutes:

```bash
export DISCOURSE_URL="https://<discussion-forum-URL>"
bash .github/scripts/fetch_meeting_minutes.sh
```

## Source

Meeting minutes are sourced from:
- Forum: https://discuss.meshery.io/
- Tag: meetings
- URL: https://discuss.meshery.io/tag/meetings
