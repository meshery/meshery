const { getEventListeners } = require('node:events');
const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const source = readFileSync(join(__dirname, '../static/js/terminal.js'), 'utf8');

for (const trigger of ['initial', 'scroll', 'touchmove', 'resize']) {
    test(`terminal stops measuring after starting on ${trigger}`, () => {
        let visible = trigger === 'initial';
        let reads = 0;
        let starts = 0;
        const container = {
            id: 'demo', style: {}, clientHeight: 50,
            getAttribute: () => null, setAttribute() {}, querySelectorAll: () => [],
            getBoundingClientRect() {
                reads++;
                const top = visible ? 10 : 800;
                return { top, height: 50, bottom: top + 50 };
            },
        };
        const document = new EventTarget();
        document.body = new EventTarget();
        document.getElementById = () => container;
        const window = Object.assign(new EventTarget(), { innerHeight: 600, scrollY: 0, pageYOffset: 0 });
        const Terminal = vm.runInNewContext(source + '\nTermynal', {
            document, window,
            getComputedStyle: () => ({ width: '200px', height: '50px', visibility: 'visible' }),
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
        if (trigger === 'resize') window.dispatchEvent(new Event('resize'));
        if (trigger === 'scroll') document.dispatchEvent(new Event('scroll'));
        if (trigger === 'touchmove') document.body.dispatchEvent(new Event('touchmove'));
        assert.equal(starts, 1);

        assert.equal(getEventListeners(window, 'resize').length, 0);
        assert.equal(getEventListeners(document, 'scroll').length, 0);
        assert.equal(getEventListeners(document.body, 'touchmove').length, 0);
        const atStart = reads;
        document.dispatchEvent(new Event('scroll'));
        document.body.dispatchEvent(new Event('touchmove'));
        assert.equal(reads, atStart);
        assert.equal(starts, 1);
    });
}

function loadTermynal() {
  const created = [];
  const makeElement = (tagName) => {
    const attributes = new Map();
    const el = {
      tagName: tagName.toUpperCase(),
      attributes,
      textContent: '',
      setAttribute(name, value) {
        attributes.set(name, String(value));
      },
      getAttribute(name) {
        return attributes.has(name) ? attributes.get(name) : null;
      },
      get innerHTML() {
        throw new Error('innerHTML should not be read when constructing line elements');
      },
      set innerHTML(_value) {
        throw new Error('innerHTML should not be used when constructing line elements');
      },
    };
    created.push(el);
    return el;
  };

  const sandbox = {
    document: {
      currentScript: null,
      createElement: makeElement,
    },
  };
  const Termynal = vm.runInNewContext(`${source}\nTermynal;`, sandbox);
  const container = {
    getAttribute: () => null,
  };
  return { instance: new Termynal(container, { noInit: true }), created };
}

test('lineDataToElements builds span elements safely without innerHTML or stray value attributes', () => {
  const { instance, created } = loadTermynal();
  const [el] = instance.lineDataToElements([
    { type: 'input', prompt: '$', value: 'kubectl apply -f <file>' },
  ]);

  assert.equal(created.length, 1);
  assert.equal(el.tagName, 'SPAN');
  assert.equal(el.textContent, 'kubectl apply -f <file>');
  assert.deepEqual(
    Object.fromEntries(el.attributes),
    { 'data-ty': 'input', 'data-ty-prompt': '$' },
  );
});

test('lineDataToElements preserves HTML-like payloads as text and handles 0/null/undefined values', () => {
  const { instance } = loadTermynal();
  const [xss, zero, missing, undef] = instance.lineDataToElements([
    { type: 'output', value: '<img src=x onerror=alert(1)>' },
    { type: 'output', value: 0 },
    { type: 'output', value: null },
    { type: 'output' },
  ]);

  assert.equal(xss.textContent, '<img src=x onerror=alert(1)>');
  assert.equal(zero.textContent, '0');
  assert.equal(missing.textContent, '');
  assert.equal(undef.textContent, '');
});

test('lineDataToElements ignores inherited properties and passes special characters via setAttribute', () => {
  const { instance } = loadTermynal();
  const proto = { inherited: 'should-not-appear' };
  const line = Object.create(proto);
  line.type = 'input';
  line.prompt = 'a"b&c<d>e';
  line.value = 'echo hi';

  const [el] = instance.lineDataToElements([line]);
  assert.equal(el.attributes.has('data-ty-inherited'), false);
  assert.equal(el.getAttribute('data-ty-prompt'), 'a"b&c<d>e');
  assert.deepEqual(
    Object.fromEntries(el.attributes),
    { 'data-ty': 'input', 'data-ty-prompt': 'a"b&c<d>e' },
  );
  assert.equal(el.textContent, 'echo hi');
});

test('lineDataToElements skips value-only objects without emitting a bare prefix attribute', () => {
  const { instance } = loadTermynal();
  const [el] = instance.lineDataToElements([{ value: 'hello world' }]);
  assert.equal(el.attributes.size, 0);
  assert.equal(el.textContent, 'hello world');
});

const inView = vm.runInNewContext(source + '\n inView', {
    document: {},
    window: { innerHeight: 150, scrollY: 0, pageYOffset: 0 },
    getComputedStyle: element => ({ visibility: element.visibility }),
});

const terminal = (top, height = 200, clientHeight = height, visibility = 'visible') => ({
    clientHeight, visibility,
    getBoundingClientRect: () => ({ top, height, bottom: top + height }),
});

test('partially visible and taller-than-viewport terminals can start', () => {
    assert.equal(inView(terminal(100)), true);
    assert.equal(inView(terminal(0)), true);
    assert.equal(inView(terminal(-50)), true);
});

test('terminals outside the viewport do not start', () => {
    assert.equal(inView(terminal(150)), false);
    assert.equal(inView(terminal(-200)), false);
    assert.equal(inView(terminal(-201)), false);
    assert.equal(inView(terminal(10, 0)), false);
});

test('visibility uses rendered bounds rather than the layout height', () => {
    assert.equal(inView(terminal(-100, 120, 80)), true);
    assert.equal(inView(terminal(-100, 80, 120)), false);
});

test('CSS-hidden and collapsed terminals do not start even within the viewport', () => {
    assert.equal(inView(terminal(100, 200, 200, 'hidden')), false);
    assert.equal(inView(terminal(100, 200, 200, 'collapse')), false);
    assert.equal(inView(terminal(100, 200, 200, 'visible')), true);
});
