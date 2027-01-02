import { act, renderHook } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const updatePatternFile = vi.fn();
const deletePatternFile = vi.fn();
const fetchDesign = vi.fn();
const notify = vi.fn();

vi.mock('@/rtk-query/design', () => ({
  useUpdatePatternFileMutation: () => [updatePatternFile],
  useDeletePatternFileMutation: () => [deletePatternFile],
  useLazyGetDesignQuery: () => [fetchDesign],
}));
vi.mock('../../../../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify }),
}));

import { EVENT_TYPES } from '../../../../../lib/event-types';
import useDesignLifecycle from './useDesignLifecycle';

describe('useDesignLifecycle error notifications', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('surfaces the API error reason on designSave failure', async () => {
    updatePatternFile.mockReturnValue({
      unwrap: () => Promise.reject({ status: 500, data: { message: 'database unavailable' } }),
    });
    const { result } = renderHook(() => useDesignLifecycle());

    await act(async () => {
      result.current.designSave();
      await Promise.resolve();
    });

    expect(notify).toHaveBeenCalledTimes(1);
    expect(notify).toHaveBeenCalledWith({
      message: 'failed to save design file: database unavailable',
      event_type: EVENT_TYPES.ERROR,
    });
  });

  it('surfaces the API error reason on designDelete failure', async () => {
    deletePatternFile.mockReturnValue({
      unwrap: () => Promise.reject({ status: 403, data: { message: 'permission denied' } }),
    });
    const { result } = renderHook(() => useDesignLifecycle());

    await act(async () => {
      await result.current.designDelete();
    });

    expect(notify).toHaveBeenCalledTimes(1);
    expect(notify).toHaveBeenCalledWith({
      message: 'failed to delete design file: permission denied',
      event_type: EVENT_TYPES.ERROR,
    });
  });

  it('surfaces the API error reason on loadDesign failure', async () => {
    fetchDesign.mockReturnValue({
      unwrap: () => Promise.reject({ status: 404, data: { message: 'design not found' } }),
    });
    const { result } = renderHook(() => useDesignLifecycle());

    await act(async () => {
      await result.current.loadDesign('missing-id');
    });

    expect(notify).toHaveBeenCalledTimes(1);
    expect(notify).toHaveBeenCalledWith({
      message: 'failed to load design file: design not found',
      event_type: EVENT_TYPES.ERROR,
    });
  });

  it('falls back to the operation message without duplicating it when error details are missing', async () => {
    updatePatternFile.mockReturnValue({
      unwrap: () => Promise.reject({ status: 500, data: {} }),
    });
    deletePatternFile.mockReturnValue({
      unwrap: () => Promise.reject({ status: 500 }),
    });
    fetchDesign.mockReturnValue({
      unwrap: () => Promise.reject(null),
    });
    const { result } = renderHook(() => useDesignLifecycle());

    await act(async () => {
      result.current.designSave();
      await Promise.resolve();
    });
    await act(async () => {
      await result.current.designDelete();
    });
    await act(async () => {
      await result.current.loadDesign('missing-id');
    });

    expect(notify).toHaveBeenNthCalledWith(1, {
      message: 'failed to save design file',
      event_type: EVENT_TYPES.ERROR,
    });
    expect(notify).toHaveBeenNthCalledWith(2, {
      message: 'failed to delete design file',
      event_type: EVENT_TYPES.ERROR,
    });
    expect(notify).toHaveBeenNthCalledWith(3, {
      message: 'failed to load design file',
      event_type: EVENT_TYPES.ERROR,
    });
  });

  it('preserves context with MeshKit error markdown', async () => {
    updatePatternFile.mockReturnValue({
      unwrap: () =>
        Promise.reject({
          status: 500,
          meshkit: {
            message: 'Unable to persist design',
            code: 'meshery-server-1001',
            suggestedRemediation: ['Retry the request'],
          },
        }),
    });
    const { result } = renderHook(() => useDesignLifecycle());

    await act(async () => {
      result.current.designSave();
      await Promise.resolve();
    });

    expect(notify).toHaveBeenCalledWith({
      message:
        'failed to save design file: **Unable to persist design**\n\n*Try:*\n- Retry the request\n\n`meshery-server-1001`',
      event_type: EVENT_TYPES.ERROR,
    });
  });
});
