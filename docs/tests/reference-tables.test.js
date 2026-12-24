const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const test = require('node:test');

const tables = [
  { rel: 'layouts/shortcodes/vulnerabilities-table.html', expectedHeaders: 9 },
  { rel: 'layouts/releases/list.html', expectedHeaders: 2 },
  { rel: 'layouts/shortcodes/error-codes-index.html', expectedHeaders: 2 },
].map(entry => ({
  ...entry,
  source: readFileSync(join(__dirname, '..', entry.rel), 'utf8'),
}));

function verifyTable(html, { rel, expectedHeaders }) {
  assert.match(html, /<thead\b[^>]*>[\s\S]*?<\/thead>/i, `${rel}: expected a <thead> section`);
  assert.match(html, /<tbody\b[^>]*>[\s\S]*?<\/tbody>/i, `${rel}: expected a <tbody> section`);

  const headers = [...html.matchAll(/<th\b([^>]*)>/gi)];
  assert.equal(headers.length, expectedHeaders, `${rel}: expected ${expectedHeaders} <th> headers`);
  for (const [, attrs] of headers) {
    assert.match(attrs, /\bscope\s*=\s*"col"/i, `${rel}: every <th> must set scope="col"`);
  }
}

for (const table of tables) {
  test(`${table.rel} wraps table sections and sets scope="col" on headers`, () => {
    verifyTable(table.source, table);
  });

  test(`${table.rel} validator catches missing thead/tbody and missing/wrong scope`, () => {
    const mutations = [
      table.source.replace('<thead>', ''),
      table.source.replace('<tbody>', ''),
      table.source.replace(' scope="col"', ''),
      table.source.replace('scope="col"', 'scope="row"'),
    ];
    for (const mutated of mutations) {
      assert.notEqual(mutated, table.source);
      assert.throws(() => verifyTable(mutated, table), assert.AssertionError);
    }
  });
}
