import json
import logging
import sys
from pathlib import Path
from typing import Optional, Tuple

import httpx
from github import Github
from pydantic import BaseSettings, SecretStr

github_api = "https://api.github.com"
DEFAULT_TIMEOUT_SECONDS = 30.0


class Settings(BaseSettings):
    github_repository: str
    github_event_path: Path
    github_event_name: Optional[str] = None
    input_token: SecretStr
    input_deploy_url: str


def get_pr_details(repo, event) -> Tuple[Optional[int], Optional[str]]:
    """Extract (pr_number, head_sha) from pull_request or workflow_run events."""
    pull_request = event.get("pull_request")
    if pull_request:
        pr_number = event.get("number") or pull_request.get("number")
        if pr_number:
            return int(pr_number), pull_request.get("head", {}).get("sha")

    workflow_run = event.get("workflow_run")
    if workflow_run:
        head_sha = workflow_run.get("head_commit", {}).get("id")
        if not head_sha:
            logging.error("No head commit found in workflow_run payload")
            return None, None
        commit = repo.get_commit(sha=head_sha)
        pulls = commit.get_pulls()
        first_pr = None
        open_pr = None
        for pr in pulls:
            if first_pr is None:
                first_pr = pr
            if getattr(pr, "state", None) == "open":
                open_pr = pr
                break
        selected_pr = open_pr or first_pr
        if selected_pr is not None:
            selected_head = getattr(getattr(selected_pr, "head", None), "sha", None)
            return selected_pr.number, selected_head or head_sha
        logging.error(f"No PR found for hash: {head_sha}")
        return None, head_sha

    logging.error("Unsupported GitHub event payload")
    return None, None


def post_preview_comment(
    github_repository: str,
    token: str,
    pr_number: int,
    deploy_url: str,
    head_sha: Optional[str] = None,
    post_fn=httpx.post,
    timeout: float = DEFAULT_TIMEOUT_SECONDS,
) -> bool:
    """Post preview deployment comment to the PR issue endpoint."""
    display_sha = head_sha or "unknown"
    github_headers = {"Authorization": f"token {token}"}
    url = f"{github_api}/repos/{github_repository}/issues/{pr_number}/comments"
    logging.info(f"Using comments URL: {url}")
    try:
        response = post_fn(
            url,
            headers=github_headers,
            json={"body": f"🚀 Preview for commit {display_sha} at: {deploy_url}"},
            timeout=timeout,
        )
    except httpx.HTTPError as exc:
        logging.error(f"HTTP error posting comment: {exc}")
        return False

    if not (200 <= response.status_code < 300):
        logging.error(
            f"Error posting comment (status {response.status_code}): {response.text}"
        )
        return False
    return True


if __name__ == "__main__":
    logging.basicConfig(level=logging.INFO)
    settings = Settings()
    deploy_url = settings.input_deploy_url.strip()
    if not deploy_url:
        logging.error("input_deploy_url must not be empty")
        sys.exit(1)
    logging.info(
        f"Running for repo={settings.github_repository} event={settings.github_event_name}"
    )
    token = settings.input_token.get_secret_value()
    g = Github(token)
    repo = g.get_repo(settings.github_repository)
    try:
        with settings.github_event_path.open() as event_file:
            event = json.load(event_file)
    except json.JSONDecodeError as e:
        logging.error(f"Error parsing event file: {e}")
        sys.exit(0)
    pr_number, pr_head_sha = get_pr_details(repo, event)
    if not pr_number:
        sys.exit(0)
    if not post_preview_comment(
        settings.github_repository,
        token,
        pr_number,
        deploy_url,
        head_sha=pr_head_sha,
    ):
        sys.exit(1)
    logging.info("Finished")