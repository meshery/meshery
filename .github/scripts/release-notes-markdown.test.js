'use strict';

// Unit tests for the release notes Markdown preparation.
// Run with:  node --test .github/scripts/release-notes-markdown.test.js

const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');

const { escapeBrackets, releaseDate, readPendingNotes } = require(path.join(__dirname, 'release-notes-markdown.js'));

test('escapes the tags in change titles', () => {
  assert.equal(
    escapeBrackets('- [Docs] Fix a caption @user (#1)\n- [CI]: add a job @user (#2)'),
    '- \\[Docs\\] Fix a caption @user (#1)\n- \\[CI\\]: add a job @user (#2)',
  );
});

test('keeps links to bot contributors', () => {
  const contributors =
    '@user, [copilot-swe-agent[bot]](https://github.com/apps/copilot-swe-agent) and [dependabot[bot]](https://github.com/apps/dependabot)';
  assert.equal(escapeBrackets(contributors), contributors);
});

test('escapes a tag next to a link and keeps the link', () => {
  assert.equal(
    escapeBrackets('- [Docs] See [the guide](https://docs.meshery.io/guides)'),
    '- \\[Docs\\] See [the guide](https://docs.meshery.io/guides)',
  );
});

test('escapes a tag followed by text in parentheses', () => {
  assert.equal(escapeBrackets('[Docs](#1) [UI] (https://meshery.io)'), '\\[Docs\\](#1) \\[UI\\] (https://meshery.io)');
});

test('escapes unbalanced brackets', () => {
  assert.equal(escapeBrackets('a ] b [ c'), 'a \\] b \\[ c');
});

test('leaves code spans unchanged', () => {
  assert.equal(escapeBrackets('[UI] Guard `items[0]` @user'), '\\[UI\\] Guard `items[0]` @user');
});

test('keeps the original date when rerunning a release', () => {
  const notes = '---\ntitle: "v1.2.3"\ndate: 2026-12-15\n---\nNotes';
  assert.equal(releaseDate(notes), '2026-12-15');
  assert.equal(releaseDate(notes, '2026-12-20T09:00:00Z'), '2026-12-15');
});

test('uses the publication date for new notes and ignores dates in the body', () => {
  const publishedAt = '2026-12-15T23:59:00Z';
  assert.equal(releaseDate('', publishedAt), '2026-12-15');
  assert.equal(releaseDate('---\ntitle: v1\n---\ndate: 2000-01-01', publishedAt), '2026-12-15');
});

test('uses the date on the pending release branch before merge', async () => {
  const repo = { owner: 'meshery', repo: 'meshery' };
  const branch = 'automation/release-v1.2.3-notes';
  const file = 'docs/content/en/project/releases/v1.2.3.md';
  const getContent = async (request) => {
    assert.equal(request.ref, branch);
    assert.equal(request.path, file);
    const content = Buffer.from('---\ndate: 2026-12-20\n---\nNotes').toString('base64');
    return { data: { content } };
  };
  const notes = await readPendingNotes({ rest: { repos: { getContent } } }, repo, branch, file);
  assert.equal(releaseDate(notes), '2026-12-20');
});

test('only treats a missing branch or file as a first run', async () => {
  const read = (status) => {
    const getContent = async () => {
      throw Object.assign(new Error('Request failed'), { status });
    };
    return readPendingNotes({ rest: { repos: { getContent } } }, {}, 'branch', 'notes.md');
  };
  assert.equal(await read(404), '');
  await assert.rejects(read(403), { status: 403 });
});

test('preserves already escaped brackets in release bodies', () => {
  const body = String.raw`- \[Docs\] Fix a caption, then [CI] repair the workflow`;
  assert.equal(escapeBrackets(body), String.raw`- \[Docs\] Fix a caption, then \[CI\] repair the workflow`);
});

test('does not escape release notes a second time', () => {
  const body = '[UI] See [the guide](https://docs.meshery.io/guides) and `items[0]`';
  assert.equal(escapeBrackets(escapeBrackets(body)), escapeBrackets(body));
});

test('preserves backslash parity when escaping brackets', () => {
  assert.equal(escapeBrackets(String.raw`\\[tag\\]`), String.raw`\\\[tag\\\]`);
  assert.equal(escapeBrackets(String.raw`\\\[tag\\\]`), String.raw`\\\[tag\\\]`);
  assert.equal(
    escapeBrackets(String.raw`\\[the guide](https://docs.meshery.io/guides)`),
    String.raw`\\[the guide](https://docs.meshery.io/guides)`,
  );
});
