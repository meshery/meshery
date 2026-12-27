const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const sidebarTemplate = readFileSync(join(__dirname, '../layouts/partials/sidebar.html'), 'utf8');
const sidebarStyles = readFileSync(join(__dirname, '../assets/scss/_sidebar.scss'), 'utf8');

function extractSidebarScript() {
    const match = sidebarTemplate.match(/<script>\s*([\s\S]*?)\s*<\/script>/);
    assert.ok(match, 'expected inline script in sidebar.html');
    return match[1]
        .replace(/\{\{\s*cond\s+\$cacheSidebar[\s\S]*?\}\}/, '""')
        .replace(/\{\{\s*\.RelPermalink\s*\}\}/g, '"/guides/"');
}

function makeClassList(initial = []) {
    const set = new Set(initial);
    return {
        contains: name => set.has(name),
        add: (...names) => names.forEach(name => set.add(name)),
        remove: (...names) => names.forEach(name => set.delete(name)),
        toggle(name, force) {
            if (force !== undefined) {
                if (force) {
                    set.add(name);
                    return true;
                }
                set.delete(name);
                return false;
            }
            if (set.delete(name)) return false;
            set.add(name);
            return true;
        },
    };
}

function makeElement(tag, { id = '', textContent = '', classes = [] } = {}) {
    const attrs = new Map();
    const el = {
        tagName: tag.toUpperCase(),
        id,
        textContent,
        type: '',
        className: '',
        innerHTML: '',
        style: { display: '' },
        classList: makeClassList(classes),
        children: [],
        parentNode: null,
        setAttribute: (name, value) => attrs.set(name, String(value)),
        getAttribute: name => (attrs.has(name) ? attrs.get(name) : null),
        hasAttribute: name => attrs.has(name),
        appendChild(child) {
            if (child.parentNode) {
                child.parentNode.children = child.parentNode.children.filter(c => c !== child);
            }
            child.parentNode = el;
            el.children.push(child);
            return child;
        },
        insertBefore(node, ref) {
            const idx = el.children.indexOf(ref);
            node.parentNode = el;
            if (idx === -1) el.children.push(node);
            else el.children.splice(idx, 0, node);
            return node;
        },
    };
    return el;
}

function makeSection({ linkId = 'm-guides', linkText = 'Guides', ulId = '', childClasses = ['collapse'], liClasses = [] } = {}) {
    const li = makeElement('li', { classes: ['with-child', ...liClasses] });
    const a = makeElement('a', { id: linkId, textContent: linkText, classes: ['td-sidebar-link'] });
    const ul = makeElement('ul', { id: ulId });
    const childLi = makeElement('li', { classes: childClasses });
    ul.appendChild(childLi);
    li.appendChild(a);
    li.appendChild(ul);

    let wrapper = null;
    li.querySelector = selector => {
        if (selector === ':scope > ul') return ul;
        if (selector === ':scope > a.td-sidebar-link') return a.parentNode === li ? a : null;
        if (selector === ':scope > .sidebar-section-flex-wrapper') return wrapper;
        return null;
    };
    const origInsertBefore = li.insertBefore;
    li.insertBefore = (node, ref) => {
        if (node.className === 'sidebar-section-flex-wrapper') wrapper = node;
        return origInsertBefore(node, ref);
    };
    ul.querySelectorAll = selector => (selector === ':scope > li' ? [childLi] : []);
    return { li, a, ul, childLi, getButton: () => (wrapper ? wrapper.children[0] : null) };
}

function runSidebar(topSections = [], nestedSections = [], { deferSlideCallbacks = false } = {}) {
    const readyCallbacks = [];
    const slideQueue = [];
    const nav = makeElement('nav', { id: 'td-section-nav' });
    const menu = makeElement('div', { id: 'td-sidebar-menu', classes: ['d-none'] });
    const jq = arg => {
        if (typeof arg === 'function') {
            readyCallbacks.push(arg);
            return;
        }
        if (arg && arg.tagName === 'UL') {
            return {
                hide() { arg.style.display = 'none'; },
                css(name, value) {
                    if (value === undefined) return arg.style[name] || '';
                    arg.style[name] = value;
                    return this;
                },
                slideToggle(_duration, cb) {
                    if (deferSlideCallbacks) {
                        slideQueue.push(() => {
                            arg.style.display = arg.style.display === 'none' ? 'block' : 'none';
                            if (cb) cb();
                        });
                    } else {
                        arg.style.display = arg.style.display === 'none' ? 'block' : 'none';
                        if (cb) cb();
                    }
                },
            };
        }
        return {
            length: 0,
            find() { return this; },
            first() { return this; },
            filter() { return this; },
            addClass() { return this; },
        };
    };

    const document = {
        getElementById: id => (id === 'td-section-nav' ? nav : id === 'td-sidebar-menu' ? menu : null),
        createElement: tag => makeElement(tag),
        querySelector: () => null,
        querySelectorAll(selector) {
            if (selector === '.td-sidebar-nav .ul-1 > li.with-child') return topSections.map(s => s.li);
            if (selector === '.td-sidebar-nav .ul-1 ul li.with-child') return nestedSections.map(s => s.li);
            return [];
        },
        addEventListener() {},
    };

    vm.runInNewContext(extractSidebarScript(), {
        $: jq,
        document,
        window: { matchMedia: () => ({ matches: false }), location: { href: 'https://docs.test/guides/', assign() {} } },
        URL,
        console,
    });
    for (const cb of readyCallbacks) cb();
    return { flushNextSlide: () => slideQueue.shift()?.() };
}

