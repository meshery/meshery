import { describe, expect, it } from 'vitest';
import { renderLegend } from './time';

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
});
