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
      instance: 'a|b',
      env: '.*',
      empty: '.*',
    });
  });

  it('uses custom All only for saved All selections in a workload matcher', () => {
    const workload = { type: 'query', includeAll: true, allValue: '()' };
    const values = buildVarValues([
      { ...workload, name: 'Deployment', current: ['$__all'] },
      { ...workload, name: 'Statefulset', current: ['api'] },
      { ...workload, name: 'Daemonset', current: ['$__all'] },
      { ...workload, name: 'unset', current: [] },
      { ...workload, name: 'blank', current: ['$__all'], allValue: '' },
    ]);
    expect(values.unset).toBe('.*');
    expect(values.blank).toBe('.*');
    expect(resolveExpr('up{pod=~"^$Deployment$Statefulset$Daemonset.*$"}', values, win)).toBe(
      'up{pod=~"^()api().*$"}',
    );
  });

  it('resolves chained custom All references in either declaration order', () => {
    const vars = [
      { name: 'parent', type: 'query', current: ['api'] },
      { name: 'service', type: 'query', current: ['$__all'], allValue: '${parent:regex}' },
      { name: 'workload', type: 'query', current: ['$__all'], allValue: '[[service]]-.*' },
    ];
    for (const ordered of [vars, [...vars].reverse()]) {
      expect(resolveExpr('up{pod=~"$workload"}', buildVarValues(ordered), win)).toBe(
        'up{pod=~"api-.*"}',
      );
    }
  });

  it.each(['$symbol', '${symbol}', '${symbol:regex}', '[[symbol]]', '[[symbol:regex]]'])(
    'inserts the configured regex literally for %s in every matcher',
    (ref) => {
      const values = buildVarValues([
        { name: 'symbol', type: 'query', current: ['$__all'], allValue: '[$&]' },
      ]);
      for (const [op, expected] of [
        ['=', '=~'],
        ['!=', '!~'],
        ['=~', '=~'],
        ['!~', '!~'],
      ]) {
        expect(resolveExpr(`up{symbol${op}"${ref}"}`, values, win)).toBe(
          `up{symbol${expected}"[$&]"}`,
        );
      }
    },
  );

  it('distinguishes custom All from an identical single selection in exact matchers', () => {
    const variable = { type: 'query', allValue: '.+' };
    const values = buildVarValues([
      { ...variable, name: 'all', current: ['$__all'] },
      { ...variable, name: 'single', current: ['.+'] },
    ]);
    expect(resolveExpr('up{a="$all",b!="$all",c="$single",d!="$single"}', values, win)).toBe(
      'up{a=~".+",b!~".+",c=".+",d!=".+"}',
    );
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
      cluster: 'prod[.]eu|dev',
      special: String.raw`a[+]b[*]c[?]d[(]e[)][[]0\\][{]1[}]\\^[$]f[|]g\\\\h|a\"b|plain`,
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

    expect(positive).toBe('sum(up{cluster=~"prod[.]eu|dev"})');
    expect(negative).toBe('sum(up{cluster!~"prod[.]eu|dev"})');
    expect(upgradedPositive).toBe('sum(up{cluster=~"prod[.]eu|dev"})');
    expect(upgradedNegative).toBe('sum(up{cluster!~"prod[.]eu|dev"})');

    const expectedSpecial = String.raw`a[+]b[*]c[?]d[(]e[)][[]0\\][{]1[}]\\^[$]f[|]g\\\\h|a\"b|plain`;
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
