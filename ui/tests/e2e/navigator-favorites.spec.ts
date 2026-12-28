import { expect, test, type Locator } from '@playwright/test';
import { DashboardPage } from './pages/DashboardPage';

const PINNED_NAV_ITEMS_STORAGE_KEY = 'meshery_pinned_nav_items';

async function clearPinnedFavorites(page: import('@playwright/test').Page): Promise<void> {
  const hadPinned = await page.evaluate((key) => {
    const existing = window.localStorage.getItem(key);
    if (existing !== null) {
      window.localStorage.removeItem(key);
      return true;
    }
    return false;
  }, PINNED_NAV_ITEMS_STORAGE_KEY);

  if (hadPinned) {
    await page.reload({ waitUntil: 'domcontentloaded' });
    await expect(page.getByTestId('favorites-section')).toBeVisible();
  }
}

async function expandNavGroup(
  page: import('@playwright/test').Page,
  groupTestId: string,
  expectedChildTestId: string,
): Promise<void> {
  const child = page.getByTestId(expectedChildTestId);
  await expect(async () => {
    if (!(await child.isVisible())) {
      await page.getByTestId(groupTestId).click();
    }
    await expect(child).toBeVisible({ timeout: 5_000 });
  }).toPass({ timeout: 60_000 });
}

async function dismissNextDevOverlay(page: import('@playwright/test').Page): Promise<void> {
  const devDialogClose = page.locator(
    'nextjs-portal [aria-label="Close"], nextjs-portal button:has-text("Close")',
  );
  if (await devDialogClose.count()) {
    await devDialogClose.first().click();
  }
}

async function expectFocusVisibleOutline(locator: Locator): Promise<void> {
  await expect
    .poll(async () =>
      locator.evaluate((el) => {
        const style = window.getComputedStyle(el);
        return style.outlineStyle !== 'none' && parseFloat(style.outlineWidth) > 0;
      }),
    )
    .toBe(true);
}

