"""Render the real pagination partial against a small Hugo content tree."""

import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path


class PaginationTest(unittest.TestCase):
    def test_section_boundaries(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "hugo.toml").write_text('baseURL = "https://example.org/"')
            layouts = root / "layouts"
            (layouts / "partials").mkdir(parents=True)
            docs = Path(__file__).resolve().parents[1]
            for name in ("pagination.html", "section-children.html"):
                shutil.copy(docs / "layouts/partials" / name, layouts / "partials")
            for layout in ("single", "section"):
                (layouts / f"{layout}.html").write_text('{{ partial "pagination.html" . }}')
            for path, title in [
                ("guide/_index", "Guide"), ("guide/a", "Alpha"), ("guide/b", "Beta"),
                ("reference/_index", "Reference"), ("reference/api", "API"),
                ("reference/nested/_index", "Nested"), ("reference/nested/item", "Item"),
                ("standalone", "Standalone"),
            ]:
                page = root / "content" / f"{path}.md"
                page.parent.mkdir(parents=True, exist_ok=True)
                page.write_text(f'+++\ntitle = "{title}"\n+++\n')
            (root / "content/guide/z.md").write_text('+++\ntitle = "Zulu"\nweight = -1\n+++\n')
            (root / "content/guide/c.md").write_text('+++\ntitle = "Charlie"\ntoc_hide = true\n+++\n')
            hugo = shutil.which("hugo", path=str(docs / "node_modules/.bin")) or "hugo"
            subprocess.run([hugo, "--quiet"], cwd=root, check=True)
            first = (root / "public/guide/z/index.html").read_text(encoding="utf-8")
            self.assertIn('href="/guide/" rel="prev"', first)
            self.assertIn('href="/guide/a/" rel="next"', first)
            end = (root / "public/guide/b/index.html").read_text(encoding="utf-8")
            self.assertIn('href="/reference/" rel="next"', end)
            self.assertIn('class="toc-label">Next section<', end)
            self.assertIn('class="toc-label">Previous<', end)
            nested = (root / "public/reference/api/index.html").read_text(encoding="utf-8")
            self.assertIn('href="/reference/nested/" rel="next"', nested)
            self.assertIn('class="toc-label">Next section<', nested)
            last = (root / "public/reference/nested/item/index.html").read_text(encoding="utf-8")
            self.assertIn('href="/standalone/" rel="next"', last)
            self.assertIn('class="toc-label">Next<', last)
            start = (root / "public/reference/index.html").read_text(encoding="utf-8")
            self.assertIn('href="/guide/b/" rel="prev"', start)
            self.assertIn("Previous section · Guide", start)
            self.assertIn('class="toc-label">Next<', start)


if __name__ == "__main__":
    unittest.main()
