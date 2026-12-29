const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const source = readFileSync(join(__dirname, '../static/js/terminal.js'), 'utf8');

function setup() {
    const document = new EventTarget();
    document.body = new EventTarget();
    document.getElementById = () => null;
    const context = {
        document,
        window: { innerHeight: 500, pageYOffset: 0 },
        getComputedStyle: () => ({ width: '300px', height: '100px' }),
    };
    const Terminal = vm.runInNewContext(source + '\nTermynal', context);
    const started = [];
    Terminal.prototype.start = function () { started.push(this.container); };
    return { Terminal, document, started };
}

function container(top) {
    return {
        id: '', style: {}, clientHeight: 100, top,
        getAttribute: () => null, setAttribute() {}, querySelectorAll: () => [],
        getBoundingClientRect() {
            return { top: this.top, height: 100, bottom: this.top + 100 };
        },
    };
}

test('a visible terminal with no ID starts immediately', () => {
    const { Terminal, started } = setup();
    const element = container(10);
    new Terminal(element);
    new Terminal(element);
    assert.deepEqual(started, [element]);
});

test('two terminals without IDs start independently and only once', () => {
    const { Terminal, document, started } = setup();
    const first = container(600);
    const second = container(800);
    new Terminal(first);
    new Terminal(second);
    assert.equal(started.length, 0);
    second.top = 10;
    document.dispatchEvent(new Event('scroll'));
    assert.deepEqual(started, [second]);
    first.top = 50;
    document.body.dispatchEvent(new Event('touchmove'));
    document.dispatchEvent(new Event('scroll'));
    document.body.dispatchEvent(new Event('touchmove'));
    assert.deepEqual(started, [second, first]);
});
