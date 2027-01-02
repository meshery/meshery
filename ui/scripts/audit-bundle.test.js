'use strict';

const assert = require('node:assert/strict');
const { spawnSync } = require('node:child_process');
const crypto = require('node:crypto');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { test } = require('node:test');
const zlib = require('node:zlib');

const productionScript = path.join(__dirname, 'audit-bundle.js');
const { evaluate, measureBundle, parseReport, renderMarkdown, validateBudget } = require(
  productionScript,
);

const BUDGET = { maxChunkBytes: 1000, maxTotalBytes: 2000, maxTotalGrowthPercent: 5 };

function createFixture(t) {
  const fixture = fs.mkdtempSync(path.join(os.tmpdir(), 'audit-bundle-'));
  t.after(() => fs.rmSync(fixture, { recursive: true, force: true }));
  return fixture;
}

// Write a fake build output whose chunks are { name: contents | byte size }.
function writeBuild(fixture, name, chunks) {
  const outDir = path.join(fixture, name);
  const chunksDir = path.join(outDir, '_next', 'static', 'chunks');
  fs.mkdirSync(chunksDir, { recursive: true });
  for (const [file, value] of Object.entries(chunks)) {
    const target = path.join(chunksDir, file);
    fs.mkdirSync(path.dirname(target), { recursive: true });
    fs.writeFileSync(target, typeof value === 'number' ? 'a'.repeat(value) : value);
  }
  return outDir;
}

function writeBudget(fixture, budget = BUDGET) {
  const file = path.join(fixture, 'budget.json');
  fs.writeFileSync(file, typeof budget === 'string' ? budget : JSON.stringify(budget));
  return file;
}

function runAudit(...args) {
  return spawnSync(process.execPath, [productionScript, ...args], { encoding: 'utf8' });
}

function lastLine(stdout) {
  return stdout.trimEnd().split('\n').at(-1);
}

function bundle(totalBytes, largestBytes = 1) {
  return {
    largest: { name: 'app.js', rawBytes: largestBytes, gzipBytes: 1 },
    totalBytes,
    chunkCount: 2,
  };
}

test('passes a bundle under every limit and reports its measurements', (t) => {
  const fixture = createFixture(t);
  const app = crypto.randomBytes(300).toString('hex');
  const outDir = writeBuild(fixture, 'out', {
    'app.js': app,
    'nested/page.js': 200,
    'empty.js': 0,
    'styles.css': 5000,
    'app.js.map': 5000,
  });

  const measured = measureBundle(outDir);
  assert.equal(measured.chunkCount, 3);
  assert.equal(measured.totalBytes, 800);
  assert.deepEqual(measured.largest, {
    name: 'app.js',
    rawBytes: 600,
    gzipBytes: zlib.gzipSync(app).length,
  });
  assert.deepEqual(
    measured.chunks.map((chunk) => chunk.name),
    ['app.js', 'nested/page.js', 'empty.js'],
  );

  const run = runAudit('--out-dir', outDir, '--budget', writeBudget(fixture));
  assert.equal(run.status, 0, run.stderr);
  assert.match(run.stdout, /Chunk count: {3}3/);
  assert.match(run.stdout, /NOT CHECKED {2}Total growth: no baseline/);
  assert.equal(lastLine(run.stdout), 'AUDIT bundle largest=600 total=800 status=pass');
});

test('reports the gzip size of the largest raw chunk, not the largest gzip size', (t) => {
  const outDir = writeBuild(createFixture(t), 'out', {
    'compressible.js': 900,
    'dense.js': crypto.randomBytes(400).toString('hex'),
  });

  const { largest, chunks } = measureBundle(outDir);

  assert.equal(largest.name, 'compressible.js');
  assert.ok(largest.gzipBytes < chunks[1].gzipBytes);
});

test('fails when one chunk is over its limit and says by how much', (t) => {
  const fixture = createFixture(t);
  const outDir = writeBuild(fixture, 'out', { 'huge.js': 1420, 'small.js': 10 });

  const run = runAudit('--out-dir', outDir, '--budget', writeBudget(fixture));

  assert.equal(run.status, 1, run.stderr);
  assert.match(
    run.stdout,
    /Chunk `huge\.js` is 1,420 bytes, over the 1,000 bytes limit by 420 bytes\./,
  );
  assert.equal(lastLine(run.stdout), 'AUDIT bundle largest=1420 total=1430 status=fail');
});

