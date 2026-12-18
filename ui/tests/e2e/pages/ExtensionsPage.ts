import { expect, type Locator, type Page } from '@playwright/test';
import { DashboardPage } from './DashboardPage';

declare global {
  interface Window {
    __mesheryOpenedUrl?: string | null;
    __mesheryOriginalOpen?: typeof window.open;
  }
}

export class ExtensionsPage {
  readonly page: Page;
  readonly extensionNavRegion: Locator;
  readonly extensionRootNavItems: Locator;
  readonly extensionRegionTopLevelLists: Locator;
  readonly performanceHeading: Locator;
  readonly performanceEnableBtn: Locator;
  readonly dockerExtensionHeading: Locator;
  readonly dockerExtensionDownloadBtn: Locator;
  readonly designEmbedLearnMoreBtn: Locator;
  readonly catalogSectionHeading: Locator;
  readonly catalogToggleSwitch: Locator;
  readonly catalogLink: Locator;
  readonly adapterDocsIstioLink: Locator;

  constructor(page: Page) {
    this.page = page;
    this.extensionNavRegion = page.getByTestId('extension-navigation-region');
    this.extensionRootNavItems = page.getByTestId('extension-nav-root-item');
    this.extensionRegionTopLevelLists = this.extensionNavRegion.locator(':scope > ul');

    this.performanceHeading = page.getByTestId('performance-analysis-heading');
    this.performanceEnableBtn = page.getByTestId('performance-analysis-enable-btn');

    this.dockerExtensionHeading = page.getByTestId('docker-extension-heading');
    this.dockerExtensionDownloadBtn = page.getByTestId('docker-extension-download-btn');

    this.designEmbedLearnMoreBtn = page.getByTestId('design-embed-learn-more-btn');

    this.catalogSectionHeading = page.getByTestId('catalog-section-heading');
    this.catalogToggleSwitch = this.catalogSectionHeading.locator('..').getByRole('switch');
    this.catalogLink = page.getByTestId('catalog-link');

    this.adapterDocsIstioLink = page.getByTestId('adapter-docs-istio');
  }

  async goto(): Promise<void> {
    const dashboardPage = new DashboardPage(this.page);
    await dashboardPage.navigateToDashboard();
    await dashboardPage.navigateToExtensions();
    await this.page.waitForURL(/\/extensions/);
    await expect(
      this.performanceHeading
        .or(this.dockerExtensionHeading)
        .or(this.catalogSectionHeading)
        .first(),
    ).toBeVisible();
  }

  async hasNavigatorExtensionsCapability(): Promise<boolean> {
    const response = await this.page.request.get('/api/provider/capabilities');
    expect(response.ok()).toBeTruthy();
    const capabilities = await response.json();
    const navigatorExtensions = capabilities?.extensions?.navigator;
    return (
      Array.isArray(navigatorExtensions) &&
      navigatorExtensions.some((item: { show?: boolean } | null | undefined) => Boolean(item?.show))
    );
  }

  async hasExtensionNavigation(): Promise<boolean> {
    return (
      (await this.extensionNavRegion.count()) > 0 && (await this.extensionRootNavItems.count()) > 0
    );
  }

  async hasPerformanceAnalysis(): Promise<boolean> {
    return (await this.performanceHeading.count()) > 0;
  }

  async hasDockerExtension(): Promise<boolean> {
    return (await this.dockerExtensionHeading.count()) > 0;
  }

  async hasDesignEmbed(): Promise<boolean> {
    return (await this.designEmbedLearnMoreBtn.count()) > 0;
  }

  async hasIstioAdapterDocs(): Promise<boolean> {
    return (await this.adapterDocsIstioLink.count()) > 0;
  }

  async hasCatalogSection(): Promise<boolean> {
    return (await this.catalogSectionHeading.count()) > 0;
  }

  async verifyPerformanceAnalysisDetails(): Promise<void> {
    await expect(this.performanceHeading).toBeVisible();
    await expect(this.performanceEnableBtn).toBeVisible();
    await expect(this.performanceEnableBtn).toBeEnabled();
  }

  async toggleCatalog(): Promise<void> {
    const wasChecked = await this.catalogToggleSwitch.isChecked();
    const prefUpdate = this.page.waitForResponse(
      (res) => res.url().includes('/api/user/prefs') && res.request().method() === 'POST',
    );
    await this.catalogToggleSwitch.click();
    const response = await prefUpdate;
    expect(response.ok()).toBeTruthy();
    await expect(this.catalogToggleSwitch).toBeChecked({ checked: !wasChecked });
  }

  async verifyExtensionNavItemsUseTopLevelLayout(): Promise<void> {
    await expect(this.extensionNavRegion).toBeVisible();
    await expect(this.extensionRootNavItems.first()).toBeVisible();
    await expect(this.extensionRegionTopLevelLists).toHaveCount(0);
  }

  normalizeUrl(url: string): string {
    const parsedUrl = new URL(url);
    const normalizedPath = parsedUrl.pathname.replace(/\/+$/, '') || '/';
    return `${parsedUrl.origin}${normalizedPath}${parsedUrl.search}${parsedUrl.hash}`;
  }

  async verifyNewTab(locator: Locator, expectedUrl: string): Promise<void> {
    const href = await locator.getAttribute('href');

    if (href) {
      expect(href).not.toBe('');
      expect(this.normalizeUrl(href)).toBe(this.normalizeUrl(expectedUrl));
      return;
    }

    await this.page.evaluate(() => {
      window.__mesheryOpenedUrl = null;
      // Save original window.open so it can be restored after the check.
      window.__mesheryOriginalOpen = window.open;
      window.open = (...args) => {
        window.__mesheryOpenedUrl = args[0] != null ? String(args[0]) : null;
        return null;
      };
    });

    await locator.click();

    try {
      await expect
        .poll(async () => {
          const openedUrl = await this.page.evaluate(() => window.__mesheryOpenedUrl ?? null);
          return openedUrl ? this.normalizeUrl(openedUrl) : null;
        })
        .toBe(this.normalizeUrl(expectedUrl));
    } finally {
      await this.page.evaluate(() => {
        if (window.__mesheryOriginalOpen) {
          window.open = window.__mesheryOriginalOpen;
          delete window.__mesheryOriginalOpen;
        }
      });
    }
  }
}
