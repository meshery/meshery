"""Check that model pages link to icons Hugo publishes."""

import re
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path
from urllib.parse import unquote

MODELS = "extensions/models"


class ModelIconsTest(unittest.TestCase):
    def test_icon_urls_are_published(self):
        docs = Path(__file__).resolve().parents[1]
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "hugo.toml").write_text('baseURL = "https://example.org/preview/"')
            partials = root / "layouts/partials"
            for name in ("models/single.html", "partials/models/icon-url.html"):
                target = root / "layouts" / name
                target.parent.mkdir(parents=True, exist_ok=True)
                shutil.copy(docs / "layouts" / name, target)
            # The rest of the page does not affect icons.
            (partials / "integration").mkdir()
            for name in ("integration/models-components", "integration/meshery-registry", "suggested-reading"):
                (partials / f"{name}.html").write_text("")
            (partials / "models/related.html").write_text("{{ return dict }}")
            (root / "layouts/baseof.html").write_text('{{ block "main" . }}{{ end }}')

            # Front matter paths come with and without a leading slash.
            models = {"agent-(opa)": "/", "plain": ""}
            for model, slash in models.items():
                page = root / "content" / MODELS / model
                icons = [f"icons/color/{model}-color.svg"]
                icons += [f"components/assign/icons/{color}/assign-{color}.svg" for color in ("color", "white")]
                for icon in icons:
                    (page / icon).parent.mkdir(parents=True)
                    (page / icon).write_text("<svg/>")
                image, color, white = (f"{slash}{MODELS}/{model}/{icon}" for icon in icons)
                (page / "index.md").write_text(
                    f"---\ntitle: {model}\ntype: models\nimage: {image}\n"
                    f"components:\n- name: assign\n  colorIcon: {color}\n  whiteIcon: {white}\n"
                    # These two have to use the model icon.
                    f"- name: no-file\n  colorIcon: {color}.missing\n  whiteIcon: {white}.missing\n"
                    "- name: not-set\n---\n"
                )

            hugo = shutil.which("hugo", path=str(docs / "node_modules/.bin")) or "hugo"
            subprocess.run([hugo, "--quiet"], cwd=root, check=True)
            for model in ("agent-opa", "plain"):
                html = (root / "public" / MODELS / model / "index.html").read_text().replace("\\/", "/")
                urls = re.findall(r"""(?:src|data-logo-for-\w+)="([^"]+)"|fallbackSrc = '([^']+)'""", html)
                urls = [unquote("".join(match)) for match in urls]
                # Three per component, then the fallback, which is the model icon.
                self.assertEqual(10, len(urls))
                self.assertEqual([urls[-1]] * 6, urls[3:9])
                for url in urls:
                    with self.subTest(url=url):
                        self.assertTrue(url.startswith("/preview/"))
                        self.assertTrue((root / "public" / url.removeprefix("/preview/")).is_file())


if __name__ == "__main__":
    unittest.main()
