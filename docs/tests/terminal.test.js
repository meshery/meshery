const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const source = readFileSync(join(__dirname, '../static/js/terminal.js'), 'utf8');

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

test('lineDataToElements and _attributes ignore inherited properties and escape attribute values', () => {
  const { instance } = loadTermynal();
  const proto = { inherited: 'should-not-appear' };
  const line = Object.create(proto);
  line.type = 'input';
  line.prompt = 'a"b&c<d>e';
  line.value = 'echo hi';

  const [el] = instance.lineDataToElements([line]);
  assert.equal(el.attributes.has('data-ty-inherited'), false);
  assert.equal(el.getAttribute('data-ty-prompt'), 'a"b&c<d>e');

  const attrs = instance._attributes(line);
  assert.equal(attrs, 'data-ty="input" data-ty-prompt="a&quot;b&amp;c&lt;d&gt;e" ');
  assert.equal(attrs.includes('inherited'), false);
  assert.equal(attrs.includes('data-ty '), false);
});

test('_attributes skips value so it never emits a bare prefix attribute', () => {
  const { instance } = loadTermynal();
  const attrs = instance._attributes({ value: 'hello world' });
  assert.equal(attrs, '');
});
