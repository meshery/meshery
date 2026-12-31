import { describe, expect, it } from 'vitest';
import { clampPageToTotal, generatePerformanceProfile } from './performance-helpers';

describe('generatePerformanceProfile', () => {
  it('preserves all endpoints and schedule when renaming a profile', () => {
    const endpoints = [
      'https://endpoint-one.com',
      'https://endpoint-two.com',
      'https://endpoint-three.com',
    ];
    const schedule = 'schedule-uuid-123';

    const profile = generatePerformanceProfile({
      id: 'profile-123',
      name: 'Renamed Profile',
      loadGenerator: 'fortio',
      additional_options: '',
      endpoint: endpoints[0],
      endpoints,
      schedule,
      serviceMesh: 'istio',
      concurrentRequest: 1,
      qps: 10,
      duration: '30s',
    });

    expect(profile.name).toBe('Renamed Profile');
    expect(profile.endpoints).toEqual(endpoints);
    expect(profile.schedule).toBe(schedule);
    expect(profile.id).toBe('profile-123');
  });

  it('falls back to a single endpoint and omits schedule when not provided', () => {
    const profile = generatePerformanceProfile({
      name: 'New Profile',
      loadGenerator: 'fortio',
      additional_options: '',
      endpoint: 'https://single-endpoint.com',
      serviceMesh: 'istio',
      concurrentRequest: 1,
      qps: 10,
      duration: '30s',
    });

    expect(profile.endpoints).toEqual(['https://single-endpoint.com']);
    expect('schedule' in profile).toBe(false);
  });

  it('omits schedule when it is empty or null', () => {
    for (const schedule of ['', null]) {
      const profile = generatePerformanceProfile({
        name: 'Profile without schedule',
        loadGenerator: 'fortio',
        additional_options: '',
        endpoint: 'https://single-endpoint.com',
        schedule,
        serviceMesh: 'istio',
        concurrentRequest: 1,
        qps: 10,
        duration: '30s',
      });

      expect('schedule' in profile).toBe(false);
    }
  });
});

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