test('section toggle exposes accessible name, aria-controls, and initial aria-expanded state', () => {
    const collapsed = makeSection({ linkId: 'm-guides', linkText: 'Guides', childClasses: ['collapse'] });
    const expanded = makeSection({ linkId: 'm-concepts', linkText: 'Concepts', ulId: 'custom-concepts-list', childClasses: ['collapse', 'show'], liClasses: ['active-path'] });
    const alwaysVisible = makeSection({ linkId: 'm-ref', linkText: 'Reference', childClasses: [] });
    const unnamed = makeSection({ linkId: '', linkText: '   ', childClasses: ['collapse'] });

    runSidebar([collapsed, expanded, alwaysVisible], [unnamed]);

    const collapsedBtn = collapsed.getButton();
    assert.equal(collapsedBtn.type, 'button');
    assert.equal(collapsedBtn.getAttribute('aria-label'), 'Toggle Guides section');
    assert.equal(collapsedBtn.getAttribute('aria-expanded'), 'false');
    assert.equal(collapsedBtn.classList.contains('is-expanded'), false);
    assert.equal(collapsed.ul.id, 'm-guides-sub');
    assert.equal(collapsedBtn.getAttribute('aria-controls'), 'm-guides-sub');

    const expandedBtn = expanded.getButton();
    assert.equal(expandedBtn.getAttribute('aria-label'), 'Toggle Concepts section');
    assert.equal(expandedBtn.getAttribute('aria-expanded'), 'true');
    assert.equal(expandedBtn.classList.contains('is-expanded'), true);
    assert.equal(expanded.ul.id, 'custom-concepts-list');
    assert.equal(expandedBtn.getAttribute('aria-controls'), 'custom-concepts-list');

    const visibleBtn = alwaysVisible.getButton();
    assert.equal(visibleBtn.getAttribute('aria-expanded'), 'true');
    assert.equal(visibleBtn.classList.contains('is-expanded'), true);
    assert.equal(alwaysVisible.li.classList.contains('active-path'), false);

    const unnamedBtn = unnamed.getButton();
    assert.equal(unnamedBtn.getAttribute('aria-label'), 'Toggle section');
    assert.equal(unnamedBtn.getAttribute('aria-controls'), null);
});

