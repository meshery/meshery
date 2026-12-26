import { expect, type Locator, type Page, type Request, type Response } from '@playwright/test';
import { DashboardPage } from './DashboardPage';

const USER_PREFERENCES_PATH = '/api/user/prefs';
const CATALOG_WRITE_TIMEOUT = 30_000;

function isSystemSync(request: Request): boolean {
  return request.method() === 'GET' && new URL(request.url()).pathname === '/api/system/sync';
}

async function waitForPreferenceWrite(request: Request): Promise<Response> {
  const response = request.failure() ? null : await request.response();
  const description = `${request.method()} ${request.url()}`;
  if (!response) {
    throw new Error(`${description} failed: ${request.failure()?.errorText ?? 'no response'}`);
  }
  const error = (await response.finished()) ?? request.failure();
  expect(error, `${description} failed`).toBeNull();
  return response;
}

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
    this.catalogToggleSwitch = this.catalogSectionHeading
      .locator('..')
      .locator('input[name="OperatorSwitch"]');
    this.catalogLink = page.getByTestId('catalog-link');

    this.adapterDocsIstioLink = page.getByTestId('adapter-docs-istio');
  }

  async goto(): Promise<void> {
    const dashboardPage = new DashboardPage(this.page);
    await dashboardPage.navigateToDashboard();
    await this.navigateToExtensions(dashboardPage);
  }

  private async navigateToExtensions(dashboardPage: DashboardPage): Promise<void> {
    await dashboardPage.navigateToExtensions();
    await this.page.waitForURL((url) => url.pathname === '/extensions');
    await expect(this.page).toHaveTitle('Extensions | Meshery');
    await expect(
      this.performanceHeading
        .or(this.dockerExtensionHeading)
        .or(this.designEmbedLearnMoreBtn)
        .or(this.catalogSectionHeading)
        .or(this.adapterDocsIstioLink)
        .first(),
    ).toBeVisible();
  }

  async openCatalog(): Promise<void> {
    const dashboardPage = new DashboardPage(this.page);
    const startupWrites = new Set<Request>();
    const recordStartupWrite = (request: Request) => {
      if (
        isSystemSync(request) ||
        (request.method() === 'POST' && new URL(request.url()).pathname === USER_PREFERENCES_PATH)
      ) {
        startupWrites.add(request);
      }
    };

    this.page.on('request', recordStartupWrite);
    try {
      const [dashboardSync] = await Promise.all([
        this.page.waitForRequest(isSystemSync),
        dashboardPage.navigateToDashboard(),
      ]);
      await waitForPreferenceWrite(dashboardSync);
      startupWrites.delete(dashboardSync);

      await this.navigateToExtensions(dashboardPage);
      await expect(this.catalogSectionHeading).toBeVisible();

      for (const request of startupWrites) {
        await waitForPreferenceWrite(request);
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
    const { promise: write, resolve, reject } = Promise.withResolvers<Response>();
    const onWriteSettled = (request: Request) => {
      if (
        request.url() === preferencesUrl &&
        request.method() === 'POST' &&
        request.postDataJSON()?.usersExtensionPreferences?.catalogContent === checked
      ) {
        void waitForPreferenceWrite(request).then(resolve, reject);
      }
    };

    this.page.on('requestfinished', onWriteSettled);
    this.page.on('requestfailed', onWriteSettled);
    const timeout = setTimeout(() => {
      reject(new Error(`Timed out waiting for the Catalog preference write to ${checked}`));
    }, CATALOG_WRITE_TIMEOUT);
    const [response] = await Promise.all([
      write,
      this.catalogToggleSwitch.click({ timeout: CATALOG_WRITE_TIMEOUT }),
    ]).finally(() => {
      clearTimeout(timeout);
      this.page.off('requestfinished', onWriteSettled);
      this.page.off('requestfailed', onWriteSettled);
    });

    expect(response.ok(), `Catalog preference write returned HTTP ${response.status()}`).toBe(true);
    const preferences = await response.json();
    expect(preferences?.usersExtensionPreferences?.catalogContent).toBe(checked);
    await expect(this.catalogToggleSwitch).toBeChecked({ checked, timeout: CATALOG_WRITE_TIMEOUT });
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
