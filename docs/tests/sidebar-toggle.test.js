const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const source = readFileSync(join(__dirname, '../static/js/main.js'), 'utf8');
const toggleTemplate = readFileSync(join(__dirname, '../layouts/partials/nav-toggle.html'), 'utf8');

test('sidebar toggle button declares type="button"', () => {
    const match = toggleTemplate.match(/<button\b([^>]*)>/i);
    assert.ok(match, 'expected a <button> in nav-toggle.html');
    assert.match(match[1], /\btype\s*=\s*"button"/i, 'nav-toggle button must declare type="button"');
});

for (const initiallyOpen of [true, false]) {
    test(`sidebar toggle reflects the restored ${initiallyOpen ? 'open' : 'closed'} state and clicks`, () => {
        // baseof.html applies the saved preference or viewport default before main.js runs.
        const classes = new Set(initiallyOpen ? ['left-container--active'] : []);
        const sidebar = {
            classList: {
                contains: name => classes.has(name),
                toggle(name) {
                    if (!classes.delete(name)) classes.add(name);
                    return classes.has(name);
                },
            },
        };
        const attributes = new Map([['aria-expanded', 'false']]);
        const button = new EventTarget();
        button.setAttribute = (name, value) => attributes.set(name, String(value));
        const elements = { '.nav-toggle-btn--document': button, '.left-container': sidebar };
        const saved = new Map();
        const jQuery = () => ({ each() {} });
        vm.runInNewContext(source, {
            $: jQuery, jQuery,
            Clipboard: class { on() {} },
            document: { querySelector: selector => elements[selector] || null, addEventListener() {} },
            localStorage: { setItem: (key, value) => saved.set(key, value) },
        });

        assert.equal(attributes.get('aria-expanded'), String(initiallyOpen));
        assert.equal(saved.size, 0);
        for (const open of [!initiallyOpen, initiallyOpen]) {
            button.dispatchEvent(new Event('click'));
            assert.equal(classes.has('left-container--active'), open);
            assert.equal(attributes.get('aria-expanded'), String(open));
            assert.equal(saved.get('leftContainer-state'), open ? 'active' : 'inactive');
        }
    });
}
