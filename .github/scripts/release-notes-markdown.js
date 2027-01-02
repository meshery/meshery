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
//   - existing bracket escapes and backslash pairs (preserve escape parity).
const KEEP_OR_BRACKET =
  /(`[^`\n]+`|\[(?:[^[\]\n]|\[[^[\]\n]*\])*\]\(https?:\/\/[^\s()]+\)|\\[\\[\]])|[[\]]/g;

function escapeBrackets(body) {
  return body.replace(KEEP_OR_BRACKET, (match, keep) => keep ?? `\\${match}`);
}

function releaseDate(existingNotes, publishedAt) {
  const [prefix, frontMatter] = existingNotes.split(/^---\r?$/m, 2);
  if (prefix === '') {
    const date = frontMatter?.match(/^date: (\d{4}-\d{2}-\d{2})$/m);
    if (date) return date[1];
  }
  return (publishedAt || new Date().toISOString()).slice(0, 10);
}

async function readPendingNotes(github, repo, branch, file) {
  try {
    const { data } = await github.rest.repos.getContent({
      ...repo,
      ref: branch,
      path: file,
    });
    return Buffer.from(data.content, 'base64').toString('utf8');
  } catch (error) {
    if (error.status === 404) return '';
    throw error;
  }
}

module.exports = { escapeBrackets, releaseDate, readPendingNotes };
