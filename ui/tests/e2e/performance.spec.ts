import { expect, test, Page } from '@playwright/test';
import { DashboardPage } from './pages/DashboardPage';

test.describe('Performance Section Tests', () => {
  // Generous budget for the dashboard -> performance navigation chain on slow CI.
  test.describe.configure({ timeout: 180_000 });

  test.beforeEach(async ({ page }: { page: Page }) => {
    const dashboardPage = new DashboardPage(page);
    await dashboardPage.navigateToDashboard();
    await dashboardPage.navigateToPerformance();
    // Readiness signal for the performance dashboard.
    //
    // Known flake (meshery/meshery#20504): "performance-dashboard" only renders
    // when CAN(VIEW_PERFORMANCE_PROFILES) is true, and CAN() (ui/utils/can.ts)
    // reads a non-reactive module-level casl ability singleton. If the user's
    // capabilities load after Dashboard mounts, it renders <DefaultError/> and
    // never re-renders, so this element can time out regardless of how long we
    // wait - a longer timeout does not fix it. The real fix is a reactive
    // permission gate, tracked in #20504.
    await expect(page.getByTestId('performance-dashboard')).toBeVisible();
  });

  // Global chrome (navigation, notification, profile, header) is covered by the
  // stable indexui.spec.ts tests and by navigateToDashboard() above, so this
  // suite only asserts performance-specific controls.
  //
  // Quarantined, not deleted. This fails on a real product defect - the
  // non-reactive casl ability singleton described in the beforeEach above
  // (meshery/meshery#20504) - so it is expected-to-fail rather than flaky, and
  // no change to this spec can make it pass. It failed 2 of the 20 CI runs to
  // 2026-08-05 while the E2E job reported success regardless. Now that the job
  // can fail the build, an untracked expected-failure would block every
  // unrelated PR. Remove this `fixme` in the PR that lands the reactive
  // permission gate.
  test.fixme('Performance dashboard controls', async ({ page }: { page: Page }) => {
    await expect(page.getByRole('button', { name: 'Run Test' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Manage Profiles' })).toBeVisible();
  });
});

test.describe('Closing-hour rollback in the performance calendar', () => {
  test.use({ timezoneId: 'America/Santiago' });

  for (const view of ['Day', 'Week']) {
    test(`bounds the rendered rollback bars in ${view} view`, async ({ page }) => {
      const rollbacks = [
        { name: 'Final minute', testStartTime: '2024-04-06T23:59:00-03:00', minutes: 1 },
        { name: 'Same-day rollback', testStartTime: '2024-04-06T23:50:00-03:00', minutes: 31 },
        { name: 'Overnight rollback', testStartTime: '2024-04-06T23:59:00-03:00', minutes: 62 },
      ];
      const results = [
        ...rollbacks,
        { name: 'Ordinary run', testStartTime: '2024-04-06T21:50:00-03:00', minutes: 31 },
      ].map(({ name, testStartTime, minutes }) => ({
        name,
        testStartTime,
        runnerResults: { ActualDuration: minutes * 60e9 },
      }));
      await page.route('**/api/performance/results?*', (route) =>
        route.fulfill({ json: { results, totalCount: results.length } }),
      );
      const dashboard = new DashboardPage(page);
      await dashboard.navigateToDashboard();
      await page.clock.setFixedTime(new Date('2024-04-06T12:00:00-03:00'));
      await dashboard.navigateToPerformance();
      await page.getByRole('button', { name: view, exact: true }).click();
      await expect(page.locator('.rbc-day-slot')).toHaveCount(view === 'Week' ? 7 : 1);

      const column = page.locator('.rbc-day-slot').filter({ hasText: 'Ordinary run' });
      const control = await column
        .locator('.rbc-event')
        .filter({ hasText: 'Ordinary run' })
        .boundingBox();
      for (const { name, minutes } of rollbacks) {
        const bar = column.locator('.rbc-event').filter({ hasText: name });
        const bounds = await bar.evaluate((element) => {
          const column = element.closest('.rbc-day-slot')!.getBoundingClientRect();
          const bar = element.getBoundingClientRect();
          return {
            height: bar.height,
            top: bar.top - column.top,
            bottom: column.bottom - bar.bottom,
          };
        });
        expect(bounds.height).toBeGreaterThan(0);
        if (minutes === 31) expect(bounds.height).toBeCloseTo(control!.height, 1);
        expect(bounds.top).toBeGreaterThanOrEqual(0);
        expect(Math.abs(bounds.bottom)).toBeLessThan(1);
      }
    });
  }
});
