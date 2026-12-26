import { describe, expect, it } from 'vitest';
import { buildVarValues, resolveExpr } from './resolve';
import type { TimeWindow } from './types';

const win: TimeWindow = { start: 1000, end: 4600, step: 15 };
const matcherBacktickError = 'PromQL raw string matcher cannot contain a backtick';

describe('backtick-quoted matchers', () => {
  it('rejects embedded backticks across exact, upgraded, regex, and label-name positions', () => {
    const vars = buildVarValues([
      { name: 'inner', type: 'query', current: ['a`b'] },
      { name: 'scope', type: 'query', current: ['$__all'], allValue: '$inner' },
      { name: 'pattern', type: 'query', current: ['$__all'], allValue: 'prod-`.*' },
      { name: 'alt', type: 'query', current: ['$__all'], allValue: 'a`b|c' },
      { name: 'jobs', type: 'query', current: ['a`b', 'c'], multi: true },
    ]);

    for (const expr of [
      'up{pod=`$scope`}',
      'up{pod!=`$scope`}',
      'up{pod=`$pattern`}',
      'up{pod!=`$pattern`}',
      'up{pod=`$alt`}',
      'up{pod=`$jobs`}',
      'up{pod=~`$scope`}',
      'up{pod!~`$scope`}',
      'up{pod=~`$pattern`}',
      'up{pod=~`$jobs`}',
      'up{`$scope`="x"}',
      'up{`$scope`=~"x"}',
    ]) {
      expect(() => resolveExpr(expr, vars, win), expr).toThrow(matcherBacktickError);
    }

    for (const expr of [
      'up{pod=`$q`}',
      'up{pod!=`$q`}',
      'up{pod=~`$q`}',
      'up{pod!~`$q`}',
      'up{`$q`="x"}',
      'up{`$q`=~"x"}',
    ]) {
      expect(() => resolveExpr(expr, { q: 'a`b' }, win), expr).toThrow(matcherBacktickError);
    }
  });

  it('preserves valid interpolated backtick matchers and uninterpolated literals', () => {
    const vars = buildVarValues([
      { name: 'scope', type: 'query', current: ['$__all'], allValue: 'prod-.*' },
    ]);

    expect(resolveExpr('up{pod=`$q`}', { q: 'ok' }, win)).toBe('up{pod=`ok`}');
    expect(resolveExpr('up{pod=~`$scope`}', vars, win)).toBe('up{pod=~`prod-.*`}');
    expect(resolveExpr('up{pod!~`$scope`}', vars, win)).toBe('up{pod!~`prod-.*`}');
    expect(resolveExpr('up{`$q`="x"}', { q: 'pod' }, win)).toBe('up{`pod`="x"}');
    expect(resolveExpr('up{pod=`a`b`}', {}, win)).toBe('up{pod=`a`b`}');
    expect(resolveExpr('up{pod=~`plain`}', { q: 'a`b' }, win)).toBe('up{pod=~`plain`}');
  });
});

describe('whole-value backtick interpolation', () => {
  it('rejects embedded backticks in ordinary matcher values and label names', () => {
    const vars = { q: '`a`b`', open: '`', inner: 'a`b', close: '`', a: '`x`', b: 'y`' };

    expect(() => resolveExpr('up{pod=$q}', vars, win)).toThrow(matcherBacktickError);
    expect(() => resolveExpr('up{$q="x"}', vars, win)).toThrow(matcherBacktickError);
    expect(() => resolveExpr('up{pod=$open$inner$close}', vars, win)).toThrow(matcherBacktickError);
    expect(() => resolveExpr('up{pod=~$open$inner$close}', vars, win)).toThrow(
      matcherBacktickError,
    );
    expect(() => resolveExpr('up{pod=$a$b}', vars, win)).toThrow(matcherBacktickError);
    expect(() => resolveExpr('up{$open$inner$close="x"}', vars, win)).toThrow(matcherBacktickError);
    expect(() => resolveExpr('up{pod=prefix_$q}', vars, win)).toThrow(matcherBacktickError);
    expect(() => resolveExpr('up{prefix_$q="x"}', vars, win)).toThrow(matcherBacktickError);
    expect(() => resolveExpr('up{prefix_$q!="x"}', vars, win)).toThrow(matcherBacktickError);
    expect(() => resolveExpr('up{${q}_suffix="x"}', vars, win)).toThrow(matcherBacktickError);
  });

  it('rejects embedded backticks in Custom-All matcher values and label names', () => {
    const vars = buildVarValues([
      { name: 'inner', type: 'query', current: ['a`b'] },
      { name: 'scope', type: 'query', current: ['$__all'], allValue: '`$inner`' },
    ]);

    expect(() => resolveExpr('up{pod=$scope}', vars, win)).toThrow(matcherBacktickError);
    expect(() => resolveExpr('up{$scope="x"}', vars, win)).toThrow(matcherBacktickError);
    expect(() => resolveExpr('up{prefix_$scope="x"}', vars, win)).toThrow(matcherBacktickError);
    expect(() => resolveExpr('up{prefix_$scope!="x"}', vars, win)).toThrow(matcherBacktickError);
    expect(() => resolveExpr('up{${scope}_suffix="x"}', vars, win)).toThrow(matcherBacktickError);
  });

  it('preserves valid whole-value backtick interpolation', () => {
    expect(resolveExpr('up{pod=$q}', { q: '`ok`' }, win)).toBe('up{pod=`ok`}');
    expect(resolveExpr('up{$q="x"}', { q: '`ok`' }, win)).toBe('up{`ok`="x"}');
    expect(resolveExpr('up{prefix_$q="x"}', { q: '`ok`' }, win)).toBe('up{prefix_`ok`="x"}');

    const vars = buildVarValues([
      { name: 'inner', type: 'query', current: ['ok'] },
      { name: 'scope', type: 'query', current: ['$__all'], allValue: '`$inner`' },
    ]);

    expect(resolveExpr('up{pod=$scope}', vars, win)).toBe('up{pod=`ok`}');
    expect(resolveExpr('up{$scope="x"}', vars, win)).toBe('up{`ok`="x"}');
  });
});

it('preserves embedded backticks inside ordinary quoted matcher values and label names', () => {
  expect(resolveExpr('up{pod="$q"}', { q: 'a`b' }, win)).toBe('up{pod="a`b"}');
  expect(resolveExpr("up{pod='$q'}", { q: 'a`b' }, win)).toBe("up{pod='a`b'}");
  expect(resolveExpr('up{"$q"="x"}', { q: '`a`b`' }, win)).toBe('up{"`a`b`"="x"}');
  expect(resolveExpr('up{\'$q\'="x"}', { q: '`a`b`' }, win)).toBe('up{\'`a`b`\'="x"}');
});
