import { test } from "node:test";
import assert from "node:assert/strict";
import { summarizeCapabilities } from "../lib/capabilities.mjs";

const labelOf = (feature) => summarizeCapabilities([{ feature }])[0]?.label;

// Every Feature constant in server/models/providers.go.
const SERVER_FEATURES = [
  "sync-prefs", "persist-results", "persist-result", "persist-smi-results", "persist-metrics",
  "persist-events", "get-events", "events-summary", "persist-smp-test-profile",
  "persist-meshery-patterns", "persist-meshery-pattern-resources", "persist-meshery-filters",
  "persist-meshery-applications", "persist-performance-profiles", "persist-schedules",
  "meshery-patterns-catalog", "meshery-filters-catalog", "clone-meshery-patterns",
  "clone-meshery-filters", "share-designs", "share-filters", "persist-connection",
  "persist-credentials", "users-profile", "users-identity", "users-keys", "organizations",
  "environments", "workspaces", "persist-anonymous-user",
];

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
