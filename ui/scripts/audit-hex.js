#!/usr/bin/env node
/**
 * meshery-ui color-literal audit
 *
 * Counts occurrences of hex colors (#RGB, #RGBA, #RRGGBB, #RRGGBBAA) and
 * rgb()/rgba() function literals in .ts/.tsx/.js/.jsx files. These
 * literals are being eliminated in favor of theme.palette.* (which comes
 * from @sistent/sistent) as part of the UI restructure.
 *
 * This script is broader than the companion ESLint rule
 * (no-restricted-syntax in ui/eslint.config.js), which only catches hex
 * strings that are exact Literal values. This audit also catches hex
 * colors embedded inside longer strings, like:
 *
 *   const x = { border: '1px solid #F91313' };
 *
 * Usage:
 *   node scripts/audit-hex.js           # summary + top 20 offenders
 *   node scripts/audit-hex.js --all     # print every offending file
 *   node scripts/audit-hex.js --json    # structured JSON to stdout
 *
 * Exit code is always 0.
 *
 * Final line of stdout is always:
 *   AUDIT hex files=<N> matches=<M>
 */

'use strict';
const fs = require('fs');
const path = require('path');
const ts = require('typescript');

const UI_ROOT = path.resolve(__dirname, '..');

function toForwardSlashes(value) {
  return value.replace(/\\/g, '/');
}

// Path of a scanned file relative to ui/, always with forward slashes so the
// report is the same on every platform: path.relative() uses backslashes on
// Windows.
function relativeToUi(file) {
  return toForwardSlashes(path.relative(UI_ROOT, file));
}

// UI-root paths excluded by the companion ESLint color-literal rule.
const IGNORED_ROOT_DIRS = new Set(['theme', 'assets', 'lib', 'public', 'tests', 'scripts']);

const IGNORED_ROOT_FILES = new Set(['eslint.config.js']);

// Directories skipped at every depth because they contain generated,
// temporary, or test-only content. UI-root exclusions are handled separately,
// so nested production directories with the same names remain scanned.
const IGNORED_DIRS = new Set([
  'node_modules',
  '__tests__',
  '.next',
  'out',
  'playground',
  'playwright-report',
  'test-results',
  '__generated__',
]);

const EXTENSIONS = new Set(['.ts', '.tsx', '.js', '.jsx']);
const TEST_FILE_PATTERN = /\.test\.(?:ts|tsx|js|jsx)$/;

// Hex colors: #RGB, #RGBA, #RRGGBB, #RRGGBBAA. Valid CSS hex lengths only.
// Uses a word boundary so #abcde (5 chars) does not match as #abc.
const HEX_PATTERN = /#(?:[0-9a-fA-F]{3,4}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})\b/g;

