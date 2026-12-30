#!/usr/bin/env node
// Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//    http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Validates the docURL field of every model definition under
// content/en/extensions/models. Each docURL is published as the documentation
// link of an integration page on meshery.io, so a stale value ships a dead
// link to every visitor of that page.
//
// Usage:
//   node scripts/check-docurls.mjs              check shape and resolve every URL
//   node scripts/check-docurls.mjs --offline    check shape only, no network
//   node scripts/check-docurls.mjs --json       machine readable output
//
// Exit code is 1 when at least one docURL is malformed or does not resolve.

import { readdir, readFile } from 'node:fs/promises';
import { join, relative, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = join(dirname(fileURLToPath(import.meta.url)), '..');
const MODEL_DIR = join(ROOT, 'content', 'en', 'extensions', 'models');
const CONCURRENCY = 12;
const TIMEOUT_MS = 20000;

const args = new Set(process.argv.slice(2));
const offline = args.has('--offline');
const asJson = args.has('--json');

async function findModelFiles(dir) {
  const out = [];
  const entries = await readdir(dir, { withFileTypes: true });
  for (const entry of entries) {
    const path = join(dir, entry.name);
    if (entry.isDirectory()) {
      out.push(...(await findModelFiles(path)));
    } else if (entry.name === 'index.md') {
      out.push(path);
    }
  }
  return out;
}

// Front matter is the block between the first two --- lines of the file.
// Matching there keeps a docURL shown in a body code block from standing in for
// a missing field, so an absent docURL is reported instead of validated.
function frontMatter(body) {
  const lines = body.split(/\r?\n/);
  if (lines[0].trim() !== '---') return null;
  const end = lines.indexOf('---', 1);
  if (end === -1) return null;
  return lines.slice(1, end).join('\n');
}

function readDocURL(body) {
  const block = frontMatter(body);
  if (block === null) return { value: null, missing: 'no front matter block' };
  // A colon without following whitespace is not a valid mapping entry, so the
  // separator is required; a bare `docURL:` is kept and reported as empty.
  const match = block.match(/^docURL:(?:[ \t]+(.*))?$/m);
  if (!match) {
    if (/^docURL:/m.test(block)) {
      return { value: null, missing: 'docURL is not followed by whitespace' };
    }
    return { value: null, missing: 'no docURL field in front matter' };
  }
  if (match[1] === undefined) return { value: '', missing: null };
  // A YAML comment starts at a hash preceded by whitespace, so drop it before
  // validating. A hash inside the URL itself, such as a fragment, is kept.
  const value = match[1]
    .replace(/^#.*$/, '')
    .replace(/[ \t]+#.*$/, '')
    .replace(/[ \t]+$/, '');
  return { value, missing: null };
}

// Values are documented as unquoted scalars, so a quoted value is rejected
// rather than unwrapped. Removing a lone leading or trailing quote would let a
// malformed scalar through, and the quoted form parses differently in yaml.
function shapeErrors(value, missing) {
  if (missing) return [missing];
  const problems = [];
  if (!value) {
    problems.push('empty value');
    return problems;
  }
  if (/^["']/.test(value) || /["']$/.test(value)) {
    problems.push('value is quoted, expected an unquoted scalar');
    return problems;
  }
  if (/\s/.test(value)) problems.push('value contains whitespace');
  // A colon followed by whitespace, or closing the value, is a mapping
  // indicator in YAML, so a plain scalar cannot contain it. URLs never need it.
  if (/:(?:\s|$)/.test(value)) {
    problems.push('value is not a valid YAML scalar (colon followed by whitespace or end of line)');
  }
  if (!/^https:\/\//.test(value)) problems.push('value is not an https URL');
  if (/\/{2,}/.test(value.replace(/^https:\/\//, ''))) problems.push('value contains a duplicated slash');
  try {
    new URL(value);
  } catch {
    problems.push('value is not a valid URL');
  }
  return problems;
}

// A body that is never read keeps its socket busy until the process exits, so
// cancel it before returning the status.
async function attemptOnce(value) {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), TIMEOUT_MS);
  try {
    const res = await fetch(value, {
      redirect: 'follow',
      signal: controller.signal,
      headers: { 'user-agent': 'meshery-docs-docurl-check' },
    });
    await res.body?.cancel();
    return res.status;
  } finally {
    clearTimeout(timer);
  }
}

// Only failures a second attempt can plausibly fix are retried: a thrown
// request (transient network error), 429, and 5xx. Deterministic answers such
// as 404 or 410 are reported once, so dead links do not double traffic. A
// retry that throws reports the first status: the server did answer, and
// reporting no response at all would hide that.
async function resolves(value) {
  let first;
  try {
    first = await attemptOnce(value);
  } catch {
    first = 0;
  }
  if (first === 200) return first;
  if (first !== 0 && first !== 429 && first < 500) return first;
  try {
    return await attemptOnce(value);
  } catch {
    return first;
  }
}

async function pool(items, size, worker) {
  const results = new Array(items.length);
  let index = 0;
  const runners = Array.from({ length: Math.min(size, items.length) }, async () => {
    while (index < items.length) {
      const current = index++;
      results[current] = await worker(items[current], current);
    }
  });
  await Promise.all(runners);
  return results;
}

const files = (await findModelFiles(MODEL_DIR)).sort();
const entries = [];
for (const file of files) {
  const body = await readFile(file, 'utf8');
  const { value, missing } = readDocURL(body);
  entries.push({ file: relative(ROOT, file), value, problems: shapeErrors(value, missing) });
}

const resolvable = entries.filter((entry) => entry.problems.length === 0);

if (!offline) {
  await pool(resolvable, CONCURRENCY, async (entry) => {
    const status = await resolves(entry.value);
    // Only a final 200 is a documentation page. Any other status, 204 and 3xx
    // leftovers included, means the route does not serve what the link claims.
    if (status !== 200) entry.problems.push(`does not resolve (${status || 'no response'})`);
  });
}

const failed = entries.filter((entry) => entry.problems.length > 0);

if (asJson) {
  console.log(JSON.stringify({ checked: entries.length, failed }, null, 2));
} else {
  for (const entry of failed) {
    console.log(`${entry.file}\n  ${entry.value || '(missing docURL)'}\n  - ${entry.problems.join('\n  - ')}`);
  }
  console.log(`\nChecked ${entries.length} model definitions${offline ? ' (offline)' : ''}. ${failed.length} failing.`);
}

// Setting exitCode instead of calling process.exit lets buffered stdout drain,
// so a piped --json report is never truncated.
process.exitCode = failed.length > 0 ? 1 : 0;
