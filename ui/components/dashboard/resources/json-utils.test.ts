import { describe, expect, it } from 'vitest';
import { safeJsonParse } from './json-utils';

describe('safeJsonParse', () => {
  it('parses valid JSON strings', () => {
    expect(safeJsonParse('{"key":"value","count":2}')).toEqual({ key: 'value', count: 2 });
  });

  it('returns null for malformed, empty, or whitespace-only JSON strings', () => {
    expect(safeJsonParse('{invalid')).toBeNull();
    expect(safeJsonParse('')).toBeNull();
    expect(safeJsonParse('   ')).toBeNull();
  });

  it('returns object inputs as-is and null for primitives or nullish values', () => {
    const obj = { nested: true };
    expect(safeJsonParse(obj)).toBe(obj);
    expect(safeJsonParse(null)).toBeNull();
    expect(safeJsonParse(undefined)).toBeNull();
    expect(safeJsonParse(123)).toBeNull();
  });
});
