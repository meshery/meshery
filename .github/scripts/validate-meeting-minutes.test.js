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
const vm = require('node:vm');
const { execFileSync } = require('node:child_process');

const {
  validateFiles,
  listAllChangedFiles,
  MAX_ENUMERABLE_FILES,
  OWNERSHIP_MARKER_PREFIX,
  REJECTION_MARKER,
  buildOwnershipMarker,
  parseOwnershipMarker,
  isTrustedAutomationComment,
  findOwnershipRecord,
  findRejectionComment,
  isAutoMergeEnabledBy,
  isOwnedAutoMergeRequest,
} = require(path.join(__dirname, 'validate-meeting-minutes.js'));

const parseWorkflow = (source) => JSON.parse(execFileSync(
  'ruby',
  [
    '-ryaml',
    '-rjson',
    '-e',
    'puts JSON.generate(YAML.safe_load(STDIN.read))',
  ],
  { input: source, encoding: 'utf8' },
));

const triggerKeys = (source) => {
  const workflow = parseWorkflow(source);
  // Ruby's YAML implementation parses the GitHub Actions `on` key as a
  // boolean under YAML 1.1. Normalize that representation explicitly.
  const normalizedTriggers = workflow.on ?? workflow.true;
  if (Array.isArray(normalizedTriggers)) return normalizedTriggers;
  return normalizedTriggers && typeof normalizedTriggers === 'object'
    ? Object.keys(normalizedTriggers)
    : [];
};

test('auto-merge workflow has no branch-dispatchable token-using trigger', () => {
  const workflowPath = path.join(
    __dirname,
    '..',
    'workflows',
    'auto-merge-meeting-minutes.yml',
  );
  const keys = triggerKeys(fs.readFileSync(workflowPath, 'utf8'));

  assert.ok(!keys.includes('workflow_dispatch'));
  assert.ok(keys.includes('pull_request_target'));
});

test('trigger guard normalizes quoted keys and sequence-form triggers', () => {
  const quoted = triggerKeys([
    'on:',
    '  pull_request_target: {}',
    '  "workflow_dispatch": {}',
  ].join('\n'));
  assert.ok(quoted.includes('pull_request_target'));
  assert.ok(quoted.includes('workflow_dispatch'));

  const sequence = triggerKeys('on: [pull_request_target]');
  assert.deepEqual(sequence, ['pull_request_target']);
});

test('auto-merge workflow skips drafts and serializes runs inside the job', () => {
  const workflowPath = path.join(
    __dirname,
    '..',
    'workflows',
    'auto-merge-meeting-minutes.yml',
  );
  const workflow = parseWorkflow(fs.readFileSync(workflowPath, 'utf8'));
  const normalizedTriggers = workflow.on ?? workflow.true;

  assert.ok(normalizedTriggers.pull_request_target.types.includes('ready_for_review'));
  assert.equal(workflow.concurrency, undefined);

  const job = workflow.jobs['auto-merge-meeting-minutes'];
  assert.deepEqual(job.concurrency, {
    group: 'auto-merge-meeting-minutes-${{ github.event.pull_request.number }}',
    'cancel-in-progress': false,
  });
  const condition = String(job.if).replace(/\s+/g, ' ').trim();
  assert.ok(condition.includes("github.repository == 'meshery/meshery'"));
  assert.ok(condition.includes('!github.event.pull_request.draft'));
  assert.ok(condition.includes("github.event.action != 'edited'"));
  assert.ok(condition.includes('github.event.changes.base != null'));
});

const SHA_A = 'a'.repeat(40);
const SHA_B = 'b'.repeat(40);
const makeComment = (id, login, body) => ({
  id,
  body,
  user: login === null ? null : { login },
});

test('ownership marker round-trips a commit SHA and rejects invalid values', () => {
  assert.equal(OWNERSHIP_MARKER_PREFIX, 'meeting-minutes-auto-merge-owner');
  const marker = buildOwnershipMarker(SHA_A);
  assert.equal(marker, `<!-- meeting-minutes-auto-merge-owner: ${SHA_A} -->`);
  assert.equal(parseOwnershipMarker(`before\n${marker}\nafter`), SHA_A);
  assert.equal(parseOwnershipMarker(buildOwnershipMarker(SHA_A.toUpperCase())), SHA_A);
  assert.equal(parseOwnershipMarker('<!-- meeting-minutes-auto-merge-owner: not-a-sha -->'), null);
  assert.equal(parseOwnershipMarker(null), null);
  assert.throws(() => buildOwnershipMarker('abc'), TypeError);
  assert.throws(() => buildOwnershipMarker('g'.repeat(40)), TypeError);
});

