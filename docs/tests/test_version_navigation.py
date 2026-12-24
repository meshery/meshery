"""Regression tests for documentation version navigation (Issue #23925),
breadcrumb layout spacing (Issue #23937), and header accessibility.

Verifies that:
1. docs/data/versions.yml only advertises published versions, avoiding 404 links.
2. docs/layouts/partials/header.html does not match root '/' as a prefix for 'latest',
   which erroneously marks 'latest' selected on every page and causes duplicate selected options.
3. docs/assets/scss/_layout.scss provides vertical breathing room between the site header
   and the breadcrumb navigation.
4. docs/layouts/partials/header.html labels the primary navigation landmark and the
   brand home link, and hides the decorative header logo containers from assistive technology.
"""

from html.parser import HTMLParser
from pathlib import Path
import re
import sys

try:
    import pytest

    @pytest.fixture
    def root() -> Path:
        return get_repo_root()
except ImportError:
    pass


def get_repo_root() -> Path:
    cur = Path(__file__).resolve()
    while cur != cur.parent:
        if (cur / "docs").is_dir() and (cur / ".github").is_dir():
            return cur
        cur = cur.parent
    raise RuntimeError("Could not determine repository root")


def test_versions_yaml(root: Path | None = None):
    root = root or get_repo_root()
    versions_file = root / "docs" / "data" / "versions.yml"
    assert versions_file.is_file(), f"Missing {versions_file}"
    content = versions_file.read_text(encoding="utf-8")

    # Parse active (non-commented) versions
    active_versions = []
    for line in content.splitlines():
        line = line.strip()
        if line.startswith("-") and "version:" in line:
            ver = line.split("version:")[1].strip().strip('"').strip("'")
            active_versions.append(ver)

    # v0.8 and v0.9 snapshots are trimmed by GitHub Pages deployment (1GB limit)
    # and must not be advertised as active versions until dedicated hosting is available.
    for trimmed_ver in ("v0.8", "v0.9"):
        assert trimmed_ver not in active_versions, (
            f"{trimmed_ver} is advertised in versions.yml but trimmed during deployment, leading to 404s"
        )


def test_header_version_selection_logic(root: Path | None = None):
    root = root or get_repo_root()
    header_file = root / "docs" / "layouts" / "partials" / "header.html"
    assert header_file.is_file(), f"Missing {header_file}"
    content = header_file.read_text(encoding="utf-8")

    # Ensure the flawed prefix check on '/' is removed:
    # `{{ if or (eq $current $linkUrl) (strings.HasPrefix $current $linkUrl) }}`
    # where $linkUrl evaluates to "/" matches every URL, causing 'latest' to always be selected.
    flawed_pattern = r'strings\.HasPrefix\s+\$current\s+\$linkUrl'
    assert not re.search(flawed_pattern, content), (
        "header.html uses strings.HasPrefix with $linkUrl ('/'), causing 'latest' to be selected on all pages"
    )

    # Ensure distinct version matching is implemented
    assert "activeVersionUrl" in content or "isVersioned" in content or "isSelected" in content, (
        "header.html must distinctly identify the active version without treating '/' as a universal prefix"
    )


def test_breadcrumb_spacing_in_layout(root: Path | None = None):
    root = root or get_repo_root()
    layout_file = root / "docs" / "assets" / "scss" / "_layout.scss"
    assert layout_file.is_file(), f"Missing {layout_file}"
    content = layout_file.read_text(encoding="utf-8")

    # The breadcrumb navigation must not have zero margin, which causes it
    # to sit flush against the fixed site header (Issue #23937).
    match = re.search(r'\.breadcrumb\s*\{([^}]+)\}', content)
    assert match, "Could not find .breadcrumb rule in _layout.scss"
    rule_body = match.group(1)

    # Determine effective top margin by evaluating declarations in order.
    # A positive shorthand margin (first value) sets the top margin, while a subsequent
    # margin-top overrides it (and vice-versa).
    effective_top_margin: float | None = None
    decl_pattern = re.compile(r'(?:^|;)\s*(margin(?:-top)?)\s*:\s*([^;]+)', re.MULTILINE)
    for match_decl in decl_pattern.finditer(rule_body):
        val_str = match_decl.group(2).strip()
        parts = val_str.split()
        if not parts:
            continue
        first_token = parts[0]
        num_match = re.match(r'^(-?\d+(?:\.\d+)?|\.\d+)', first_token)
        if num_match:
            effective_top_margin = float(num_match.group(1))

    assert effective_top_margin is not None, (
        "Could not parse effective margin or margin-top declaration in .breadcrumb rule"
    )
    assert effective_top_margin > 0, (
        f".breadcrumb in _layout.scss must specify a positive top margin, but effective value is {effective_top_margin}"
    )


_VOID_TAGS = frozenset({
    "area", "base", "br", "col", "embed", "hr", "img", "input",
    "link", "meta", "param", "source", "track", "wbr",
})


