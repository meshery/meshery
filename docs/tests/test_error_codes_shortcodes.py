"""Regression tests for error-codes reference shortcodes and deep-link handling.

Verifies that:
1. docs/layouts/partials/error-codes/component-meta.html, error-codes-index.html,
   and error-codes-detail.html produce matching section headings and non-empty,
   collision-free anchor IDs for all components in docs/data/errorref/*.json
   (including component types such as 'component' for meshery-operator and
   'controller' for meshsync).
2. Every error entry across docs/data/errorref/*.json receives a unique
   canonical `<component_name>-<code>` cell ID and a unique `-more-info` detail
   row ID (even when multiple codes share an error moniker).
3. docs/static/js/error-code-handler.js resolves and reveals the exact hidden
   detail row for `#<component_name>-<code>` and `#<moniker>-<code>` hashes.
"""

from __future__ import annotations

import json
from pathlib import Path
import re
import subprocess
import unittest


def get_repo_root() -> Path:
    cur = Path(__file__).resolve()
    while cur != cur.parent:
        if (cur / "docs").is_dir() and (cur / ".github").is_dir():
            return cur
        cur = cur.parent
    raise RuntimeError("Could not determine repository root")


def compute_component_meta(component_type: str, component_name: str) -> tuple[str, str]:
    """Mirror docs/layouts/partials/error-codes/component-meta.html semantics."""
    if component_type == "adapter":
        heading = f"Meshery Adapter for {component_name}"
    elif component_type == "client":
        heading = f"Meshery Client for {component_name}"
    elif component_type == "library":
        heading = f"Meshery Library for {component_name}"
    elif component_type == "controller":
        heading = f"Meshery Controller for {component_name}"
    elif component_type == "component":
        heading = component_name.replace("-", " ").title()
    elif component_type and component_name:
        heading = f"{component_name.replace('-', ' ').title()} ({component_type})"
    else:
        heading = (component_name or component_type).replace("-", " ").title()

    # Mirror Hugo's urlize for ASCII component headings.
    anchor = re.sub(r"[^a-z0-9-]+", "-", heading.lower()).strip("-")
    return heading, anchor


