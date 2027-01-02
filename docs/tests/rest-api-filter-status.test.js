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

    test(`${layout} keeps endpoint permalinks consistent when filters change`, async t => {
        const browser = await chromium.launch({ channel: 'chrome' });
        t.after(() => browser.close());
        const page = await browser.newPage({ reducedMotion: 'reduce' });
        const html = readFileSync(join(__dirname, '../layouts', layout), 'utf8');
        const summary = html.match(/<p [^>]*data-rest-api-results-text[^>]*>.*?<\/p>/)[0];
        const script = html.match(/<script type="text\/javascript">[\s\S]*?<\/script>/)[0];
        const fixture = `
            <h1 id="overview">REST API reference</h1>
            <main data-rest-api-root>
                <input type="search" data-rest-api-search>
                <button data-tag-filter="all" data-tag-label="All resources">All resources</button>
                ${summary}
                ${['pods', 'nodes'].map(id => `
                    <button data-tag-filter="${id}" data-tag-label="${id}">${id}</button>
                    <div class="rest-api-nav-item">
                        <a href="#${id}" data-operation-link data-operation-id="${id}" data-tag-name="${id}" data-search="${id}">${id}</a>
                    </div>
                    <section data-operation-panel data-operation-id="${id}"><h3 id="${id}-response">Response</h3></section>
                `).join('')}
            </main>${script}`;
        await page.route('https://docs.test/**', route => route.fulfill({ body: fixture, contentType: 'text/html' }));
        const base = 'https://docs.test/reference/rest-apis/endpoints/?source=docs';
        const search = page.getByRole('searchbox');
        const status = page.getByRole('status');
        const panel = id => page.locator(`[data-operation-panel][data-operation-id="${id}"]`);

        // Switching resources from a nested anchor must replace the old permalink.
        await page.goto(base + '#pods-response');
        assert.ok(await panel('pods').isVisible());
        await page.getByRole('button', { name: 'nodes', exact: true }).click();
        assert.ok(await panel('nodes').isVisible());
        assert.equal(page.url(), base + '#nodes');
        await page.reload();
        assert.ok(await panel('nodes').isVisible());

        // Search within all resources: the current link remains if it still matches.
        await page.getByRole('button', { name: 'All resources' }).click();
        await page.evaluate(() => new Promise(resolve => {
            window.addEventListener('hashchange', resolve, { once: true });
            location.hash = 'nodes-response';
        }));
        await page.getByRole('button', { name: 'All resources' }).click();
        await search.fill('nodes');
        await status.filter({ hasText: 'for "nodes"' }).waitFor({ timeout: 3000 });
        assert.equal(page.url(), base + '#nodes-response');
        await search.fill('pods');
        await status.filter({ hasText: 'for "pods"' }).waitFor({ timeout: 3000 });
        assert.ok(await panel('pods').isVisible());
        assert.equal(page.url(), base + '#pods');
        assert.ok(await search.evaluate(input => input === document.activeElement));

        // An empty result has no endpoint to share. Preserve the query string.
        await search.fill('missing');
        await status.filter({ hasText: 'No endpoints match' }).waitFor({ timeout: 3000 });
        assert.equal(page.url(), base);
        assert.equal(await page.locator('[data-operation-panel]:visible').count(), 0);

        // Generic page headings are not operation permalinks.
        await page.goto(base + '#overview');
        await search.fill('nodes');
        await status.filter({ hasText: 'for "nodes"' }).waitFor({ timeout: 3000 });
        assert.equal(page.url(), base + '#overview');
    });
}
