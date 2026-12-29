import { describe, expect, it } from 'vitest';
import { formatValue, parsePromMatrix, renderLegend } from './time';

// Oracle: the Prometheus text exposition / PromQL string-literal escaping rules,
// which escape backslash, double quote and newline inside a quoted label value.
describe('renderLegend label escaping', () => {
  it('leaves ordinary label values unchanged', () => {
    expect(renderLegend(undefined, { __name__: 'up', job: 'api', pod: 'p-1' })).toBe(
      'up{job="api", pod="p-1"}',
    );
  });

  it('escapes a double quote so one label cannot read as two', () => {
    expect(renderLegend(undefined, { k: 'a",b="c' })).toBe('{k="a\\",b=\\"c"}');
  });

  it('escapes backslashes before quotes so the output is unambiguous', () => {
    expect(renderLegend(undefined, { path: 'C:\\tmp\\"x"' })).toBe('{path="C:\\\\tmp\\\\\\"x\\""}');
  });

  it('escapes newlines onto one legend line', () => {
    expect(renderLegend(undefined, { msg: 'line1\nline2' })).toBe('{msg="line1\\nline2"}');
  });

  it('does not alter values substituted through a legendFormat template', () => {
    expect(renderLegend('{{pod}}', { pod: 'a"b' })).toBe('a"b');
  });

  it.each(['service-name', '地域', '地域{区}名', 'service_name', 'service.name'])(
    'resolves %s in a saved legend for each returned series',
    (key) => {
      const result = ['checkout', 'payments'].map((service) => ({
        metric: { [key]: service, job: 'api' },
        values: [[60, '1']],
      }));
      const series = parsePromMatrix(
        { data: { resultType: 'matrix', result } },
        `{{\njob\n}} / {{ ${key} }}`,
      );
      expect(series.map((s) => s.name)).toEqual(['api / checkout', 'api / payments']);
    },
  );

  it.each(['\u3000地域\u3000', '地\r\n域'])(
    'resolves the exact whitespace-bearing key %j',
    (key) => {
      const result = ['checkout', 'payments'].map((value) => ({
        metric: { 地域: 'trimmed', [key]: value },
        values: [[60, '1']],
      }));
      const series = parsePromMatrix({ data: { resultType: 'matrix', result } }, `{{${key}}}`);
      expect(series.map((s) => s.name)).toEqual(['checkout', 'payments']);
    },
  );

  it('preserves literal braces around legacy, extended, and missing tokens', () => {
    expect(
      renderLegend('{{{\njob\n}}} {{{地域{区}名}}} {{{missing}}} {{{missing-key}}}', {
        job: 'api',
        '地域{区}名': 'checkout',
      }),
    ).toBe('{api} {checkout} {} {{{missing-key}}}');
  });

  it.each(['\r', '\n', '\r\n'])('requires an exact token for an internal %j', (lineBreak) => {
    const key = `地${lineBreak}域`;
    expect(renderLegend(`{{${key}}} / {{ ${key} }}`, { [key]: 'checkout' })).toBe(
      `checkout / {{ ${key} }}`,
    );
  });

  it('distinguishes empty and missing labels without reading inherited properties', () => {
    const result = [
      {
        metric: { 'service-name': '', constructor: 'checkout', ['__proto__']: 'primary' },
        values: [[60, '1']],
      },
      { metric: {}, values: [[60, '2']] },
    ];
    const series = parsePromMatrix(
      { data: { resultType: 'matrix', result } },
      '[{{service-name}}] [{{constructor}}] [{{__proto__}}]',
    );
    expect(series.map((s) => s.name)).toEqual([
      '[] [checkout] [primary]',
      '[{{service-name}}] [] []',
    ]);
  });

  it('preserves unmatched extended tokens and clears missing legacy tokens per series', () => {
    const result = [
      { metric: { job: 'api', 'service-name': 'checkout' }, values: [[60, '1']] },
      { metric: { job: 'worker' }, values: [[60, '2']] },
    ];
    const series = parsePromMatrix(
      { data: { resultType: 'matrix', result } },
      '{{job}} [{{missing}}] {{service-name}} {{p95 / p99}}',
    );
    expect(series.map((s) => s.name)).toEqual([
      'api [] checkout {{p95 / p99}}',
      'worker [] {{service-name}} {{p95 / p99}}',
    ]);
  });

  it('keeps legacy identifier keys bare and quotes any other key', () => {
    expect(renderLegend(undefined, { job: 'api', _x1: 'v' })).toBe('{job="api", _x1="v"}');
    expect(renderLegend(undefined, { 'a="x", b': 'v' })).toBe('{"a=\\"x\\", b"="v"}');
    expect(renderLegend(undefined, { 'http.status': '200' })).toBe('{"http.status"="200"}');
  });

  it('keeps two distinct series distinguishable (value and key ambiguity)', () => {
    const resp = {
      data: {
        resultType: 'vector',
        result: [
          { metric: { __name__: 'up', job: 'api", pod="one' }, value: [1, '0'] },
          { metric: { __name__: 'up', job: 'api', pod: 'one' }, value: [1, '1'] },
          { metric: { __name__: 'up', 'job="api", pod': 'one' }, value: [1, '2'] },
        ],
      },
    };
    const names = parsePromMatrix(resp).map((s) => s.name);
    // Independent property: no two different label sets share a legend.
    expect(new Set(names).size).toBe(3);
    expect(names[1]).toBe('up{job="api", pod="one"}');
  });

  it('keeps a non-legacy metric name distinguishable from a name plus labels', () => {
    const collision = renderLegend(undefined, { __name__: 'up{job="api", pod="one"}' });
    const real = renderLegend(undefined, { __name__: 'up', job: 'api', pod: 'one' });
    expect(real).toBe('up{job="api", pod="one"}');
    expect(collision).not.toBe(real);
    expect(collision).toBe('{__name__="up{job=\\"api\\", pod=\\"one\\"}"}');
  });

  it('leaves ordinary and synthetic metric names as a bare prefix', () => {
    expect(renderLegend(undefined, { __name__: 'job:up:rate5m' })).toBe('job:up:rate5m');
    expect(renderLegend(undefined, { __name__: '42:A' })).toBe('42:A');
    expect(renderLegend(undefined, { __name__: 'http.requests', code: '200' })).toBe(
      'http.requests{code="200"}',
    );
  });

  it('quotes a metric name that contains whitespace or label syntax', () => {
    expect(renderLegend(undefined, { __name__: 'a b' })).toBe('{__name__="a b"}');
    expect(renderLegend(undefined, { __name__: 'a,b=c' })).toBe('{__name__="a,b=c"}');
  });

  it('renders an empty label set as {} so it differs from a series named "value"', () => {
    const empty = renderLegend(undefined, {});
    const named = renderLegend(undefined, { __name__: 'value' });
    expect(empty).toBe('{}');
    expect(named).toBe('value');
    expect(empty).not.toBe(named);
  });

  it('keeps an empty metric and a series named "value" distinct through parsePromMatrix', () => {
    const resp = {
      data: {
        resultType: 'vector',
        result: [
          { metric: {}, value: [1, '1'] },
          { metric: { __name__: 'value' }, value: [1, '2'] },
        ],
      },
    };
    const names = parsePromMatrix(resp).map((s) => s.name);
    expect(new Set(names).size).toBe(2);
  });
});

