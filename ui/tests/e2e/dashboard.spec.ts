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

function dashboardTab(page: Page, label: string) {
  const labelText = `:text-is(${JSON.stringify(label)})`;
  return page.getByRole('tab').and(page.locator(`${labelText}, :has(${labelText})`));
}

function hasSingleQueryValue(name: string, value: string) {
  return (url: URL) => {
    const values = url.searchParams.getAll(name);
    return values.length === 1 && values[0] === value;
  };
}

// Layout action buttons (Edit, Cancel, Save, Save and Close, Reset) wrap their
// label in a tooltip. While the tooltip is open, the button's accessible name
// becomes the tooltip text, so match the visible label instead of the name.
function layoutActionButton(page: Page, label: string) {
  return page.getByRole('button').filter({ has: page.getByText(label, { exact: true }) });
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
    await expect(layoutActionButton(page, 'Edit')).toBeVisible();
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
    await layoutActionButton(page, 'Edit').click();
    await expect(layoutActionButton(page, 'Cancel')).toBeVisible();
    await expect(layoutActionButton(page, 'Save')).toBeVisible();
    await expect(layoutActionButton(page, 'Save and Close')).toBeVisible();
    await expect(layoutActionButton(page, 'Reset')).toBeVisible();
    await expect(widgetsHeading).toBeVisible();

    // With its tooltip closed, Cancel's accessible name is its label. Move the
    // pointer off the button first: Cancel appears under it after Edit is clicked.
    await page.mouse.move(0, 0);
    await expect(page.getByRole('button', { name: 'Cancel', exact: true })).toBeVisible();

    // Open Cancel's tooltip on purpose. While it is open the accessible name is
    // the tooltip text, so the click must still find the button by its label.
    await layoutActionButton(page, 'Cancel').hover();
    await expect(
      page.getByRole('tooltip').filter({ hasText: 'Stop editing and discard any unsaved changes' }),
    ).toBeVisible();
    await layoutActionButton(page, 'Cancel').click();
    await expect(layoutActionButton(page, 'Edit')).toBeVisible();
    await expect(widgetsHeading).toBeHidden();
    expect(preferenceWrites).toEqual([]);
  });
});
