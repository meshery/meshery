// Run after the Hugo build with the docs dev dependencies and Chrome installed.
const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const test = require('node:test');
const { chromium } = require('playwright-core');

const endpoints = join(__dirname, '../public/reference/rest-apis/endpoints');
const fields = [
    ['validationItems', 'object', 'Yes'],
    ['validationItems[key].schema', 'string', 'Yes'],
    ['validationItems[key].value', 'string', 'Yes'],
    ['validationItems[key].valueType', 'string', 'No'],
    ['result', 'object', 'Yes'],
    ['result[key].errors', 'array of string', 'No'],
    ['result[key].isValid', 'boolean', 'Yes'],
];

test('the HTML validation reference documents each request and result entry', async t => {
    const browser = await chromium.launch({ channel: 'chrome' });
    t.after(() => browser.close());
    const page = await browser.newPage({ javaScriptEnabled: false });
    await page.route('**/*', route => route.abort());
    await page.setContent(readFileSync(join(endpoints, 'index.html'), 'utf8'));
    const panel = page.locator('[data-operation-panel][data-operation-id="post-api-registry-validate"]');
    const rows = await panel.locator('tbody tr').evaluateAll(rows =>
        rows.map(row => Array.from(row.cells, cell => cell.textContent.trim()).slice(0, 3)));
    assert.deepEqual(rows, fields);
});

function findValidationOperation(markdown) {
    const normalized = markdown.replaceAll('\r\n', '\n');
    return normalized.split(/^### /m).find(section => section.startsWith('POST /api/registry/validate\n'));
}

test('the Markdown validation operation accepts LF and CRLF and stops at the next heading', () => {
    for (const newline of ['\n', '\r\n']) {
        const markdown = ['### POST /api/registry/validate', 'body', '### GET /other'].join(newline);
        assert.equal(findValidationOperation(markdown), 'POST /api/registry/validate\nbody\n');
    }
});

test('the Markdown validation reference includes the same keyed fields', () => {
    const markdown = readFileSync(join(endpoints, 'index.md'), 'utf8');
    const operation = findValidationOperation(markdown);
    assert.ok(operation, 'missing POST /api/registry/validate in the Markdown reference');
    for (const [name, type, required] of fields) {
        assert.ok(operation.includes('| `' + name + '` | ' + type + ' | ' + required + ' |'), name);
    }
});
