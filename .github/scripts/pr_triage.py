"""Flag open pull requests that are waiting on someone.

Two labels, each added when its condition holds and removed when it no longer does:

  pr/needs-triage  waiting TRIAGE_DAYS or more with no reviewer and no assignee
  pr/stale         no activity from a person for STALE_DAYS or more

Drafts, pull requests opened by bots, and pull requests with a label listed in
EXEMPT_LABELS are left alone. Nothing is ever closed.

MODE decides what a run does. `report` (the default) only writes the job summary,
`label` also updates the labels, and `comment` also posts a reminder when a label
is added. A run adds labels to at most MAX_PRS pull requests, longest waiting first.
"""

import json
import os
import subprocess
import sys
import time
from datetime import datetime, timedelta, timezone

NEEDS_TRIAGE = "pr/needs-triage"
STALE = "pr/stale"
MODES = ("report", "label", "comment")
MARKER = "<!-- pr-triage -->"
# A pull request gets at most one reminder in this many days.
COMMENT_COOLDOWN_DAYS = 14
# How many of the newest comments and reviews are read for each pull request.
RECENT = 30
# GitHub often answers 502 when asked for 100 of these pull requests at once.
PAGE_SIZE = 50

QUERY = """
query($owner: String!, $name: String!, $cursor: String) {
  repository(owner: $owner, name: $name) {
    pullRequests(states: OPEN, first: %(page)d, after: $cursor) {
      pageInfo { hasNextPage endCursor }
      nodes {
        number isDraft createdAt
        author { login __typename }
        assignees(first: 1) { totalCount }
        reviewRequests(first: 1) { totalCount }
        labels(first: 50) { nodes { name } }
        commits(last: 1) { nodes { commit { committedDate } } }
        comments(last: %(recent)d) { nodes { createdAt author { login __typename } } }
        reviews(last: %(recent)d) { nodes { createdAt author { login __typename } } }
        timelineItems(last: 5, itemTypes: [REOPENED_EVENT, READY_FOR_REVIEW_EVENT, HEAD_REF_FORCE_PUSHED_EVENT]) {
          nodes { __typename ... on ReopenedEvent { createdAt } ... on ReadyForReviewEvent { createdAt }
            ... on HeadRefForcePushedEvent { createdAt } }
        }
      }
    }
  }
}
""" % {"recent": RECENT, "page": PAGE_SIZE}


def gh(*args, attempts=1):
    """Run `gh api` and return its output, retrying when attempts allows it."""
    for attempt in range(1, attempts + 1):
        result = subprocess.run(["gh", "api", *args], capture_output=True, text=True)
        if result.returncode == 0:
            return result.stdout
        if attempt < attempts:
            time.sleep(5 * attempt)
    raise RuntimeError(result.stderr.strip() or "gh api failed")


def fetch_open_prs(repo):
    owner, name = repo.split("/")
    prs, cursor = [], None
    while True:
        args = ["graphql", "-f", f"query={QUERY}", "-f", f"owner={owner}", "-f", f"name={name}"]
        if cursor:
            args += ["-f", f"cursor={cursor}"]
        page = json.loads(gh(*args, attempts=3))["data"]["repository"]["pullRequests"]
        prs += page["nodes"]
        if not page["pageInfo"]["hasNextPage"]:
            return prs
        cursor = page["pageInfo"]["endCursor"]


def parse_time(value):
    return datetime.fromisoformat(value.replace("Z", "+00:00"))


def is_bot(actor):
    return bool(actor) and actor["__typename"] == "Bot"  # null is a deleted account, so a person


def waiting_since(pr):
    """When the pull request was opened, reopened or marked ready, whichever is latest."""
    events = [e["createdAt"] for e in pr["timelineItems"]["nodes"] if e["__typename"] != "HeadRefForcePushedEvent"]
    return max(map(parse_time, [pr["createdAt"], *events]))


def last_activity(pr):
    """When a person last did something. Bots, this one included, do not count."""
    times = [pr["createdAt"]]
    times += [e["createdAt"] for e in pr["timelineItems"]["nodes"]]
    times += [c["commit"]["committedDate"] for c in pr["commits"]["nodes"]]
    for nodes in (pr["comments"]["nodes"], pr["reviews"]["nodes"]):
        people = [n["createdAt"] for n in nodes if not is_bot(n["author"])]
        if not people and len(nodes) == RECENT:
            # Only bots in view, so a person may have written just before them.
            people = [nodes[0]["createdAt"]]
        times += people
    return max(map(parse_time, times))


def has_reviewer(pr):
    if pr["assignees"]["totalCount"] or pr["reviewRequests"]["totalCount"]:
        return True
    reviews = pr["reviews"]["nodes"]
    # Replying to a review comment is recorded as a review by the author.
    return len(reviews) == RECENT or any(not is_bot(r["author"]) and r["author"] != pr["author"] for r in reviews)


