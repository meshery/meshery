const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const test = require('node:test');

const shortcodes = [
  {
    name: 'adapters-table.html',
    expectedHeaders: 4,
    expectedImages: 1,
    source: readFileSync(join(__dirname, '../layouts/shortcodes/adapters-table.html'), 'utf8'),
  },
  {
    name: 'network-ports.html',
    expectedHeaders: 3,
    expectedImages: 1,
    source: readFileSync(join(__dirname, '../layouts/shortcodes/network-ports.html'), 'utf8'),
  },
];

function stripHugo(html) {
  return html
    .replace(/\{\{-?\s*\/\*[\s\S]*?\*\/\s*-?\}\}/g, '')
    // Preserve non-empty Hugo expressions inside attributes (e.g. alt="{{ .Params.name }}").
    .replace(/\{\{[\s\S]*?\}\}/g, '__hugo__');
}

function parseAttributes(rawAttrs) {
  const attrs = new Map();
  const re = /([a-zA-Z_:][\w:.-]*)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>`]+)))?/g;
  let match;
  while ((match = re.exec(rawAttrs)) !== null) {
    attrs.set(match[1].toLowerCase(), match[2] ?? match[3] ?? match[4] ?? '');
  }
  return attrs;
}

function findStartTags(html, tagName) {
  const sanitized = stripHugo(html);
  const re = new RegExp(`<${tagName}\\b([^>]*?)\\s*/?>`, 'gi');
  const results = [];
  let match;
  while ((match = re.exec(sanitized)) !== null) {
    results.push(parseAttributes(match[1]));
  }
  return results;
}

function verifyTableShortcode(html, { name, expectedHeaders, expectedImages }) {
  const headers = findStartTags(html, 'th');
  assert.equal(headers.length, expectedHeaders, `${name}: expected ${expectedHeaders} <th> elements`);
  for (const attrs of headers) {
    assert.equal(
      (attrs.get('scope') || '').trim().toLowerCase(),
      'col',
      `${name}: every <th> must declare scope="col"`
    );
  }

  const images = findStartTags(html, 'img');
  assert.equal(images.length, expectedImages, `${name}: expected ${expectedImages} <img> element(s)`);
  for (const attrs of images) {
    assert.ok(attrs.has('alt'), `${name}: decorative adapter <img> must declare alt=""`);
    assert.equal(
      attrs.get('alt'),
      '',
      `${name}: decorative adapter <img> adjacent to its name must use empty alt=""`
    );
    assert.equal(
      (attrs.get('aria-hidden') || '').trim().toLowerCase(),
      'true',
      `${name}: decorative adapter <img> must set aria-hidden="true"`
    );
  }
}

for (const shortcode of shortcodes) {
  test(`${shortcode.name} marks column headers and hides decorative adapter icons`, () => {
    verifyTableShortcode(shortcode.source, shortcode);
  });

  test(`${shortcode.name} validator catches missing scope and exposed decorative icons`, () => {
    const mutations = [
      ['missing scope on first header', shortcode.source.replace(' scope="col"', '')],
      ['wrong scope value', shortcode.source.replace('scope="col"', 'scope="row"')],
      ['missing alt attribute', shortcode.source.replace(' alt=""', '')],
      ['dynamic non-empty alt', shortcode.source.replace('alt=""', 'alt="{{ .Params.name }}"')],
      ['static non-empty alt', shortcode.source.replace('alt=""', 'alt="Adapter logo"')],
      ['missing aria-hidden', shortcode.source.replace(' aria-hidden="true"', '')],
      ['aria-hidden="false"', shortcode.source.replace('aria-hidden="true"', 'aria-hidden="false"')],
    ];

    for (const [label, mutated] of mutations) {
      assert.notEqual(mutated, shortcode.source, `${shortcode.name} mutation had no effect: ${label}`);
      assert.throws(() => verifyTableShortcode(mutated, shortcode), assert.AssertionError, `${shortcode.name}: ${label}`);
    }
  });
}
