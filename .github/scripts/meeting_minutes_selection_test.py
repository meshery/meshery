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
    def run_archive(self, topics):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "feed.json").write_text(json.dumps({"topic_list": {"topics": topics}}))
            curl = root / "curl"
            curl.write_text(
                '#!/bin/bash\n'
                'url="${!#}"\n'
                'case "$url" in\n'
                '    */tag/meetings.json) cat feed.json ;;\n'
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
                check=True,
            )
            archive = root / ".github/meetings/archive"
            requests = root / "requested-topics"
            urls = requests.read_text().splitlines() if requests.exists() else []
            return sorted(path.name for path in archive.glob("*.md")), urls, result.stdout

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
            "Meshery Build & Release | March 28th 2024",
            "[Recap] Meshery Development Meeting - August 9th, 2023",
            "Meshery Dev Meeting Minutes (Christmas Eve Edition 2025)",
        ]
        for title in titles:
            with self.subTest(title=title):
                files, _, _ = self.run_archive([topic(1, title, "2026-01-01")])
                self.assertEqual(files, ["2026-01-01-1.md"])

    def test_does_not_fetch_or_write_when_no_topic_matches(self):
        files, urls, stdout = self.run_archive([
            topic(8402, "Looking for a MeshMate – LFX Mentorship Applicant", "2026-12-01"),
            topic(8107, "How to Present an Issue/PR in a Development Meeting: feedback wanted",
                  "2026-10-09"),
        ])
        self.assertEqual(files, [])
        self.assertEqual(urls, [])
        self.assertIn("No Meshery development or Build & Release meeting notes found", stdout)


if __name__ == "__main__":
    unittest.main()
