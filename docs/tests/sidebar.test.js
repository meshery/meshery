// With Hugo Extended and Chrome installed, from docs/ run:
// npm install --no-save --package-lock=false playwright jquery@3
// node --test tests/sidebar.test.js
const assert = require('node:assert/strict');
const { execFileSync } = require('node:child_process');
const { cpSync, existsSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } = require('node:fs');
const { tmpdir } = require('node:os');
const { join } = require('node:path');
const test = require('node:test');
const { chromium } = require('playwright');

const localHugo = join(__dirname, '../node_modules/.bin/hugo');

test('only the active sidebar destination is announced as current', async t => {
    const root = mkdtempSync(join(tmpdir(), 'sidebar-'));
    t.after(() => rmSync(root, { recursive: true, force: true }));
    const partials = join(root, 'layouts/partials');
    mkdirSync(partials, { recursive: true });
    for (const name of ['sidebar', 'sidebar-tree', 'sidebar-nav-tree', 'section-children']) {
        cpSync(join(__dirname, '../layouts/partials', name + '.html'), join(partials, name + '.html'));
    }
    for (const name of ['search-input', 'navbar-lang-selector']) {
        writeFileSync(join(partials, name + '.html'), '');
    }
    for (const layout of ['page', 'section']) {
        writeFileSync(join(root, 'layouts', layout + '.html'),
            '<script src="/jquery.js"></script>{{ partial "sidebar.html" . }}');
    }
    mkdirSync(join(root, 'content/guide'), { recursive: true });
    for (const name of ['_index', 'a', 'b']) {
        writeFileSync(join(root, 'content/guide', name + '.md'), '---\ntitle: ' + name + '\n---\n');
    }
    writeFileSync(join(root, 'content/guide/alias.md'), '---\ntitle: Alias\nmanualLink: /guide/a/\n---\n');

    writeFileSync(join(root, 'content/guide/ref.md'), '---\ntitle: Ref\nmanualLinkRelref: /guide/b.md\n---\n');

    const browser = await chromium.launch({ channel: 'chrome' });
    t.after(() => browser.close());
    for (const cached of [false, true]) {
        for (const foldable of [false, true]) {
            await t.test(`cached=${cached}, foldable=${foldable}`, async () => {
                writeFileSync(join(root, 'hugo.toml'), `disableKinds = ["taxonomy", "term", "home"]
[params.ui]
sidebar_menu_foldable = ${foldable}
sidebar_cache_limit = ${cached ? 1 : 2000}
`);
                execFileSync(existsSync(localHugo) ? localHugo : 'hugo', ['--minify'], { cwd: root });
                const page = await browser.newPage();
                await page.route('http://docs.test/**', route => {
                    const path = new URL(route.request().url()).pathname;
                    return route.fulfill({ path: path === '/jquery.js' ? require.resolve('jquery')
                        : join(root, 'public', path, path.endsWith('/') ? 'index.html' : '') });
                });
                for (const path of ['/guide/', '/guide/a/', '/guide/b/', '/guide/alias/', '/guide/ref/']) {
                    await page.goto('http://docs.test' + path);
                    const nav = page.locator('#td-section-nav');
                    assert.equal(await nav.evaluate(el => el.hasAttribute('data-sidebar-src')), cached);
                    await nav.locator('a.active').waitFor({ state: 'attached', timeout: 5000 });
                    const current = nav.locator('a[aria-current]');
                    if (path === '/guide/alias/' || path === '/guide/ref/') {
                        assert.equal(await current.count(), 0);
                    } else {
                        assert.equal(await current.count(), 1);
                        assert.equal(await current.getAttribute('aria-current'), 'page');
                        assert.equal(await current.getAttribute('href'), path);
                        assert.ok(await current.evaluate(el => el.classList.contains('active')));
                    }
                }
                await page.close();
            });
        }
    }
});
