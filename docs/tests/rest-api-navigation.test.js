// Run with node --test docs/tests/rest-api-navigation.test.js after building the docs.
const assert = require('node:assert/strict');
const { join } = require('node:path');
const test = require('node:test');
const { chromium } = require('playwright-core');

test('Enter follows a REST endpoint link to its operation heading', async t => {
    const browser = await chromium.launch({ channel: 'chrome' });
    t.after(() => browser.close());
    const page = await browser.newPage({ reducedMotion: 'reduce' });
    const path = join(__dirname, '../public/reference/rest-apis/endpoints/index.html');
    await page.route('**/*', route => route.request().isNavigationRequest()
        ? route.fulfill({ path })
        : route.abort());
    await page.goto('https://docs.test/reference/rest-apis/endpoints/#get-api-registry-connections');
    assert.equal(await page.locator('.rest-api-operation__path:focus').count(), 0, 'initial load keeps focus');

    // Filtering can select an operation automatically. Keep focus in the input.
    const search = page.locator('[data-rest-api-search]');
    await search.fill('/api/registry/connections');
    assert.ok(await search.evaluate(el => el === document.activeElement));

    const link = page.locator('a[href="#post-api-registry-connections"]');
    await link.click();
    assert.ok(await link.evaluate(el => el === document.activeElement), 'pointer click keeps link focus');

    await page.locator('a[href="#get-api-registry-connections"]').press('Enter');
    const heading = page.locator('[data-operation-panel].is-active h2.rest-api-operation__path');
    assert.equal(await heading.getAttribute('id'), 'get-api-registry-connections');
    assert.ok(await heading.evaluate(el => el === document.activeElement), 'Enter focuses the heading');
    assert.equal(await heading.getAttribute('tabindex'), '-1');

    // A missing heading must not interrupt panel selection or scrolling.
    const errors = [];
    page.on('pageerror', error => errors.push(error.message));
    await page.locator('#post-api-registry-connections').evaluate(el => el.remove());
    await link.press('Enter');
    assert.equal(await page.locator('[data-operation-panel].is-active').getAttribute('data-operation-id'),
        'post-api-registry-connections');
    assert.deepEqual(errors, []);
});
