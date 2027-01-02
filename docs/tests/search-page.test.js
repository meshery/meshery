// Run after building docs with Hugo. Requires Chrome and the docs dev dependencies.
const assert = require('node:assert/strict');
const { join } = require('node:path');
const test = require('node:test');
const { chromium } = require('playwright-core');

test('docs search announces the displayed results without moving focus', async t => {
    const browser = await chromium.launch({ channel: 'chrome' });
    t.after(() => browser.close());
    const page = await browser.newPage();
    const docs = join(__dirname, '..');
    const index = [
        { ref: '/guide/', title: 'Meshery guide' },
        { ref: '/install/', title: 'Meshery installation' },
        { ref: '/cert-manager/', title: 'cert-manager' },
        { ref: '/project/releases/1/', title: 'Meshery release' },
    ];

    // Use the built search markup with local scripts and a deterministic index.
    await page.route('**/*', route => {
        const request = route.request();
        if (request.isNavigationRequest()) {
            return route.fulfill({ path: join(docs, 'public/search/index.html') });
        }
        if (request.resourceType() === 'xhr' && request.url().endsWith('.json')) {
            return new URL(page.url()).searchParams.get('q') === 'failure'
                ? route.fulfill({ status: 503 })
                : route.fulfill({ json: index });
        }
        return route.abort();
    });

    const prefixHrefs = ['/guide/', '/install/'];
    for (const [query, expected, links, expectedHrefs] of [
        ['meshery', '2 results found.', 2, prefixHrefs],
        ['meshery *', '2 results found.', 2, prefixHrefs],
        ['*', 'No results found.', 0],
        ['** ***', 'No results found.', 0],
        ['mesh meshery', '2 results found.', 2, prefixHrefs],
        ['mesh* inst', '2 results found.', 2, prefixHrefs],
        ['mesh inst', '2 results found.', 2, prefixHrefs],
        ['inst mesh', '2 results found.', 2, prefixHrefs],
        ['guide', '1 result found.', 1],
        ['cert-manager', '1 result found.', 1],
        ['--', 'No results found.', 0],
        ['release', 'No results found.', 0],
        ['missing', 'No results found.', 0],
        ['  ', 'Please enter a search term.', 0],
        ['failure', 'Error loading search index. Please check the console.', 0],
    ]) {
        await t.test(query.trim() || 'empty query', async () => {
            await page.goto('https://docs.test/search/?q=' + encodeURIComponent(query));
            // Recheck docs/package.json pins when changing these production scripts.
            // Search captures jQuery 3.3.1 from layouts/partials/head.html before
            // the footer loads another copy. Tests use 3.7.1. Lunr comes from
            // the unversioned unpkg URL in layouts/_default/search.html (currently 2.3.9).
            await page.addScriptTag({ path: require.resolve('jquery') });
            await page.addScriptTag({ path: require.resolve('lunr') });
            const status = page.getByRole('status');
            assert.equal(await status.count(), 1);
            const initialStatus = await status.elementHandle();
            await page.locator('#search-title').evaluate(el => {
                el.tabIndex = -1;
                el.focus();
            });
            await page.addScriptTag({ path: join(docs, 'public/js/search-page.js') });
            await status.filter({ hasText: expected }).waitFor({ timeout: 5000 });
            // Live updates must reach the existing region, not a replacement.
            assert.equal(await initialStatus.textContent(), expected);
            const results = page.locator('#search-results a');
            assert.equal(await results.count(), links);
            if (['inst mesh', 'mesh inst', 'mesh* inst'].includes(query)) {
                const title = results.filter({ hasText: 'Meshery installation' });
                assert.deepEqual(await title.locator('.search-highlight').allTextContents(), ['Mesh', 'inst']);
                assert.equal(await title.textContent(), 'Meshery installation');
            }
            if (query === 'meshery *' || query === 'mesh meshery') {
                assert.deepEqual(await results.locator('.search-highlight').allTextContents(), ['Meshery', 'Meshery']);
            }
            if (expectedHrefs) {
                const hrefs = await results.evaluateAll(anchors => anchors.map(a => a.getAttribute('href')));
                const root = await page.evaluate(() =>
                    document.querySelector('a.navbar-brand, #td-section-nav a.tree-root')?.href || location.origin
                );
                const urls = expectedHrefs.map(path => new URL(path.slice(1), root).href);
                assert.deepEqual(hrefs.sort(), urls.sort());
            }
            assert.equal(await page.evaluate(() => document.activeElement.id), 'search-title');
        });
    }
});
