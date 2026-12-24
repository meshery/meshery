import { expect, test } from '@playwright/test';
import { ExtensionsPage } from './pages/ExtensionsPage';

const URLS = {
  DESIGNS: {
    DOCS: 'https://docs.meshery.io/',
    DESIGNER_EMBED: 'https://meshery.io/extensions/meshery-design-embed',
  },
  DOCKER: {
    EXTENSION: 'https://hub.docker.com/extensions/meshery/docker-extension-meshery',
  },
  MESHERY: {
    CATALOG: 'https://meshery.io/catalog',
    ADAPTER_DOCS: 'https://docs.meshery.io/concepts/architecture/adapters',
  },
};

test.describe('Extensions Section Tests', () => {
  test.describe.configure({ timeout: 180_000 });

  test('Verify extension nav items use top-level layout', async ({ page }) => {
    const extensionsPage = new ExtensionsPage(page);
    const [hasVisibleExtensions] = await Promise.all([
      extensionsPage.hasNavigatorExtensionsCapability(),
      page.goto('/', { waitUntil: 'domcontentloaded' }),
    ]);
    test.skip(!hasVisibleExtensions, 'The provider has no visible Navigator extensions.');
    await extensionsPage.verifyExtensionNavItemsUseTopLevelLayout();
  });

  test('Verify Meshery Catalog Section Details', async ({ page }) => {
    const extensionsPage = new ExtensionsPage(page);
    await extensionsPage.openCatalog();
    const initialChecked = (await extensionsPage.getCatalogPreference()) ?? true;
    await expect(extensionsPage.catalogToggleSwitch).toBeChecked({ checked: initialChecked });

    const restoreCatalog = async () => {
      if ((await extensionsPage.catalogToggleSwitch.isChecked()) !== initialChecked) {
        await extensionsPage.toggleCatalog(initialChecked);
      }
      expect(await extensionsPage.getCatalogPreference()).toBe(initialChecked);
    };

    try {
      await extensionsPage.toggleCatalog(!initialChecked);
      await extensionsPage.verifyNewTab(extensionsPage.catalogLink, URLS.MESHERY.CATALOG);
    } catch (error) {
      await restoreCatalog().catch((cleanupError) => {
        test.info().annotations.push({
          type: 'Catalog cleanup failure',
          description: String(cleanupError),
        });
      });
      throw error;
    }
    await restoreCatalog();
  });

  test.describe(() => {
    let extensionsPage: ExtensionsPage;

    test.beforeEach(async ({ page }) => {
      extensionsPage = new ExtensionsPage(page);
      await extensionsPage.goto();
    });

    test('Verify Performance Analysis Details', async () => {
      test.skip(
        !(await extensionsPage.hasPerformanceAnalysis()),
        'Performance Analysis section is not rendered for this provider in CI.',
      );
      await extensionsPage.verifyPerformanceAnalysisDetails();
    });

    test('Verify Meshery Docker Extension Details', async () => {
      test.skip(
        !(await extensionsPage.hasDockerExtension()),
        'Docker extension section is not rendered for this provider in CI.',
      );
      await expect(extensionsPage.dockerExtensionHeading).toBeVisible();
      await extensionsPage.verifyNewTab(
        extensionsPage.dockerExtensionDownloadBtn,
        URLS.DOCKER.EXTENSION,
      );
    });

    test('Verify Meshery Design Embed Details', async () => {
      test.skip(
        !(await extensionsPage.hasDesignEmbed()),
        'Design Embed section is not rendered for this provider in CI.',
      );
      await expect(extensionsPage.designEmbedLearnMoreBtn).toBeVisible();
      await extensionsPage.verifyNewTab(
        extensionsPage.designEmbedLearnMoreBtn,
        URLS.DESIGNS.DESIGNER_EMBED,
      );
    });

    test('Verify Meshery Adapter for Istio Section', async () => {
      test.skip(
        !(await extensionsPage.hasIstioAdapterDocs()),
        'Istio adapter docs link is not rendered for this provider in CI.',
      );
      await extensionsPage.verifyNewTab(
        extensionsPage.adapterDocsIstioLink,
        URLS.MESHERY.ADAPTER_DOCS,
      );
    });
  });
});
