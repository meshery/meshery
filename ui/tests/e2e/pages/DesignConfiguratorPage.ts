import type { Locator, Page } from '@playwright/test';

export class DesignConfiguratorPage {
  readonly page: Page;
  readonly appBar: Locator;
  readonly codeEditor: Locator;
  readonly categorySelector: Locator;
  readonly databaseCategory: Locator;
  readonly analyticsCategory: Locator;
  readonly modelSelector: Locator;
  readonly modelAzure: Locator;
  readonly modelContainer: Locator;
  readonly saveButton: Locator;
  readonly updateButton: Locator;

  constructor(page: Page) {
    this.page = page;

    this.appBar = page.getByTestId('design-configurator-app-bar');
    this.codeEditor = page.getByTestId('design-configurator-code-editor');
    this.categorySelector = page.getByTestId('category-selector');
    this.databaseCategory = page.getByTestId('Database');
    this.analyticsCategory = page.getByTestId('Analytics');
    this.modelSelector = page.getByTestId('model-selector');
    this.modelAzure = page.getByTestId('azure-db-for-mysql');
    this.modelContainer = page.getByTestId('model-component-list');
    this.saveButton = page.getByTestId('design-configurator-save-design-btn');
    this.updateButton = page.getByTestId('design-configurator-update-design-btn');
  }

  async navigateTo(designId?: string): Promise<void> {
    const query = designId ? `?design_id=${designId}` : '';
    await this.page.goto(`/configuration/designs/configurator${query}`);
  }

  async saveDesign(): Promise<void> {
    await this.saveButton.click();
  }

  async updateDesign(): Promise<void> {
    await this.updateButton.click();
  }
}
