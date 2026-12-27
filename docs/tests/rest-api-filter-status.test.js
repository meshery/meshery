const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const test = require('node:test');
const { chromium } = require('playwright-core');

for (const layout of ['_default/rest-apis.html', 'rest-apis/single.html']) {
    test(`${layout} exposes REST filter results without moving search focus`, async t => {
        const browser = await chromium.launch({ channel: 'chrome' });
        t.after(() => browser.close());
        const page = await browser.newPage();
        const html = readFileSync(join(__dirname, '../layouts', layout), 'utf8');
        // Exercise the template's summary and script against a small endpoint list.
        const summary = html.match(/<p [^>]*data-rest-api-results-text[^>]*>.*?<\/p>/)[0];
        const script = html.match(/<script type="text\/javascript">[\s\S]*?<\/script>/)[0];
        await page.setContent(`
            <main data-rest-api-root>
                <input type="search" data-rest-api-search>
                ${summary}
                ${['pods', 'nodes'].map(id => `
                    <div class="rest-api-nav-item">
                        <a data-operation-link data-operation-id="${id}" data-search="${id}">${id}</a>
                    </div>
                    <section data-operation-panel data-operation-id="${id}"></section>
                `).join('')}
            </main>${script}`);

        const search = page.getByRole('searchbox');
        const status = page.getByRole('status');
        assert.equal(await status.count(), 1);
        for (const [query, expected] of [
            ['pods', 'Showing 1 endpoint in All resources for "pods".'],
            ['missing', 'No endpoints match the current filters.'],
            ['', 'Showing all 2 endpoints.'],
        ]) {
            await search.fill(query);
            await status.filter({ hasText: expected }).waitFor({ timeout: 3000 });
            assert.equal(await status.textContent(), expected);
            assert.ok(await search.evaluate(input => input === document.activeElement));
        }
    });
}
