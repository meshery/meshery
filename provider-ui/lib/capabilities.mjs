// Order matters: the first matching entry wins, so more specific prefixes
// must come before broader ones (e.g. "persist-meshery-pattern" before
// "persist-"). Returning a stable category label per feature lets the info
// popover collapse 25+ raw capability names into a handful of meaningful
// chips, which is what users actually want to see at a glance.
export const CAPABILITY_CATEGORY_RULES = [
  {
    label: "Identity",
    match: (f) => f.startsWith("users-") || f === "organizations" || f === "persist-anonymous-user",
  },
  { label: "Workspaces", match: (f) => f === "environments" || f === "workspaces" },
  { label: "Catalog", match: (f) => f.endsWith("-catalog") },
  {
    label: "Content",
    match: (f) =>
      f.startsWith("persist-meshery-pattern") ||
      f.startsWith("persist-meshery-filter") ||
      f === "persist-meshery-applications" ||
      f.startsWith("clone-meshery-") ||
      f === "share-designs" ||
      f === "share-filters",
  },
  {
    label: "Performance",
    match: (f) =>
      f === "persist-results" ||
      f === "persist-result" ||
      f === "persist-smi-results" ||
      f === "persist-metrics" ||
      f === "persist-schedules" ||
      f === "persist-performance-profiles" ||
      f === "persist-smp-test-profile",
  },
  { label: "Connections", match: (f) => f === "persist-connection" || f === "persist-credentials" },
  {
    label: "Events",
    match: (f) => f === "persist-events" || f === "get-events" || f === "events-summary",
  },
  { label: "Sync", match: (f) => f === "sync-prefs" },
];

// Group a ProviderProperties.capabilities[] payload into category counts.
// Returns a sorted array of { label, count } so the popover renders chips in
// a deterministic order regardless of how the remote ordered its
// /capabilities response. Anything that does not match a known prefix is
// bucketed under "Other" so we surface the full count without losing it.
export function summarizeCapabilities(capabilities) {
  if (!Array.isArray(capabilities) || capabilities.length === 0) return [];
  const counts = new Map();
  capabilities.forEach((c) => {
    const feature = c?.feature || "";
    if (!feature) return;
    const rule = CAPABILITY_CATEGORY_RULES.find((r) => r.match(feature));
    const label = rule ? rule.label : "Other";
    counts.set(label, (counts.get(label) || 0) + 1);
  });
  const order = CAPABILITY_CATEGORY_RULES.map((r) => r.label).concat("Other");
  return order
    .filter((label) => counts.has(label))
    .map((label) => ({ label, count: counts.get(label) }));
}
