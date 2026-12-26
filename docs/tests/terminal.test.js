const { getEventListeners } = require('node:events');
const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const source = readFileSync(join(__dirname, '../static/js/terminal.js'), 'utf8');

for (const trigger of ['initial', 'scroll', 'touchmove']) {
    test(`terminal stops measuring after starting on ${trigger}`, () => {
        let visible = trigger === 'initial';
        let reads = 0;
        let starts = 0;
        const container = {
            id: 'demo', style: {}, clientHeight: 50,
            getAttribute: () => null, setAttribute() {}, querySelectorAll: () => [],
            getBoundingClientRect() {
                reads++;
                return { top: visible ? 10 : 800 };
            },
        };
        const document = new EventTarget();
        document.body = new EventTarget();
        document.getElementById = () => container;
        const Terminal = vm.runInNewContext(source + '\nTermynal', {
            document, window: { innerHeight: 600, scrollY: 0, pageYOffset: 0 },
            getComputedStyle: () => ({ width: '200px', height: '50px' }),
            $: target => ({ on: (name, handler) => target.addEventListener(name, handler) }),
        });
        Terminal.prototype.start = () => { starts++; };
        new Terminal(container);
        assert.equal(starts, Number(visible));
        if (!visible) {
            document.dispatchEvent(new Event('scroll'));
            assert.equal(starts, 0);
        }
        visible = true;
        if (trigger === 'scroll') document.dispatchEvent(new Event('scroll'));
        if (trigger === 'touchmove') document.body.dispatchEvent(new Event('touchmove'));
        assert.equal(starts, 1);

        assert.equal(getEventListeners(document, 'scroll').length, 0);
        assert.equal(getEventListeners(document.body, 'touchmove').length, 0);
        const atStart = reads;
        document.dispatchEvent(new Event('scroll'));
        document.body.dispatchEvent(new Event('touchmove'));
        assert.equal(reads, atStart);
        assert.equal(starts, 1);
    });
}
