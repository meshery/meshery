'use strict';

// Prepares a GitHub release body for the docs site. Used by the "Release Notes
// Publisher" workflow (.github/workflows/release-notes.yml).
//
// Change titles start with tags such as "[Docs]", whose brackets are escaped so
// that Markdown never reads them as links. Two things must stay as written:
//   - inline links, such as [dependabot[bot]](https://github.com/apps/dependabot),
//     which release-drafter writes for bot contributors. The link text may hold
//     one level of nested brackets.
//   - code spans, where Markdown shows a backslash instead of dropping it.
const KEEP_OR_BRACKET =
  /(`[^`\n]+`|\[(?:[^[\]\n]|\[[^[\]\n]*\])*\]\(https?:\/\/[^\s()]+\))|[[\]]/g;

function escapeBrackets(body) {
  return body.replace(KEEP_OR_BRACKET, (match, keep) => keep ?? `\\${match}`);
}

module.exports = { escapeBrackets };
