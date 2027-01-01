"""Regression tests for meeting topic selection using Discourse fixtures."""

import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().with_name("fetch_meeting_minutes.sh")


def topic(topic_id, title, date):
    return {
        "id": topic_id,
        "slug": f"topic-{topic_id}",
        "title": title,
        "created_at": f"{date}T12:00:00Z",
    }


class MeetingMinutesSelectionTest(unittest.TestCase):
    def run_archive(self, topics, *, second_page=None, raw_feed=None, expect_error=False):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            feed = {"topics": topics}
            if second_page is not None:
                feed["more_topics_url"] = "/tag/meetings?match_all_tags=true&page=1"
                (root / "second.json").write_text(json.dumps({"topic_list": second_page}))
            if raw_feed is None:
                raw_feed = json.dumps({"topic_list": feed})
            (root / "feed.json").write_text(raw_feed)
            curl = root / "curl"
            curl.write_text(
                '#!/bin/bash\n'
                'url="${!#}"\n'
                'case "$url" in\n'
                '    */tag/meetings.json) cat feed.json ;;\n'
                '    "https://discuss.example.test/tag/meetings.json?match_all_tags=true&page=1") cat second.json ;;\n'
                '    */t/*)\n'
                '        printf "%s\\n" "$url" >> requested-topics\n'
                '        printf "%s\\n" \'{"post_stream":{"posts":[{"cooked":"<p>Notes</p>"}]}}\' ;;\n'
                '    *) exit 1 ;;\n'
                'esac\n'
            )
            curl.chmod(0o755)

            result = subprocess.run(
                ["bash", str(SCRIPT)],
                cwd=root,
                env={**os.environ, "PATH": f"{root}:{os.environ['PATH']}",
                     "DISCOURSE_URL": "https://discuss.example.test"},
                capture_output=True,
                text=True,
                check=False,
            )
            archive = root / ".github/meetings/archive"
            requests = root / "requested-topics"
            urls = requests.read_text().splitlines() if requests.exists() else []
            files = sorted(path.name for path in archive.glob("*.md"))
            if expect_error:
                self.assertNotEqual(result.returncode, 0)
                self.assertTrue(result.stderr)
                self.assertNotIn("No Meshery development", result.stdout)
                self.assertEqual((files, urls), ([], []))
            else:
                self.assertEqual(result.returncode, 0, result.stderr)
            return files, urls, result.stdout

    def test_skips_newer_community_posts_and_archives_newest_matching_topic(self):
        files, urls, _ = self.run_archive([
            topic(8585, "Looking for a MeshMate to help me find my footing", "2026-12-15"),
            topic(8402, "Looking for a MeshMate – LFX Mentorship Applicant", "2026-12-01"),
            topic(2928, "Newcomers call experience and Star Meshery", "2023-06-22"),
            topic(7821, "Meshery Development Meeting | June 24th, 2026", "2026-06-24"),
            topic(7948, "Meshery Development Meeting | August 12th, 2026", "2026-08-12"),
        ])
        self.assertEqual(files, ["2026-08-12-7948.md"])
        self.assertEqual(urls, ["https://discuss.example.test/t/topic-7948/7948.json"])

    def test_recognizes_build_and_release_minutes_and_development_recaps(self):
        titles = [
            "Meshery Build and Release Meeting Minutes | Jan 9th, 2025",
            "Meshery Development Meet September 24th 2025",
            "Meshery Development Meeting October 1st",
            "Meshery Build and Release call Meeting minutes (23rd May 2024)",
            "Meshery Build & Release | March 28th 2024",
            "[Recap] Meshery Development Meeting - August 9th, 2023",
            "Meshery Dev Meeting Minutes (Christmas Eve Edition 2025)",
        ]
        for title in titles:
            with self.subTest(title=title):
                files, _, _ = self.run_archive([topic(1, title, "2026-01-01")])
                self.assertEqual(files, ["2026-01-01-1.md"])

    def test_invalid_feeds_fail_instead_of_reporting_no_meeting(self):
        for raw in ("", "{", "{}", '{"topic_list":{"topics":{}}}'):
            with self.subTest(raw=raw):
                self.run_archive([], raw_feed=raw, expect_error=True)

    def test_invalid_records_fail_even_after_a_valid_meeting(self):
        meeting = topic(1, "Meshery Dev Meeting | May 1", "2026-05-01")
        undated = {k: v for k, v in meeting.items() if k != "created_at"}
        for record in (
            None,
            undated,
            {**meeting, "created_at": None},
            {**meeting, "title": ""},
            {**meeting, "slug": None},
            {**meeting, "id": None},
        ):
            with self.subTest(record=record):
                self.run_archive([meeting], second_page={"topics": [record]}, expect_error=True)

    def test_empty_page_is_a_valid_no_match(self):
        files, urls, stdout = self.run_archive([])
        self.assertEqual((files, urls), ([], []))
        self.assertIn("No Meshery development", stdout)

    def test_follows_pagination_and_compares_creation_times_across_pages(self):
        older = topic(1, "Meshery Development Meeting | May 1", "2026-05-01")
        newer = topic(2, "Meshery Development Meeting | May 8", "2026-05-08")
        other = topic(3, "Looking for a MeshMate", "2026-05-09")
        for first, second in [([other], [newer]), ([older], [newer]), ([newer], [older])]:
            with self.subTest(first=first):
                files, urls, _ = self.run_archive(first, second_page={"topics": second})
                self.assertEqual(files, ["2026-05-08-2.md"])
                self.assertEqual(urls, ["https://discuss.example.test/t/topic-2/2.json"])

    def test_repeated_page_fails_without_archiving_partial_results(self):
        self.run_archive(
            [topic(1, "Meshery Dev Meeting | May 1", "2026-05-01")],
            second_page={"topics": [], "more_topics_url": "/tag/meetings?match_all_tags=true&page=1"},
            expect_error=True,
        )

    def test_compares_fractional_seconds_and_timezone_offsets(self):
        timestamps = [
            "2026-05-01T12:00:00Z",
            "2026-05-01T17:30:00.120+05:30",
            "2026-05-01T08:00:00.169-04:00",
        ]
        topics = [
            {**topic(i, "Meshery Dev Meeting | May 1", "2026-05-01"), "created_at": stamp}
            for i, stamp in enumerate(timestamps, start=1)
        ]
        files, _, _ = self.run_archive(topics)
        self.assertEqual(files, ["2026-05-01-3.md"])

    def test_does_not_fetch_or_write_when_no_topic_matches(self):
        files, urls, stdout = self.run_archive([
            topic(8402, "Looking for a MeshMate – LFX Mentorship Applicant", "2026-12-01"),
            topic(4, "Meshery Development Meeting October planning", "2026-10-10"),
            topic(8107, "How to Present an Issue/PR in a Development Meeting: feedback wanted",
                  "2026-10-09"),
        ])
        self.assertEqual(files, [])
        self.assertEqual(urls, [])
        self.assertIn("No Meshery development or Build & Release meeting notes found", stdout)


if __name__ == "__main__":
    unittest.main()
