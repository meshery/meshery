'use strict';

// Validation logic for the "Auto-Merge Meeting Minutes" workflow
// (.github/workflows/auto-merge-meeting-minutes.yml).
//
// That workflow auto-approves and auto-merges a PR to master, using a token
// that bypasses branch protection, if every changed file is under
// docs/meetings/. The check therefore has to be exhaustive: a single file
// outside docs/meetings/ must block the auto-merge.
//
// Extracted here so the enumeration + validation can be unit-tested without
// running the workflow. See issue #22684.

// Only files under this prefix may be auto-merged by this workflow.
const ALLOWED_PATH_PREFIX = 'docs/meetings/';

// GitHub's pulls.listFiles enumerates at most 3000 files (30 pages of 100).
// If a PR reaches that ceiling we cannot prove every file is in scope, so we
// fail closed rather than auto-merging a PR we could not fully inspect.
const MAX_ENUMERABLE_FILES = 3000;

// listAllChangedFiles returns EVERY file changed in the PR by following
// pagination. The previous single-page listFiles({ per_page: 100 }) call
// silently ignored files beyond the first 100, which let a PR with >100 files
// smuggle files outside docs/meetings/ past this gate and get auto-merged to
// master (bypassing branch protection). See issue #22684.
async function listAllChangedFiles(github, owner, repo, pullNumber) {
  return github.paginate(github.rest.pulls.listFiles, {
    owner,
    repo,
    pull_number: pullNumber,
    per_page: 100,
  });
}

function isAllowedMeetingPath(filePath) {
  if (typeof filePath !== 'string' || !filePath.startsWith(ALLOWED_PATH_PREFIX)) {
    return false;
  }
  if (filePath.includes('\\') || filePath.includes('\0')) {
    return false;
  }
  const segments = filePath.split('/');
  return !segments.some((seg) => seg === '' || seg === '.' || seg === '..');
}

// validateFiles decides whether a PR is eligible for auto-merge. It must change
// at least one file, every file must be cleanly inside ALLOWED_PATH_PREFIX
// (no traversal/backslash/malformed entries), and the file list must not have
// hit the enumeration ceiling (fail closed).
function validateFiles(files) {
  if (!Array.isArray(files)) {
    return {
      filesCount: 0,
      validFiles: [],
      invalidFiles: ['<non-array-file-list>'],
      enumerationCapped: false,
      isValid: false,
    };
  }

  const validFiles = [];
  const invalidFiles = [];

  for (const file of files) {
    if (!file || typeof file !== 'object' || typeof file.filename !== 'string' || !file.filename) {
      invalidFiles.push(
        file && typeof file.filename === 'string' && file.filename
          ? file.filename
          : '<invalid-file-entry>'
      );
      continue;
    }

    // A renamed file reports its new path in `filename` and its old path in
    // `previous_filename`. BOTH must be under docs/meetings/: a rename that
    // moves a file out of (or into) docs/meetings/ still changes a file
    // outside the allowed area, so it must block the auto-merge.
    const paths = [file.filename];
    if ('previous_filename' in file && file.previous_filename != null) {
      if (typeof file.previous_filename !== 'string' || !file.previous_filename) {
        invalidFiles.push('<invalid-previous-filename>');
        continue;
      }
      paths.push(file.previous_filename);
    }

    const outside = paths.filter((p) => !isAllowedMeetingPath(p));
    if (outside.length === 0) {
      validFiles.push(file.filename);
    } else {
      for (const p of outside) {
        invalidFiles.push(p);
      }
    }
  }

  // NB: a PR that genuinely changes exactly MAX_ENUMERABLE_FILES is also
  // rejected — the flattened list cannot distinguish "exactly 3000" from
  // "capped at 3000", and failing closed is the safe default for a workflow
  // that bypasses branch protection.
  const enumerationCapped = files.length >= MAX_ENUMERABLE_FILES;
  const isValid =
    files.length > 0 && invalidFiles.length === 0 && !enumerationCapped;

  return {
    filesCount: files.length,
    validFiles,
    invalidFiles,
    enumerationCapped,
    isValid,
  };
}

module.exports = {
  ALLOWED_PATH_PREFIX,
  MAX_ENUMERABLE_FILES,
  listAllChangedFiles,
  validateFiles,
};
