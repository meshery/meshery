import { renderHook, act } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { useConnectionActions } from './ConnectionTable.hooks';

const notify = vi.fn();
const updateConnectionByIdMutator = vi.fn();
const addConnectionToEnvironmentMutator = vi.fn();
const removeConnectionFromEnvMutator = vi.fn();
const saveEnvironmentMutator = vi.fn();

vi.mock('../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify }),
}));

vi.mock('@/rtk-query/connection', () => ({
  useUpdateConnectionByIdMutation: () => [updateConnectionByIdMutator],
}));

vi.mock('../../rtk-query/environments', () => ({
  useAddConnectionToEnvironmentMutation: () => [addConnectionToEnvironmentMutator],
  useRemoveConnectionFromEnvironmentMutation: () => [removeConnectionFromEnvMutator],
  useSaveEnvironmentMutation: () => [saveEnvironmentMutator],
}));

describe('useConnectionActions updateConnectionStatus', () => {
  beforeEach(() => {
    notify.mockReset();
    updateConnectionByIdMutator.mockReset();
  });

  it('displays server-returned connection details when deleting a single connection', async () => {
    updateConnectionByIdMutator.mockImplementation(() => ({
      unwrap: () =>
        Promise.resolve({
          id: 'conn-mesh-1',
          name: 'meshery-local',
          kind: 'meshery',
          status: 'deleted',
        }),
    }));

    const { result } = renderHook(() => useConnectionActions({ organizationId: 'org-1' }));

    await act(async () => {
      await result.current.updateConnectionStatus('conn-mesh-1', 'deleted');
    });

    expect(notify).toHaveBeenCalledWith(
      expect.objectContaining({
        message: '1 Connection deleted: meshery-local (meshery, conn-mesh-1)',
        event_type: expect.objectContaining({ type: 'success' }),
      }),
    );
  });

  it('includes connection details on non-delete status updates', async () => {
    updateConnectionByIdMutator.mockImplementation(() => ({
      unwrap: () =>
        Promise.resolve({
          id: 'conn-k8s-1',
          name: 'kind-cluster',
          kind: 'kubernetes',
          status: 'disconnected',
        }),
    }));

    const { result } = renderHook(() => useConnectionActions({ organizationId: 'org-1' }));

    await act(async () => {
      await result.current.updateConnectionStatus('conn-k8s-1', 'disconnected');
    });

    expect(notify).toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'Connection status updated: kind-cluster (kubernetes, conn-k8s-1) (disconnected)',
        event_type: expect.objectContaining({ type: 'success' }),
      }),
    );
  });

  it('uses delete error message with fallback connection details when delete fails', async () => {
    updateConnectionByIdMutator.mockImplementation(() => ({
      unwrap: () => Promise.reject(new Error('provider unavailable')),
    }));

    const { result } = renderHook(() => useConnectionActions({ organizationId: 'org-1' }));

    await act(async () => {
      await result.current.updateConnectionStatus('conn-mesh-2', 'deleted', {
        id: 'conn-mesh-2',
        name: 'meshery-remote',
        kind: 'meshery',
      });
    });

    expect(notify).toHaveBeenCalledWith(
      expect.objectContaining({
        message:
          'Failed to delete connection (meshery-remote (meshery, conn-mesh-2)): provider unavailable',
        event_type: expect.objectContaining({ type: 'error' }),
      }),
    );
  });
});
