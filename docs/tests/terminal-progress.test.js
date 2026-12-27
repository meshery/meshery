const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const source = readFileSync(join(__dirname, '../static/js/terminal.js'), 'utf8');
const Termynal = vm.runInNewContext(source + '\nTermynal', { document: {} });

async function renderFrames(options, override = null) {
    const container = { getAttribute: () => null, appendChild() {} };
    const terminal = new Termynal(container, { noInit: true, progressLength: 4, ...options });
    terminal._wait = async () => {};
    const frames = [];
    await terminal.progress({
        getAttribute: key => key === 'data-ty-progressPercent' ? override : null,
        set textContent(value) {
            if (value) frames.push(value);
        },
    });
    return frames;
}

const fullBar = ['█ 25%', '██ 50%', '███ 75%', '████ 100%'];
for (const [name, options, override, expected] of [
    ['default', {}, null, fullBar],
    ['fractional length', { progressLength: 4.9 }, null, fullBar],
    ['invalid percentage', { progressPercent: NaN }, null, fullBar],
    ['exact boundary', { progressPercent: 50 }, null, ['█ 25%', '██ 50%']],
    ['partial step', { progressPercent: 60 }, null, ['█ 25%', '██ 50%', '██ 60%']],
    ['zero', { progressPercent: 0 }, null, ['0%']],
    ['line override', { progressPercent: 75 }, '40', ['█ 25%', '█ 40%']],
]) {
    test('terminal progress: ' + name, async () => {
        assert.deepEqual(await renderFrames(options, override), expected);
    });
}

test('terminal progress fills the last cell after the label rounds to 100%', async () => {
    const frames = await renderFrames({ progressLength: 200 });
    assert.equal(frames.length, 200);
    assert.deepEqual(frames.slice(-2), ['█'.repeat(199) + ' 100%', '█'.repeat(200) + ' 100%']);
});

test('terminal progress displays the exact fractional limit', async () => {
    const frames = await renderFrames({ progressLength: 300, progressPercent: 25.1 });
    assert.equal(frames.length, 76);
    assert.equal(frames.at(-1), '█'.repeat(75) + ' 25.1%');
});

test('an exact fractional boundary fills the last cell without an extra frame', async () => {
    const frames = await renderFrames({ progressLength: 250, progressPercent: 64.4 });
    assert.equal(frames.length, 161);
    assert.equal(frames.at(-1), '█'.repeat(161) + ' 64.4%');
});

test('an exact fractional boundary never loses a filled cell', async () => {
    const frames = await renderFrames({ progressLength: 375, progressPercent: 18.4 });
    assert.equal(frames.length, 69);
    assert.equal(frames.at(-1), '█'.repeat(69) + ' 18.4%');
});
