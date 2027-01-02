import type { Locator, Page } from '@playwright/test';

export class ProviderSelectionPage {
  readonly page: Page;
  readonly providerDropdown: Locator;

  constructor(page: Page) {
    this.page = page;
    this.providerDropdown = this.page.getByLabel('Select Provider');
  }

  getProviderMenuItem(providerName: string): Locator {
    return this.page.getByRole('menuitem', { name: providerName });
  }

  async navigateToProviderSelection(): Promise<void> {
    await this.page.goto('/provider');
  }

  async selectProvider(providerName: string): Promise<void> {
    await this.providerDropdown.click();
    await this.getProviderMenuItem(providerName).click();
  }
}
