import { expect, test, type Page } from '@playwright/test';
import { DashboardPage } from './pages/DashboardPage';

const CATEGORY_TABS = [
  'Overview',
  'Node',
  'Namespace',
  'Workload',
  'Configuration',
  'Network',
  'Security',
  'Storage',
  'CRDS',
] as const;

// Tabs and LayoutActionButton wrap visible labels in <CustomTooltip>, which
// sets aria-label to the tooltip description on hover and overrides the
// control's accessible name (e.g. clicking Edit leaves the pointer over Cancel).
// Match by exact rendered label text instead of accessible name.
function dashboardControl(page: Page, role: 'tab' | 'button', label: string) {
  const labelText = `:text-is(${JSON.stringify(label)})`;
  return page.getByRole(role).and(page.locator(`${labelText}, :has(${labelText})`));
}

function dashboardTab(page: Page, label: string) {
  return dashboardControl(page, 'tab', label);
}

function dashboardActionButton(page: Page, label: string) {
  return dashboardControl(page, 'button', label);
}

function hasSingleQueryValue(name: string, value: string) {
  return (url: URL) => {
    const values = url.searchParams.getAll(name);
    return values.length === 1 && values[0] === value;
  };
}

// The search field is collapsed until its button is clicked. The button has no
// accessible name; the existing Sistent test id is the stable handle.
async function showSearch(page: Page, placeholder: string) {
  const search = page.locator('[data-testid="search-bar-wrapper"]').filter({
    has: page.locator(`input[placeholder="${placeholder}"]`),
  });
  await expect(search).toBeVisible();
  const box = search.getByRole('textbox', { name: placeholder, exact: true });
  if (!(await box.isVisible())) {
    await search.getByRole('button').click();
  }
  await expect(box).toBeVisible();
}

test.describe('Dashboard', () => {
  // Dashboard navigation can consume the 60s default, matching connections.spec.ts.
  test.describe.configure({ timeout: 180_000 });

  test.skip(
    () => test.info().project.name !== 'chromium-local-provider',
    'Dashboard tests target the Local provider.',
  );

  test('shows the dashboard title, category tabs, selected Overview tab, and Edit control', async ({
    page,
  }) => {
    await new DashboardPage(page).navigateToDashboard();
    // MesheryPage appends " | Meshery" to the page title.
    await expect(page).toHaveTitle('Dashboard | Meshery');

    for (const label of CATEGORY_TABS) {
      await expect(dashboardTab(page, label)).toBeVisible();
    }

    await expect(dashboardTab(page, 'Overview')).toHaveAttribute('aria-selected', 'true');
    await expect(dashboardActionButton(page, 'Edit')).toBeVisible();
  });

  test('Node and Namespace tabs show search and a Name column', async ({ page }) => {
    await new DashboardPage(page).navigateToDashboard();

    for (const category of ['Node', 'Namespace']) {
      const tab = dashboardTab(page, category);
      await tab.click();
      await expect(page).toHaveURL(hasSingleQueryValue('resourceCategory', category));
      await expect(tab).toHaveAttribute('aria-selected', 'true');
      await showSearch(page, `Search ${category}...`);
      await expect(page.getByRole('columnheader', { name: 'Name', exact: true })).toBeVisible();
    }
  });

  test('Workload deep link selects Deployment, and Pod can be selected', async ({ page }) => {
    await page.goto('/?resourceCategory=Workload&resource=Deployment');
    await expect(dashboardTab(page, 'Workload')).toHaveAttribute('aria-selected', 'true');
    await expect(dashboardTab(page, 'Deployment')).toHaveAttribute('aria-selected', 'true');
    await showSearch(page, 'Search Deployment...');

    const podTab = dashboardTab(page, 'Pod');
    await podTab.click();
    await expect(page).toHaveURL(hasSingleQueryValue('resource', 'Pod'));
    await expect(podTab).toHaveAttribute('aria-selected', 'true');
    await showSearch(page, 'Search Pod...');
  });

  test('an unknown resource category falls back to Overview', async ({ page }) => {
    await page.goto('/?resourceCategory=NotACategory');
    await expect(page).toHaveURL(hasSingleQueryValue('resourceCategory', 'Overview'));
    await expect(dashboardTab(page, 'Overview')).toHaveAttribute('aria-selected', 'true');
  });

  test('Edit then Cancel does not write dashboard preferences', async ({ page }) => {
    await new DashboardPage(page).navigateToDashboard();

    const preferenceWrites: string[] = [];
    page.on('request', (request) => {
      if (request.method() === 'POST' && new URL(request.url()).pathname === '/api/user/prefs') {
        preferenceWrites.push(request.url());
      }
    });

    const widgetsHeading = page.getByRole('heading', { name: 'Widgets', exact: true });
    await dashboardActionButton(page, 'Edit').click();
    await expect(dashboardActionButton(page, 'Cancel')).toBeVisible();
    await expect(dashboardActionButton(page, 'Save')).toBeVisible();
    await expect(dashboardActionButton(page, 'Save and Close')).toBeVisible();
    await expect(dashboardActionButton(page, 'Reset')).toBeVisible();
    await expect(widgetsHeading).toBeVisible();

    // Cancel renders where Edit was, under the pointer. Open its tooltip first so
    // the click runs against the hovered state every time: an open tooltip used
    // to rename the button to its description, stalling this click.
    const cancelButton = page.getByRole('button', { name: 'Cancel', exact: true });
    await cancelButton.hover();
    await expect(
      page.getByRole('tooltip').filter({ hasText: 'Stop editing and discard any unsaved changes' }),
    ).toBeVisible();
    await cancelButton.click();
    await expect(page.getByRole('button', { name: 'Edit', exact: true })).toBeVisible();
    await expect(widgetsHeading).toBeHidden();
    expect(preferenceWrites).toEqual([]);
  });
});