class ErrorCodesShortcodesTests(unittest.TestCase):
    def setUp(self) -> None:
        self.root = get_repo_root()
        self.partial_path = (
            self.root / "docs" / "layouts" / "partials" / "error-codes" / "component-meta.html"
        )
        self.index_path = (
            self.root / "docs" / "layouts" / "shortcodes" / "error-codes-index.html"
        )
        self.detail_path = (
            self.root / "docs" / "layouts" / "shortcodes" / "error-codes-detail.html"
        )
        self.handler_path = (
            self.root / "docs" / "static" / "js" / "error-code-handler.js"
        )
        self.errorref_dir = self.root / "docs" / "data" / "errorref"

    def test_shortcodes_delegate_to_shared_component_meta_partial(self) -> None:
        self.assertTrue(self.partial_path.is_file(), f"Missing {self.partial_path}")
        partial_src = self.partial_path.read_text(encoding="utf-8")
        index_src = self.index_path.read_text(encoding="utf-8")
        detail_src = self.detail_path.read_text(encoding="utf-8")

        self.assertIn('partial "error-codes/component-meta.html"', index_src)
        self.assertIn('partial "error-codes/component-meta.html"', detail_src)
        self.assertIn('<a href="#{{ $meta.anchor }}">', index_src)
        self.assertIn('<h2 id="{{ $meta.anchor }}" class="title">{{ $meta.heading }}</h2>', detail_src)

        for required_type in ('"adapter"', '"client"', '"library"', '"controller"', '"component"'):
            self.assertIn(required_type, partial_src)

        self.assertIn('{{ $componentCodeID := printf "%s-%v" ($component.component_name | urlize) $err_code.code }}', detail_src)
        self.assertIn('{{ $legacyCodeID := "" }}', detail_src)
        self.assertIn('<span id="{{ $legacyCodeID }}"></span>', detail_src)
        self.assertIn('<td id="{{ $componentCodeID }}"', detail_src)
        self.assertIn('<button type="button" class="error-details-toggle"', detail_src)
        self.assertIn('aria-expanded="false"', detail_src)
        self.assertIn('aria-controls="{{ $detailsID }}"', detail_src)
        self.assertIn('aria-label="Details for {{ $err_code.name }}-{{ $err_code.code }}"', detail_src)
        self.assertIn('{{ $detailsID := printf "%s-%s-%v-more-info" ($component.component_name | urlize) $err_code.name $err_code.code }}', detail_src)

    def test_all_errorref_exports_have_unique_headings_anchors_and_ids(self) -> None:
        export_files = sorted(self.errorref_dir.glob("*.json"))
        self.assertGreater(len(export_files), 0, "Expected errorref JSON files")

        seen_anchors: dict[str, str] = {}
        seen_code_ids: dict[str, str] = {}
        seen_details_ids: dict[str, str] = {}

        for path in export_files:
            payload = json.loads(path.read_text(encoding="utf-8"))
            export = payload["errors_export"]
            comp_type = export["component_type"]
            comp_name = export["component_name"]

            heading, anchor = compute_component_meta(comp_type, comp_name)
            self.assertTrue(heading, f"Empty heading for {path.name}")
            self.assertTrue(anchor, f"Empty anchor for {path.name}")
            self.assertNotIn(
                anchor,
                seen_anchors,
                f"Anchor collision {anchor!r} between {seen_anchors.get(anchor)} and {path.name}",
            )
            seen_anchors[anchor] = path.name

            for _, err in export["errors"].items():
                code_id = f"{comp_name.lower()}-{err['code']}"
                details_id = f"{comp_name.lower()}-{err['name']}-{err['code']}-more-info"

                self.assertNotIn(
                    code_id,
                    seen_code_ids,
                    f"Code cell ID collision {code_id!r} between {seen_code_ids.get(code_id)} and {path.name}",
                )
                seen_code_ids[code_id] = path.name

                if comp_type in ("adapter", "client", "library"):
                    legacy_id = f"{anchor}-{err['code']}"
                    self.assertNotIn(
                        legacy_id,
                        seen_code_ids,
                        f"Legacy cell ID collision {legacy_id!r} between {seen_code_ids.get(legacy_id)} and {path.name}",
                    )
                    seen_code_ids[legacy_id] = path.name

                self.assertNotIn(
                    details_id,
                    seen_details_ids,
                    f"Details row ID collision {details_id!r} between {seen_details_ids.get(details_id)} and {path.name}",
                )
                seen_details_ids[details_id] = path.name

        self.assertEqual(seen_anchors.get("meshery-operator"), "meshery-operator_errors_export.json")
        self.assertEqual(seen_anchors.get("meshery-server"), "meshery-server_errors_export.json")
        self.assertEqual(seen_anchors.get("meshery-controller-for-meshsync"), "meshsync_errors_export.json")
        self.assertIn("meshery-operator-1001", seen_code_ids)
        self.assertIn("meshsync-1000", seen_code_ids)

    def test_error_code_handler_expands_matching_detail_row(self) -> None:
        node_script = """
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");

const handlerCode = fs.readFileSync(process.argv[1], "utf8");

function makeDom(hashValue) {
  const hiddenRow1 = { id: "mesheryctl-ErrUnauthenticatedCode-1001-more-info", style: { display: "none", visibility: "hidden" } };
  const hiddenRow2 = { id: "mesheryctl-ErrUnauthenticatedCode-1155-more-info", style: { display: "none", visibility: "hidden" } };
  const hiddenOp = { id: "meshery-operator-ErrGetMeshsyncCode-1001-more-info", style: { display: "none", visibility: "hidden" } };
  const hiddenSync = { id: "meshsync-ErrInitConfigCode-1000-more-info", style: { display: "none", visibility: "hidden" } };
  const hiddenCilium = { id: "cilium-ErrInstallCiliumCode-1000-more-info", style: { display: "none", visibility: "hidden" } };

  const tr1 = { id: "ErrUnauthenticatedCode-1001", dataset: { detailsId: hiddenRow1.id }, closest: (s) => (s === "tr" ? tr1 : null) };
  const tr2 = { id: "ErrUnauthenticatedCode-1155", dataset: { detailsId: hiddenRow2.id }, closest: (s) => (s === "tr" ? tr2 : null) };
  const trOp = { id: "ErrGetMeshsyncCode-1001", dataset: { detailsId: hiddenOp.id }, closest: (s) => (s === "tr" ? trOp : null) };
  const trSync = { id: "ErrInitConfigCode-1000", dataset: { detailsId: hiddenSync.id }, closest: (s) => (s === "tr" ? trSync : null) };
  const trCilium = { id: "ErrInstallCiliumCode-1000", dataset: { detailsId: hiddenCilium.id }, closest: (s) => (s === "tr" ? trCilium : null) };

  for (const row of [tr1, tr2, trOp, trSync, trCilium]) {
    const toggle = {
      expanded: "false",
      setAttribute(name, value) {
        assert.strictEqual(name, "aria-expanded");
        this.expanded = value;
      },
    };
    row.querySelector = (selector) => selector === ".error-details-toggle" ? toggle : null;
  }

  const td1 = { id: "mesheryctl-1001", closest: (s) => (s === "tr" ? tr1 : null) };
  const td2 = { id: "mesheryctl-1155", closest: (s) => (s === "tr" ? tr2 : null) };
  const tdOp = { id: "meshery-operator-1001", closest: (s) => (s === "tr" ? trOp : null) };
  const tdSync = { id: "meshsync-1000", closest: (s) => (s === "tr" ? trSync : null) };
  const tdCilium = { id: "cilium-1000", closest: (s) => (s === "tr" ? trCilium : null) };
  const spanLegacyCilium = { id: "meshery-adapter-for-cilium-1000", closest: (s) => (s === "tr" ? trCilium : null) };

  const byId = new Map([
    [hiddenRow1.id, hiddenRow1],
    [hiddenRow2.id, hiddenRow2],
    [hiddenOp.id, hiddenOp],
    [hiddenSync.id, hiddenSync],
    [hiddenCilium.id, hiddenCilium],
    [tr1.id, tr1],
    [tr2.id, tr2],
    [trOp.id, trOp],
    [trSync.id, trSync],
    [trCilium.id, trCilium],
    [td1.id, td1],
    [td2.id, td2],
    [tdOp.id, tdOp],
    [tdSync.id, tdSync],
    [tdCilium.id, tdCilium],
    [spanLegacyCilium.id, spanLegacyCilium],
  ]);

  const listeners = {};
  const sandbox = {
    window: {
      location: { hash: hashValue },
      addEventListener: (ev, fn) => { listeners["win:" + ev] = fn; },
    },
    document: {
      getElementById: (id) => byId.get(id) || null,
      addEventListener: (ev, fn) => { listeners["doc:" + ev] = fn; },
    },
  };
  vm.runInNewContext(handlerCode, sandbox);
  listeners["doc:DOMContentLoaded"]();
  return {
    hiddenRow1, hiddenRow2, hiddenOp, hiddenSync, hiddenCilium,
    button: tr2.querySelector(".error-details-toggle"),
    click: ({ inRow = true, link = false } = {}) => listeners["doc:click"]({
      target: {
        closest(selector) {
          if (selector === "tr[data-details-id]") return inRow ? tr2 : null;
          if (selector === "a") return link ? {} : null;
          return null;
        },
      },
    }),
    hashChange: listeners["win:hashchange"],
  };
}

let res = makeDom("#mesheryctl-1155");
assert.strictEqual(res.hiddenRow2.style.visibility, "visible");
assert.strictEqual(res.hiddenRow1.style.visibility, "hidden");
assert.strictEqual(res.button.expanded, "true");
res.hashChange();
assert.strictEqual(res.button.expanded, "true");
res.click({ inRow: false });
assert.strictEqual(res.button.expanded, "true");
res.click({ link: true });
assert.strictEqual(res.hiddenRow2.style.display, "table-row");
assert.strictEqual(res.button.expanded, "true");
res.click();
assert.strictEqual(res.hiddenRow2.style.display, "none");
assert.strictEqual(res.button.expanded, "false");
res.click();
assert.strictEqual(res.hiddenRow2.style.display, "table-row");
assert.strictEqual(res.button.expanded, "true");

res = makeDom("#meshery-operator-1001");
assert.strictEqual(res.hiddenOp.style.visibility, "visible");
assert.strictEqual(res.hiddenSync.style.visibility, "hidden");

res = makeDom("#meshsync-1000");
assert.strictEqual(res.hiddenSync.style.visibility, "visible");
assert.strictEqual(res.hiddenOp.style.visibility, "hidden");

res = makeDom("#meshery-adapter-for-cilium-1000");
assert.strictEqual(res.hiddenCilium.style.visibility, "visible");
"""
        proc = subprocess.run(
            ["node", "-e", node_script, str(self.handler_path)],
            capture_output=True,
            text=True,
            check=False,
        )
        self.assertEqual(proc.returncode, 0, f"Node check failed:\n{proc.stderr}")


if __name__ == "__main__":
    unittest.main()
