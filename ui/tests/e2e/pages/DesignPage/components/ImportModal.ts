import type { Locator, Page } from '@playwright/test';
import path from 'path';

export type ImportDesignType = 'File' | 'URL';

export class ImportModal {
  readonly page: Page;
  readonly modal: Locator;
  readonly designFileInput: Locator;
  readonly urlInput: Locator;
  readonly fileChoose: Locator;
  readonly importBtn: Locator;

  constructor(page: Page) {
    this.page = page;
    this.modal = page.getByTestId('import-design-modal');
    this.designFileInput = page.getByLabel('Design file name');
    this.urlInput = page.getByLabel('URL *');
    this.fileChoose = page.getByRole('textbox', { name: 'file', exact: true });
    this.importBtn = page.getByRole('button', { name: 'Import' });
  }

  async clickImportType(type: ImportDesignType): Promise<void> {
    await this.page.getByRole('radio', { name: type }).click();
  }

  importDesign(type: ImportDesignType, fileOrUrl: string, designName: string): Promise<void> {
    if (type === 'File') {
      return this._importDesignFromFile(fileOrUrl, designName);
    } else if (type === 'URL') {
      return this._importDesignFromURL(fileOrUrl, designName);
    } else {
      throw new Error('Invalid import type');
    }
  }

  // TODO: filechooser is nolonger shown but a intemediate import modal is shown
  async _importDesignFromFile(filePath: string, designName: string): Promise<void> {
    await this.designFileInput.fill(designName);
    const fileChooserPromoise = this.page.waitForEvent('filechooser');
    await this.fileChoose.click();
    const fileChooser = await fileChooserPromoise;
    await fileChooser.setFiles(path.resolve(filePath));
    await this.importBtn.click();
  }

  async _importDesignFromURL(url: string, designName: string): Promise<void> {
    await this.urlInput.fill(url);
    await this.designFileInput.fill(designName);
    await this.importBtn.click();
  }
}
