const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const source = readFileSync(join(__dirname, '../static/js/terminal.js'), 'utf8');
const Termynal = vm.runInNewContext(source + '\nTermynal', { document: {} });

for (const [name, options, override, expected] of [
    ['default', {}, null, [25, 50, 75, 100]],
    ['exact boundary', { progressPercent: 50 }, null, [25, 50]],
    ['partial step', { progressPercent: 60 }, null, [25, 50, 60]],
    ['zero', { progressPercent: 0 }, null, [0]],
    ['line override', { progressPercent: 75 }, '40', [25, 40]],
]) {
    test('terminal progress: ' + name, async () => {
        const container = { getAttribute: () => null, appendChild() {} };
        const terminal = new Termynal(container, { noInit: true, progressLength: 4, ...options });
        terminal._wait = async () => {};
        const frames = [];
        let lastFrame;
        await terminal.progress({
            getAttribute: key => key === 'data-ty-progressPercent' ? override : null,
            set textContent(value) {
                lastFrame = value;
                if (value) frames.push(Number(value.match(/(\d+)%$/)[1]));
            },
        });
        assert.deepEqual(frames, expected);
        assert.equal(lastFrame.split('█').length - 1, Math.floor(expected.at(-1) * 4 / 100));
    });
}