test('sidebar stylesheet rotates caret for is-expanded without tying it to link color rules', () => {
    const caretRuleMatch = sidebarStyles.match(/& li\.active-path > \.sidebar-section-flex-wrapper > \.sidebar-section-toggle \.caret-icon,\s*& \.sidebar-section-toggle\.is-expanded \.caret-icon\s*\{([^}]*)\}/);
    assert.ok(caretRuleMatch, 'expected shared active-path and is-expanded caret rotation rule');
    assert.match(caretRuleMatch[1], /transform:\s*rotate\(90deg\)/);
    assert.doesNotMatch(sidebarStyles, /\.td-sidebar-link[^\{]*is-expanded|is-expanded[^\{]*--sidebar-active-text-color/);
});

test('clicking a section toggle updates aria-expanded, show class, and active-path', () => {
    const section = makeSection({ linkId: 'm-guides', linkText: 'Guides', childClasses: ['collapse'] });
    runSidebar([section]);

    const btn = section.getButton();
    assert.equal(btn.getAttribute('aria-expanded'), 'false');
    assert.equal(btn.classList.contains('is-expanded'), false);
    assert.equal(section.childLi.classList.contains('show'), false);

    btn.onclick({ preventDefault() {} });
    assert.equal(btn.getAttribute('aria-expanded'), 'true');
    assert.equal(btn.classList.contains('is-expanded'), true);
    assert.equal(section.childLi.classList.contains('show'), true);
    assert.equal(section.li.classList.contains('active-path'), true);

    btn.onclick({ preventDefault() {} });
    assert.equal(btn.getAttribute('aria-expanded'), 'false');
    assert.equal(btn.classList.contains('is-expanded'), false);
    assert.equal(section.childLi.classList.contains('show'), false);
    assert.equal(section.li.classList.contains('active-path'), false);
    assert.equal(section.ul.style.display, '');
});

test('collapsing an initially visible section without collapse class stays consistent', () => {
    const section = makeSection({ linkId: 'm-ref', linkText: 'Reference', childClasses: [] });
    runSidebar([section]);

    const btn = section.getButton();
    assert.equal(btn.getAttribute('aria-expanded'), 'true');
    assert.equal(btn.classList.contains('is-expanded'), true);
    assert.equal(section.li.classList.contains('active-path'), false);

    btn.onclick({ preventDefault() {} });
    assert.equal(btn.getAttribute('aria-expanded'), 'false');
    assert.equal(btn.classList.contains('is-expanded'), false);
    assert.equal(section.childLi.classList.contains('collapse'), true);
    assert.equal(section.childLi.classList.contains('show'), false);
    assert.equal(section.li.classList.contains('active-path'), false);

    btn.onclick({ preventDefault() {} });
    assert.equal(btn.getAttribute('aria-expanded'), 'true');
    assert.equal(btn.classList.contains('is-expanded'), true);
    assert.equal(section.childLi.classList.contains('show'), true);
    assert.equal(section.li.classList.contains('active-path'), true);
});

test('queued rapid clicks track requested state and skip stale slideToggle callbacks', () => {
    // 1. Collapsed: open -> close
    const openClose = makeSection({ linkId: 'm-guides', linkText: 'Guides', childClasses: ['collapse'] });
    const q1 = runSidebar([openClose], [], { deferSlideCallbacks: true });
    const b1 = openClose.getButton();

    b1.onclick({ preventDefault() {} }); // open queued
    assert.equal(b1.getAttribute('aria-expanded'), 'true');
    assert.equal(b1.classList.contains('is-expanded'), true);
    assert.equal(openClose.li.classList.contains('active-path'), true);

    b1.onclick({ preventDefault() {} }); // close queued before open completes
    assert.equal(b1.getAttribute('aria-expanded'), 'false');
    assert.equal(b1.classList.contains('is-expanded'), false);
    assert.equal(openClose.li.classList.contains('active-path'), false);

    q1.flushNextSlide(); // stale open callback fires
    assert.equal(b1.getAttribute('aria-expanded'), 'false');
    assert.equal(b1.classList.contains('is-expanded'), false);

    q1.flushNextSlide(); // final close callback fires
    assert.equal(b1.getAttribute('aria-expanded'), 'false');
    assert.equal(b1.classList.contains('is-expanded'), false);
    assert.equal(openClose.childLi.classList.contains('collapse'), true);
    assert.equal(openClose.childLi.classList.contains('show'), false);
    assert.equal(openClose.ul.style.display, '');

    // 2. Expanded: close -> open before close completes
    const closeOpen = makeSection({ linkId: 'm-concepts', linkText: 'Concepts', childClasses: ['collapse', 'show'], liClasses: ['active-path'] });
    const q2 = runSidebar([closeOpen], [], { deferSlideCallbacks: true });
    const b2 = closeOpen.getButton();

    b2.onclick({ preventDefault() {} }); // close queued
    assert.equal(b2.getAttribute('aria-expanded'), 'false');
    assert.equal(b2.classList.contains('is-expanded'), false);
    assert.equal(closeOpen.li.classList.contains('active-path'), false);

    b2.onclick({ preventDefault() {} }); // open queued before close completes
    assert.equal(b2.getAttribute('aria-expanded'), 'true');
    assert.equal(b2.classList.contains('is-expanded'), true);
    assert.equal(closeOpen.li.classList.contains('active-path'), true);

    q2.flushNextSlide(); // stale close callback fires (must not hide or flip false)
    assert.equal(b2.getAttribute('aria-expanded'), 'true');
    assert.equal(b2.classList.contains('is-expanded'), true);
    assert.equal(closeOpen.childLi.classList.contains('show'), true);

    q2.flushNextSlide(); // final open callback fires
    assert.equal(b2.getAttribute('aria-expanded'), 'true');
    assert.equal(b2.classList.contains('is-expanded'), true);
    assert.equal(closeOpen.childLi.classList.contains('show'), true);

    // 3. Collapsed: three rapid clicks (open -> close -> open)
    const threeClicks = makeSection({ linkId: 'm-ref', linkText: 'Reference', childClasses: ['collapse'] });
    const q3 = runSidebar([threeClicks], [], { deferSlideCallbacks: true });
    const b3 = threeClicks.getButton();

    b3.onclick({ preventDefault() {} }); // open
    assert.equal(b3.getAttribute('aria-expanded'), 'true');
    assert.equal(b3.classList.contains('is-expanded'), true);
    b3.onclick({ preventDefault() {} }); // close
    assert.equal(b3.getAttribute('aria-expanded'), 'false');
    assert.equal(b3.classList.contains('is-expanded'), false);
    b3.onclick({ preventDefault() {} }); // open again
    assert.equal(b3.getAttribute('aria-expanded'), 'true');
    assert.equal(b3.classList.contains('is-expanded'), true);
    assert.equal(threeClicks.li.classList.contains('active-path'), true);

    q3.flushNextSlide(); // stale open
    assert.equal(b3.getAttribute('aria-expanded'), 'true');
    assert.equal(b3.classList.contains('is-expanded'), true);
    q3.flushNextSlide(); // stale close
    assert.equal(b3.getAttribute('aria-expanded'), 'true');
    assert.equal(b3.classList.contains('is-expanded'), true);
    assert.equal(threeClicks.childLi.classList.contains('show'), true);
    q3.flushNextSlide(); // final open
    assert.equal(b3.getAttribute('aria-expanded'), 'true');
    assert.equal(b3.classList.contains('is-expanded'), true);
    assert.equal(threeClicks.childLi.classList.contains('show'), true);
});
