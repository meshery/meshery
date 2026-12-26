import { expect, it } from 'vitest';
import { resolveExpr } from './promql';

const win = { start: 1000, end: 4600, step: 15 };

it('resolves backtick aliases before validating raw replacement data', () => {
  const vars = { 'a`b': 'ok', outer: '[[a`b]]' };
  expect(resolveExpr('label_replace(up, "service", `$outer`, "job", ".*")', vars, win)).toBe(
    'label_replace(up, "service", `ok`, "job", ".*")',
  );
});
