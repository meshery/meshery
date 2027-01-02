const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const source = readFileSync(join(__dirname, '../static/js/main.js'), 'utf8');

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

const layout = readFileSync(join(__dirname, '../layouts/_default/baseof.html'), 'utf8');
const init = [...layout.matchAll(/<script>([\s\S]*?)<\/script>/g)]
    .find(([, script]) => script.includes('leftContainer-state'));
assert.ok(init, 'expected the sidebar initialization script in baseof.html');

function loadSidebar(width, storage) {
    let open;
    const classList = {
        toggle(name, active) {
            assert.equal(name, 'left-container--active');
            open = active;
        },
    };
    vm.runInNewContext(init[1], {
        document: { querySelector: selector => selector === '.left-container' ? { classList } : null },
        window: {
            matchMedia(query) {
                assert.match(query, /^\((min|max)-width: 75em\)$/);
                return { matches: query.includes('max') ? width <= 1200 : width >= 1200 };
            },
        },
        localStorage: {
            getItem: key => storage.get(key) ?? null,
            setItem: (key, value) => storage.set(key, value),
        },
    });
    return open;
}

test('a viewport default does not become a saved sidebar choice on the next page', () => {
    const storage = new Map();
    assert.equal(loadSidebar(1440, storage), true);
    assert.equal(loadSidebar(390, storage), false);
    assert.equal(loadSidebar(1440, storage), true);
    assert.equal(storage.size, 0);
});

test('the sidebar starts closed at the inclusive 75em overlay breakpoint', () => {
    assert.equal(loadSidebar(1200, new Map()), false);
});

test('an explicit sidebar choice takes priority over the viewport default', () => {
    assert.equal(loadSidebar(390, new Map([['leftContainer-state', 'active']])), true);
    assert.equal(loadSidebar(1440, new Map([['leftContainer-state', 'inactive']])), false);
});
