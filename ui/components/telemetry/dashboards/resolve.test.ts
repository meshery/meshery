import { describe, expect, it } from 'vitest';
import { buildVarValues, resolveDatasourceUid, resolveExpr } from './resolve';
import type { Datasource, TemplateVar, TimeWindow } from './types';

const win: TimeWindow = { start: 1000, end: 4600, step: 15 };

const decodePromqlString = (query: string): string => {
  const quoted = query.match(/label=~("(?:\\.|[^"\\])*")/)?.[1];
  if (!quoted) throw new Error('Expected a quoted PromQL label matcher');
  return JSON.parse(quoted) as string;
};

describe('buildVarValues', () => {
  it('resolves single, multi, all/unset, and skips datasource vars', () => {
    const vars: TemplateVar[] = [
      { name: 'job', type: 'query', current: ['api'] },
      { name: 'instance', type: 'query', current: ['a', 'b'], multi: true },
      { name: 'env', type: 'query', current: ['$__all'], includeAll: true },
      { name: 'empty', type: 'query', current: [] },
      { name: 'datasource', type: 'datasource', current: ['uid-1'] },
    ];
    expect(buildVarValues(vars)).toEqual({
      job: 'api',
      instance: '(a|b)',
      env: '.*',
      empty: '.*',
    });
  });

  it('escapes regex metacharacters in multi-value selections', () => {
    const vars: TemplateVar[] = [
      { name: 'cluster', type: 'query', current: ['prod.eu', 'dev'], multi: true },
      {
        name: 'special',
        type: 'query',
        current: ['a+b*c?d(e)[0]{1}^$f|g\\h', 'a"b', 'plain'],
        multi: true,
      },
    ];
    expect(buildVarValues(vars)).toEqual({
      cluster: '(prod[.]eu|dev)',
      special: String.raw`(a[+]b[*]c[?]d[(]e[)][[]0\\][{]1[}]\\^[$]f[|]g\\\\h|a\"b|plain)`,
    });
  });

  it('matches only selected values in positive and negative regex matchers', () => {
    const varValues = buildVarValues([
      { name: 'cluster', type: 'query', current: ['prod.eu', 'dev'], multi: true },
      {
        name: 'special',
        type: 'query',
        current: ['a+b*c?d(e)[0]{1}^$f|g\\h', 'a"b', 'plain'],
        multi: true,
      },
    ]);

    const positive = resolveExpr('sum(up{cluster=~"$cluster"})', varValues, win);
    const negative = resolveExpr('sum(up{cluster!~"$cluster"})', varValues, win);
    const upgradedPositive = resolveExpr('sum(up{cluster="$cluster"})', varValues, win);
    const upgradedNegative = resolveExpr('sum(up{cluster!="$cluster"})', varValues, win);

    expect(positive).toBe('sum(up{cluster=~"(prod[.]eu|dev)"})');
    expect(negative).toBe('sum(up{cluster!~"(prod[.]eu|dev)"})');
    expect(upgradedPositive).toBe('sum(up{cluster=~"(prod[.]eu|dev)"})');
    expect(upgradedNegative).toBe('sum(up{cluster!~"(prod[.]eu|dev)"})');

    const expectedSpecial = String.raw`(a[+]b[*]c[?]d[(]e[)][[]0\\][{]1[}]\\^[$]f[|]g\\\\h|a\"b|plain)`;
    const specialPositive = resolveExpr('sum(up{label=~"$special"})', varValues, win);
    expect(specialPositive).toBe(`sum(up{label=~"${expectedSpecial}"})`);
    expect(resolveExpr('sum(up{label!~"$special"})', varValues, win)).toBe(
      `sum(up{label!~"${expectedSpecial}"})`,
    );
    expect(resolveExpr('sum(up{label="$special"})', varValues, win)).toBe(
      `sum(up{label=~"${expectedSpecial}"})`,
    );
    expect(resolveExpr('sum(up{label!="$special"})', varValues, win)).toBe(
      `sum(up{label!~"${expectedSpecial}"})`,
    );

    const pattern = positive.match(/cluster=~"([^"]+)"/)![1];
    const re = new RegExp(`^(?:${pattern})$`, 'u');
    const available = ['prod.eu', 'dev', 'prod-eu'];
    expect(available.filter((v) => re.test(v))).toEqual(['prod.eu', 'dev']);
    expect(available.filter((v) => !re.test(v))).toEqual(['prod-eu']);

    const specialPattern = decodePromqlString(specialPositive);
    const specialRe = new RegExp(`^(?:${specialPattern})$`, 'u');
    const selected = ['a+b*c?d(e)[0]{1}^$f|g\\h', 'a"b', 'plain'];
    const nearMisses = [
      'a+b*c?d(e)[0]{1}^$f|g/h',
      'a+b*c?d(e)[0]{1}^$f|g\\\\h',
      'a-b',
      'a"c',
      'plane',
    ];
    expect(selected.filter((value) => specialRe.test(value))).toEqual(selected);
    expect(nearMisses.filter((value) => specialRe.test(value))).toEqual([]);
  });

  it('keeps every selected value when a multi-value variable is embedded in a larger pattern', () => {
    const varValues = buildVarValues([
      { name: 'app', type: 'query', current: ['api', 'web'], multi: true },
      { name: 'cluster', type: 'query', current: ['prod.eu', 'dev'], multi: true },
    ]);
    // PromQL anchors the whole matcher regex, as `^(?:...)$`. The quoted
    // matcher value is captured escape-aware, so an escaped quote doesn't end
    // it early, and decoded with JSON.parse, as decodePromqlString does.
    const matcherRegex = (query: string, label: string): RegExp => {
      const quoted = query.match(new RegExp(String.raw`${label}(?:=~|!~)("(?:\\.|[^"\\])*")`))?.[1];
      if (!quoted) throw new Error(`Expected a ${label} regex matcher in ${query}`);
      const pattern = JSON.parse(quoted) as string;
      return new RegExp(`^(?:${pattern})$`, 'u');
    };
    const pods = ['api-7d9f', 'web-5c2a', 'api', 'web', 'other-1', 'xapi-1'];

    // Regex matcher with text after the variable.
    const suffixed = resolveExpr('sum(up{pod=~"$app-.*"})', varValues, win);
    expect(suffixed).toBe('sum(up{pod=~"(api|web)-.*"})');
    const suffixedRe = matcherRegex(suffixed, 'pod');
    expect(pods.filter((p) => suffixedRe.test(p))).toEqual(['api-7d9f', 'web-5c2a']);

    // Negative matcher excludes exactly the same set.
    const negated = resolveExpr('sum(up{pod!~"$app-.*"})', varValues, win);
    expect(negated).toBe('sum(up{pod!~"(api|web)-.*"})');
    const negatedRe = matcherRegex(negated, 'pod');
    expect(pods.filter((p) => !negatedRe.test(p))).toEqual(['api', 'web', 'other-1', 'xapi-1']);

    // Exact matcher upgraded to a regex, with text on both sides of the variable.
    const upgraded = resolveExpr('sum(up{pod="x$app-1"})', varValues, win);
    expect(upgraded).toBe('sum(up{pod=~"x(api|web)-1"})');
    const upgradedRe = matcherRegex(upgraded, 'pod');
    expect(['xapi-1', 'xweb-1', 'api-1', 'xapi'].filter((p) => upgradedRe.test(p))).toEqual([
      'xapi-1',
      'xweb-1',
    ]);

    // Escaped metacharacters stay literal inside the group.
    const escaped = resolveExpr('sum(up{cluster=~"$cluster-.*"})', varValues, win);
    expect(escaped).toBe('sum(up{cluster=~"(prod[.]eu|dev)-.*"})');
    const escapedRe = matcherRegex(escaped, 'cluster');
    expect(['prod.eu-1', 'dev-1', 'prod-eu-1', 'dev'].filter((c) => escapedRe.test(c))).toEqual([
      'prod.eu-1',
      'dev-1',
    ]);
  });
});

describe('resolveDatasourceUid', () => {
  const datasources: Datasource[] = [
    { uid: 'prom-uid', name: 'Prometheus', type: 'prometheus', isDefault: true },
    { uid: 'loki-uid', name: 'Loki', type: 'loki' },
  ];

  it('resolves a $datasource variable to its current value (by name or uid)', () => {
    const vars: TemplateVar[] = [
      { name: 'datasource', type: 'datasource', current: ['Prometheus'] },
    ];
    expect(resolveDatasourceUid('$datasource', vars, datasources)).toBe('prom-uid');
    expect(resolveDatasourceUid('${datasource}', vars, datasources)).toBe('prom-uid');
  });

  it('falls back to the default datasource for unset var, empty, or "default"', () => {
    expect(resolveDatasourceUid('$datasource', [], datasources)).toBe('prom-uid');
    expect(resolveDatasourceUid('', [], datasources)).toBe('prom-uid');
    expect(resolveDatasourceUid('default', [], datasources)).toBe('prom-uid');
  });

  it('passes through a concrete uid', () => {
    expect(resolveDatasourceUid('loki-uid', [], datasources)).toBe('loki-uid');
  });
});
