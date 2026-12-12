import { expect, type Locator, type Page } from '@playwright/test';

export class DeployModal {
  readonly page: Page;
  readonly modalContent: Locator;
  readonly nextButton: Locator;
  readonly checkboxBypassDryRun: Locator;
  readonly loader: Locator;

  constructor(page: Page) {
    this.page = page;
    this.modalContent = page.getByTestId('stepper-content');
    this.nextButton = page.getByTestId('deploy-stepper-next-btn');
    this.checkboxBypassDryRun = page.getByTestId('bypass-dry-run-checkbox');
    this.loader = page.getByTestId('loading');
  }

  getStepLabel(index: number): Locator {
    return this.page.getByTestId(`step-label-${index}`);
  }

  getEnvironmentSelect(envKey: string): Locator {
    return this.page.getByTestId(`env-${envKey}`);
  }

  async expectStepToBeVisible(index: number): Promise<void> {
    const step = this.getStepLabel(index);
    await expect(step).toBeVisible();
  }

  async goToNextStep(): Promise<void> {
    await this.nextButton.click();
  }

  async toggleBypassDryRun(): Promise<void> {
    await this.checkboxBypassDryRun.click();
  }

  async selectEnvironment(envKey: string): Promise<void> {
    const envSelector = this.getEnvironmentSelect(envKey);
    await envSelector.click();
  }

  async waitForLoader(): Promise<void> {
    await this.loader.waitFor({ state: 'detached' });
  }

  async deployWithBypass(): Promise<void> {
    const errorMessage = this.page.getByTestId('dry-run-summary-errors');
    if (await errorMessage.isVisible()) {
      await this.toggleBypassDryRun();
    }
    await this.goToNextStep();
  }
}