test('fails when the total is over its limit', (t) => {
  const fixture = createFixture(t);
  const outDir = writeBuild(fixture, 'out', { 'a.js': 900, 'b.js': 900, 'c.js': 300 });

  const run = runAudit('--out-dir', outDir, '--budget', writeBudget(fixture));

  assert.equal(run.status, 1, run.stderr);
  assert.match(
    run.stdout,
    /Total JavaScript is 2,100 bytes, over the 2,000 bytes limit by 100 bytes\./,
  );
});

test('fails when the total grows too much, whatever the chunks are called', (t) => {
  const fixture = createFixture(t);
  const baseline = writeBuild(fixture, 'base', { 'a-1111.js': 600, 'b-1111.js': 400 });
  const outDir = writeBuild(fixture, 'pr', { 'a-2222.js': 600, 'b-2222.js': 472 });
  const report = path.join(fixture, 'report.json');

  const budget = writeBudget(fixture);
  const run = runAudit(
    ...['--out-dir', outDir, '--baseline', baseline],
    ...['--budget', budget, '--report', report],
  );

  assert.equal(run.status, 1, run.stderr);
  assert.match(
    run.stdout,
    /Total JavaScript grew 7\.20% \(72 bytes\) over the base build, more than the allowed 5%\./,
  );

  // The report of a failed audit must still be there for CI to publish.
  const rendered = runAudit('--render', report, '--budget', budget);
  assert.equal(rendered.status, 0, rendered.stderr);
  assert.match(rendered.stdout, /Status: \*\*FAIL\*\*/);
  assert.match(
    rendered.stdout,
    /\| Total JavaScript \(raw\) \| 1\.00 kB \| 1\.07 kB \| \+0\.07 kB \|/,
  );
  assert.match(rendered.stdout, /\| Total growth \| 7\.20% \| 5% \| FAIL \|/);
  assert.doesNotMatch(rendered.stdout, /different limits/);
});

test('allows values exactly at each limit and rejects one byte more', () => {
  const base = bundle(1000);
  const check = (current, budget = BUDGET) => evaluate({ current, base, budget });
  const roomy = { ...BUDGET, maxTotalGrowthPercent: 100 };

  assert.equal(check(bundle(1050, 1000)).status, 'pass');
  assert.match(check(bundle(1051)).failures.join(), /grew 5\.10%/);
  assert.match(check(bundle(1050, 1001)).failures.join(), /by 1 bytes/);
  assert.equal(check(bundle(2000), roomy).status, 'pass');
  assert.match(check(bundle(2001), roomy).failures.join(), /Total JavaScript is 2,001 bytes/);
});

test('passes a bundle that shrank', () => {
  const result = evaluate({ current: bundle(900), base: bundle(1000), budget: BUDGET });

  assert.equal(result.status, 'pass');
  assert.equal(result.checks[2].actual, '-10.00%');
});

test('says when the base build is already over the limit', () => {
  const result = evaluate({
    current: bundle(1500, 1200),
    base: bundle(1500, 1200),
    budget: BUDGET,
  });

  assert.match(result.failures.join(), /The base build is already over it\./);
});

test('cannot run when the build output, or the baseline, is missing or empty', (t) => {
  const fixture = createFixture(t);
  const budget = writeBudget(fixture);
  const outDir = writeBuild(fixture, 'out', { 'a.js': 10 });
  const missing = path.join(fixture, 'missing');
  const empty = writeBuild(fixture, 'empty', { 'styles.css': 10 });
  const zeroSized = writeBuild(fixture, 'zero', { 'a.js': 0 });

  for (const [args, message] of [
    [['--out-dir', missing], 'UI build output not found'],
    [['--out-dir', empty], 'No JavaScript to measure'],
    [['--out-dir', zeroSized], 'No JavaScript to measure'],
    [['--out-dir', outDir, '--baseline', missing], 'UI build output not found'],
    [['--out-dir', outDir, '--baseline', zeroSized], 'No JavaScript to measure'],
  ]) {
    const run = runAudit(...args, '--budget', budget);
    assert.equal(run.status, 2, args.join(' '));
    assert.equal(run.stdout, '');
    assert.ok(run.stderr.includes(message), run.stderr);
    assert.ok(run.stderr.includes(path.join(args.at(-1), '_next', 'static', 'chunks')));
    assert.match(run.stderr, /npm run build/);
  }
});

