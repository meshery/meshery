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
        window: Object.assign(new EventTarget(), { innerHeight: 500, pageYOffset: 0 }),
        getComputedStyle: element => ({ width: '300px', height: '100px', visibility: element.visibility }),
    };
    const Terminal = vm.runInNewContext(source + '\nTermynal', context);
    const started = [];
    Terminal.prototype.start = function () { started.push(this.container); };
    return { Terminal, document, window: context.window, started };
}

function container(top) {
    return {
        id: '', style: {}, clientHeight: 100, top, visibility: 'visible',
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

test('an intersecting CSS-hidden terminal starts only once after becoming visible', () => {
    const { Terminal, document, started } = setup();
    const element = container(10);
    element.visibility = 'hidden';
    new Terminal(element);
    assert.deepEqual(started, []);
    document.dispatchEvent(new Event('scroll'));
    assert.deepEqual(started, []);

    element.visibility = 'visible';
    document.body.dispatchEvent(new Event('touchmove'));
    assert.deepEqual(started, [element]);
    document.dispatchEvent(new Event('scroll'));
    document.body.dispatchEvent(new Event('touchmove'));
    assert.deepEqual(started, [element]);
});

test('growing the viewport reveals a terminal without a scroll', () => {
    const { Terminal, window, started } = setup();
    const element = container(600);
    new Terminal(element);
    assert.deepEqual(started, []);

    window.innerHeight = 550;
    window.dispatchEvent(new Event('resize'));
    assert.deepEqual(started, []);

    window.innerHeight = 650;
    window.dispatchEvent(new Event('resize'));
    window.dispatchEvent(new Event('resize'));
    assert.deepEqual(started, [element]);
});
