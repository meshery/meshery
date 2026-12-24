const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const headPath = join(__dirname, '../layouts/partials/head.html');
const source = readFileSync(headPath, 'utf8');

function loadClickHandler() {
  const match = source.match(/\/\/ Function to handle anchor links\s*([\s\S]*?)<\/script>/);
  assert.ok(match, 'expected anchor click listener block in head.html');
  let clickHandler = null;
  const windowObj = { location: { hash: '' } };
  vm.runInNewContext(match[1], {
    window: windowObj,
    document: {
      addEventListener(type, fn) {
        if (type === 'click') clickHandler = fn;
      },
    },
  });
  assert.equal(typeof clickHandler, 'function', 'expected click listener to register');
  return { clickHandler, windowObj };
}

test('ignores links without href without throwing', () => {
  const { clickHandler, windowObj } = loadClickHandler();
  const anchorWithoutHref = {
    tagName: 'A',
    getAttribute: () => null,
    closest: selector => (selector === 'a[href]' ? null : null),
  };
  assert.doesNotThrow(() => clickHandler({ target: anchorWithoutHref }));
  assert.equal(windowObj.location.hash, '');
});

test('ignores targets without closest() without throwing', () => {
  const { clickHandler, windowObj } = loadClickHandler();
  assert.doesNotThrow(() => clickHandler({ target: null }));
  assert.doesNotThrow(() => clickHandler({ target: { nodeType: 3 } }));
  assert.equal(windowObj.location.hash, '');
});

test('updates hash for direct anchor clicks and clicks on nested elements', () => {
  const { clickHandler, windowObj } = loadClickHandler();
  const link = {
    tagName: 'A',
    getAttribute: name => (name === 'href' ? '#install' : null),
    closest: selector => (selector === 'a[href]' ? link : null),
  };
  const nestedSpan = {
    tagName: 'SPAN',
    closest: selector => (selector === 'a[href]' ? link : null),
  };

  clickHandler({ target: link });
  assert.equal(windowObj.location.hash, '#install');

  windowObj.location.hash = '';
  clickHandler({ target: nestedSpan });
  assert.equal(windowObj.location.hash, '#install');
});

test('ignores non-fragment links and anchors returning null href', () => {
  const { clickHandler, windowObj } = loadClickHandler();
  const external = {
    tagName: 'A',
    getAttribute: name => (name === 'href' ? 'https://meshery.io' : null),
    closest: selector => (selector === 'a[href]' ? external : null),
  };
  const nullHref = {
    tagName: 'A',
    getAttribute: () => null,
    closest: selector => (selector === 'a[href]' ? nullHref : null),
  };

  clickHandler({ target: external });
  assert.equal(windowObj.location.hash, '');
  assert.doesNotThrow(() => clickHandler({ target: nullHref }));
  assert.equal(windowObj.location.hash, '');
});
