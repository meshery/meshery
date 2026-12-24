const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const test = require('node:test');

const templates = [
  'layouts/shortcodes/integration-tests.html',
  'layouts/compatibility-matrix/single.html',
].map(rel => ({
  rel,
  source: readFileSync(join(__dirname, '..', rel), 'utf8'),
}));

function verifyTemplate(html, rel) {
  const headers = [...html.matchAll(/<th\b([^>]*)>/gi)];
  assert.equal(headers.length, 6, `${rel}: expected 6 <th> headers`);
  for (const [, attrs] of headers) {
    assert.match(attrs, /\bscope\s*=\s*"col"/i, `${rel}: every <th> must set scope="col"`);
  }

  assert.doesNotMatch(
    html,
    /alt="Test Status"/,
    `${rel}: test status icon must report Passing or Failing, not generic "Test Status"`
  );

  const altRefs = html.match(/alt="\{\{\s*\$test_alt\s*\}\}"/g) || [];
  assert.equal(altRefs.length, 2, `${rel}: expected both edge and stable rows to use $test_alt`);
  const passingAssignments = html.match(/\$test_alt\s*=\s*"Passing"/g) || [];
  const failingAssignments = html.match(/\$test_alt\s*=\s*"Failing"/g) || [];
  assert.equal(passingAssignments.length, 2, `${rel}: expected Passing branch for edge and stable`);
  assert.equal(failingAssignments.length, 2, `${rel}: expected Failing branch for edge and stable`);
}

for (const { rel, source } of templates) {
  test(`${rel} uses scoped headers and descriptive pass/fail alt text`, () => {
    verifyTemplate(source, rel);
  });

  test(`${rel} validator catches generic alt text and missing scope`, () => {
    const mutations = [
      source.replace(' scope="col"', ''),
      source.replace('alt="{{ $test_alt }}"', 'alt="Test Status"'),
      source.replace('$test_alt = "Failing"', '$test_alt = "Passing"'),
    ];
    for (const mutated of mutations) {
      assert.notEqual(mutated, source);
      assert.throws(() => verifyTemplate(mutated, rel), assert.AssertionError);
    }
  });
}
