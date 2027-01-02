// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { isSoftDeleted } from '../isSoftDeleted';

describe('isSoftDeleted', () => {
  it('does not throw and is false for null/undefined deletedAt (#27429)', () => {
    expect(isSoftDeleted(null)).toBe(false);
    expect(isSoftDeleted(undefined)).toBe(false);
  });
  it('handles timestamp strings', () => {
    expect(isSoftDeleted('2026-12-29T00:00:00Z')).toBe(true);
    expect(isSoftDeleted('')).toBe(false);
  });
  it('handles sql.NullTime-like objects', () => {
    expect(isSoftDeleted({ Valid: true, Time: '2026-12-29T00:00:00Z' })).toBe(true);
    expect(isSoftDeleted({ Valid: false, Time: null })).toBe(false);
    expect(isSoftDeleted({ valid: true })).toBe(true);
  });
});
