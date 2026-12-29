const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const source = readFileSync(join(__dirname, '../static/js/navbar.js'), 'utf8');

function pressSlash(tagName, options = {}) {
    let focused = false;
    const document = new EventTarget();
    document.activeElement = { tagName };
    document.getElementById = id => id === 'sidebar-search-input'
        ? { focus() { focused = true; } } : null;
    vm.runInNewContext(source, { document });
    const event = new Event('keydown', { cancelable: true });
    event.key = '/';
    event.isComposing = options.composing;
    if (options.handled) event.preventDefault();
    document.dispatchEvent(event);
    return { focused, prevented: event.defaultPrevented };
}

test('slash leaves native select typeahead and composition alone', () => {
    assert.deepEqual(pressSlash('SELECT'), { focused: false, prevented: false });
    assert.deepEqual(pressSlash('INPUT'), { focused: false, prevented: false });
    assert.deepEqual(pressSlash('TEXTAREA'), { focused: false, prevented: false });
    assert.deepEqual(pressSlash('BODY', { composing: true }), { focused: false, prevented: false });
});

test('slash focuses search only for an unhandled shortcut', () => {
    assert.equal(pressSlash('BODY', { handled: true }).focused, false);
    assert.deepEqual(pressSlash('BODY'), { focused: true, prevented: true });
});

const mainSource = readFileSync(join(__dirname, '../static/js/main.js'), 'utf8');

function setupPrimaryNav(isMobile) {
    const document = new EventTarget();
    document.body = {};
    document.activeElement = document.body;
    const link = {};
    const classes = new Set();
    let inert = false;
    const panel = {
        id: 'main_navbar',
        get inert() { return inert; },
        set inert(value) {
            inert = value;
            // Simulate focus being lost if a focused descendant becomes inert.
            if (value && this.contains(document.activeElement)) {
                document.activeElement = document.body;
            }
        },
        classList: {
            contains: name => classes.has(name),
            toggle(name, force) {
                const active = force === undefined ? !classes.has(name) : force;
                if (active) classes.add(name);
                else classes.delete(name);
                return active;
            },
            remove: name => classes.delete(name),
        },
        contains: element => element === panel || element === link,
    };
    const attributes = new Map();
    const button = new EventTarget();
    button.setAttribute = (name, value) => attributes.set(name, String(value));
    button.contains = element => element === button;
    let focused = false;
    button.focus = () => {
        focused = true;
        document.activeElement = button;
    };
    document.querySelector = selector => selector === '.nav-toggle-btn--main' ? button : null;
    document.getElementById = id => id === panel.id ? panel : null;
    const media = new EventTarget();
    media.matches = isMobile;
    const jQuery = () => ({ each() {} });
    vm.runInNewContext(mainSource, {
        $: jQuery, jQuery, document,
        window: { matchMedia: () => media },
        Clipboard: class { on() {} },
    });
    const clickOutside = () => document.dispatchEvent(new Event('click'));
    return { panel, button, link, attributes, document, media, clickOutside, focused: () => focused };
}

test('collapsed mobile primary navigation is inert and reports its state', () => {
    const { panel, button, attributes, clickOutside } = setupPrimaryNav(true);
    assert.equal(attributes.get('aria-controls'), panel.id);
    assert.equal(attributes.get('aria-expanded'), 'false');
    assert.equal(panel.inert, true);
    button.dispatchEvent(new Event('click'));
    assert.equal(attributes.get('aria-expanded'), 'true');
    assert.equal(panel.inert, false);
    button.dispatchEvent(new Event('click'));
    assert.equal(attributes.get('aria-expanded'), 'false');
    assert.equal(panel.inert, true);
    button.dispatchEvent(new Event('click'));
    clickOutside();
    assert.equal(attributes.get('aria-expanded'), 'false');
    assert.equal(panel.inert, true);
});

test('Escape closes mobile primary navigation and returns focus to its toggle', () => {
    const { panel, button, attributes, document, focused } = setupPrimaryNav(true);
    button.dispatchEvent(new Event('click'));
    const event = new Event('keydown');
    event.key = 'Escape';
    document.dispatchEvent(event);
    assert.equal(attributes.get('aria-expanded'), 'false');
    assert.equal(panel.inert, true);
    assert.equal(focused(), true);
});

test('desktop links remain available when resizing from or to mobile', () => {
    const { panel, button, attributes, media } = setupPrimaryNav(false);
    assert.equal(panel.inert, false);
    media.matches = true;
    media.dispatchEvent(new Event('change'));
    assert.equal(panel.inert, true);
    button.dispatchEvent(new Event('click'));
    media.matches = false;
    media.dispatchEvent(new Event('change'));
    assert.equal(panel.inert, false);
    assert.equal(attributes.get('aria-expanded'), 'false');
    media.matches = true;
    media.dispatchEvent(new Event('change'));
    assert.equal(panel.inert, true);
});

test('Escape when mobile navigation is closed does not move focus', () => {
    const { panel, attributes, document, focused } = setupPrimaryNav(true);
    const before = document.activeElement;
    const event = new Event('keydown');
    event.key = 'Escape';
    document.dispatchEvent(event);
    assert.equal(attributes.get('aria-expanded'), 'false');
    assert.equal(panel.inert, true);
    assert.equal(focused(), false);
    assert.equal(document.activeElement, before);
});

test('resizing to mobile returns focus from the now-inert navigation to its toggle', () => {
    const { panel, button, link, document, media, focused } = setupPrimaryNav(false);
    document.activeElement = link;
    media.matches = true;
    media.dispatchEvent(new Event('change'));
    assert.equal(panel.inert, true);
    assert.equal(focused(), true);
    assert.equal(document.activeElement, button);
});

test('resizing does not steal focus outside the panel or when returning to desktop', () => {
    const { panel, button, link, document, media, focused } = setupPrimaryNav(false);
    const before = document.activeElement;
    media.matches = true;
    media.dispatchEvent(new Event('change'));
    assert.equal(panel.inert, true);
    assert.equal(document.activeElement, before);
    assert.equal(focused(), false);

    button.dispatchEvent(new Event('click'));
    document.activeElement = link;
    media.matches = false;
    media.dispatchEvent(new Event('change'));
    assert.equal(panel.inert, false);
    assert.equal(document.activeElement, link);
    assert.equal(focused(), false);
});
