const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const test = require('node:test');

const tableCss = readFileSync(join(__dirname, '../assets/scss/_table.scss'), 'utf8');

const tables = [
  { rel: 'layouts/shortcodes/vulnerabilities-table.html', expectedHeaders: 9, preserveStripe: true },
  { rel: 'layouts/releases/list.html', expectedHeaders: 2, preserveStripe: true },
  { rel: 'layouts/shortcodes/error-codes-index.html', expectedHeaders: 2, preserveStripe: false },
].map(entry => ({
  ...entry,
  source: readFileSync(join(__dirname, '..', entry.rel), 'utf8'),
}));

function verifyTable(html, { rel, expectedHeaders, preserveStripe }) {
  assert.match(html, /<thead\b[^>]*>[\s\S]*?<\/thead>/i, `${rel}: expected a <thead> section`);
  assert.match(html, /<tbody\b[^>]*>[\s\S]*?<\/tbody>/i, `${rel}: expected a <tbody> section`);

  if (preserveStripe) {
    assert.match(html, /<table\b[^>]*class="[^"]*\breference-table-legacy-stripe\b[^"]*"/, `${rel}: expected legacy stripe parity class`);
  }

  const headers = [...html.matchAll(/<th\b([^>]*)>/gi)];
  assert.equal(headers.length, expectedHeaders, `${rel}: expected ${expectedHeaders} <th> headers`);
  for (const [, attrs] of headers) {
    assert.match(attrs, /\bscope\s*=\s*"col"/i, `${rel}: every <th> must set scope="col"`);
  }
}

test('_table.scss preserves legacy stripe parity rules', () => {
  assert.match(tableCss, /\.td-content > table\.reference-table-legacy-stripe tbody tr:nth-of-type\(odd\)\s*\{\s*background-color:\s*transparent !important;/);
  assert.match(tableCss, /\.td-content > table\.reference-table-legacy-stripe tbody tr:nth-of-type\(even\)\s*\{\s*background-color:\s*var\(--color-primary-medium\) !important;/);
});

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
