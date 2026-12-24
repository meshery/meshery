import { expect, it } from 'vitest';
import { buildVarValues, resolveExpr } from './resolve';
import type { TimeWindow } from './types';

const win: TimeWindow = { start: 1000, end: 4600, step: 15 };

it('rejects embedded backticks in backtick-quoted matchers', () => {
  const vars = buildVarValues([
    { name: 'inner', type: 'query', current: ['a`b'] },
    { name: 'scope', type: 'query', current: ['$__all'], allValue: '$inner' },
  ]);
  expect(() => resolveExpr('up{pod=`$scope`}', vars, win)).toThrow();
  expect(() => resolveExpr('up{pod=`$q`}', { q: 'a`b' }, win)).toThrow();
});
