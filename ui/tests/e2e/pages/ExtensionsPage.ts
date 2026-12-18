import { expect, type Locator, type Page, type Request } from '@playwright/test';
import { DashboardPage } from './DashboardPage';

const USER_PREFERENCES_PATH = '/api/user/prefs';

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
    await this.page.waitForURL((url) => url.pathname === '/extensions');
    await expect(this.page).toHaveTitle('Extensions | Meshery');
  }

  async openCatalog(): Promise<void> {
    const startupWrites: Request[] = [];
    const recordStartupWrite = (request: Request) => {
      const path = new URL(request.url()).pathname;
      const method = request.method();
      if (
        (method === 'GET' && path === '/api/system/sync') ||
        (method === 'POST' && path === USER_PREFERENCES_PATH)
      ) {
        startupWrites.push(request);
      }
    };

    this.page.on('request', recordStartupWrite);
    try {
      await this.goto();
      await expect(this.catalogSectionHeading).toBeVisible();
      await this.page.evaluate(
        () => new Promise<void>((resolve) => requestIdleCallback(() => resolve())),
      );

      for (const request of startupWrites) {
        const response = await request.response();
        const description = `${request.method()} ${request.url()}`;
        if (!response) {
          throw new Error(`Startup request failed before its response: ${description}`);
        }
        const error = (await response.finished()) ?? request.failure();
        expect(error, `Startup request failed: ${description}`).toBeNull();
      }
    } finally {
      this.page.off('request', recordStartupWrite);
    }
  }

  async hasNavigatorExtensionsCapability(): Promise<boolean> {
    const response = await this.page.waitForResponse(
      (response) =>
        new URL(response.url()).pathname === '/api/provider/capabilities' &&
        response.request().method() === 'GET',
    );
    expect(response.ok(), `Provider capabilities returned HTTP ${response.status()}`).toBe(true);
    const capabilities = await response.json();
    const navigatorExtensions = capabilities?.extensions?.navigator;
    return (
      Array.isArray(navigatorExtensions) &&
      navigatorExtensions.some((item: { show?: boolean } | null | undefined) => Boolean(item?.show))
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

  async verifyPerformanceAnalysisDetails(): Promise<void> {
    await expect(this.performanceHeading).toBeVisible();
    await expect(this.performanceEnableBtn).toBeVisible();
    await expect(this.performanceEnableBtn).toBeEnabled();
  }

  async getCatalogPreference(): Promise<boolean | undefined> {
    const response = await this.page.request.get(USER_PREFERENCES_PATH);
    await expect(response).toBeOK();
    const preferences = await response.json();
    return preferences?.usersExtensionPreferences?.catalogContent;
  }

  async toggleCatalog(checked: boolean): Promise<void> {
    const preferencesUrl = new URL(USER_PREFERENCES_PATH, this.page.url()).href;
    const [response] = await Promise.all([
      this.page.waitForResponse((response) => {
        const request = response.request();
        return (
          response.url() === preferencesUrl &&
          request.method() === 'POST' &&
          request.postDataJSON()?.usersExtensionPreferences?.catalogContent === checked
        );
      }),
      this.catalogToggleSwitch.click(),
    ]);
    expect(response.ok(), `Catalog preference write returned HTTP ${response.status()}`).toBe(true);
    const preferences = await response.json();
    expect(preferences?.usersExtensionPreferences?.catalogContent).toBe(checked);
    await expect(this.catalogToggleSwitch).toBeChecked({ checked });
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