test.describe('Navigator Favorites', () => {
  test.describe.configure({ timeout: 180_000 });

  test.skip(
    () => test.info().project.name !== 'chromium-local-provider',
    'Navigator Favorites E2E tests target the Local provider.',
  );

  test.beforeEach(async ({ page }) => {
    const dashboardPage = new DashboardPage(page);
    await dashboardPage.navigateToDashboard();
    await expect(page.getByTestId('favorites-section')).toBeVisible();
    await dismissNextDevOverlay(page);
    await clearPinnedFavorites(page);
  });

  test('reveals pin on hover and keyboard focus, exposes accessible state, and toggles with Enter and Space', async ({
    page,
  }) => {
    const navRow = page.getByTestId('nav-row-dashboard');
    const rowContent = page.getByTestId('dashboard');
    const rowLink = navRow.locator('a').first();
    const pinButton = page.getByTestId('pin-button-dashboard');
    const favoritesSection = page.getByTestId('favorites-section');
    const initialUrl = page.url();

    await page.mouse.move(0, 0);
    await expect(pinButton).toHaveCSS('opacity', '0');

    // Hovering the row reveals its pin button.
    await rowContent.hover();
    await expect(pinButton).toHaveCSS('opacity', '1');

    // Moving the pointer away hides the unpinned pin button again.
    await page.mouse.move(0, 0);
    await expect(pinButton).toHaveCSS('opacity', '0');

    // Focusing inside the row (:focus-within) reveals the pin button.
    await rowLink.focus();
    await expect(pinButton).toHaveCSS('opacity', '1');

    // In Next.js 16 dev mode, the async Security Insight modal can auto-open on cold start
    // and trap Tab focus inside <nextjs-portal>; dismiss any dev overlay dialog if present.
    await dismissNextDevOverlay(page);
    await rowLink.focus();

    // Tabbing onto the pin button applies :focus-visible outline and exposes accessible metadata.
    await page.keyboard.press('Tab');
    await expect(pinButton).toBeFocused();
    await expectFocusVisibleOutline(pinButton);
    await expect(
      page.getByRole('button', { name: 'Pin Dashboard to Favorites', exact: true }),
    ).toBeFocused();
    await expect(pinButton).toHaveAttribute('aria-pressed', 'false');

    // Enter pins the item into Favorites without triggering navigation.
    await page.keyboard.press('Enter');
    await expect(pinButton).toHaveAttribute('aria-pressed', 'true');
    await expect(page).toHaveURL(initialUrl);
    await expect(
      page.getByRole('button', { name: 'Unpin Dashboard from Favorites', exact: true }).first(),
    ).toBeVisible();
    await expect(favoritesSection.getByTestId('favorite-dashboard')).toBeVisible();

    // Pin toggle buttons must stay compact (~24px icon button) rather than stretching across the flex row.
    const unpinFavoriteButton = favoritesSection.getByTestId('unpin-button-dashboard');
    await expect(unpinFavoriteButton).toBeVisible();
    const mainPinBox = await pinButton.boundingBox();
    const favUnpinBox = await unpinFavoriteButton.boundingBox();
    expect(mainPinBox).not.toBeNull();
    expect(favUnpinBox).not.toBeNull();
    expect(mainPinBox!.width).toBeLessThanOrEqual(40);
    expect(favUnpinBox!.width).toBeLessThanOrEqual(40);

    // Space unpins the item and restores the empty state without triggering navigation.
    await expect(pinButton).toBeFocused();
    await page.keyboard.press('Space');
    await expect(pinButton).toHaveAttribute('aria-pressed', 'false');
    await expect(page).toHaveURL(initialUrl);
    await expect(favoritesSection.getByTestId('favorite-dashboard')).toHaveCount(0);
    await expect(page.getByTestId('favorites-empty-state')).toBeVisible();
  });

  test('hovering a parent category row does not reveal nested-row pin buttons', async ({
    page,
  }) => {
    await expandNavGroup(page, 'lifecycle', 'nav-row-service_mesh');

    const parentHeader = page.getByTestId('lifecycle');
    const nestedRowContent = page.getByTestId('service_mesh');
    const nestedPinButton = page.getByTestId('pin-button-service_mesh');

    await page.mouse.move(0, 0);
    await expect(nestedPinButton).toHaveCSS('opacity', '0');

    await parentHeader.hover();
    await expect(nestedPinButton).toHaveCSS('opacity', '0');

    await nestedRowContent.hover();
    await expect(nestedPinButton).toHaveCSS('opacity', '1');
  });

  test('pinning persists across page reload and unpinning from Favorites removes it', async ({
    page,
  }) => {
    const favoritesSection = page.getByTestId('favorites-section');
    const initialUrl = page.url();

    await page.getByTestId('dashboard').hover();
    await page.getByTestId('pin-button-dashboard').click();
    await expect(favoritesSection.getByTestId('favorite-dashboard')).toBeVisible();
    await expect(page).toHaveURL(initialUrl);

    await page.reload({ waitUntil: 'domcontentloaded' });
    await expect(favoritesSection).toBeVisible();
    await dismissNextDevOverlay(page);
    await expect(favoritesSection.getByTestId('favorite-dashboard')).toBeVisible();
    await expect(page.getByTestId('pin-button-dashboard')).toHaveAttribute('aria-pressed', 'true');

    await favoritesSection.getByTestId('unpin-button-dashboard').click();
    await expect(favoritesSection.getByTestId('favorite-dashboard')).toHaveCount(0);
    await expect(page.getByTestId('favorites-empty-state')).toBeVisible();
    await expect(page).toHaveURL(initialUrl);
  });

  test('static Adapters favorite navigates to /management/adapter', async ({ page }) => {
    const favoritesSection = page.getByTestId('favorites-section');

    await expandNavGroup(page, 'lifecycle', 'nav-row-service_mesh');
    await page.getByTestId('service_mesh').hover();
    await page.getByTestId('pin-button-service_mesh').click();

    const adaptersFavorite = favoritesSection.getByTestId('favorite-service_mesh');
    await expect(adaptersFavorite).toBeVisible();
    await adaptersFavorite.click();

    await expect(page).toHaveURL(/\/management\/adapter(?:$|[?#])/);
    await expect(page.getByText(/Adapter Unavailable|Select Meshery Adapter/)).toBeVisible();
  });

  test('hidden or unauthorized items do not become accessible through Favorites', async ({
    page,
  }) => {
    const favoritesSection = page.getByTestId('favorites-section');

    // Pre-seed a hidden capability item ('extensions'), two CASL-gated items
    // ('service_mesh' and 'connection'), and an allowed item ('dashboard').
    await page.evaluate(
      ({ key }) => {
        window.localStorage.setItem(
          key,
          JSON.stringify(['extensions', 'service_mesh', 'connection', 'dashboard']),
        );
        window.sessionStorage.setItem('keys', '[]');
      },
      { key: PINNED_NAV_ITEMS_STORAGE_KEY },
    );

    await page.route('**/api/provider/capabilities*', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          providerUrl: '',
          restrictedAccess: {
            isMesheryUIRestricted: true,
            allowedComponents: {
              navigator: {
                dashboard: true,
                lifecycle: {
                  connection: true,
                  service_mesh: true,
                },
              },
            },
          },
          capabilities: [],
          extensions: { navigator: [] },
        }),
      });
    });

    await page.route('**/api/identity/orgs/*/users/keys*', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ keys: [] }),
      });
    });

    await page.reload({ waitUntil: 'domcontentloaded' });
    await expect(favoritesSection).toBeVisible();
    await dismissNextDevOverlay(page);

    // Allowed item renders with distinct row testid and does not inherit RootDiv not-allowed cursor.
    await expect(favoritesSection.getByTestId('favorite-dashboard')).toBeVisible();
    await expect(page.getByTestId('favorites-row-dashboard')).toHaveCount(1);
    await expect(page.getByTestId('nav-row-dashboard')).toHaveCount(1);
    await expect(page.getByTestId('nav-row-dashboard')).not.toHaveCSS('cursor', 'not-allowed');

    // Hidden item (show: false) is excluded from Favorites and has no pin control.
    await expect(favoritesSection.getByTestId('favorite-extensions')).toHaveCount(0);
    await expect(page.getByTestId('pin-button-extensions')).toHaveCount(0);

    // CASL-unauthorized Favorite row stays disabled via PermissionShield and cannot navigate via mouse or keyboard.
    const unauthorizedFavorite = favoritesSection.getByTestId('favorite-service_mesh');
    await expect(unauthorizedFavorite).toBeVisible();
    const unauthorizedRow = favoritesSection.getByTestId('favorites-row-service_mesh');
    const unauthorizedLink = page.locator(
      '[data-testid="favorites-section"] [aria-disabled="true"]:has([data-testid="favorite-service_mesh"])',
    );
    await expect(unauthorizedLink).toBeVisible();
    await expect(unauthorizedLink).toHaveAttribute('tabindex', '-1');

    // PermissionShield lock icon (second Box child inside PermissionShield wrapper,
    // adjacent to the aria-disabled link container) and unpin button must not overlap.
    // Note: MUI createSvgIcon omits data-testid="SecurityIcon" when NODE_ENV === 'production'.
    const unpinButton = favoritesSection.getByTestId('unpin-button-service_mesh');
    const shieldIcon = unauthorizedRow.locator(':scope > div > div + div > svg').first();
    await expect(shieldIcon).toBeVisible();
    const shieldBox = await shieldIcon.boundingBox();
    const unpinBox = await unpinButton.boundingBox();
    expect(shieldBox).not.toBeNull();
    expect(unpinBox).not.toBeNull();
    expect(shieldBox!.x + shieldBox!.width).toBeLessThanOrEqual(unpinBox!.x);

    // Mouse activation on the disabled Favorite row must not navigate to /management/adapter.
    const favoriteBox = await unauthorizedFavorite.boundingBox();
    expect(favoriteBox).not.toBeNull();
    await page.mouse.click(
      favoriteBox!.x + Math.min(24, favoriteBox!.width / 4),
      favoriteBox!.y + favoriteBox!.height / 2,
    );
    await expect(page).not.toHaveURL(/\/management\/adapter/);

    // Keyboard activation on the disabled Favorite link must not navigate either.
    await unauthorizedLink.focus();
    await page.keyboard.press('Enter');
    await expect(page).not.toHaveURL(/\/management\/adapter/);

    // Existing unauthorized Favorite can be removed via real mouse click on its unpin button (no force click).
    await expect(unpinButton).toBeVisible();
    await unpinButton.click();
    await expect(favoritesSection.getByTestId('favorite-service_mesh')).toHaveCount(0);

    // Second unauthorized Favorite can be removed via keyboard activation.
    const secondUnpinButton = favoritesSection.getByTestId('unpin-button-connection');
    await secondUnpinButton.focus();
    await expect(secondUnpinButton).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(favoritesSection.getByTestId('favorite-connection')).toHaveCount(0);

    const storedIds = await page.evaluate((key) => {
      const raw = window.localStorage.getItem(key);
      return raw ? JSON.parse(raw) : [];
    }, PINNED_NAV_ITEMS_STORAGE_KEY);
    // Unresolved hidden ID ('extensions') is preserved in storage while unpinned items are removed.
    expect(storedIds).toEqual(['extensions', 'dashboard']);
  });

  test('collapsed favorite link exposes accessible name and shows a single tooltip on keyboard focus', async ({
    page,
  }) => {
    const favoritesSection = page.getByTestId('favorites-section');
    const toggleButton = page.getByRole('button', { name: 'Toggle sidebar navigation' });

    await page.getByTestId('dashboard').hover();
    await page.getByTestId('pin-button-dashboard').click();
    await expect(favoritesSection.getByTestId('favorite-dashboard')).toBeVisible();

    await toggleButton.click();
    try {
      const collapsedFavoriteLink = page
        .getByTestId('favorites-row-dashboard')
        .locator('a')
        .first();
      const firstMainNavLink = page.getByTestId('nav-row-dashboard').locator('a').first();
      await expect(collapsedFavoriteLink).toBeVisible();
      await expect(collapsedFavoriteLink).toHaveAttribute('aria-label', 'Dashboard');

      // Keep pointer away so only keyboard :focus-visible can open the tooltip.
      await page.mouse.move(0, 0);
      await firstMainNavLink.focus();
      await page.keyboard.press('Shift+Tab');
      await expect(collapsedFavoriteLink).toBeFocused();

      const tooltips = page.getByRole('tooltip');
      await expect(tooltips).toHaveCount(1);
      await expect(tooltips).toHaveText('Dashboard');

      await firstMainNavLink.focus();
      await expect(tooltips).toHaveCount(0);
    } finally {
      await toggleButton.click();
    }
  });
});
