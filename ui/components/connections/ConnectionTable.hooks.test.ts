import { beforeEach, describe, expect, it, vi } from 'vitest';
import { renderHook } from '@testing-library/react';
import { EVENT_TYPES } from '../../lib/event-types';

const notify = vi.fn();
const saveEnvironmentMutator = vi.fn();
const addConnectionToEnvironmentMutator = vi.fn();
const removeConnectionFromEnvironmentMutator = vi.fn();
const updateConnectionByIdMutator = vi.fn();

vi.mock('../../rtk-query/environments', () => ({
  useSaveEnvironmentMutation: () => [saveEnvironmentMutator],
  useAddConnectionToEnvironmentMutation: () => [addConnectionToEnvironmentMutator],
  useRemoveConnectionFromEnvironmentMutation: () => [removeConnectionFromEnvironmentMutator],
}));

vi.mock('@/rtk-query/connection', () => ({
  useUpdateConnectionByIdMutation: () => [updateConnectionByIdMutator],
}));

vi.mock('../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify }),
}));

import { useConnectionActions } from './ConnectionTable.hooks';

describe('useConnectionActions – saveEnvironment', () => {
  beforeEach(() => {
    notify.mockReset();
    saveEnvironmentMutator.mockReset();
    addConnectionToEnvironmentMutator.mockReset();
    removeConnectionFromEnvironmentMutator.mockReset();
    updateConnectionByIdMutator.mockReset();

    saveEnvironmentMutator.mockReturnValue({
      unwrap: () => Promise.resolve({ id: 'env-1', name: 'staging' }),
    });
    addConnectionToEnvironmentMutator.mockReturnValue({
      unwrap: () => Promise.resolve({}),
    });
  });

  it('sends canonical organizationId (not organization_id) when creating an environment', async () => {
    const { result } = renderHook(() => useConnectionActions({ organizationId: 'org-1' }));

    await result.current.saveEnvironment('conn-1', 'cluster-a', 'staging');

    expect(saveEnvironmentMutator).toHaveBeenCalledTimes(1);
    const payload = saveEnvironmentMutator.mock.calls[0][0];
    expect(payload).toEqual({
      body: {
        name: 'staging',
        organizationId: 'org-1',
      },
    });
    expect(payload.body).not.toHaveProperty('organization_id');
    expect(addConnectionToEnvironmentMutator).toHaveBeenCalledWith({
      environmentId: 'env-1',
      connectionId: 'conn-1',
    });
    expect(notify).toHaveBeenCalledWith({
      message: 'Environment "staging" created',
      event_type: EVENT_TYPES.SUCCESS,
    });
  });
});
