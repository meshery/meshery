// Run with node --test tests/skip-link.test.js after building the docs.
const assert = require('node:assert/strict');
const { basename, join } = require('node:path');
const test = require('node:test');
const { chromium } = require('playwright-core');

test('keyboard users can bypass docs navigation without JavaScript', async t => {
    const browser = await chromium.launch({ channel: 'chrome' });
    t.after(() => browser.close());
    const root = join(__dirname, '../public');

    for (const width of [375, 1440]) {
        await t.test(`${width}px`, async () => {
            const page = await browser.newPage({ javaScriptEnabled: false, viewport: { width, height: 800 } });
            // Serve the built page and its local styles, including preview-prefixed URLs.
            await page.route('**/*', route => {
                const url = new URL(route.request().url());
                if (url.hostname !== 'docs.test') return route.abort();
                if (route.request().isNavigationRequest()) {
                    return route.fulfill({ path: join(root, 'concepts/logical/workspaces/index.html') });
                }
                if (url.pathname.endsWith('.css')) {
                    return route.fulfill({ path: join(root, 'css', basename(url.pathname)) });
                }
                return route.abort();
            });
            await page.goto('https://docs.test/concepts/logical/workspaces/');
            const skip = page.getByRole('link', { name: 'Skip to main content', exact: true });
            assert.equal(await skip.count(), 1);
            assert.ok(await skip.evaluate(el => el.getBoundingClientRect().bottom <= 0));

            await page.keyboard.press('Tab');
            assert.ok(await skip.evaluate(el => {
                const rect = el.getBoundingClientRect();
                return el === document.activeElement &&
                    document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2) === el;
            }), 'the first Tab must reveal the skip link above the fixed header');

            // Readers can also continue to the normal navigation.
            await page.keyboard.press('Tab');
            assert.equal(await page.locator('header nav :focus').count(), 1);
            await page.keyboard.press('Shift+Tab');
            await page.keyboard.press('Enter');
            assert.ok(await page.locator('main').evaluate(el => el === document.activeElement));
            await page.keyboard.press('Tab');
            assert.equal(await page.locator('main :focus').count(), 1);
            await page.close();
        });
    }
});
