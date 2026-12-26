"""Render the integration shortcode with mixed Edge and Stable histories."""

import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path


@unittest.skipUnless(shutil.which("hugo"), "requires Hugo")
class IntegrationChannelsTest(unittest.TestCase):
    def test_latest_edge_survives_newer_stable_run(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            runs = root / "content/project/compatibility"
            runs.mkdir(parents=True)
            layouts = root / "layouts"
            (layouts / "shortcodes").mkdir(parents=True)
            shortcode = Path(__file__).resolve().parents[1] / "layouts/shortcodes/integration-tests.html"
            shutil.copy(shortcode, layouts / "shortcodes")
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
            self.assertIn("2026-01-03", html)
            self.assertIn("2026-01-02", html)
            self.assertNotIn("2026-01-01", html)
