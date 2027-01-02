#!/usr/bin/env node
/**
 * meshery-ui bundle-size audit
 *
 * Measures the JavaScript that `next build` emits to out/_next/static/chunks
 * and enforces the limits in ui/bundle-budget.json:
 *
 *   - maxChunkBytes:          raw size of the largest single chunk
 *   - maxTotalBytes:          raw size of all chunks together
 *   - maxTotalGrowthPercent:  growth of that total over a baseline build
 *
 * audit-size.js counts lines of source, so it cannot see a heavy import. This
 * audit measures what the browser downloads. Chunk file names carry content
 * hashes, so builds are compared by largest chunk and total, never by name.
 *
 * Usage (run a UI build first):
 *   node scripts/audit-bundle.js                       # check ui/out
 *   node scripts/audit-bundle.js --baseline <dir>      # also check growth over another build's out/
 *   node scripts/audit-bundle.js --out-dir <dir>       # check a different build output
 *   node scripts/audit-bundle.js --budget <file>       # use a different budget file
 *   node scripts/audit-bundle.js --report <file>       # also write the measurements as JSON
 *   node scripts/audit-bundle.js --render <file>       # print a --report file as Markdown, checked
 *                                                      # against --budget, and exit
 *
 * Exit code: 0 within budget, 1 over budget, 2 when the audit could not run.
 *
 * Final line of stdout, whenever the bundle was measured, is:
 *   AUDIT bundle largest=<bytes> total=<bytes> status=pass|fail
 */

'use strict';

const fs = require('fs');
const path = require('path');
const { parseArgs } = require('util');
const zlib = require('zlib');

const UI_ROOT = path.resolve(__dirname, '..');
const DEFAULT_OUT_DIR = path.join(UI_ROOT, 'out');
const DEFAULT_BUDGET_FILE = path.join(UI_ROOT, 'bundle-budget.json');
const CHUNKS_SUBDIR = path.join('_next', 'static', 'chunks');
const TOP_CHUNKS = 10;

function isPositiveInteger(value) {
  return Number.isSafeInteger(value) && value > 0;
}

function readJson(file, label) {
  let text;
  try {
    text = fs.readFileSync(file, 'utf8');
  } catch (error) {
    throw new Error(`Cannot read the ${label} ${file}: ${error.message}`);
  }
  try {
    return JSON.parse(text);
  } catch (error) {
    throw new Error(`The ${label} ${file} is not valid JSON: ${error.message}`);
  }
}

function validateBudget(budget, source) {
  if (budget === null || typeof budget !== 'object' || Array.isArray(budget)) {
    throw new Error(`${source}: the budget must be a JSON object.`);
  }
  for (const field of ['maxChunkBytes', 'maxTotalBytes']) {
    if (!isPositiveInteger(budget[field])) {
      throw new Error(`${source}: "${field}" must be a positive whole number of bytes.`);
    }
  }
  const growth = budget.maxTotalGrowthPercent;
  if (!Number.isFinite(growth) || growth < 0 || growth > 100) {
    throw new Error(`${source}: "maxTotalGrowthPercent" must be a number from 0 to 100.`);
  }
  return {
    maxChunkBytes: budget.maxChunkBytes,
    maxTotalBytes: budget.maxTotalBytes,
    maxTotalGrowthPercent: growth,
  };
}

function listJsFiles(dir) {
  return fs.readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) return listJsFiles(full);
    return entry.isFile() && path.extname(entry.name) === '.js' ? [full] : [];
  });
}

// Measure every .js chunk under <outDir>/_next/static/chunks, largest first.
function measureBundle(outDir) {
  const chunksDir = path.join(path.resolve(outDir), CHUNKS_SUBDIR);
  const buildHint = 'Build the UI first: run "npm run build" in ui/.';

  if (!fs.existsSync(chunksDir)) {
    throw new Error(`UI build output not found: ${chunksDir} does not exist. ${buildHint}`);
  }

  const chunks = listJsFiles(chunksDir)
    .map((file) => {
      const contents = fs.readFileSync(file);
      return {
        name: path.relative(chunksDir, file).replace(/\\/g, '/'),
        rawBytes: contents.length,
        gzipBytes: zlib.gzipSync(contents).length,
      };
    })
    .sort((a, b) => b.rawBytes - a.rawBytes || a.name.localeCompare(b.name));

  const totalBytes = chunks.reduce((sum, chunk) => sum + chunk.rawBytes, 0);
  if (totalBytes === 0) {
    throw new Error(`No JavaScript to measure in ${chunksDir}. ${buildHint}`);
  }
  return { largest: chunks[0], totalBytes, chunkCount: chunks.length, chunks };
}

