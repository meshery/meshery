import { describe, expect, it } from 'vitest';
import { formatReplicaCount, formatWorkloadPods } from './replica-utils';

describe('replica-utils', () => {
  it('returns 0 / 0 and 0 for observed status with omitted zero counters', () => {
    expect(formatWorkloadPods({ observedGeneration: 2 })).toBe('0 / 0');
    expect(formatReplicaCount({ observedGeneration: 2 }, 'replicas')).toBe(0);
  });

  it('returns undefined for missing or empty status', () => {
    expect(formatWorkloadPods({})).toBeUndefined();
    expect(formatWorkloadPods(null)).toBeUndefined();
    expect(formatReplicaCount({}, 'replicas')).toBeUndefined();
    expect(formatReplicaCount(undefined, 'readyReplicas')).toBeUndefined();
  });

  it('returns undefined when replica counters are non-numeric, boolean, or objects', () => {
    expect(formatReplicaCount({ replicas: 'abc' }, 'replicas')).toBeUndefined();
    expect(formatReplicaCount({ replicas: true }, 'replicas')).toBeUndefined();
    expect(formatReplicaCount({ replicas: {} }, 'replicas')).toBeUndefined();
    expect(formatWorkloadPods({ replicas: 'abc', availableReplicas: 1 })).toBeUndefined();
    expect(formatWorkloadPods({ replicas: 2, availableReplicas: {} })).toBeUndefined();
  });
});
