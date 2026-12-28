const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const headerSource = readFileSync(join(__dirname, '../layouts/partials/header.html'), 'utf8');
const baseofSource = readFileSync(join(__dirname, '../layouts/_default/baseof.html'), 'utf8');
const navbarSource = readFileSync(join(__dirname, '../static/js/navbar.js'), 'utf8');

function extractInitialThemeScript() {
    const match = baseofSource.match(/<script>\s*(\(function \(\) \{[\s\S]*?window\.applyDocsTheme = applyTheme;[\s\S]*?\}\)\(\);)\s*<\/script>/);
    assert.ok(match, 'expected inline theme script in baseof.html');
    return match[1];
}

function createHarness({ savedMode = null, systemDark = false, useBaseof = true } = {}) {
    const storage = new Map();
    if (savedMode !== null) storage.set('mode', savedMode);

    const localStorage = {
        getItem: key => (storage.has(key) ? storage.get(key) : null),
        setItem: (key, value) => storage.set(key, String(value)),
    };

    const bodyClasses = new Set();
    const buttonAttrs = new Map([['aria-pressed', 'false']]);
    const button = new EventTarget();
    button.setAttribute = (name, value) => buttonAttrs.set(name, String(value));

    const logo = {
        src: '',
        style: { visibility: 'hidden' },
        dataset: {
            logoForDark: '/images/nav-icons/mode-toggle-icon-moon.png',
            logoForLight: '/images/nav-icons/mode-toggle-icon-sun.png',
        },
    };

    const mediaQuery = {
        matches: systemDark,
        listeners: [],
        addEventListener(type, cb) {
            if (type === 'change') this.listeners.push(cb);
        },
        emitChange(matches) {
            this.matches = matches;
            for (const cb of this.listeners) cb({ matches });
        },
    };

    const docListeners = new EventTarget();
    const winListeners = new EventTarget();
    const windowObj = {
        matchMedia: () => mediaQuery,
        addEventListener: (...args) => winListeners.addEventListener(...args),
        dispatchEvent: event => winListeners.dispatchEvent(event),
    };
    const documentObj = {
        body: {
            classList: {
                contains: name => bodyClasses.has(name),
                toggle(name, force) {
                    const active = force === undefined ? !bodyClasses.has(name) : Boolean(force);
                    if (active) bodyClasses.add(name);
                    else bodyClasses.delete(name);
                    return active;
                },
            },
        },
        getElementById: id => (id === 'mode-toggle-btn' ? button : null),
        querySelectorAll: selector => (selector === '.logo-dark-light, #logo-dark-light' ? [logo] : []),
        addEventListener: (...args) => docListeners.addEventListener(...args),
        dispatchEvent: event => docListeners.dispatchEvent(event),
        activeElement: null,
    };

    const context = vm.createContext({
        window: windowObj,
        document: documentObj,
        localStorage,
        Event,
    });

    if (useBaseof) {
        vm.runInContext(extractInitialThemeScript(), context);
    }

    return {
        button,
        buttonAttrs,
        bodyClasses,
        logo,
        storage,
        localStorage,
        mediaQuery,
        windowObj,
        documentObj,
        loadNavbar() {
            vm.runInContext(navbarSource, context);
            documentObj.dispatchEvent(new Event('DOMContentLoaded'));
        },
        emitStorage(key, newValue) {
            const event = new Event('storage');
            event.storageArea = localStorage;
            event.key = key;
            event.newValue = newValue;
            windowObj.dispatchEvent(event);
        },
    };
}

test('header theme toggle exposes a named pressed-state button and decorative icon', () => {
    const buttonMatch = headerSource.match(/<button\b[^>]*id="mode-toggle-btn"[^>]*>([\s\S]*?)<\/button>/);
    assert.ok(buttonMatch, 'expected #mode-toggle-btn in header.html');
    const [markup, inner] = buttonMatch;
    assert.match(markup, /\btype="button"/);
    assert.match(markup, /\baria-label="Dark mode"/);
    assert.match(markup, /\baria-pressed="false"/);
    assert.match(inner, /\balt=""/);
    assert.match(inner, /\baria-hidden="true"/);
});

for (const scenario of [
    { name: 'saved dark preference', savedMode: 'dark-mode', systemDark: false, expected: true },
    { name: 'saved light preference', savedMode: 'light-mode', systemDark: true, expected: false },
    { name: 'system dark preference', savedMode: null, systemDark: true, expected: true },
    { name: 'system light preference', savedMode: null, systemDark: false, expected: false },
]) {
    test(`baseof inline theme script syncs aria-pressed for ${scenario.name}`, () => {
        const h = createHarness(scenario);
        assert.equal(h.bodyClasses.has('dark-mode'), scenario.expected);
        assert.equal(h.buttonAttrs.get('aria-pressed'), String(scenario.expected));
        assert.equal(h.logo.style.visibility, 'visible');
        assert.equal(
            h.logo.src,
            scenario.expected ? h.logo.dataset.logoForDark : h.logo.dataset.logoForLight,
        );
    });
}

test('navbar toggle click, system preference changes, and cross-tab storage keep aria-pressed in sync', () => {
    const h = createHarness({ savedMode: null, systemDark: false });
    h.loadNavbar();
    assert.equal(h.buttonAttrs.get('aria-pressed'), 'false');

    // Follow OS theme changes when no explicit preference is stored.
    h.mediaQuery.emitChange(true);
    assert.equal(h.bodyClasses.has('dark-mode'), true);
    assert.equal(h.buttonAttrs.get('aria-pressed'), 'true');

    // Explicit click saves preference and flips aria-pressed.
    h.button.dispatchEvent(new Event('click'));
    assert.equal(h.storage.get('mode'), 'light-mode');
    assert.equal(h.bodyClasses.has('dark-mode'), false);
    assert.equal(h.buttonAttrs.get('aria-pressed'), 'false');

    // OS changes are ignored once a preference is stored.
    h.mediaQuery.emitChange(true);
    assert.equal(h.bodyClasses.has('dark-mode'), false);
    assert.equal(h.buttonAttrs.get('aria-pressed'), 'false');

    // Cross-tab storage update switches to dark mode.
    h.storage.set('mode', 'dark-mode');
    h.emitStorage('mode', 'dark-mode');
    assert.equal(h.bodyClasses.has('dark-mode'), true);
    assert.equal(h.buttonAttrs.get('aria-pressed'), 'true');

    // Clearing storage falls back to current system preference (false), forcing a real theme change.
    h.mediaQuery.matches = false;
    h.storage.clear();
    h.emitStorage(null, null);
    assert.equal(h.bodyClasses.has('dark-mode'), false);
    assert.equal(h.buttonAttrs.get('aria-pressed'), 'false');

    // Clicking again switches back to dark mode.
    h.button.dispatchEvent(new Event('click'));
    assert.equal(h.storage.get('mode'), 'dark-mode');
    assert.equal(h.bodyClasses.has('dark-mode'), true);
    assert.equal(h.buttonAttrs.get('aria-pressed'), 'true');
});

test('navbar fallback updates aria-pressed when window.applyDocsTheme is absent', () => {
    const h = createHarness({ savedMode: 'dark-mode', systemDark: false, useBaseof: false });
    h.loadNavbar();
    assert.equal(h.bodyClasses.has('dark-mode'), true);
    assert.equal(h.buttonAttrs.get('aria-pressed'), 'true');

    h.button.dispatchEvent(new Event('click'));
    assert.equal(h.bodyClasses.has('dark-mode'), false);
    assert.equal(h.buttonAttrs.get('aria-pressed'), 'false');
});
