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
                        <a data-operation-link data-operation-id="${id}" data-tag-name="cluster" data-search="${id} cluster">${id}</a>
                    </div>
                    <section data-operation-panel data-operation-id="${id}"><h3 id="${id}-response">Response</h3></section>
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

        // Fragment navigation must reveal the active link as well as the panel.
        for (const [query, hash, id, retained] of [
            ['pods', 'nodes', 'nodes', ''],
            ['nodes', 'pods-response', 'pods', ''],
            ['cluster', 'nodes-response', 'nodes', 'cluster'],
        ]) {
            await search.fill(query);
            await status.filter({ hasText: `for "${query}"` }).waitFor({ timeout: 3000 });
            await page.evaluate(target => new Promise(resolve => {
                window.addEventListener('hashchange', () => resolve(), { once: true });
                location.hash = target;
            }), hash);
            assert.equal(await search.inputValue(), retained);
            const active = page.locator(`[data-operation-link][data-operation-id="${id}"]`);
            assert.equal(await active.getAttribute('aria-current'), 'true');
            assert.ok(await active.isVisible());
            assert.ok(await page.locator(`[data-operation-panel][data-operation-id="${id}"]`).isVisible());
        }
    });
}