def _check_header_accessibility(content: str) -> None:
    sanitized = re.sub(r"\{\{.*?\}\}", "HUGO_EXPR", content, flags=re.DOTALL)

    class HeaderParser(HTMLParser):
        def __init__(self) -> None:
            super().__init__()
            self.nav_labels: list[str] = []
            self.nav_hidden = False
            self.brand_labels: list[str] = []
            self.brand_hidden = False
            self.logo_hidden: dict[str, bool] = {}
            self._brand_depth = 0
            self._hidden_depth = 0
            self._stack: list[tuple[str, bool, bool]] = []

        def handle_starttag(self, tag: str, attrs: list[tuple[str, str | None]]) -> None:
            attr_map = {k.lower(): (v or "") for k, v in attrs}
            classes = set(attr_map.get("class", "").split())
            is_brand = tag == "a" and "navbar-brand" in classes
            is_hidden = attr_map.get("aria-hidden", "").strip().lower() == "true"

            if tag == "nav" and "navbar" in classes:
                self.nav_labels.append(attr_map.get("aria-label", "").strip())
                self.nav_hidden = self.nav_hidden or is_hidden or self._hidden_depth > 0
            if is_brand:
                self.brand_labels.append(attr_map.get("aria-label", "").strip())
                self.brand_hidden = self.brand_hidden or is_hidden or self._hidden_depth > 0
            if self._brand_depth > 0:
                for cls in ("navbar-logo", "mobile"):
                    if cls in classes:
                        self.logo_hidden[cls] = is_hidden or self._hidden_depth > 0

            if tag in _VOID_TAGS:
                return
            self._stack.append((tag, is_brand, is_hidden))
            if is_brand:
                self._brand_depth += 1
            if is_hidden:
                self._hidden_depth += 1

        def handle_endtag(self, tag: str) -> None:
            if not any(open_tag == tag for open_tag, _, _ in self._stack):
                return
            while self._stack:
                open_tag, was_brand, was_hidden = self._stack.pop()
                if was_brand:
                    self._brand_depth -= 1
                if was_hidden:
                    self._hidden_depth -= 1
                if open_tag == tag:
                    break

    parser = HeaderParser()
    parser.feed(sanitized)

    assert len(parser.nav_labels) == 1, (
        f"Expected one primary <nav class='... navbar'> in header.html, found {len(parser.nav_labels)}"
    )
    nav_label = parser.nav_labels[0]
    assert not parser.nav_hidden, "header.html primary <nav> must not be hidden with aria-hidden"
    assert nav_label, "header.html primary <nav> must have a non-empty aria-label"
    assert "navigation" not in nav_label.lower(), (
        f"header.html <nav> aria-label {nav_label!r} should not repeat the landmark role 'navigation'"
    )

    assert len(parser.brand_labels) == 1, (
        f"Expected one <a class='navbar-brand'> in header.html, found {len(parser.brand_labels)}"
    )
    assert not parser.brand_hidden, "header.html <a class='navbar-brand'> must not be hidden with aria-hidden"
    assert parser.brand_labels[0], (
        "header.html <a class='navbar-brand'> must have a non-empty aria-label"
    )

    for logo_cls in ("navbar-logo", "mobile"):
        assert logo_cls in parser.logo_hidden, (
            f"Expected .{logo_cls} inside <a class='navbar-brand'> in header.html"
        )
        assert parser.logo_hidden[logo_cls], (
            f"header.html .{logo_cls} inside <a class='navbar-brand'> must be hidden with aria-hidden='true'"
        )


def test_header_brand_and_nav_accessibility(root: Path | None = None):
    root = root or get_repo_root()
    header_file = root / "docs" / "layouts" / "partials" / "header.html"
    assert header_file.is_file(), f"Missing {header_file}"
    _check_header_accessibility(header_file.read_text(encoding="utf-8"))


def _check_decorative_icons(content: str, label: str, expected_count: int) -> None:
    sanitized = re.sub(r"\{\{/\*.*?\*/\}\}", "", content, flags=re.DOTALL)
    sanitized = re.sub(r"\{\{.*?\}\}", "HUGO_EXPR", sanitized, flags=re.DOTALL)

    class IconParser(HTMLParser):
        def __init__(self) -> None:
            super().__init__()
            self.total = 0
            self.unhidden = 0

        def handle_starttag(self, tag: str, attrs: list[tuple[str, str | None]]) -> None:
            if tag != "i":
                return
            self.total += 1
            attr_map = {k.lower(): (v or "") for k, v in attrs}
            if attr_map.get("aria-hidden", "").strip().lower() != "true":
                self.unhidden += 1

    parser = IconParser()
    parser.feed(sanitized)

    assert parser.total == expected_count, (
        f"Expected {expected_count} <i> icon(s) in {label}, found {parser.total}"
    )
    assert parser.unhidden == 0, (
        f"Found {parser.unhidden} <i> icon(s) without aria-hidden='true' in {label}"
    )


def test_decorative_icons_hidden(root: Path | None = None):
    root = root or get_repo_root()
    targets = [
        ("docs/layouts/partials/page-meta-links.html", 4),
        ("docs/layouts/partials/sidebar-nav-tree.html", 2),
    ]
    for rel_path, expected_count in targets:
        target = root / rel_path
        assert target.is_file(), f"Missing {target}"
        _check_decorative_icons(target.read_text(encoding="utf-8"), rel_path, expected_count)


def main():
    root = get_repo_root()
    test_versions_yaml(root)
    test_header_version_selection_logic(root)
    test_breadcrumb_spacing_in_layout(root)
    test_header_brand_and_nav_accessibility(root)
    test_decorative_icons_hidden(root)
    print("All version navigation and layout regression tests passed!")


if __name__ == "__main__":
    try:
        main()
    except AssertionError as exc:
        print(f"FAILED: {exc}", file=sys.stderr)
        sys.exit(1)
