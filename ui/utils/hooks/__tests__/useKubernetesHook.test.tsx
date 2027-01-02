import { renderHook, act } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const notify = vi.fn();
const dispatch = vi.fn();
const operatorStatus = vi.fn();
const meshsyncStatus = vi.fn();

vi.mock('../useNotification', () => ({
  useNotification: () => ({ notify }),
}));

vi.mock('react-redux', () => ({
  useDispatch: () => dispatch,
  useSelector: () => ({}),
}));

vi.mock('@/store/slices/mesheryUi', () => ({
  updateProgressAction: (payload: unknown) => ({ type: 'ui/progress', payload }),
}));

vi.mock('@/rtk-query/connection', () => ({
  useLazyPingKubernetesQuery: () => [vi.fn()],
  useLazyGetOperatorStatusQuery: () => [operatorStatus],
  useLazyGetMeshsyncStatusQuery: () => [meshsyncStatus],
  useLazyGetBrokerStatusQuery: () => [vi.fn()],
}));

import {
  isUnknownControllerStatus,
  useMeshsSyncController,
  useMesheryOperator,
} from '../useKubernetesHook';
import { EVENT_TYPES } from '../../../lib/event-types';

const resolves = (value: unknown) => ({ unwrap: () => Promise.resolve(value) });

describe('isUnknownControllerStatus', () => {
  it('matches the wire spelling and the controller spelling', () => {
    expect(isUnknownControllerStatus('UNKOWN')).toBe(true);
    expect(isUnknownControllerStatus('UNKNOWN')).toBe(true);
    expect(isUnknownControllerStatus('Unknown')).toBe(true);
    expect(isUnknownControllerStatus('Deployed')).toBe(false);
    expect(isUnknownControllerStatus(undefined)).toBe(false);
  });
});

describe('controller pings with an unknown status', () => {
  beforeEach(() => {
    notify.mockReset();
    dispatch.mockReset();
    operatorStatus.mockReset();
    meshsyncStatus.mockReset();
  });

  // The server answers UNKOWN when it has no controllers for the connection.
  it('reports an unknown MeshSync as not reachable', async () => {
    meshsyncStatus.mockReturnValue(resolves({ name: 'MeshSync', status: 'UNKOWN' }));
    const { result } = renderHook(() => useMeshsSyncController());

    await act(async () => {
      await result.current.ping({ connectionID: 'c1' });
    });

    expect(notify).toHaveBeenCalledTimes(1);
    expect(notify).toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'MeshSync could not be reached',
        event_type: EVENT_TYPES.ERROR,
      }),
    );
  });

  it.each([
    ['UNKOWN', 'UNKOWN'],
    ['UNKNOWN', 'UNKNOWN'],
    ['Unknown', 'UNKNOWN'],
  ])('reports a Meshery Operator status of %s as an error', async (wire, shown) => {
    operatorStatus.mockReturnValue(resolves({ status: wire }));
    const { result } = renderHook(() => useMesheryOperator());

    await act(async () => {
      await result.current.ping({ connectionID: 'c1' });
    });

    expect(notify).toHaveBeenCalledWith(
      expect.objectContaining({
        message: `Meshery Operator status: ${shown}`,
        event_type: EVENT_TYPES.ERROR,
      }),
    );
  });
});
