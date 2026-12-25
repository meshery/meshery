import { describe, expect, it } from 'vitest';
import { buildVarValues, resolveExpr } from './resolve';
import type { TimeWindow } from './types';

const win: TimeWindow = { start: 1000, end: 4600, step: 15 };

describe('pre-escaped multi-value replacements', () => {
  it('rejects embedded backticks in raw replacements', () => {
    const vars = buildVarValues([{ name: 'jobs', current: ['a`b', 'c'], multi: true }]);
    const query = (arg: string) => `label_replace(up, "service", ${arg}, "job", ".*")`;

    expect(() => resolveExpr(query('`$jobs`'), vars, win)).toThrow(
      'PromQL raw string replacement cannot contain a backtick',
    );
  });
});