test('rejects a missing, malformed or invalid budget', (t) => {
  const fixture = createFixture(t);
  const outDir = writeBuild(fixture, 'out', { 'a.js': 10 });

  const absent = runAudit('--out-dir', outDir, '--budget', path.join(fixture, 'absent.json'));
  assert.equal(absent.status, 2);
  assert.match(absent.stderr, /Cannot read the budget file/);

  const malformed = runAudit('--out-dir', outDir, '--budget', writeBudget(fixture, '{ nope'));
  assert.equal(malformed.status, 2);
  assert.match(malformed.stderr, /is not valid JSON/);

  for (const [field, values] of Object.entries({
    maxChunkBytes: [undefined, 0, -1, 1.5, '1000', NaN, Infinity],
    maxTotalBytes: [undefined, 0, -1, null],
    maxTotalGrowthPercent: [undefined, -1, 101, '5', NaN, Infinity],
  })) {
    for (const value of values) {
      assert.throws(() => validateBudget({ ...BUDGET, [field]: value }, 'budget'), {
        message: new RegExp(`"${field}" must be`),
      });
    }
  }
  for (const budget of [null, [], 5]) {
    assert.throws(() => validateBudget(budget, 'budget'), /must be a JSON object/);
  }
});

test('ships a valid budget file', () => {
  const file = path.join(__dirname, '..', 'bundle-budget.json');
  validateBudget(JSON.parse(fs.readFileSync(file, 'utf8')), file);
});

test('treats a report as untrusted input when rendering it', () => {
  const report = { current: bundle(1500, 1200), base: null, budget: BUDGET };
  report.current.largest.name = 'a.js`\n\n@everyone [x](https://example.com) <img src=x>|';
  report.status = 'pass';

  const render = () => renderMarkdown({ ...parseReport(report, 'report'), budget: BUDGET });
  const markdown = render();
  assert.match(markdown, /Status: \*\*FAIL\*\*/);
  assert.doesNotMatch(markdown, /@everyone|\[x\]|<img/);

  // A bare host name would be autolinked outside a code span.
  report.current.largest.name = 'www.example.com/login';
  assert.match(render(), /Chunk `www\.example\.com\/login` is/);

  for (const totalBytes of ['1500', 0, -5, '| injected |']) {
    const invalid = { ...report, current: { ...report.current, totalBytes } };
    assert.throws(() => parseReport(invalid, 'report'), /not a valid bundle measurement/);
  }
  assert.throws(() => parseReport({}, 'report'), /not a valid bundle measurement/);
  assert.throws(() => parseReport(null, 'report'), /not a valid bundle measurement/);
});

test('renders the status from the given budget, not the one in the report', (t) => {
  const fixture = createFixture(t);
  const report = path.join(fixture, 'report.json');
  const inflated = { ...BUDGET, maxChunkBytes: 999999 };
  fs.writeFileSync(
    report,
    JSON.stringify({ current: bundle(1500, 1200), base: null, budget: inflated }),
  );

  const run = runAudit('--render', report, '--budget', writeBudget(fixture));

  assert.equal(run.status, 0, run.stderr);
  assert.match(run.stdout, /Status: \*\*FAIL\*\*/);
  assert.match(run.stdout, /measured with different limits/);
  assert.match(run.stdout, /- `maxChunkBytes`: 1000 → 999999/);
  assert.doesNotMatch(run.stdout, /`maxTotalBytes`/);
});

test('rejects a report whose sizes contradict each other', () => {
  const parse = (current) => parseReport({ current, base: null, budget: BUDGET }, 'report');

  assert.throws(() => parse(bundle(1000, 1001)), /sizes contradict each other/);
  // Two chunks of at most 400 bytes cannot add up to 1,000.
  assert.throws(() => parse(bundle(1000, 400)), /sizes contradict each other/);
  assert.equal(parse(bundle(1000, 500)).current.totalBytes, 1000);
});
