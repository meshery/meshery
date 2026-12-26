const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const source = readFileSync(join(__dirname, '../layouts/partials/channel-filters.html'), 'utf8');
const script = source.match(/<script>([\s\S]*?)<\/script>/)[1];

function matrix(channels) {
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
    const document = {
        getElementById: id => ({ checkbox_edge: edge, checkbox_stable: stable })[id],
        querySelectorAll: selector => rows.filter(row => selector === '#test-table .test-details.' + row.channel),
    };
    const window = new EventTarget();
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