function formatBytes(bytes) {
  return `${bytes.toLocaleString('en-US')} bytes`;
}

// Decimal units: 1 MB = 1,000,000 bytes.
function formatSize(bytes) {
  return Math.abs(bytes) >= 1e6
    ? `${(bytes / 1e6).toFixed(2)} MB`
    : `${(bytes / 1e3).toFixed(2)} kB`;
}

function formatPercent(percent) {
  return `${percent.toFixed(2)}%`;
}

// Check a bundle against the budget. `base` is null when there is no baseline
// build, in which case growth is reported as not checked.
function evaluate({ current, base, budget }) {
  function sizeCheck(name, actual, baseActual, limit, describe) {
    const pass = actual <= limit;
    const baseAlsoOver = base && baseActual > limit ? ' The base build is already over it.' : '';
    return {
      name,
      actual: formatSize(actual),
      limit: formatSize(limit),
      status: pass ? 'PASS' : 'FAIL',
      message: pass
        ? null
        : `${describe} is ${formatBytes(actual)}, over the ${formatBytes(limit)} limit ` +
          `by ${formatBytes(actual - limit)}.${baseAlsoOver}`,
    };
  }

  const checks = [
    sizeCheck(
      'Largest chunk',
      current.largest.rawBytes,
      base?.largest.rawBytes,
      budget.maxChunkBytes,
      `Chunk \`${current.largest.name}\``,
    ),
    sizeCheck(
      'Total JavaScript',
      current.totalBytes,
      base?.totalBytes,
      budget.maxTotalBytes,
      'Total JavaScript',
    ),
  ];

  const limit = `${budget.maxTotalGrowthPercent}%`;
  if (!base) {
    checks.push({ name: 'Total growth', actual: 'no baseline', limit, status: 'NOT CHECKED' });
  } else {
    const grownBytes = current.totalBytes - base.totalBytes;
    const growthPercent = (grownBytes / base.totalBytes) * 100;
    const pass = growthPercent <= budget.maxTotalGrowthPercent;
    checks.push({
      name: 'Total growth',
      actual: formatPercent(growthPercent),
      limit,
      status: pass ? 'PASS' : 'FAIL',
      message: pass
        ? null
        : `Total JavaScript grew ${formatPercent(growthPercent)} (${formatBytes(grownBytes)}) ` +
          `over the base build, more than the allowed ${limit}.`,
    });
  }

  const failures = checks.filter((check) => check.status === 'FAIL').map((check) => check.message);
  return { checks, failures, status: failures.length === 0 ? 'pass' : 'fail' };
}

function renderText({ current, base, budget }, result) {
  const lines = [
    'meshery-ui bundle-size audit',
    '============================',
    `Scope: ${CHUNKS_SUBDIR.replace(/\\/g, '/')}/**/*.js`,
    '',
    `Top ${Math.min(TOP_CHUNKS, current.chunkCount)} largest chunks (raw / gzip bytes):`,
  ];
  for (const { name, rawBytes, gzipBytes } of current.chunks.slice(0, TOP_CHUNKS)) {
    const flag = rawBytes > budget.maxChunkBytes ? '!!' : '  ';
    lines.push(
      `  ${flag} ${String(rawBytes).padStart(10)} ${String(gzipBytes).padStart(10)}  ${name}`,
    );
  }

  lines.push(
    '',
    'Summary:',
    `  Largest chunk: ${current.largest.name}`,
    `    raw:         ${formatBytes(current.largest.rawBytes)}`,
    `    gzip:        ${formatBytes(current.largest.gzipBytes)}`,
    `  Total raw:     ${formatBytes(current.totalBytes)}`,
    `  Chunk count:   ${current.chunkCount}`,
  );
  if (base) lines.push(`  Base total:    ${formatBytes(base.totalBytes)}`);

  lines.push('', 'Budget:');
  for (const { name, actual, limit, status } of result.checks) {
    lines.push(`  ${status.padEnd(11)}  ${name}: ${actual} (limit ${limit})`);
  }
  if (result.failures.length > 0) {
    lines.push('', 'Over budget:', ...result.failures.map((message) => `  - ${message}`));
  }

  lines.push(
    '',
    `AUDIT bundle largest=${current.largest.rawBytes} total=${current.totalBytes} status=${result.status}`,
  );
  return lines.join('\n') + '\n';
}

