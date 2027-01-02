import { describe, expect, it, vi } from 'vitest';
import {
  controllerHasLogs,
  controllerTargetCandidates,
  isTargetNotFound,
  resolveControllerTarget,
} from './controllerLogs';

const notFound = { status: 404, meshkit: { message: 'gone', code: 'meshery-server-1509' } };
const forbidden = { status: 403, meshkit: { message: 'no', code: 'meshery-server-1510' } };

describe('controllerTargetCandidates', () => {
  it('addresses each controller workload in the meshery namespace', () => {
    expect(controllerTargetCandidates('operator')).toEqual([
      { resource: 'deployment', namespace: 'meshery', name: 'meshery-operator' },
    ]);
    expect(controllerTargetCandidates('meshsync')).toEqual([
      { resource: 'deployment', namespace: 'meshery', name: 'meshery-meshsync' },
    ]);
  });

  it('tries the current broker StatefulSet name before the legacy one', () => {
    expect(controllerTargetCandidates('broker').map((t) => t.name)).toEqual([
      'meshery-nats',
      'meshery-broker',
    ]);
  });
});

describe('controllerHasLogs', () => {
  it.each(['DEPLOYED', 'RUNNING', 'CONNECTED', 'ENABLED', 'DEPLOYING', 'UNKNOWN', 'Not Active'])(
    'offers logs for %s',
    (state) => expect(controllerHasLogs(state)).toBe(true),
  );

  it.each(['UNDEPLOYED', 'NOTDEPLOYED', 'DISABLED', '', undefined, null])(
    'offers no logs for %s',
    (state) => expect(controllerHasLogs(state)).toBe(false),
  );
});

describe('isTargetNotFound', () => {
  it('recognises the console not-found code and a bare 404', () => {
    expect(isTargetNotFound(notFound)).toBe(true);
    expect(isTargetNotFound({ status: 404 })).toBe(true);
  });

  it('does not treat other failures as not-found', () => {
    expect(isTargetNotFound(undefined)).toBe(false);
    expect(isTargetNotFound(forbidden)).toBe(false);
    expect(isTargetNotFound({ status: 'FETCH_ERROR' })).toBe(false);
  });
});

describe('resolveControllerTarget', () => {
  const broker = controllerTargetCandidates('broker');

  it('does not probe a controller with a single name', async () => {
    const probe = vi.fn();
    const [operator] = controllerTargetCandidates('operator');
    await expect(resolveControllerTarget([operator], probe)).resolves.toBe(operator);
    expect(probe).not.toHaveBeenCalled();
  });

  it('rejects an empty candidate list rather than resolving to nothing', async () => {
    const probe = vi.fn();
    await expect(resolveControllerTarget([], probe)).rejects.toThrow(/at least one candidate/);
    expect(probe).not.toHaveBeenCalled();
  });

  it('takes the first candidate that exists', async () => {
    const probe = vi.fn().mockResolvedValue({});
    await expect(resolveControllerTarget(broker, probe)).resolves.toBe(broker[0]);
    expect(probe).toHaveBeenCalledTimes(1);
  });

  it('falls back to the legacy name when the current one is not found', async () => {
    const probe = vi.fn().mockResolvedValueOnce({ error: notFound }).mockResolvedValueOnce({});
    await expect(resolveControllerTarget(broker, probe)).resolves.toBe(broker[1]);
    expect(probe).toHaveBeenCalledTimes(2);
  });

  it('stops at a failure other than not-found, leaving it for the panel to report', async () => {
    const probe = vi.fn().mockResolvedValue({ error: forbidden });
    await expect(resolveControllerTarget(broker, probe)).resolves.toBe(broker[0]);
    expect(probe).toHaveBeenCalledTimes(1);
  });

  it('returns the newest name when none exists, so the panel reports not-found', async () => {
    const probe = vi.fn().mockResolvedValue({ error: notFound });
    await expect(resolveControllerTarget(broker, probe)).resolves.toBe(broker[0]);
    expect(probe).toHaveBeenCalledTimes(2);
  });
});
