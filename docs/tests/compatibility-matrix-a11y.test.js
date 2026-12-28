const assert = require('node:assert/strict');
const { existsSync, readFileSync } = require('node:fs');
const { join } = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const docsDir = join(__dirname, '..');
const templatePath = join(docsDir, 'layouts/shortcodes/compatibility-matrix-kubernetes.html');
const source = readFileSync(templatePath, 'utf8');

const expectedAdapters = [
  'meshery-istio',
  'meshery-linkerd',
  'meshery-kuma',
  'meshery-traefik-mesh',
  'meshery-cilium',
  'meshery-consul',
];

function stripHugo(html) {
  return html
    .replace(/\{\{-?\s*\/\*[\s\S]*?\*\/\s*-?\}\}/g, '')
    .replace(/\{\{[\s\S]*?\}\}/g, '__hugo__');
}

function verifyTemplate(html) {
  const sanitized = stripHugo(html);
  const headers = [...sanitized.matchAll(/<th\b([^>]*)>/gi)];
  assert.equal(headers.length, 7, 'expected 7 column headers');
  for (const [, attrs] of headers) {
    assert.match(attrs, /\bscope\s*=\s*"col"/i, 'every <th> must declare scope="col"');
  }

  assert.doesNotMatch(
    sanitized,
    /<td\b[^>]*\bonclick\s*=/i,
    'compatibility status cells must use <a> links instead of td onclick handlers'
  );
  assert.doesNotMatch(html, /redirectToPastResults/, 'unused redirectToPastResults handler should be removed');

  const statusCellMatch = html.match(/<td\b[^>]*class="compatibility-status"[^>]*>([\s\S]*?)<\/td>/);
  assert.ok(statusCellMatch, 'expected a .compatibility-status cell');
  assert.match(statusCellMatch[1], /<a\b[^>]*href="\{\{[^}]*past-results\/[^}]*\}\}"[^>]*aria-label=/);

  for (const adapter of expectedAdapters) {
    assert.ok(html.includes(`"${adapter}"`), `missing adapter ${adapter}`);
    assert.ok(
      existsSync(join(docsDir, `content/en/project/compatibility-matrix/${adapter}-past-results.md`)),
      `missing past-results page for ${adapter}`
    );
  }
}

test('compatibility matrix uses scoped headers and keyboard-accessible past-results links', () => {
  verifyTemplate(source);
});

test('showCompatability updates the nested link without removing it', () => {
  const scriptMatch = source.match(/<script>([\s\S]*?)<\/script>/);
  assert.ok(scriptMatch, 'expected inline script');
  const scriptSource = scriptMatch[1].replace(/\{\{\s*"([^"]+)"\s*\|\s*relURL\s*\}\}/g, '/$1');

  const cases = [
    ['✓', 'Passing', 'passing.svg'],
    ['✗', 'Failing', 'failing.svg'],
    ['—', 'Partial', null],
    ['N/A', 'Not Applicable', 'na-icon.svg'],
  ];
  const cells = cases.map(([symbol]) => {
    const link = {
      textContent: symbol,
      innerHTML: symbol,
    };
    return {
      innerHTML: 'SHOULD_NOT_BE_OVERWRITTEN',
      querySelector: selector => (selector === 'a' ? link : null),
      link,
    };
  });

  vm.runInNewContext(scriptSource, {
    document: {
      readyState: 'complete',
      addEventListener() {},
      querySelectorAll: selector => (selector === '.compatibility-status' ? cells : []),
    },
  });

  for (let i = 0; i < cases.length; i++) {
    const [, expectedLabel, expectedIcon] = cases[i];
    assert.equal(cells[i].innerHTML, 'SHOULD_NOT_BE_OVERWRITTEN');
    if (expectedIcon) {
      assert.match(cells[i].link.innerHTML, new RegExp(expectedIcon));
      assert.match(cells[i].link.innerHTML, /alt="" aria-hidden="true"/);
    } else {
      assert.doesNotMatch(cells[i].link.innerHTML, /passing\.svg/);
      assert.doesNotMatch(cells[i].link.innerHTML, /failing\.svg/);
      assert.match(cells[i].link.innerHTML, /<span class="partialIndicator" aria-hidden="true">—<\/span>/);
    }
    assert.match(cells[i].link.innerHTML, new RegExp(`<span class="tooltiptext">${expectedLabel}</span>`));
  }

  assert.match(source, /\.tooltipss\s*\{[^}]*--compat-indicator-size:\s*2\.5rem;/);
  assert.match(source, /\.yellowCheckbox\s*\{[^}]*width:\s*var\(--compat-indicator-size\);/);
  assert.match(source, /\.partialIndicator\s*\{[^}]*width:\s*var\(--compat-indicator-size\);/);
  assert.match(source, /else if \(label === "Partial"\)/);
});

test('template validator rejects missing scope or td onclick regressions', () => {
  const mutations = [
    source.replace(' scope="col"', ''),
    source.replace('class="compatibility-status"', 'class="compatibility-status" onclick="redirectToPastResults(\'meshery-istio\')"'),
  ];
  for (const mutated of mutations) {
    assert.notEqual(mutated, source);
    assert.throws(() => verifyTemplate(mutated), assert.AssertionError);
  }
});