// `budget` decides the status. `reportedBudget` is the one the audit used; when
// they differ, the report says so instead of trusting it.
function renderMarkdown({ current, base, budget, reportedBudget }) {
  const result = evaluate({ current, base, budget });
  const row = (label, pick, format) => {
    const change = base ? pick(current) - pick(base) : 0;
    const sign = change > 0 ? '+' : '';
    return base
      ? `| ${label} | ${format(pick(base))} | ${format(pick(current))} | ${sign}${format(change)} |`
      : `| ${label} | n/a | ${format(pick(current))} | n/a |`;
  };

  const lines = [
    '### UI Bundle Size Audit',
    '',
    `Status: **${result.status.toUpperCase()}**`,
    '',
    '| Metric | Base | PR | Change |',
    '|---|---:|---:|---:|',
    row('Largest JS chunk (raw)', (bundle) => bundle.largest.rawBytes, formatSize),
    row('Largest JS chunk (gzip)', (bundle) => bundle.largest.gzipBytes, formatSize),
    row('Total JavaScript (raw)', (bundle) => bundle.totalBytes, formatSize),
    row('Number of chunks', (bundle) => bundle.chunkCount, String),
    '',
    '| Check | Actual | Limit | Status |',
    '|---|---:|---:|---|',
    ...result.checks.map(
      ({ name, actual, limit, status }) => `| ${name} | ${actual} | ${limit} | ${status} |`,
    ),
  ];
  if (result.failures.length > 0) {
    lines.push('', ...result.failures.map((message) => `- ${message}`));
  }

  const changedLimits = Object.keys(budget).filter((key) => budget[key] !== reportedBudget[key]);
  if (changedLimits.length > 0) {
    lines.push(
      '',
      '**This pull request was measured with different limits.** The status above uses the base ' +
        "limits; the check itself used the pull request's:",
      '',
      ...changedLimits.map((key) => `- \`${key}\`: ${budget[key]} → ${reportedBudget[key]}`),
    );
  }
  return lines.join('\n') + '\n';
}

// CI renders a pull request's report with write access to comments, so a report
// is untrusted input: accept only the expected numbers, strip everything but
// file-name characters from the chunk name, and drop all other fields. Its budget
// is returned only to be compared with a trusted one.
function parseReport(report, source) {
  function parseBundle(bundle, label) {
    const sizes = [
      bundle?.largest?.rawBytes,
      bundle?.largest?.gzipBytes,
      bundle?.totalBytes,
      bundle?.chunkCount,
    ];
    if (!sizes.every(isPositiveInteger) || typeof bundle.largest.name !== 'string') {
      throw new Error(`${source}: "${label}" is not a valid bundle measurement.`);
    }
    const [rawBytes, gzipBytes, totalBytes, chunkCount] = sizes;
    if (rawBytes > totalBytes || totalBytes > rawBytes * chunkCount) {
      throw new Error(`${source}: the "${label}" sizes contradict each other.`);
    }
    const name = bundle.largest.name.replace(/[^\w.~/-]/g, '_').slice(0, 200);
    return { largest: { name, rawBytes, gzipBytes }, totalBytes, chunkCount };
  }

  return {
    current: parseBundle(report?.current, 'current'),
    base: report.base === null ? null : parseBundle(report.base, 'base'),
    reportedBudget: validateBudget(report.budget, source),
  };
}

function main(argv) {
  const { values: options } = parseArgs({
    args: argv,
    options: {
      'out-dir': { type: 'string', default: DEFAULT_OUT_DIR },
      baseline: { type: 'string' },
      budget: { type: 'string', default: DEFAULT_BUDGET_FILE },
      report: { type: 'string' },
      render: { type: 'string' },
    },
  });

  const budget = validateBudget(readJson(options.budget, 'budget file'), options.budget);
  if (options.render !== undefined) {
    const report = parseReport(readJson(options.render, 'bundle report'), options.render);
    process.stdout.write(renderMarkdown({ ...report, budget }));
    return 0;
  }

  const audit = {
    budget,
    current: measureBundle(options['out-dir']),
    base: options.baseline === undefined ? null : measureBundle(options.baseline),
  };
  if (options.report !== undefined) {
    fs.writeFileSync(options.report, JSON.stringify(audit, null, 2) + '\n');
  }

  const result = evaluate(audit);
  process.stdout.write(renderText(audit, result));
  return result.status === 'pass' ? 0 : 1;
}

if (require.main === module) {
  try {
    process.exitCode = main(process.argv.slice(2));
  } catch (error) {
    process.stderr.write(`ERROR bundle: ${error.message}\n`);
    process.exitCode = 2;
  }
}

module.exports = { evaluate, measureBundle, parseReport, renderMarkdown, validateBudget };