describe('formatValue', () => {
  it('scales unitless values with K/M/B suffixes', () => {
    expect(formatValue(42)).toBe('42.00');
    expect(formatValue(1500)).toBe('1.50K');
    expect(formatValue(2_500_000)).toBe('2.50M');
    expect(formatValue(2_500_000_000, 'short')).toBe('2.50B');
    expect(formatValue(0.1234)).toBe('0.1234');
  });

  it('moves to the next suffix when rounding reaches it', () => {
    expect(formatValue(999_999)).toBe('1.00M');
    expect(formatValue(999.999)).toBe('1.00K');
  });

  it('keeps percent units', () => {
    expect(formatValue(42, 'percent')).toBe('42.00%');
    expect(formatValue(0.42, 'percentunit')).toBe('42.00%');
  });

  it('formats bytes with IEC prefixes', () => {
    expect(formatValue(512, 'bytes')).toBe('512.00 B');
    expect(formatValue(512 * 1024 ** 2, 'bytes')).toBe('512.00 MiB');
    expect(formatValue(1.5 * 1024 ** 3, 'bytes')).toBe('1.50 GiB');
    expect(formatValue(1024 ** 2 - 1, 'bytes')).toBe('1.00 MiB');
  });

  it('formats decbytes with SI prefixes', () => {
    expect(formatValue(2e9, 'decbytes')).toBe('2.00 GB');
    expect(formatValue(1500, 'decbytes')).toBe('1.50 kB');
  });

  it('formats data rates', () => {
    expect(formatValue(2e6, 'Bps')).toBe('2.00 MB/s');
    expect(formatValue(2 * 1024 ** 2, 'binBps')).toBe('2.00 MiB/s');
  });

  it('scales seconds to the largest fitting time unit', () => {
    expect(formatValue(0.25, 's')).toBe('250.00 ms');
    expect(formatValue(42, 's')).toBe('42.00 s');
    expect(formatValue(90, 's')).toBe('1.50 min');
    expect(formatValue(7200, 's')).toBe('2.00 hour');
    expect(formatValue(3 * 86400, 's')).toBe('3.00 day');
    expect(formatValue(59.999, 's')).toBe('1.00 min');
  });

  it('scales milliseconds', () => {
    expect(formatValue(250, 'ms')).toBe('250.00 ms');
    expect(formatValue(1500, 'ms')).toBe('1.50 s');
    expect(formatValue(0, 'ms')).toBe('0.00 ms');
    expect(formatValue(-0, 'ms')).toBe('0.00 ms');
    expect(formatValue(0, 's')).toBe('0.00 s');
  });

  it('moves to a larger time unit only when rounding reaches it', () => {
    expect(formatValue(59.8, 's')).toBe('59.80 s');
    expect(formatValue(-59.8, 's')).toBe('-59.80 s');
    expect(formatValue(59800, 'ms')).toBe('59.80 s');
    expect(formatValue(3585, 's')).toBe('59.75 min');
    expect(formatValue(59.999, 's')).toBe('1.00 min');
    expect(formatValue(3599.9, 's')).toBe('1.00 hour');
  });

  it('moves from milliseconds to seconds when rounding reaches 1000 ms', () => {
    expect(formatValue(0.999999, 's')).toBe('1.00 s');
    expect(formatValue(-0.999999, 's')).toBe('-1.00 s');
    expect(formatValue(999.999, 'ms')).toBe('1.00 s');
    expect(formatValue(-999.999, 'ms')).toBe('-1.00 s');
    expect(formatValue(0.99999, 's')).toBe('999.99 ms');
  });

  it('keeps rate units', () => {
    expect(formatValue(1500, 'reqps')).toBe('1.50K req/s');
    expect(formatValue(12, 'ops')).toBe('12.00 ops/s');
  });

  it('applies custom suffix and prefix units', () => {
    expect(formatValue(3, 'suffix: pods')).toBe('3.00 pods');
    expect(formatValue(3, 'prefix:$')).toBe('$3.00');
  });

  it('keeps an unknown unit instead of dropping it', () => {
    expect(formatValue(3, 'widgets')).toBe('3.00 widgets');
  });

  it('does not print negative zero for tiny negative values', () => {
    expect(formatValue(-0.001, 'bytes')).toBe('0.00 B');
    expect(formatValue(-0.00001)).toBe('0.0000');
    expect(formatValue(-0.000001, 's')).toBe('0.00 ms');
    expect(formatValue(-0.00001, 'percentunit')).toBe('0.00%');
    expect(formatValue(-1.5, 'bytes')).toBe('-1.50 B');
  });

  it('formats non-finite values as a dash', () => {
    expect(formatValue(Number.NaN, 'bytes')).toBe('—');
    expect(formatValue(Number.POSITIVE_INFINITY, 's')).toBe('—');
  });

  it('shows infinity without a unit when asked to', () => {
    expect(formatValue(Number.POSITIVE_INFINITY, 'bytes', true)).toBe('+∞');
    expect(formatValue(Number.NEGATIVE_INFINITY, 's', true)).toBe('−∞');
    expect(formatValue(Number.NaN, 'bytes', true)).toBe('—');
  });
});
