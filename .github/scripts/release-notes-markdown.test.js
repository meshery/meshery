'use strict';

// Unit tests for the release notes Markdown preparation.
// Run with:  node --test .github/scripts/release-notes-markdown.test.js

const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');

const { escapeBrackets } = require(path.join(__dirname, 'release-notes-markdown.js'));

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
