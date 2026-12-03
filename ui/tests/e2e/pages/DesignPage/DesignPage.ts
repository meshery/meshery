import type { Locator, Page } from '@playwright/test';
import { ImportModal } from './components/ImportModal';
import { DashboardPage } from '../DashboardPage';
import { DeployModal } from './components/DeployModal';

export type DesignVisibility = 'public' | 'published';

interface BaseCardElements {
  display: {
    card: Locator;
    name: Locator;
    visibility: Locator;
    modifiedDate: Locator;
    actionsBar: Locator;
  };
  actionToggleBtn: Locator;
  actionElements: {
    validate: Locator;
    dryRun: Locator;
    deploy: Locator;
    unDeploy: Locator;
    clone: Locator;
    download: Locator;
    edit: Locator;
    info: Locator;
  };
}

interface CardElements extends Omit<BaseCardElements, 'actionElements'> {
  actionElements: BaseCardElements['actionElements'] & Record<string, Locator>;
}

export class DesignPage {
  readonly page: Page;
  readonly DashboardPage: DashboardPage;
  readonly DeployModal: DeployModal;
  readonly ImportModal: ImportModal;
  readonly pageLoader: Locator;
  readonly createDesignBtn: Locator;
  readonly importDesignBtn: Locator;
  readonly searchBar: Locator;
  readonly searchBtn: Locator;
  readonly designGrid: Locator;
  readonly designCards: Locator;
  readonly deleteDesignBtn: Locator;
  readonly deleteDesignModalHeader: Locator;
  readonly deleteConfirmationBtn: Locator;
  readonly universalFilter: Locator;
  readonly visibilityFilter: Locator;
  readonly filterApplyBtn: Locator;

  constructor(page: Page) {
    this.page = page;
    this.DashboardPage = new DashboardPage(page);
    this.DeployModal = new DeployModal(page);
    this.ImportModal = new ImportModal(page);

    this.pageLoader = page.getByTestId('page-loader');
    this.createDesignBtn = page.getByTestId('meshery-patterns-create-design-btn');
    this.importDesignBtn = page.getByTestId('meshery-patterns-import-design-btn');
    this.searchBar = page.getByTestId('meshery-patterns-search-bar');
    this.searchBtn = page.getByTestId('meshery-patterns-search-btn');
    this.designGrid = page.getByTestId('meshery-patterns-grid');
    this.designCards = page.getByTestId('meshery-pattern-card-item');
    this.deleteDesignBtn = page.getByTestId('pattern-btn-delete');

    this.deleteDesignModalHeader = page.getByTestId('modal-header');
    this.deleteConfirmationBtn = page.getByTestId('prompt-primary-button');

    this.universalFilter = page.getByTestId('meshery-patterns-universal-filter');
    this.visibilityFilter = page.getByTestId('meshery-patterns-universal-filter-select-visibility');
    this.filterApplyBtn = page.getByTestId('meshery-patterns-universal-filter-apply-btn');
  }

  async navigateTo(): Promise<void> {
    await this.DashboardPage.navigateToDashboard();
    await this.DashboardPage.navigateToDesigns();
    await this.pageLoader.waitFor({ state: 'detached' });
  }

  async navigateToDesignConfigurator(): Promise<void> {
    await this.applyVisibilityFilter('published');
    const firstCard = this.getFirstCardByVisibilityBadge('published');
    const cardElements = this.getCardElements(firstCard, 'published');
    await cardElements.actionElements.edit.click();
  }

  async clickImportDesignButton(): Promise<void> {
    await this.importDesignBtn.click();
  }

  getBaseCardElements(card: Locator): BaseCardElements {
    return {
      display: {
        card: card,
        name: card.getByTestId('pattern-card-name'),
        visibility: card.getByTestId('visibility-chip-menu'),
        modifiedDate: card.getByTestId('pattern-card-modified-on'),
        actionsBar: card.getByTestId('pattern-card-actions'),
      },
      actionToggleBtn: card.getByTestId('action-btn-toggle'),
      actionElements: {
        validate: this.page.getByTestId('action-btn-option-Validate'),
        dryRun: this.page.getByTestId('action-btn-option-Dry Run'),
        deploy: this.page.getByTestId('action-btn-option-Deploy'),
        unDeploy: this.page.getByTestId('action-btn-option-Undeploy'),
        clone: card.getByTestId('pattern-btn-clone'),
        download: card.getByTestId('pattern-btn-download'),
        edit: card.getByTestId('pattern-btn-edit'),
        info: card.getByTestId('pattern-btn-info'),
      },
    };
  }

  async applyVisibilityFilter(visibility: DesignVisibility): Promise<void> {
    await this.universalFilter.click();
    await this.visibilityFilter.first().click();
    await this.page.getByTestId(`meshery-patterns-universal-filter-option-${visibility}`).click();

    await this.filterApplyBtn.click();
  }

  getFirstCardByVisibilityBadge(visibility: DesignVisibility): Locator {
    return this.designCards
      .filter({
        has: this.page.getByTestId(`design-visibility-${visibility}`),
      })
      .first();
  }

  getCardElements(card: Locator, visibility: DesignVisibility): CardElements {
    const baseElements = this.getBaseCardElements(card);

    const extraActions: Record<string, Locator> = {};
    const actionElements = this._getCardActionsMap()[visibility] || [];
    actionElements.forEach((element) => {
      extraActions[element] = card.getByTestId(`pattern-btn-${element}`);
    });

    return {
      ...baseElements,
      display: {
        ...baseElements.display,
      },
      actionElements: {
        ...baseElements.actionElements,
        ...extraActions,
      },
    };
  }

  _getCardActionsMap(): Record<DesignVisibility, string[]> {
    return {
      public: [],
      published: ['unpublish'],
    };
  }
}
