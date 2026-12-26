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
    assert.deepEqual(pressSlash('BODY', { composing: true }), { focused: false, prevented: false });
    assert.deepEqual(pressSlash('SELECT'), { focused: false, prevented: false });
    assert.deepEqual(pressSlash('INPUT'), { focused: false, prevented: false });
    assert.deepEqual(pressSlash('TEXTAREA'), { focused: false, prevented: false });
    assert.deepEqual(pressSlash('BODY', { composing: true }), { focused: false, prevented: false });

test('slash focuses search only for an unhandled shortcut', () => {
    assert.equal(pressSlash('BODY', { handled: true }).focused, false);
    assert.deepEqual(pressSlash('BODY'), { focused: true, prevented: true });
});
