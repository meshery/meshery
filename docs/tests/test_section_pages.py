"""Exercise section lists under a docs preview path with real Hugo templates."""

import re
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path


class SectionPagesTest(unittest.TestCase):
    def test_immediate_children(self):
        docs = Path(__file__).resolve().parents[1]
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "hugo.toml").write_text('baseURL = "https://example.org/preview/"')
            layouts = root / "layouts"
            for folder, name in [
                ("shortcodes", "section-pages"),
                ("partials", "section-index"),
                ("partials", "section-children"),
            ]:
                source = docs / "layouts" / folder / f"{name}.html"
                (layouts / folder).mkdir(parents=True, exist_ok=True)
                shutil.copy(source, layouts / folder)
            (layouts / "home.html").write_text("{{ .Content }}")
            (layouts / "section.html").write_text('{{ partial "section-index.html" . }}')
            (layouts / "page.html").write_text("{{ .Content }}")
            content = root / "content"
            content.mkdir()
            (content / "_index.md").write_text(
                '+++\ntitle = "Home"\n+++\n'
                '{{< section-pages section="guide/cli" exclude="other, hidden" >}}\n'
                '{{< section-pages section="missing" >}}\n'
            )
            for path, title, extra in [
                ("guide/_index", "Guide", ""),
                ("guide/cli/_index", "CLI", ""),
                ("guide/cli/nested/_index", "Nested", ""),
                ("guide/cli/nested/item", "Grandchild", ""),
                # Hugo also attaches deeper pages without an intervening _index to CLI.
                ("guide/cli/errors/component/code", "Generated detail", ""),
                ("guide/cli/alpha/index", "Alpha", 'description = "Bundle"\ntoc_hide = true'),
                ("guide/cli/beta", "Beta", "hide_summary = true"),
                ("guide/cli/hidden", "Hidden", ""),
                ("guide/cli/faq", "FAQ", ""),
                ("guide/cli/quick-start", "Start", ""),
                ("guide/cli/private", "Private", "hide_homepage = true"),
                ("guide/cli-extra", "Similar path", ""),
            ]:
                page = content / f"{path}.md"
                page.parent.mkdir(parents=True, exist_ok=True)
                page.write_text(f'+++\ntitle = "{title}"\n{extra}\n+++\n')

            hugo = shutil.which("hugo", path=str(docs / "node_modules/.bin")) or "hugo"
            subprocess.run([hugo, "--quiet"], cwd=root, check=True)
            home = (root / "public/index.html").read_text()
            self.assertEqual(re.findall(r'href="([^"]+)"', home), [
                "/preview/guide/cli/alpha/", "/preview/guide/cli/beta/",
                "/preview/guide/cli/nested/",
            ])
            self.assertIn("Bundle", home)
            self.assertEqual(home.count("No pages found in this section."), 1)
            section = (root / "public/guide/cli/index.html").read_text()
            self.assertIn("Private", section)
            self.assertNotIn("Beta", section)
            self.assertLess(section.index("Nested"), section.index("Alpha"))


if __name__ == "__main__":
    unittest.main()