def wanted_labels(pr, now, config):
    """Return the triage labels this pull request should have, or None to leave it alone."""
    labels = {label["name"] for label in pr["labels"]["nodes"]}
    if pr["isDraft"] or is_bot(pr["author"]) or labels & config["exempt"]:
        return None
    wanted = set()
    if not has_reviewer(pr) and now - waiting_since(pr) >= timedelta(days=config["triage_days"]):
        wanted.add(NEEDS_TRIAGE)
    if now - last_activity(pr) >= timedelta(days=config["stale_days"]):
        wanted.add(STALE)
    return wanted


def make_plan(prs, now, config):
    """Return (changes for this run, totals). A change is {number, add, remove}."""
    changes, totals = [], {"open": len(prs), "skipped": 0, NEEDS_TRIAGE: 0, STALE: 0, "to_label": 0}
    for pr in sorted(prs, key=waiting_since):
        wanted = wanted_labels(pr, now, config)
        if wanted is None:
            totals["skipped"] += 1
            continue
        for label in wanted:
            totals[label] += 1
        current = {label["name"] for label in pr["labels"]["nodes"]} & {NEEDS_TRIAGE, STALE}
        add, remove = sorted(wanted - current), sorted(current - wanted)
        if add:
            totals["to_label"] += 1
            if totals["to_label"] > config["max_prs"]:
                add = []
        if add or remove:
            changes.append({"number": pr["number"], "add": add, "remove": remove})
    return changes, totals


def reminder(labels, config):
    lines = [MARKER]
    if NEEDS_TRIAGE in labels:
        lines.append(
            f"This pull request has been waiting for {config['triage_days']} days or more without a reviewer or an "
            "assignee. If it is ready, make sure its required checks pass and ask for a review in the "
            "[community Slack](https://slack.meshery.io).\n"
        )
    if STALE in labels:
        lines.append(
            f"This pull request has had no activity for {config['stale_days']} days or more. If you are still working "
            "on it, push a commit or leave a comment and the label is removed on the next run.\n"
        )
    lines.append("This is only a reminder. Nothing is closed automatically.")
    return "\n".join(lines)


def reminded_recently(repo, number, now):
    since = (now - timedelta(days=COMMENT_COOLDOWN_DAYS)).strftime("%Y-%m-%dT%H:%M:%SZ")
    path = f"repos/{repo}/issues/{number}/comments?per_page=100&since={since}"
    return MARKER in gh(path, "--paginate", "--jq", '.[] | select(.user.type == "Bot") | .body')


def apply_change(repo, change, now, config):
    issue = f"repos/{repo}/issues/{change['number']}"
    for label in change["remove"]:
        gh("-X", "DELETE", f"{issue}/labels/{label.replace('/', '%2F')}")
    if change["add"]:
        gh("-X", "POST", f"{issue}/labels", *(arg for label in change["add"] for arg in ("-f", f"labels[]={label}")))
        if config["mode"] == "comment" and not reminded_recently(repo, change["number"], now):
            gh("-X", "POST", f"{issue}/comments", "-f", f"body={reminder(change['add'], config)}")


def summary(repo, changes, totals, config):
    lines = [
        f"## Pull request triage ({config['mode']})",
        "",
        f"- Open: {totals['open']}, of which {totals['skipped']} left alone (draft, bot or opt-out label)",
        f"- `{NEEDS_TRIAGE}` ({config['triage_days']}+ days, no reviewer or assignee): {totals[NEEDS_TRIAGE]}",
        f"- `{STALE}` ({config['stale_days']}+ days without activity): {totals[STALE]}",
        f"- Not labeled yet: {totals['to_label']}, at most {config['max_prs']} per run",
        "",
        "| Pull request | Add | Remove |\n| --- | --- | --- |",
    ]
    for c in changes:
        link = f"[#{c['number']}](https://github.com/{repo}/pull/{c['number']})"
        lines.append(f"| {link} | {', '.join(c['add'])} | {', '.join(c['remove'])} |")
    return "\n".join(lines) + "\n"


def load_config(env):
    config = {
        "mode": env.get("MODE") or "report",
        "triage_days": int(env.get("TRIAGE_DAYS") or 7),
        "stale_days": int(env.get("STALE_DAYS") or 30),
        "max_prs": int(env.get("MAX_PRS") or 25),
        "exempt": {name.strip() for name in env.get("EXEMPT_LABELS", "").split(",") if name.strip()},
    }
    if config["mode"] not in MODES:
        raise SystemExit(f"MODE must be one of {', '.join(MODES)}, not {config['mode']!r}")
    return config


def main():
    config, repo, now = load_config(os.environ), os.environ["GITHUB_REPOSITORY"], datetime.now(timezone.utc)
    changes, totals = make_plan(fetch_open_prs(repo), now, config)
    text = summary(repo, changes, totals, config)
    print(text)
    with open(os.environ.get("GITHUB_STEP_SUMMARY") or os.devnull, "a", encoding="utf-8") as f:
        f.write(text)
    if config["mode"] == "report":
        return 0
    failed = 0
    for change in changes:
        try:
            apply_change(repo, change, now, config)
        except RuntimeError as err:  # for example a locked conversation
            failed += 1
            print(f"::warning::Could not update #{change['number']}: {err}")
        time.sleep(1)  # GitHub asks for a second between writes.
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