test('ownership records trust only automation-authored comments and use the latest record', () => {
  const comments = [
    makeComment(1, 'meshery-ci', buildOwnershipMarker(SHA_A)),
    makeComment(2, 'someone-else', buildOwnershipMarker(SHA_B)),
    makeComment(3, 'MESHERY-CI', buildOwnershipMarker(SHA_B)),
    makeComment(4, 'meshery-ci', 'no marker'),
  ];

  assert.equal(isTrustedAutomationComment(comments[2], 'meshery-ci'), true);
  assert.equal(isTrustedAutomationComment(comments[1], 'meshery-ci'), false);
  assert.equal(isTrustedAutomationComment(makeComment(5, null, 'x'), 'meshery-ci'), false);
  assert.equal(isTrustedAutomationComment(comments[0], ''), false);

  const record = findOwnershipRecord(comments, 'meshery-ci');
  assert.equal(record.headSha, SHA_B);
  assert.equal(record.comment.id, 3);
  assert.equal(findOwnershipRecord([comments[1]], 'meshery-ci'), null);
  assert.equal(findOwnershipRecord(null, 'meshery-ci'), null);
  assert.equal(findOwnershipRecord(comments, null), null);
});

test('rejection comment lookup ignores untrusted comments and picks the latest marker', () => {
  assert.equal(REJECTION_MARKER, '<!-- meeting-minutes-auto-merge-rejection -->');
  const comments = [
    makeComment(10, 'meshery-ci', `old\n\n${REJECTION_MARKER}`),
    makeComment(11, 'someone-else', `forged\n\n${REJECTION_MARKER}`),
    makeComment(12, 'meshery-ci', `new\n\n${REJECTION_MARKER}`),
  ];

  assert.equal(findRejectionComment(comments, 'meshery-ci').id, 12);
  assert.equal(findRejectionComment([comments[1]], 'meshery-ci'), null);
  assert.equal(findRejectionComment(null, 'meshery-ci'), null);
});

