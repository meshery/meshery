'use strict';

// Unit tests for the Auto-Merge Meeting Minutes validation logic.
// Run with:  node --test .github/scripts/
//
// Regression coverage for issue #22684: the validation must enumerate EVERY
// changed file (across pagination), so a PR with more than 100 files cannot
// hide a file outside docs/meetings/ beyond the first page.

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const {
  validateFiles,
  listAllChangedFiles,
  MAX_ENUMERABLE_FILES,
} = require(path.join(__dirname, 'validate-meeting-minutes.js'));

const parseWorkflow = (source) => {
  const root = {};
  let currentTop = null;
  let currentSecond = null;

  for (const rawLine of source.split(/\r?\n/)) {
    const line = rawLine.replace(/#.*$/, '');
    if (!line.trim()) continue;
    const indent = line.match(/^ */)[0].length;
    const trimmed = line.trim();

    if (indent === 0) {
      const m = trimmed.match(/^([^:]+):\s*(.*)$/);
      if (!m) continue;
      currentTop = m[1] === 'true' ? true : m[1];
      currentSecond = null;
      if (m[2] === '') {
        root[currentTop] = {};
      } else {
        root[currentTop] = m[2];
      }
      continue;
    }

    if (currentTop == null) continue;
    if (typeof root[currentTop] !== 'object' || Array.isArray(root[currentTop])) continue;

    if (indent === 2) {
      const m = trimmed.match(/^([^:]+):\s*(.*)$/);
      if (!m) continue;
      currentSecond = m[1];
      root[currentTop][currentSecond] = m[2] === '' ? {} : m[2];
      continue;
    }

    if (indent >= 4 && currentSecond != null) {
      const container = root[currentTop][currentSecond];
      if (trimmed.startsWith('- ')) {
        if (!Array.isArray(container)) root[currentTop][currentSecond] = [];
        root[currentTop][currentSecond].push(trimmed.slice(2).trim().replace(/^['"]|['"]$/g, ''));
        continue;
      }
      const m = trimmed.match(/^([^:]+):\s*(.*)$/);
      if (!m) continue;
      if (typeof container !== 'object' || Array.isArray(container)) root[currentTop][currentSecond] = {};
      root[currentTop][currentSecond][m[1]] = m[2];
    }
  }

  return root;
};

test('auto-merge workflow has no branch-dispatchable token-using trigger', () => {
  const workflowPath = path.join(
    __dirname,
    '..',
    'workflows',
    'auto-merge-meeting-minutes.yml',
  );
  const workflow = parseWorkflow(fs.readFileSync(workflowPath, 'utf8'));

  const normalizedTriggers = workflow.on ?? workflow.true;
  const triggerKeys = typeof normalizedTriggers === 'object' && !Array.isArray(normalizedTriggers)
    ? Object.keys(normalizedTriggers)
    : Array.isArray(normalizedTriggers)
      ? normalizedTriggers
      : [];

  assert.ok(!triggerKeys.includes('workflow_dispatch'));
  assert.ok(triggerKeys.includes('pull_request_target'));
});

const meetingFile = (i) => ({ filename: `docs/meetings/2026/week-${i}.md` });

test('rejects a >100-file PR whose out-of-scope file is beyond the first page', () => {
  // 150 files: all under docs/meetings/ except one at index 120 (page 2).
  const files = [];
  for (let i = 0; i < 150; i++) {
    files.push(i === 120 ? { filename: 'server/handlers/evil.go' } : meetingFile(i));
  }

  const result = validateFiles(files);

  assert.equal(result.filesCount, 150);
  assert.equal(result.isValid, false);
  assert.deepEqual(result.invalidFiles, ['server/handlers/evil.go']);
});

test('rejects a rename that moves a file out of docs/meetings/ (previous_filename)', () => {
  // listFiles reports a rename with the new path in filename and the old path
  // in previous_filename. The new path is in scope but the move deletes a file
  // outside docs/meetings/, so the PR must be blocked.
  const files = [
    { filename: 'docs/meetings/2026/a.md', previous_filename: 'server/a.go', status: 'renamed' },
  ];

  const result = validateFiles(files);

  assert.equal(result.isValid, false);
  assert.ok(result.invalidFiles.includes('server/a.go'));
});

test('accepts a large PR that is entirely under docs/meetings/', () => {
  const files = Array.from({ length: 250 }, (_, i) => meetingFile(i));

  const result = validateFiles(files);

  assert.equal(result.isValid, true);
  assert.equal(result.invalidFiles.length, 0);
});

test('rejects an empty PR (nothing to merge)', () => {
  assert.equal(validateFiles([]).isValid, false);
});

test('fails closed when the file count hits the enumeration ceiling', () => {
  const files = Array.from({ length: MAX_ENUMERABLE_FILES }, (_, i) => meetingFile(i));

  const result = validateFiles(files);

  assert.equal(result.enumerationCapped, true);
  assert.equal(result.isValid, false);
});

test('listAllChangedFiles follows pagination (not a single 100-file page)', async () => {
  // Simulate a 127-file PR served across pages; github.paginate flattens them.
  const allFiles = Array.from({ length: 127 }, (_, i) => meetingFile(i));
  let calledWith;

  const github = {
    rest: { pulls: { listFiles: Symbol('listFiles') } },
    paginate: async (fn, params) => {
      calledWith = { fn, params };
      return allFiles;
    },
  };

  const files = await listAllChangedFiles(github, 'meshery', 'meshery', 20161);

  assert.equal(files.length, 127); // all pages, not just the first 100
  assert.equal(calledWith.fn, github.rest.pulls.listFiles);
  assert.equal(calledWith.params.per_page, 100);
  assert.equal(calledWith.params.pull_number, 20161);
});

test('rejects path traversal and non-canonical segments inside docs/meetings/', () => {
  const traversal = validateFiles([
    { filename: 'docs/meetings/../.github/workflows/evil.yml' },
  ]);
  assert.equal(traversal.isValid, false);
  assert.deepEqual(traversal.invalidFiles, [
    'docs/meetings/../.github/workflows/evil.yml',
  ]);

  const dotSegment = validateFiles([
    { filename: 'docs/meetings/./week-1.md' },
  ]);
  assert.equal(dotSegment.isValid, false);

  const emptySegment = validateFiles([
    { filename: 'docs/meetings//week-1.md' },
  ]);
  assert.equal(emptySegment.isValid, false);

  const backslash = validateFiles([
    { filename: 'docs/meetings/2026\\..\\evil.yml' },
  ]);
  assert.equal(backslash.isValid, false);
});

test('fails closed on non-array input and malformed file records', () => {
  assert.equal(validateFiles(null).isValid, false);
  assert.equal(validateFiles(undefined).isValid, false);

  const malformed = validateFiles([{ filename: '' }, { filename: 123 }, null]);
  assert.equal(malformed.isValid, false);
  assert.equal(malformed.invalidFiles.length, 3);

  const badPrev = validateFiles([
    { filename: 'docs/meetings/2026/a.md', previous_filename: 42 },
  ]);
  assert.equal(badPrev.isValid, false);
  assert.deepEqual(badPrev.invalidFiles, ['<invalid-previous-filename>']);
});

test('treats null previous_filename as absent, rejects empty, and rejects NUL bytes', () => {
  // Non-rename records project `previous_filename` as null; the record must
  // stay valid or every ordinary auto-merge PR would be blocked.
  const nullPrev = validateFiles([
    { filename: 'docs/meetings/2026/a.md', previous_filename: null },
  ]);
  assert.equal(nullPrev.isValid, true);
  assert.deepEqual(nullPrev.validFiles, ['docs/meetings/2026/a.md']);
  assert.deepEqual(nullPrev.invalidFiles, []);

  const emptyPrev = validateFiles([
    { filename: 'docs/meetings/2026/a.md', previous_filename: '' },
  ]);
  assert.equal(emptyPrev.isValid, false);
  assert.deepEqual(emptyPrev.invalidFiles, ['<invalid-previous-filename>']);

  const nulByte = validateFiles([
    { filename: 'docs/meetings/2026/a\u0000.md' },
  ]);
  assert.equal(nulByte.isValid, false);
  assert.deepEqual(nulByte.invalidFiles, ['docs/meetings/2026/a\u0000.md']);
});

test('rejects rename traversal in previous_filename and accepts plain valid meeting paths', () => {
  const renameTraversal = validateFiles([
    {
      filename: 'docs/meetings/2026/week-1.md',
      previous_filename: 'docs/meetings/../.github/workflows/evil.yml',
      status: 'renamed',
    },
  ]);
  assert.equal(renameTraversal.isValid, false);
  assert.deepEqual(renameTraversal.invalidFiles, [
    'docs/meetings/../.github/workflows/evil.yml',
  ]);

  const valid = validateFiles([{ filename: 'docs/meetings/2026/week-1.md' }]);
  assert.equal(valid.isValid, true);
  assert.deepEqual(valid.validFiles, ['docs/meetings/2026/week-1.md']);
  assert.deepEqual(valid.invalidFiles, []);
});
