import { test as base, expect, type Page } from '@playwright/test';
import { DYNAMIC_TIMEOUTS } from '../delays';
import { ENV } from '../env';

/* eslint-disable react-hooks/rules-of-hooks */

function getMeshmapDesignUrl(id?: string): string {
  return `${ENV.MESHERY_SERVER_URL}/extension/meshmap${id ? `?design=${id}` : ''}`;
}

// Follows Page Object pattern
export class DesignsPage {
  readonly page: Page;

  constructor(page: Page) {
    this.page = page;
  }

  async loadDefault(): Promise<void> {
    await this.page.goto(getMeshmapDesignUrl());
    await expect(this.page.getByTestId('DesignerContainer')).toBeVisible();
  }

  async loadDesign(id: string): Promise<void> {
    await this.page.goto(getMeshmapDesignUrl(id));
    await expect(this.page.getByTestId('DesignerContainer')).toBeVisible();
  }

  // NOTE: Refactor the import form to use accessible labels
  // and proper roles selectors to make it easier to test
  async importDesignFromURI(
    type: string,
    uri: string,
    name: string,
    expectedNumberOfComponents = 1,
  ): Promise<void> {
    const timeout = DYNAMIC_TIMEOUTS.DESING_IMPORT(expectedNumberOfComponents);
    const page = this.page;
    await page.getByRole('tab', { name: 'Designs' }).click();
    await page.getByRole('button', { name: 'Import Design' }).click();
    await page.getByLabel('Meshery Design').click();
    await page.locator('li').filter({ hasText: type }).click();
    await page.getByLabel('URL *').fill(uri);
    await page.getByLabel('Design file name').fill(name);
    await page.getByRole('button', { name: 'Import' }).click();
    const designsTable = page.getByRole('table', { name: 'sidepabel-tab-content' });
    await expect(designsTable).toBeVisible();

    // check if imported design is shown in getSidePanelTab
    await expect(designsTable.getByTitle(`designs-table-row-${name}`)).toBeVisible({
      timeout,
    });
  }

  async loadDesignFromSidePanel(name: string): Promise<void> {
    const page = this.page;
    await page.getByRole('tab', { name: 'Designs' }).click();
    const designsTable = page.getByRole('table', { name: 'sidepabel-tab-content' });
    await expect(designsTable).toBeVisible();
    await designsTable.getByTitle(`designs-table-row-${name}`).click();
  }
}

export class ConnectionsPage {
  readonly page: Page;

  constructor(page: Page) {
    this.page = page;
  }
}

export const test = base.extend<{ designsPage: DesignsPage }>({
  designsPage: async ({ page }, use) => {
    const designerPage = new DesignsPage(page);
    await designerPage.loadDefault();
    await use(designerPage);
  },
});

export { expect };
