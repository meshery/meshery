#!/usr/bin/env python3
"""End-to-end tests for .github/scripts/fetch_meeting_minutes.sh."""

from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import subprocess
import tempfile
import threading
import unittest

SCRIPT_PATH = Path(__file__).resolve().with_name("fetch_meeting_minutes.sh")


class _MockDiscourseServer:
    def __init__(self, routes: dict[str, tuple[int, object]]) -> None:
        self.routes = routes
        self.server = ThreadingHTTPServer(("127.0.0.1", 0), self._make_handler())
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)

    def _make_handler(self):
        routes = self.routes

        class Handler(BaseHTTPRequestHandler):
            def do_GET(self) -> None:
                if self.path not in routes:
                    self.send_response(404)
                    self.end_headers()
                    return
                status, payload = routes[self.path]
                body = payload.encode("utf-8") if isinstance(payload, str) else json.dumps(payload).encode("utf-8")
                self.send_response(status)
                self.send_header("Content-Type", "application/json" if not isinstance(payload, str) else "text/html")
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

            def log_message(self, format: str, *args) -> None:
                return

        return Handler

    @property
    def base_url(self) -> str:
        host, port = self.server.server_address
        return f"http://{host}:{port}"

    def __enter__(self) -> "_MockDiscourseServer":
        self.thread.start()
        return self

    def __exit__(self, exc_type, exc, tb) -> None:
        self.server.shutdown()
        self.server.server_close()
        self.thread.join(timeout=5)


def run_fetch_script(workdir: Path, discourse_url: str) -> subprocess.CompletedProcess[str]:
    env = os.environ.copy()
    for key in ("http_proxy", "https_proxy", "HTTP_PROXY", "HTTPS_PROXY", "all_proxy", "ALL_PROXY"):
        env.pop(key, None)
    env["NO_PROXY"] = "127.0.0.1,localhost"
    env["DISCOURSE_URL"] = discourse_url
    return subprocess.run(
        ["bash", str(SCRIPT_PATH)],
        cwd=workdir,
        env=env,
        capture_output=True,
        text=True,
        check=False,
    )


class FetchMeetingMinutesTest(unittest.TestCase):
    def test_selects_newest_unpinned_topic_over_bumped_and_pinned_topics(self) -> None:
        routes = {
            "/tag/meetings.json": (
                200,
                {
                    "topic_list": {
                        "topics": [
                            {
                                "id": 100,
                                "slug": "pinned-guide",
                                "title": "Pinned Guide",
                                "pinned": True,
                                "created_at": "2026-12-10T00:00:00Z",
                            },
                            {
                                "id": 2928,
                                "slug": "old-bumped-topic",
                                "title": "Old Bumped Topic",
                                "pinned": False,
                                "created_at": "2023-06-22T12:52:08Z",
                            },
                            {
                                "id": 8402,
                                "slug": "latest-dev-call",
                                "title": "Meshery Dev Call",
                                "pinned": False,
                                "created_at": "2026-12-01T20:58:26Z",
                            },
                        ]
                    }
                },
            ),
            "/t/latest-dev-call/8402.json": (
                200,
                {"post_stream": {"posts": [{"cooked": "<p>Latest notes</p>"}]}},
            ),
        }

        with tempfile.TemporaryDirectory() as tmpdir, _MockDiscourseServer(routes) as srv:
            work = Path(tmpdir)
            result = run_fetch_script(work, srv.base_url + "/")
            self.assertEqual(result.returncode, 0, result.stderr)

            archive_files = list((work / ".github/meetings/archive").glob("*.md"))
            self.assertEqual([p.name for p in archive_files], ["2026-12-01-8402.md"])
            content = archive_files[0].read_text(encoding="utf-8")
            self.assertIn("# Meshery Dev Call", content)
            self.assertIn(f"**Source:** {srv.base_url}/t/latest-dev-call/8402", content)
            self.assertIn("<p>Latest notes</p>", content)

            # Re-running with identical content leaves the output untouched.
            second = run_fetch_script(work, srv.base_url)
            self.assertEqual(second.returncode, 0, second.stderr)
            self.assertIn("already exist and are up to date", second.stdout)

    def test_ignores_html_or_invalid_topic_metadata_without_writing_archive(self) -> None:
        routes = {
            "/tag/meetings.json": (
                200,
                {
                    "topic_list": {
                        "topics": [
                            {
                                "id": "not-a-number",
                                "slug": "../bad-slug",
                                "title": "Invalid Topic",
                                "pinned": False,
                                "created_at": "invalid-date",
                            }
                        ]
                    }
                },
            ),
        }

        with tempfile.TemporaryDirectory() as tmpdir, _MockDiscourseServer(routes) as srv:
            work = Path(tmpdir)
            result = run_fetch_script(work, srv.base_url)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertIn("Invalid or missing topic ID", result.stdout)
            self.assertEqual(list((work / ".github/meetings/archive").glob("*.md")), [])

    def test_rejects_html_payload_gracefully(self) -> None:
        routes = {
            "/tag/meetings.json": (200, "<html><body>Maintenance</body></html>"),
        }

        with tempfile.TemporaryDirectory() as tmpdir, _MockDiscourseServer(routes) as srv:
            work = Path(tmpdir)
            result = run_fetch_script(work, srv.base_url)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertIn("did not contain a valid .topic_list.topics array", result.stdout)
            self.assertEqual(list((work / ".github/meetings/archive").glob("*.md")), [])


if __name__ == "__main__":
    unittest.main()
