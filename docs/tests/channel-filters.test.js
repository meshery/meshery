const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const source = readFileSync(join(__dirname, '../layouts/partials/channel-filters.html'), 'utf8');
const script = source.match(/<script>([\s\S]*?)<\/script>/)[1];

function matrix(channels, window = new EventTarget(), document = {}) {
    const edge = new EventTarget();
    const stable = new EventTarget();
    edge.checked = stable.checked = true;
    const rows = channels.map(channel => ({
        channel,
        classList: {
            visible: true,
            toggle(name, force) {
                assert.equal(name, channel + '_visible');
                this.visible = force;
            },
        },
    }));
    const container = {
        querySelector: selector => ({ '[data-channel="edge"]': edge, '[data-channel="stable"]': stable })[selector],
        querySelectorAll: selector => rows.filter(row => selector === '.test-details.' + row.channel),
    };
    document.currentScript = { closest: selector => selector === '[data-channel-matrix]' ? container : null };
    vm.runInNewContext(script, { document, window });
    return { edge, stable, window, visible: () => rows.map(row => row.classList.visible) };
}

test('restored filters and repeated changes reflect checked state', () => {
    const { edge, stable, window, visible } = matrix(['edge', 'stable', 'edge']);
    edge.checked = false;
    window.dispatchEvent(new Event('pageshow'));
    assert.deepEqual(visible(), [false, true, false]);
    edge.dispatchEvent(new Event('change'));
    assert.deepEqual(visible(), [false, true, false]);
    stable.checked = false;
    stable.dispatchEvent(new Event('change'));
    assert.equal(edge.checked, true);
    assert.deepEqual(visible(), [true, false, true]);
});

test('an empty channel cannot leave both filters unchecked', () => {
    const { edge, stable, visible } = matrix(['stable']);
    stable.checked = false;
    stable.dispatchEvent(new Event('change'));
    edge.checked = false;
    edge.dispatchEvent(new Event('change'));
    assert.equal(stable.checked, true);
    assert.deepEqual(visible(), [true]);
});

test('two matrices isolate changes and restore their own state on pageshow', () => {
    const window = new EventTarget();
    const document = {};
    const first = matrix(['edge', 'stable'], window, document);
    const second = matrix(['edge', 'stable'], window, document);
    second.edge.checked = false;
    second.edge.dispatchEvent(new Event('change'));
    assert.deepEqual(first.visible(), [true, true]);
    assert.deepEqual(second.visible(), [false, true]);
    first.stable.checked = false;
    window.dispatchEvent(new Event('pageshow'));
    assert.deepEqual(first.visible(), [true, false]);
    assert.deepEqual(second.visible(), [false, true]);
    second.stable.checked = false;
    second.stable.dispatchEvent(new Event('change'));
    assert.equal(second.edge.checked, true);
    assert.equal(first.stable.checked, false);
});
