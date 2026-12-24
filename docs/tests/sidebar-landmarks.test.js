const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const test = require('node:test');

const templatePath = join(__dirname, '../layouts/partials/sidebar-tree.html');
const source = readFileSync(templatePath, 'utf8');

function stripHugo(html) {
  return html
    .replace(/\{\{\/\*[\s\S]*?\*\/\}\}/g, '')
    .replace(/\{\{[\s\S]*?\}\}/g, ' ');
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
  const re = new RegExp(`<${tagName}\\b([^>]*)>`, 'gi');
  const results = [];
  let match;
  while ((match = re.exec(sanitized)) !== null) {
    results.push(parseAttributes(match[1]));
  }
  return results;
}

function verifySidebarLandmarks(html) {
  const forms = findStartTags(html, 'form').filter(attrs =>
    (attrs.get('class') || '').split(/\s+/).includes('td-sidebar__search')
  );
  assert.equal(forms.length, 2, 'expected both sidebar search form branches');

  for (const attrs of forms) {
    assert.equal(
      attrs.get('role'),
      'search',
      'sidebar search <form> must expose role="search"'
    );
    const label = (attrs.get('aria-label') || '').trim();
    assert.ok(label.length > 0, 'sidebar search <form> must have a non-empty aria-label');
    assert.ok(
      !/\bsearch\b/i.test(label),
      `sidebar search <form> aria-label ${JSON.stringify(label)} should not repeat "search"`
    );
    assert.notEqual(
      (attrs.get('aria-hidden') || '').trim().toLowerCase(),
      'true',
      'sidebar search <form> must not be hidden with aria-hidden="true"'
    );
  }

  const navs = findStartTags(html, 'nav').filter(
    attrs => attrs.get('id') === 'td-section-nav'
  );
  assert.equal(navs.length, 1, 'expected one <nav id="td-section-nav"> landmark');

  const nav = navs[0];
  const navLabel = (nav.get('aria-label') || '').trim();
  assert.ok(navLabel.length > 0, '<nav id="td-section-nav"> must have a non-empty aria-label');
  assert.ok(
    !/\bnavigation\b/i.test(navLabel),
    `<nav id="td-section-nav"> aria-label ${JSON.stringify(navLabel)} should not repeat "navigation"`
  );
  assert.notEqual(
    (nav.get('aria-hidden') || '').trim().toLowerCase(),
    'true',
    '<nav id="td-section-nav"> must not be hidden with aria-hidden="true"'
  );
}

test('sidebar search forms and navigation tree expose labelled landmarks', () => {
  verifySidebarLandmarks(source);
});

test('verifySidebarLandmarks catches missing, redundant, and hidden landmark attributes', () => {
  const mutations = [
    ['first form missing role="search"', source.replace(' role="search"', '')],
    ['first form missing aria-label', source.replace(' aria-label="Documentation"', '')],
    ['second form missing role="search"', source.replace(/(<form[^>]*?) role="search"([^>]*>[\s\S]*?) role="search"/, '$1 role="search"$2')],
    ['second form missing aria-label', source.replace(/(<form[^>]*?) aria-label="Documentation"([^>]*>[\s\S]*?) aria-label="Documentation"/, '$1 aria-label="Documentation"$2')],
    ['redundant search label', source.replace('aria-label="Documentation"', 'aria-label="Documentation search"')],
    ['form hidden with aria-hidden', source.replace('role="search"', 'role="search" aria-hidden="true"')],
    ['nav missing aria-label', source.replace('\n      aria-label="Sidebar"', '')],
    ['nav redundant navigation label', source.replace('aria-label="Sidebar"', 'aria-label="Sidebar navigation"')],
    ['nav hidden with aria-hidden', source.replace('aria-label="Sidebar"', 'aria-label="Sidebar" aria-hidden="true"')],
  ];

  for (const [name, mutated] of mutations) {
    assert.notEqual(mutated, source, `mutation did not change source: ${name}`);
    assert.throws(() => verifySidebarLandmarks(mutated), assert.AssertionError, name);
  }
});

test('baseof omits redundant role="main" and Tag Manager iframe has a title', () => {
  // compatibility-run/baseof.html and error-codes/baseof.html are omitted here because
  // docs-regression-tests.yml sparse-checkout does not include those directories.
  const baseof = readFileSync(join(__dirname, '../layouts/_default/baseof.html'), 'utf8');
  const mainTags = findStartTags(baseof, 'main');
  assert.equal(mainTags.length, 1, 'expected one <main> element in baseof.html');
  assert.equal(mainTags[0].get('role'), undefined, '<main> in baseof.html must not declare redundant role="main"');

  const gtm = readFileSync(join(__dirname, '../layouts/partials/scripts/google-tagmanager-body.html'), 'utf8');
  const iframes = findStartTags(gtm, 'iframe');
  assert.equal(iframes.length, 1, 'expected one <iframe> in google-tagmanager-body.html');
  const iframeTitle = (iframes[0].get('title') || '').trim();
  assert.ok(iframeTitle.length > 0, 'Tag Manager <iframe> must have a non-empty title');
});
