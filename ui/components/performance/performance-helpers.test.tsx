
import { describe, expect, it } from 'vitest';
import { generatePerformanceProfile } from './performance-helpers';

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
});
