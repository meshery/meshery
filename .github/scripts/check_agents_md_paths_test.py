"""Tests for the AGENTS.md path check."""

from pathlib import Path
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
from check_agents_md_paths import (  # noqa: E402
    REPO_ROOT,
    check_document,
    collect_references,
    missing_references,
)


class AgentsMdPathCheckTest(unittest.TestCase):
    def setUp(self) -> None:
        self._tmp = tempfile.TemporaryDirectory()
        self.root = Path(self._tmp.name)
        self.addCleanup(self._tmp.cleanup)

    def _write(self, relative: str, content: str = "") -> None:
        target = self.root / relative
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(content, encoding="utf-8")

    def _missing(self, text: str) -> list[tuple[str, int, str]]:
        return [
            (reference.path, reference.line, reference.kind)
            for reference in missing_references(text, self.root)
        ]

    def test_live_repository_document_passes(self) -> None:
        self.assertEqual(check_document(REPO_ROOT / "AGENTS.md", REPO_ROOT), [])

    def test_reports_missing_inline_code_path(self) -> None:
        self._write("server/models/providers.go")
        text = (
            "line one\n"
            "- **Providers:** interface in `server/models/providers.go`.\n"
            "- **GraphQL:** `server/internal/graphql/schema/schema.graphql`.\n"
        )
        self.assertEqual(
            self._missing(text),
            [("server/internal/graphql/schema/schema.graphql", 3, "code")],
        )

    def test_reports_missing_relative_markdown_link(self) -> None:
        self._write("docs/exists.md")
        text = "[ok](./docs/exists.md#anchor)\n[missing](./docs/missing.md#frag)\n"
        self.assertEqual(self._missing(text), [("docs/missing.md", 2, "link")])

    def test_reports_missing_titled_markdown_link(self) -> None:
        for title in ('"Policy"', "'Policy'", "(Policy)"):
            with self.subTest(title=title):
                text = f'[Policy](./MISSING.md {title})\n'
                self.assertEqual(
                    self._missing(text),
                    [("MISSING.md", 1, "link")],
                )

    def test_accepts_angle_delimited_markdown_link(self) -> None:
        self._write("SECURITY.md")
        self.assertEqual(self._missing("[Policy](<./SECURITY.md>)\n"), [])
        self.assertEqual(
            self._missing("[Gone](<./GONE.md>)\n"),
            [("GONE.md", 1, "link")],
        )

    def test_ignores_non_repository_targets(self) -> None:
        self._write("docs/example")
        text = (
            "[external](https://example.com) [anchor](#section) "
            "[mail](mailto:a@b.c)\n"
            "`docs/**` `.github/workflows/*.{yml,yaml}` "
            "`.github/workflows/<file>`\n"
            "`ui/node_modules/@meshery/schemas/dist/mesheryApi.js` "
            "`ui/tsconfig.tsbuildinfo`\n"
            "`make golangci` `git commit -s` `docs/example` "
            "`LICENSE` `Makefile`\n"
        )
        self.assertEqual(self._missing(text), [])

    def test_resolves_module_references(self) -> None:
        self._write("ui/rtk-query/utils.ts")
        self.assertEqual(self._missing("`ui/rtk-query/utils`"), [])

    def test_markdown_links_require_exact_target(self) -> None:
        self._write("ui/rtk-query/utils.ts")
        self.assertEqual(
            self._missing("[utils](./ui/rtk-query/utils)\n"),
            [("ui/rtk-query/utils", 1, "link")],
        )

    def test_requires_directories_for_trailing_slash(self) -> None:
        self.assertEqual(
            self._missing("`server/missing/`"),
            [("server/missing/", 1, "code")],
        )
        self._write("server/missing/file.txt", "x")
        self.assertEqual(self._missing("`server/missing/`"), [])

    def test_collects_line_and_kind(self) -> None:
        references = collect_references("[x](./a.md)\n`server/a.go`\n")
        self.assertEqual(
            [
                (reference.path, reference.line, reference.kind)
                for reference in references
            ],
            [("a.md", 1, "link"), ("server/a.go", 2, "code")],
        )


if __name__ == "__main__":
    unittest.main()