test('auto-merge ownership requires matching account, MERGE method, and validated head', () => {
  const owned = { mergeMethod: 'MERGE', enabledBy: { login: 'meshery-ci' } };

  assert.equal(isAutoMergeEnabledBy(owned, 'MESHERY-CI'), true);
  assert.equal(isAutoMergeEnabledBy({ ...owned, enabledBy: null }, 'meshery-ci'), false);
  assert.equal(isAutoMergeEnabledBy(owned, ''), false);
  assert.equal(isAutoMergeEnabledBy(null, 'meshery-ci'), false);

  assert.equal(isOwnedAutoMergeRequest(owned, 'meshery-ci', SHA_A, SHA_A), true);
  assert.equal(isOwnedAutoMergeRequest(owned, 'meshery-ci', SHA_A.toUpperCase(), SHA_A), true);
  assert.equal(isOwnedAutoMergeRequest({ ...owned, enabledBy: { login: 'other' } }, 'meshery-ci', SHA_A, SHA_A), false);
  assert.equal(isOwnedAutoMergeRequest({ ...owned, mergeMethod: 'SQUASH' }, 'meshery-ci', SHA_A, SHA_A), false);
  assert.equal(isOwnedAutoMergeRequest(owned, 'meshery-ci', SHA_B, SHA_A), false);
  assert.equal(isOwnedAutoMergeRequest(owned, 'meshery-ci', null, SHA_A), false);
  assert.equal(isOwnedAutoMergeRequest(null, 'meshery-ci', SHA_A, SHA_A), false);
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

const workflowPath = path.join(
  __dirname,
  '..',
  'workflows',
  'auto-merge-meeting-minutes.yml',
);

const makeCore = () => {
  const core = {
    outputs: {},
    failed: [],
    infos: [],
    warnings: [],
    info: (message) => core.infos.push(String(message)),
    warning: (message) => core.warnings.push(String(message)),
    setFailed: (message) => core.failed.push(String(message)),
    setOutput: (name, value) => {
      core.outputs[name] = value;
    },
  };
  return core;
};

const runWorkflowScript = async (stepId, { env, github, context, core }) => {
  const workflow = parseWorkflow(fs.readFileSync(workflowPath, 'utf8'));
  const step = workflow.jobs['auto-merge-meeting-minutes'].steps.find(
    (candidate) => candidate.id === stepId,
  );
  assert.ok(step && step.with && step.with.script, `missing script for step ${stepId}`);
  const sandbox = {
    require,
    console,
    github,
    context,
    core,
    process: {
      env: {
        GITHUB_WORKSPACE: path.resolve(__dirname, '..', '..'),
        ...env,
      },
    },
  };
  await vm.runInNewContext(`(async () => {\n${step.with.script}\n})()`, sandbox, {
    filename: `${stepId}.js`,
  });
};

const cleanupContext = {
  repo: { owner: 'meshery', repo: 'meshery' },
  payload: { pull_request: { number: 123, head: { sha: SHA_A } } },
};

const makeCleanupGithub = ({ comments, autoMergeRequest }) => {
  const graphqlCalls = [];
  return {
    graphqlCalls,
    github: {
      rest: {
        users: {
          getAuthenticated: async () => ({ data: { login: 'meshery-ci' } }),
        },
        issues: { listComments: Symbol('listComments') },
      },
      paginate: async () => comments,
      graphql: async (query, variables) => {
        graphqlCalls.push({ query, variables });
        if (query.includes('disablePullRequestAutoMerge')) {
          return {};
        }
        return {
          repository: {
            pullRequest: {
              id: 'PR_kw_test',
              state: 'OPEN',
              baseRefName: 'master',
              headRefOid: SHA_A,
              autoMergeRequest,
            },
          },
        };
      },
    },
  };
};

test('cleanup disables automation-owned request without checkout script', async () => {
  const core = makeCore();
  const { github, graphqlCalls } = makeCleanupGithub({
    comments: [makeComment(99, 'meshery-ci', `Owned\n\n${buildOwnershipMarker(SHA_A)}`)],
    autoMergeRequest: {
      enabledAt: '2027-01-01T00:00:00Z',
      mergeMethod: 'MERGE',
      commitBody: null,
      enabledBy: { login: 'meshery-ci' },
    },
  });

  await runWorkflowScript('disable_auto_merge', {
    env: {
      PR_NUMBER: '123',
      VALIDATED_HEAD_SHA: SHA_A,
      IS_VALID: 'false',
      GITHUB_WORKSPACE: path.join(__dirname, 'checkout-did-not-run'),
    },
    github,
    context: cleanupContext,
    core,
  });

  assert.deepEqual(core.failed, []);
  assert.equal(
    graphqlCalls.some(({ query }) => query.includes('disablePullRequestAutoMerge')),
    true,
  );
  assert.equal(core.outputs.disabled, 'true');
  assert.match(core.outputs.disable_reason, /validation did not pass/);
});

test('cleanup falls back to legacy Validated-Head ownership for pre-rollout requests', async () => {
  const core = makeCore();
  const { github, graphqlCalls } = makeCleanupGithub({
    comments: [],
    autoMergeRequest: {
      enabledAt: '2027-01-01T00:00:00Z',
      mergeMethod: 'MERGE',
      commitBody: `Auto-merged meeting minutes update.\n\nValidated-Head: ${SHA_A}\n\nLegacy body`,
      enabledBy: { login: 'meshery-ci' },
    },
  });

  await runWorkflowScript('disable_auto_merge', {
    env: {
      PR_NUMBER: '123',
      VALIDATED_HEAD_SHA: SHA_A,
      IS_VALID: 'false',
    },
    github,
    context: cleanupContext,
    core,
  });

  assert.deepEqual(core.failed, []);
  assert.equal(
    graphqlCalls.some(({ query }) => query.includes('disablePullRequestAutoMerge')),
    true,
  );
  assert.equal(core.outputs.disabled, 'true');
});

test('cleanup leaves requests without trusted ownership comment or legacy marker untouched', async () => {
  const core = makeCore();
  const { github, graphqlCalls } = makeCleanupGithub({
    comments: [makeComment(5, 'someone-else', buildOwnershipMarker(SHA_A))],
    autoMergeRequest: {
      enabledAt: '2027-01-01T00:00:00Z',
      mergeMethod: 'MERGE',
      commitBody: 'Manually configured auto-merge.',
      enabledBy: { login: 'meshery-ci' },
    },
  });

  await runWorkflowScript('disable_auto_merge', {
    env: {
      PR_NUMBER: '123',
      VALIDATED_HEAD_SHA: SHA_A,
      IS_VALID: 'false',
    },
    github,
    context: cleanupContext,
    core,
  });

  assert.deepEqual(core.failed, []);
  assert.equal(
    graphqlCalls.some(({ query }) => query.includes('disablePullRequestAutoMerge')),
    false,
  );
  assert.equal(core.outputs.disabled, undefined);
});

test('cleanup skips stale non-master base-change run when PR now targets master', async () => {
  const core = makeCore();
  const { github, graphqlCalls } = makeCleanupGithub({
    comments: [makeComment(99, 'meshery-ci', `Owned\n\n${buildOwnershipMarker(SHA_A)}`)],
    autoMergeRequest: {
      enabledAt: '2027-01-01T00:00:00Z',
      mergeMethod: 'MERGE',
      commitBody: null,
      enabledBy: { login: 'meshery-ci' },
    },
  });

  await runWorkflowScript('disable_auto_merge', {
    env: {
      PR_NUMBER: '123',
      VALIDATED_HEAD_SHA: SHA_A,
      IS_VALID: 'false',
    },
    github,
    context: {
      repo: { owner: 'meshery', repo: 'meshery' },
      payload: {
        pull_request: {
          number: 123,
          base: { ref: 'feature-branch' },
          head: { sha: SHA_A },
        },
      },
    },
    core,
  });

  assert.deepEqual(core.failed, []);
  assert.equal(
    graphqlCalls.some(({ query }) => query.includes('disablePullRequestAutoMerge')),
    false,
  );
  assert.equal(core.outputs.disabled, undefined);
});

const enableContext = {
  repo: { owner: 'meshery', repo: 'meshery' },
  payload: { pull_request: { number: 123, head: { sha: SHA_A } } },
};

const makeEnableGithub = ({ createCommentError } = {}) => {
  const events = [];
  return {
    events,
    github: {
      rest: {
        pulls: {
          get: async () => ({
            data: {
              merged: false,
              state: 'open',
              base: { ref: 'master' },
              head: { sha: SHA_A },
            },
          }),
        },
        users: {
          getAuthenticated: async () => ({ data: { login: 'meshery-ci' } }),
        },
        issues: {
          listComments: Symbol('listComments'),
          createComment: async ({ body }) => {
            events.push({ type: 'createComment', body });
            if (createCommentError) {
              throw createCommentError;
            }
            return { data: { id: 77 } };
          },
          updateComment: async ({ comment_id, body }) => {
            events.push({ type: 'updateComment', comment_id, body });
            return { data: {} };
          },
        },
      },
      paginate: async () => [],
      graphql: async (query, variables) => {
        if (query.includes('enablePullRequestAutoMerge')) {
          events.push({ type: 'enableAutoMerge', variables });
          return {};
        }
        return { repository: { pullRequest: { id: 'PR_kw_test', autoMergeRequest: null } } };
      },
    },
  };
};

test('enable step records pending ownership before enabling and updates outcome after', async () => {
  const core = makeCore();
  const { github, events } = makeEnableGithub();

  await runWorkflowScript('enable_auto_merge', {
    env: {
      PR_NUMBER: '123',
      VALIDATED_HEAD_SHA: SHA_A,
      FILES_COUNT: '2',
    },
    github,
    context: enableContext,
    core,
  });

  assert.deepEqual(core.failed, []);
  const enableIndex = events.findIndex(({ type }) => type === 'enableAutoMerge');
  assert.ok(enableIndex > 0);
  assert.equal(events[0].type, 'createComment');
  assert.match(events[0].body, /Pending/);
  assert.ok(events[0].body.includes(buildOwnershipMarker(SHA_A)));
  assert.equal(events[enableIndex + 1].type, 'updateComment');
  assert.match(events[enableIndex + 1].body, /Enabled/);
  assert.ok(events[enableIndex + 1].body.includes(buildOwnershipMarker(SHA_A)));
});

test('enable step does not enable auto-merge when the ownership comment cannot be written', async () => {
  const core = makeCore();
  const { github, events } = makeEnableGithub({
    createCommentError: new Error('comment API unavailable'),
  });

  await runWorkflowScript('enable_auto_merge', {
    env: {
      PR_NUMBER: '123',
      VALIDATED_HEAD_SHA: SHA_A,
      FILES_COUNT: '2',
    },
    github,
    context: enableContext,
    core,
  });

  assert.equal(events.some(({ type }) => type === 'enableAutoMerge'), false);
  assert.equal(core.failed.length, 1);
  assert.match(core.failed[0], /Failed to record auto-merge ownership/);
});

test('rejection comment posts without checkout script when cleanup disabled auto-merge', async () => {
  const core = makeCore();
  const createdComments = [];
  const github = {
    rest: {
      users: {
        getAuthenticated: async () => ({ data: { login: 'meshery-ci' } }),
      },
      issues: {
        listComments: Symbol('listComments'),
        createComment: async ({ body }) => {
          createdComments.push(body);
          return { data: { id: 88 } };
        },
        updateComment: async () => ({ data: {} }),
      },
    },
    paginate: async () => [],
  };

  await runWorkflowScript('post_rejection_comment', {
    env: {
      DISABLE_REASON: 'validated head SHA is missing',
      GITHUB_WORKSPACE: path.join(__dirname, 'checkout-did-not-run'),
    },
    github,
    context: cleanupContext,
    core,
  });

  assert.deepEqual(core.failed, []);
  assert.deepEqual(core.warnings, []);
  assert.equal(createdComments.length, 1);
  assert.match(createdComments[0], /Auto-merge was disabled for this pull request \(validated head SHA is missing\)/);
  assert.ok(createdComments[0].includes(REJECTION_MARKER));
});
