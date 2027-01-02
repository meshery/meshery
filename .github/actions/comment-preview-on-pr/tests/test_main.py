import importlib.util
import sys
import types
import unittest
from pathlib import Path
from types import SimpleNamespace


def _install_dependency_stubs():
    try:
        import httpx  # noqa: F401
    except Exception:
        httpx_mod = types.ModuleType("httpx")

        class HTTPError(Exception):
            pass

        httpx_mod.HTTPError = HTTPError
        httpx_mod.post = lambda *args, **kwargs: None
        sys.modules["httpx"] = httpx_mod

    try:
        from github import Github  # noqa: F401
    except Exception:
        github_mod = types.ModuleType("github")
        github_mod.Github = object
        sys.modules["github"] = github_mod

    try:
        from pydantic import BaseSettings, SecretStr  # noqa: F401
    except Exception:
        pydantic_mod = types.ModuleType("pydantic")

        class BaseSettings:
            pass

        class SecretStr:
            pass

        pydantic_mod.BaseSettings = BaseSettings
        pydantic_mod.SecretStr = SecretStr
        sys.modules["pydantic"] = pydantic_mod


_install_dependency_stubs()

MAIN_PATH = Path(__file__).resolve().parents[1] / "app" / "main.py"
SPEC = importlib.util.spec_from_file_location("comment_preview_main", MAIN_PATH)
comment_preview_main = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(comment_preview_main)


class CommentPreviewTest(unittest.TestCase):
    def test_pull_request_event_extracts_number_and_sha(self):
        event = {
            "number": 42,
            "pull_request": {"number": 42, "head": {"sha": "abc1234"}},
        }
        pr_number, sha = comment_preview_main.get_pr_details(None, event)
        self.assertEqual((pr_number, sha), (42, "abc1234"))

    def test_workflow_run_prefers_open_pr_over_closed_pr(self):
        closed_pr = SimpleNamespace(
            number=10, state="closed", head=SimpleNamespace(sha="oldsha")
        )
        open_pr = SimpleNamespace(
            number=11, state="open", head=SimpleNamespace(sha="newsha")
        )
        commit = SimpleNamespace(get_pulls=lambda: [closed_pr, open_pr])
        repo = SimpleNamespace(get_commit=lambda sha: commit)

        pr_number, sha = comment_preview_main.get_pr_details(
            repo, {"workflow_run": {"head_commit": {"id": "headsha"}}}
        )
        self.assertEqual((pr_number, sha), (11, "newsha"))

    def test_workflow_run_with_only_closed_pr_returns_none(self):
        closed_pr = SimpleNamespace(
            number=10, state="closed", head=SimpleNamespace(sha="oldsha")
        )
        commit = SimpleNamespace(get_pulls=lambda: [closed_pr])
        repo = SimpleNamespace(get_commit=lambda sha: commit)

        pr_number, sha = comment_preview_main.get_pr_details(
            repo, {"workflow_run": {"head_commit": {"id": "headsha"}}}
        )
        self.assertIsNone(pr_number)
        self.assertEqual(sha, "headsha")

    def test_workflow_run_without_head_commit_returns_none(self):
        pr_number, sha = comment_preview_main.get_pr_details(
            None, {"workflow_run": {"head_commit": {}}}
        )
        self.assertIsNone(pr_number)
        self.assertIsNone(sha)

    def test_post_preview_comment_rejects_300_and_passes_timeout(self):
        calls = []

        def fake_post(url, headers=None, json=None, timeout=None):
            calls.append((url, headers, json, timeout))
            return SimpleNamespace(status_code=300, text="Multiple Choices")

        ok = comment_preview_main.post_preview_comment(
            "meshery/meshery",
            "tok",
            99,
            "https://preview.example.com",
            head_sha="deadbeef",
            post_fn=fake_post,
            timeout=15.0,
        )
        self.assertFalse(ok)
        self.assertEqual(len(calls), 1)
        self.assertEqual(calls[0][3], 15.0)
        self.assertIn("deadbeef", calls[0][2]["body"])

    def test_post_preview_comment_accepts_201_and_handles_http_error(self):
        def ok_post(*args, **kwargs):
            return SimpleNamespace(status_code=201, text="Created")

        self.assertTrue(
            comment_preview_main.post_preview_comment(
                "meshery/meshery",
                "tok",
                99,
                "https://preview.example.com",
                post_fn=ok_post,
            )
        )

        def err_post(*args, **kwargs):
            raise comment_preview_main.httpx.HTTPError("timed out")

        self.assertFalse(
            comment_preview_main.post_preview_comment(
                "meshery/meshery",
                "tok",
                99,
                "https://preview.example.com",
                post_fn=err_post,
            )
        )


if __name__ == "__main__":
    unittest.main()
