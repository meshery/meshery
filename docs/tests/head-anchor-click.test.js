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
  assert.doesNotThrow(() => clickHandler({ button: 0, target: anchorWithoutHref }));
  assert.equal(windowObj.location.hash, '');
});

test('ignores targets without closest() without throwing', () => {
  const { clickHandler, windowObj } = loadClickHandler();
  assert.doesNotThrow(() => clickHandler({ button: 0, target: null }));
  assert.doesNotThrow(() => clickHandler({ button: 0, target: { nodeType: 3 } }));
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

  clickHandler({ button: 0, target: link });
  assert.equal(windowObj.location.hash, '#install');

  windowObj.location.hash = '';
  clickHandler({ button: 0, target: nestedSpan });
  assert.equal(windowObj.location.hash, '#install');
});

test('ignores modified, non-primary, and default-prevented clicks on nested elements', () => {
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

  for (const event of [
    { button: 0, metaKey: true, target: nestedSpan },
    { button: 0, ctrlKey: true, target: nestedSpan },
    { button: 0, shiftKey: true, target: nestedSpan },
    { button: 0, altKey: true, target: nestedSpan },
    { button: 1, target: nestedSpan },
    { button: 0, defaultPrevented: true, target: nestedSpan },
  ]) {
    clickHandler(event);
    assert.equal(windowObj.location.hash, '');
  }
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

  clickHandler({ button: 0, target: external });
  assert.equal(windowObj.location.hash, '');
  assert.doesNotThrow(() => clickHandler({ button: 0, target: nullHref }));
  assert.equal(windowObj.location.hash, '');
});
