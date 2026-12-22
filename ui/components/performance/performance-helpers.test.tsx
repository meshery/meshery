import { describe, expect, it } from 'vitest';
import { clampPageToTotal } from './performance-helpers';

describe('clampPageToTotal', () => {
  it('steps back when the last profile on the last page is deleted', () => {
    // 21 profiles, pageSize 10: pages 0,1,2 (1 item on page 2).
    // After deleting it, total is 20 and page 2 no longer exists.
    expect(clampPageToTotal(2, 20, 10)).toBe(1);
  });
  it('keeps a valid page unchanged', () => {
    expect(clampPageToTotal(1, 20, 10)).toBe(1);
    expect(clampPageToTotal(0, 5, 10)).toBe(0);
  });
  it('returns first page when nothing remains', () => {
    expect(clampPageToTotal(2, 0, 10)).toBe(0);
  });
});
