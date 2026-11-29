import { expect, test, type Page } from '@playwright/test';
import { DashboardPage } from './pages/DashboardPage';

// Category tabs render an icon beside the label. The icon's alt text is part of
// the accessible name, so most tabs are "<icon alt> <label>" rather than the
// label alone. Overview's icon is an unlabeled svg, so its name is "Overview".
const CATEGORY_TABS = [
  'Overview',
  'Node Node',
  'Namespace Namespace',
  'Deployment Workload',
  'ConfigMap Configuration',
  'Service Network',
  'ClusterRole Security',
  'PersistentVolume Storage',
  'CustomResourceDefinition CRDS',
] as const;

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

  test.beforeEach(async ({ page }) => {
    const dashboardPage = new DashboardPage(page);
    await dashboardPage.navigateToDashboard();
  });

  test('shows the dashboard title, category tabs, selected Overview tab, and Edit control', async ({
    page,
  }) => {
    // MesheryPage appends " | Meshery" to the page title.
    await expect(page).toHaveTitle('Dashboard | Meshery');

    for (const name of CATEGORY_TABS) {
      await expect(page.getByRole('tab', { name, exact: true })).toBeVisible();
    }

    await expect(page.getByRole('tab', { name: 'Overview', exact: true })).toHaveAttribute(
      'aria-selected',
      'true',
    );
    await expect(page.getByRole('button', { name: 'Edit', exact: true })).toBeVisible();
  });

  test('Node and Namespace tabs show search and a Name column', async ({ page }) => {
    await page.getByRole('tab', { name: 'Node Node', exact: true }).click();
    await expect(page).toHaveURL(/resourceCategory=Node/);
    // The tab tooltip opens on click and renames the tab to "View Node" until it closes.
    await expect(page.getByRole('tab', { name: /Node/, selected: true })).toBeVisible();
    await showSearch(page, 'Search Node...');
    await expect(page.getByRole('columnheader', { name: 'Name' })).toBeVisible();

    await page.getByRole('tab', { name: 'Namespace Namespace', exact: true }).click();
    await expect(page).toHaveURL(/resourceCategory=Namespace/);
    await expect(page.getByRole('tab', { name: /Namespace/, selected: true })).toBeVisible();
    await showSearch(page, 'Search Namespace...');
    await expect(page.getByRole('columnheader', { name: 'Name' })).toBeVisible();
  });

  test('Workload deep link selects Deployment, and Pod can be selected', async ({ page }) => {
    await page.goto('/?resourceCategory=Workload&resource=Deployment');
    await expect(
      page.getByRole('tab', { name: 'Deployment Workload', exact: true }),
    ).toHaveAttribute('aria-selected', 'true');
    await expect(
      page.getByRole('tab', { name: 'Deployment Deployment', exact: true }),
    ).toHaveAttribute('aria-selected', 'true');
    await showSearch(page, 'Search Deployment...');

    await page.getByRole('tab', { name: 'Pod Pod', exact: true }).click();
    await expect(page).toHaveURL(/resource=Pod/);
    await expect(page.getByRole('tab', { name: 'Pod Pod', exact: true })).toHaveAttribute(
      'aria-selected',
      'true',
    );
    await showSearch(page, 'Search Pod...');
  });

  test('an unknown resource category falls back to Overview', async ({ page }) => {
    await page.goto('/?resourceCategory=NotACategory');
    await expect(page).toHaveURL(/resourceCategory=Overview/);
    await expect(page.getByRole('tab', { name: 'Overview', exact: true })).toHaveAttribute(
      'aria-selected',
      'true',
    );
  });

  test('Edit then Cancel does not write dashboard preferences', async ({ page }) => {
    const preferenceWrites: string[] = [];
    page.on('request', (request) => {
      if (request.method() === 'POST' && request.url().includes('/api/user/prefs')) {
        preferenceWrites.push(request.url());
      }
    });

    await page.getByRole('button', { name: 'Edit', exact: true }).click();
    await expect(page.getByRole('button', { name: 'Cancel', exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Save and Close', exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Reset', exact: true })).toBeVisible();
    await expect(page.getByRole('heading', { name: 'Widgets' })).toBeVisible();

    await page.getByRole('button', { name: 'Cancel', exact: true }).click();
    await expect(page.getByRole('button', { name: 'Edit', exact: true })).toBeVisible();
    await expect(page.getByRole('heading', { name: 'Widgets' })).toBeHidden();
    expect(preferenceWrites).toEqual([]);
  });
});
