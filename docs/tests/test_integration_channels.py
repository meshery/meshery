"""Render the integration shortcode with mixed Edge and Stable histories."""

import shutil
import subprocess
import tempfile
import unittest
from html.parser import HTMLParser
from pathlib import Path


class ChannelRows(HTMLParser):
    def __init__(self):
        super().__init__()
        self.rows = []

    def handle_starttag(self, tag, attrs):
        classes = dict(attrs).get("class", "").split()
        if tag == "tr" and "test-details" in classes:
            self.rows.append([name for name in classes if name in ("edge", "stable")])


@unittest.skipUnless(shutil.which("hugo"), "requires Hugo")
class IntegrationChannelsTest(unittest.TestCase):
    def test_latest_edge_survives_newer_stable_run(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            runs = root / "content/project/compatibility"
            runs.mkdir(parents=True)
            layouts = root / "layouts"
            source = Path(__file__).resolve().parents[1] / "layouts"
            for template in ("shortcodes/integration-tests.html", "partials/channel-filters.html"):
                target = layouts / template
                target.parent.mkdir(parents=True, exist_ok=True)
                shutil.copy(source / template, target)
            (root / "hugo.toml").write_text('baseURL = "https://example.org/"')
            (layouts / "index.html").write_text("{{ .Content }}")
            (root / "content/_index.md").write_text("---\ntitle: Results\n---\n{{< integration-tests >}}")
            for day, version in enumerate(["edge", "edge", "v1.0.0"], 1):
                (runs / f"{day}.md").write_text(
                    "---\nmeshery-component: example\nservice-mesh: demo\n"
                    f"meshery-component-version: {version}\n"
                    f'timestamp: "2026-01-0{day}"\n---\n'
                )
            subprocess.run(["hugo", "--cacheDir", str(root / "cache")],
                           cwd=root, check=True)
            html = (root / "public/index.html").read_text()
            parser = ChannelRows()
            parser.feed(html)
            self.assertCountEqual(parser.rows, [["edge"], ["stable"]])
            self.assertIn("2026-01-03", html)
            self.assertIn("2026-01-02", html)
            self.assertNotIn("2026-01-01", html)
