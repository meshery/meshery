import { describe, expect, it, vi } from 'vitest';

vi.mock('uuid', () => ({
  v4: () => 'mocked-uuid-value',
}));

import {
  buildPerformanceRunUrl,
  generateTestName,
  generateUUID,
  getCalendarRangeBounds,
} from './helper';

describe('generateTestName', () => {
  it('returns the original name when one is supplied', () => {
    expect(generateTestName('my-test', 'istio')).toBe('my-test');
  });

  it('falls back to a "No mesh"-prefixed timestamped name for an empty mesh', () => {
    const name = generateTestName('', '');
    expect(name.startsWith('No mesh_')).toBe(true);
  });

  it('treats "None" the same as an empty mesh', () => {
    const name = generateTestName('', 'None');
    expect(name.startsWith('No mesh_')).toBe(true);
  });

  it('uses the supplied mesh name when generating a fallback', () => {
    const name = generateTestName('', 'linkerd');
    expect(name.startsWith('linkerd_')).toBe(true);
  });

  it('treats whitespace-only names as empty', () => {
    const name = generateTestName('   ', 'consul');
    expect(name.startsWith('consul_')).toBe(true);
  });
});

describe('generateUUID', () => {
  it('proxies to the uuid v4 implementation', () => {
    expect(generateUUID()).toBe('mocked-uuid-value');
  });
});

describe('buildPerformanceRunUrl', () => {
  it('constructs valid URL when no Kubernetes contexts are selected', () => {
    const url = buildPerformanceRunUrl('test-profile-id', [], 'name=load-test&qps=50');
    expect(url).toBe(
      '/api/user/performance/profiles/test-profile-id/run?cert=true&name=load-test&qps=50',
    );
  });

  it('constructs valid URL when Kubernetes contexts are selected', () => {
    const url = buildPerformanceRunUrl(
      'test-profile-id',
      ['ctx-1', 'ctx-2'],
      'name=load-test&qps=50',
    );
    expect(url).toBe(
      '/api/user/performance/profiles/test-profile-id/run?contexts=ctx-1&contexts=ctx-2&cert=true&name=load-test&qps=50',
    );
  });

  it('handles null or undefined selectedK8sContexts', () => {
    const url = buildPerformanceRunUrl('test-profile-id', null, 'name=load-test');
    expect(url).toBe('/api/user/performance/profiles/test-profile-id/run?cert=true&name=load-test');
  });

  it('handles empty params string', () => {
    const url = buildPerformanceRunUrl('test-profile-id', []);
    expect(url).toBe('/api/user/performance/profiles/test-profile-id/run?cert=true');
  });
});

describe('getCalendarRangeBounds', () => {
  it('uses the single date for Day view', () => {
    const day = new Date(2026, 10, 24);
    expect(getCalendarRangeBounds([day])).toEqual({ start: day, end: day });
  });

  it('uses the first and last visible date for Week view', () => {
    // Dec 29 2026 to Jan 4 2027, a week that crosses a month boundary.
    const week = Array.from({ length: 7 }, (_, i) => new Date(2026, 11, 29 + i));
    expect(getCalendarRangeBounds(week)).toEqual({ start: week[0], end: week[6] });
  });

  it('passes start and end through for Month view', () => {
    const start = new Date(2026, 9, 26);
    const end = new Date(2026, 11, 6);
    expect(getCalendarRangeBounds({ start, end })).toEqual({ start, end });
  });

  it('returns null for an empty array', () => {
    expect(getCalendarRangeBounds([])).toBeNull();
  });

  it('returns null for a missing range', () => {
    expect(getCalendarRangeBounds(undefined)).toBeNull();
  });
});
