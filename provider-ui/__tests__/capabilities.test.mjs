import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { summarizeCapabilities } from "../lib/capabilities.mjs";

const labelOf = (feature) => summarizeCapabilities([{ feature }])[0]?.label;

// Read the Feature constants from the server source, so a feature added there
// without a category here fails this test instead of landing in "Other".
const providersGo = readFileSync(
  new URL("../../server/models/providers.go", import.meta.url),
  "utf8",
);
const SERVER_FEATURES = [
  ...providersGo.matchAll(/^\s*[A-Za-z]\w*\s+Feature\s*=\s*"([^"]+)"/gm),
].map((match) => match[1]);

test("the server feature list is read from providers.go", () => {
  assert.ok(SERVER_FEATURES.length >= 30, `found only ${SERVER_FEATURES.length} features`);
  assert.ok(SERVER_FEATURES.includes("sync-prefs"));
  assert.ok(SERVER_FEATURES.includes("persist-anonymous-user"));
});

test("every feature Meshery Server defines has a known category", () => {
  const uncategorized = SERVER_FEATURES.filter((feature) => labelOf(feature) === "Other");
  assert.deepEqual(uncategorized, []);
});

test("features defined by Meshery Server map to their category", () => {
  const expected = {
    "persist-anonymous-user": "Identity",
    "users-profile": "Identity",
    organizations: "Identity",
    workspaces: "Workspaces",
    "meshery-patterns-catalog": "Catalog",
    "persist-meshery-applications": "Content",
    "persist-meshery-pattern-resources": "Content",
    "share-filters": "Content",
    "share-designs": "Content",
    "persist-smi-results": "Performance",
    "persist-results": "Performance",
    "persist-credentials": "Connections",
    "persist-events": "Events",
    "get-events": "Events",
    "events-summary": "Events",
    "sync-prefs": "Sync",
  };
  for (const [feature, label] of Object.entries(expected)) {
    assert.equal(labelOf(feature), label, feature);
  }
});

test("unknown features are still counted under Other", () => {
  assert.deepEqual(summarizeCapabilities([{ feature: "brand-new-thing" }, { feature: "" }, {}]), [
    { label: "Other", count: 1 },
  ]);
});

test("counts are grouped and returned in category order", () => {
  assert.deepEqual(
    summarizeCapabilities([
      { feature: "sync-prefs" },
      { feature: "brand-new-thing" },
      { feature: "users-profile" },
      { feature: "organizations" },
      { feature: "get-events" },
    ]),
    [
      { label: "Identity", count: 2 },
      { label: "Events", count: 1 },
      { label: "Sync", count: 1 },
      { label: "Other", count: 1 },
    ],
  );
});

test("missing or empty capabilities summarize to nothing", () => {
  assert.deepEqual(summarizeCapabilities(undefined), []);
  assert.deepEqual(summarizeCapabilities(null), []);
  assert.deepEqual(summarizeCapabilities([]), []);
});
