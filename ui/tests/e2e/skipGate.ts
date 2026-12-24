/**
 * Skip-budget gate for the E2E suite (meshery/meshery#26628).
 *
 * CI green must mean the core flows actually ran, not that they skipped
 * themselves. Two rules enforce that, and both are checked by the custom
 * reporter at the end of a CI run:
 *
 * 1. A test tagged `@required-in-ci` must never skip in CI. Its
 *    preconditions are provisioned by the CI job itself (Kind cluster, host
 *    kubeconfig, running server), so a skip there means the flow is broken,
 *    not that the environment is missing something. Specs use
 *    `requirePrecondition` (utils/requiredInCi) so the precondition failure
 *    fails the test in CI and only self-skips on a local machine.
 * 2. Every other skipped test must be on the explicit allowlist below, with
 *    the reason it is allowed to skip. A new self-skip therefore fails CI
 *    until someone either makes the test run or adds it here with a reason a
 *    reviewer can judge. The allowlist is a ceiling, not a quota: a shard
 *    that skips fewer than these is fine.
 *
 * Local runs are not gated: a contributor without a cluster still gets
 * self-skips instead of failures.
 */

export const REQUIRED_IN_CI_TAG = '@required-in-ci';

export interface SkippedTest {
  title: string;
  tags: string[];
}

export interface SkipAllowlistEntry {
  title: string;
  reason: string;
}

/**
 * Tests allowed to skip in CI, each with its reason. Removing an entry is
 * how a test graduates to required: tag it `@required-in-ci` and route its
 * precondition through `requirePrecondition` in the same change.
 */
export const SKIP_ALLOWLIST: SkipAllowlistEntry[] = [
  // The controllers-config propagation case needs a connected cluster. It
  // registers its own connection from the host kubeconfig when none is
  // connected, so it runs in CI; it stays allowlisted until a green CI run
  // proves the propagation apply itself, then it graduates like the
  // connection lifecycle tests did.
  {
    title: 'Apply a watch-scope and broker service override to a connected cluster',
    reason:
      'Propagation apply not yet proven in CI; self-registers a connected cluster when available.',
  },
  // Provider-dependent sections: the Local provider in CI renders none of
  // these, so there is nothing to assert against.
  {
    title: 'Verify extension nav items use top-level layout',
    reason: 'The CI provider has no visible Navigator extensions.',
  },
  {
    title: 'Verify Performance Analysis Details',
    reason: 'Performance Analysis section is not rendered for the CI provider.',
  },
  {
    title: 'Verify Meshery Docker Extension Details',
    reason: 'Docker extension section is not rendered for the CI provider.',
  },
  {
    title: 'Verify Meshery Design Embed Details',
    reason: 'Design Embed section is not rendered for the CI provider.',
  },
  {
    title: 'Verify Meshery Adapter for Istio Section',
    reason: 'Istio adapter docs link is not rendered for the CI provider.',
  },
  // Declared skips / fixmes with their tracking context in the spec.
  {
    title: 'Connect to Meshery Istio Adapter and configure it',
    reason: 'Declared skip: no Istio adapter is provisioned in CI.',
  },
  {
    title: 'Performance dashboard controls',
    reason: 'test.fixme on the non-reactive permission gate defect (meshery/meshery#20504).',
  },
  {
    title: 'Charts (Grafana) page loads',
    reason: 'test.fixme: telemetry nav path cost makes it fail unrelated PRs; see spec comment.',
  },
  {
    title: 'Configure Existing Istio adapter through Mesh Adapter URL from Management page',
    reason: 'Whole describe is skipped and tagged @unstable; no adapter provisioned in CI.',
  },
  {
    title: 'Ping Istio Adapter',
    reason: 'Whole describe is skipped and tagged @unstable; no adapter provisioned in CI.',
  },
  // Dashboard specs target the Local provider and skip by design in the
  // remote-provider project, which only runs on push to master.
  {
    title: 'shows the dashboard title, category tabs, selected Overview tab, and Edit control',
    reason: 'Dashboard tests target the Local provider; skipped in the remote-provider project.',
  },
  {
    title: 'Node and Namespace tabs show search and a Name column',
    reason: 'Dashboard tests target the Local provider; skipped in the remote-provider project.',
  },
  {
    title: 'Workload deep link selects Deployment, and Pod can be selected',
    reason: 'Dashboard tests target the Local provider; skipped in the remote-provider project.',
  },
  {
    title: 'an unknown resource category falls back to Overview',
    reason: 'Dashboard tests target the Local provider; skipped in the remote-provider project.',
  },
  {
    title: 'Edit then Cancel does not write dashboard preferences',
    reason: 'Dashboard tests target the Local provider; skipped in the remote-provider project.',
  },
];

/**
 * Return one violation message per skipped test that CI must not accept:
 * a required-in-CI test that skipped, or a skip with no allowlist entry.
 * An empty array means the run's skips are within budget.
 */
export function evaluateSkips(skipped: SkippedTest[]): string[] {
  const allowlisted = new Set(SKIP_ALLOWLIST.map((entry) => entry.title));
  const violations: string[] = [];

  for (const test of skipped) {
    if (test.tags.includes(REQUIRED_IN_CI_TAG)) {
      violations.push(
        `Required-in-CI test skipped: "${test.title}". Its preconditions are ` +
          'provisioned by CI, so this skip means the flow is broken.',
      );
    } else if (!allowlisted.has(test.title)) {
      violations.push(
        `Unallowlisted skipped test: "${test.title}". Make it run in CI, or ` +
          'add it to SKIP_ALLOWLIST in ui/tests/e2e/skipGate.ts with the reason it may skip.',
      );
    }
  }

  return violations;
}
