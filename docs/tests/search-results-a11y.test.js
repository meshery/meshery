const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

const scriptPath = join(__dirname, '../static/js/search-page.js');
const searchHtmlPath = join(__dirname, '../layouts/_default/search.html');
const searchCssPath = join(__dirname, '../assets/scss/_search.scss');
const scriptSource = readFileSync(scriptPath, 'utf8');
const searchHtml = readFileSync(searchHtmlPath, 'utf8');
const searchCss = readFileSync(searchCssPath, 'utf8');

function runSearchRender() {
  const created = [];
  const statusTexts = [];
  const resultsAppended = [];

  function makeElem(spec) {
    const elem = {
      spec,
      attrs: {},
      items: [],
      textVal: '',
      htmlVal: '',
      attr(k, v) {
        this.attrs[k] = v;
        return this;
      },
      text(v) {
        this.textVal = v;
        this.htmlVal = String(v)
          .replace(/&/g, '&amp;')
          .replace(/</g, '&lt;')
          .replace(/>/g, '&gt;')
          .replace(/"/g, '&quot;');
        return this;
      },
      html(v) {
        if (v === undefined) return this.htmlVal;
        this.htmlVal = v;
        return this;
      },
      append(...nodes) {
        this.items.push(...nodes);
        return this;
      },
      children() {
        return this.items;
      },
    };
    return elem;
  }

  function $(input) {
    if (input === '#search-status') {
      return { text: v => statusTexts.push(v) };
    }
    if (input === '#search-title') {
      return { text: () => {} };
    }
    if (input === '#search-results') {
      return { append: el => resultsAppended.push(el) };
    }
    if (typeof input === 'string' && input.startsWith('<')) {
      const elem = makeElem(input);
      created.push(elem);
      return elem;
    }
    return makeElem(String(input));
  }
  $.ajax = () => ({
    then(fn) {
      fn([{ ref: '/guide/', title: 'Meshery guide', description: 'Getting started.' }]);
      return {
        then(next) {
          next();
          return { catch() {} };
        },
        catch() {},
      };
    },
  });

  const lunr = () => ({ search: () => [{ ref: '/guide/' }] });
  lunr.tokenizer = { separator: /[\s\-]+/ };

  let readyFn = null;
  const origDoc = {
    querySelector: () => null,
  };
  const jqReady = input => {
    if (input && typeof input === 'object' && input.ready !== undefined) {
      return { ready: fn => { readyFn = fn; } };
    }
    return $(input);
  };
  jqReady.ajax = $.ajax;

  const doc = {
    ready: true,
    querySelector: origDoc.querySelector,
  };

  vm.runInNewContext(scriptSource, {
    jQuery: jqReady,
    $: jqReady,
    lunr,
    document: doc,
    window: { location: { search: '?q=guide', href: 'https://docs.test/search/?q=guide', origin: 'https://docs.test' } },
    URL,
    URLSearchParams,
    console,
  });

  assert.equal(typeof readyFn, 'function', 'expected document.ready handler');
  readyFn();
  return { created, statusTexts, resultsAppended };
}

test('search page renders h2 result headings under h1 and hides decorative bullets', () => {
  assert.match(searchHtml, /<h1\b[^>]*id="search-title"/);
  const { resultsAppended, statusTexts } = runSearchRender();

  assert.deepEqual(statusTexts, ['1 result found.']);
  assert.equal(resultsAppended.length, 1, 'expected results list to be appended to #search-results');

  const listItems = resultsAppended[0].items.filter(el => el.spec.includes('search-result-item'));
  assert.equal(listItems.length, 1, 'expected one rendered .search-result-item');

  const titles = listItems[0].items.filter(el => el.spec.includes('search-result-title'));
  assert.equal(titles.length, 1, 'expected title heading attached inside .search-result-item');
  assert.match(titles[0].spec, /^<h2\b[^>]*>$/);
  assert.doesNotMatch(titles[0].spec, /^<h3\b/);

  const bullets = titles[0].items.filter(el => el.spec.includes('search-result-bullet'));
  assert.equal(bullets.length, 1, 'expected decorative bullet attached inside <h2>');
  assert.match(bullets[0].spec, /\baria-hidden="true"/);

  assert.match(searchCss, /\.search-result-title\s*\{[^}]*font-weight:\s*400;/);
  assert.match(searchCss, /\.search-result-title\s*\{[^}]*margin-top:\s*1\.2rem;/);
  assert.match(searchCss, /\.search-result-title\s*\{[^}]*margin-bottom:\s*1\.6rem;/);
});