// rgb() / rgba() function calls inside strings.
// Match case-insensitive rgb()/rgba() calls without matching longer identifiers.
const RGB_PATTERN = /(?<![\w$-])rgba?\(/gi;

function walk(dir, out, scanErrors) {
  let entries;

  try {
    entries = fs.readdirSync(dir, {
      withFileTypes: true,
    });
  } catch (error) {
    const message = toForwardSlashes(
      `Unable to read directory ${relativeToUi(dir)}: ${error.message}`,
    );

    scanErrors.push(message);

    return;
  }

  for (const entry of entries) {
    if (
      dir === UI_ROOT &&
      (IGNORED_ROOT_DIRS.has(entry.name) || IGNORED_ROOT_FILES.has(entry.name))
    ) {
      continue;
    }

    if (IGNORED_DIRS.has(entry.name)) {
      continue;
    }

    const full = path.join(dir, entry.name);

    if (entry.isDirectory()) {
      walk(full, out, scanErrors);
    } else if (
      entry.isFile() &&
      EXTENSIONS.has(path.extname(entry.name)) &&
      !TEST_FILE_PATTERN.test(entry.name)
    ) {
      out.push(full);
    }
  }
}

function countMatches(src, pattern) {
  pattern.lastIndex = 0;
  let count = 0;
  while (pattern.exec(src) !== null) count++;
  return count;
}

function maskComments(src) {
  const sourceFile = ts.createSourceFile(
    'audit-source.tsx',
    src,
    ts.ScriptTarget.Latest,
    true,
    ts.ScriptKind.TSX,
  );
  const chars = src.split('');
  const jsxTextRanges = [];
  const commentRanges = new Map();

  function addCommentRanges(ranges) {
    for (const range of ranges || []) {
      commentRanges.set(`${range.pos}:${range.end}`, range);
    }
  }

  function visit(node) {
    if (ts.isJsxText(node)) {
      jsxTextRanges.push({
        start: node.getStart(sourceFile),
        end: node.end,
      });
    }

    addCommentRanges(ts.getLeadingCommentRanges(src, node.pos));
    addCommentRanges(ts.getTrailingCommentRanges(src, node.end));

    if (ts.isJsxExpression(node)) {
      const openBrace = node
        .getChildren(sourceFile)
        .find((child) => child.kind === ts.SyntaxKind.OpenBraceToken);

      if (openBrace) {
        addCommentRanges(ts.getTrailingCommentRanges(src, openBrace.end));
      }
    }

    ts.forEachChild(node, visit);
  }

  visit(sourceFile);

  for (const range of commentRanges.values()) {
    const overlapsJsxText = jsxTextRanges.some(
      ({ start, end }) => range.pos < end && range.end > start,
    );

    if (overlapsJsxText) continue;

    for (let i = range.pos; i < range.end; i++) {
      if (chars[i] !== '\n' && chars[i] !== '\r') {
        chars[i] = ' ';
      }
    }
  }

  return chars.join('');
}
function scanFile(file) {
  const src = fs.readFileSync(file, 'utf8');
  const maskedSrc = maskComments(src);
  const hex = countMatches(maskedSrc, HEX_PATTERN);
  const rgb = countMatches(maskedSrc, RGB_PATTERN);
  return { hex, rgb };
}

function main() {
  const args = process.argv.slice(2);
  const showAll = args.includes('--all');
  const asJson = args.includes('--json');

  const files = [];
  const scanErrors = [];
  walk(UI_ROOT, files, scanErrors);

  const offenders = [];
  let totalHex = 0;
  let totalRgb = 0;
  for (const file of files) {
    let hex;
    let rgb;

    try {
      ({ hex, rgb } = scanFile(file));
    } catch (error) {
      const message = toForwardSlashes(
        `Unable to read file ${relativeToUi(file)}: ${error.code || error.message}`,
      );
      scanErrors.push(message);
      continue;
    }

    if (hex === 0 && rgb === 0) {
      continue;
    }
    const rel = relativeToUi(file);
    offenders.push({ file: rel, hex, rgb, total: hex + rgb });
    totalHex += hex;
    totalRgb += rgb;
  }
  offenders.sort((a, b) => b.total - a.total || a.file.localeCompare(b.file));

  const totalMatches = totalHex + totalRgb;

  if (asJson) {
    process.stdout.write(
      JSON.stringify(
        {
          audit: 'hex',
          files: offenders.length,
          matches: totalMatches,
          hex: totalHex,
          rgb: totalRgb,
          offenders,
          scanErrors,
          scanComplete: scanErrors.length === 0,
        },
        null,
        2,
      ) + '\n',
    );
    return;
  }

  if (scanErrors.length > 0) {
    process.stderr.write(`WARNING: Scan incomplete. ${scanErrors.length} filesystem error(s).\n`);

    for (const error of scanErrors) {
      process.stderr.write(`${error}\n`);
    }
  }
  process.stdout.write('meshery-ui color-literal audit\n');
  process.stdout.write('==============================\n');
  process.stdout.write('Patterns: #RGB/#RGBA/#RRGGBB/#RRGGBBAA, rgb(), rgba()\n');
  process.stdout.write('Scope:    all eligible UI source files\n');
  process.stdout.write(`Ignored at any depth: ${[...IGNORED_DIRS].join(', ')}\n`);
  process.stdout.write(
    `Ignored at UI root: ${[...IGNORED_ROOT_DIRS, ...IGNORED_ROOT_FILES].join(', ')}\n\n`,
  );

  const limit = showAll ? offenders.length : Math.min(20, offenders.length);
  if (offenders.length === 0) {
    process.stdout.write('No color literals found outside the ignored paths. 🎯\n\n');
  } else {
    const header = showAll ? 'Offenders (hex + rgb count)' : `Top ${limit} files (hex + rgb count)`;
    process.stdout.write(`${header}:\n`);
    for (let i = 0; i < limit; i++) {
      const { file, hex, rgb } = offenders[i];
      const tag = `${hex}h+${rgb}r`.padStart(8);
      process.stdout.write(`  ${tag}  ${file}\n`);
    }
    if (!showAll && offenders.length > limit) {
      process.stdout.write(`  ... and ${offenders.length - limit} more (use --all to see them)\n`);
    }
    process.stdout.write('\n');
  }

  process.stdout.write('Summary:\n');
  process.stdout.write(`  Files:   ${offenders.length}\n`);
  process.stdout.write(`  Hex:     ${totalHex}\n`);
  process.stdout.write(`  rgb/a:   ${totalRgb}\n`);
  process.stdout.write(`  Total:   ${totalMatches}\n\n`);
  process.stdout.write(
    `AUDIT hex files=${offenders.length} matches=${totalMatches} hex=${totalHex} rgb=${totalRgb}\n`,
  );
}

main();
