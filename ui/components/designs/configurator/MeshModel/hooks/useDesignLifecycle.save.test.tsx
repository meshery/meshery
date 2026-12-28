import { act, renderHook } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const updatePatternFile = vi.fn();
const fetchDesign = vi.fn();
const notify = vi.fn();

vi.mock('@/rtk-query/design', () => ({
  useUpdatePatternFileMutation: () => [updatePatternFile],
  useDeletePatternFileMutation: () => [vi.fn()],
  useLazyGetDesignQuery: () => [fetchDesign],
}));
vi.mock('../../../../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify }),
}));

import useDesignLifecycle from './useDesignLifecycle';

const answer = (value: unknown) => ({ unwrap: () => Promise.resolve(value) });
const sentTimes = () =>
  updatePatternFile.mock.calls.map(([request]) => request.updateBody.expectedUpdatedAt);

describe('useDesignLifecycle saves', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    fetchDesign.mockReturnValue(answer({ patternFile: 'name: web', updatedAt: 't1' }));
  });

  it('updates a loaded design again and again from the time of its last save', async () => {
    updatePatternFile
      .mockReturnValueOnce(answer([{ id: 'd-1', updatedAt: 't2' }]))
      .mockReturnValueOnce(answer([{ id: 'd-1', updatedAt: 't3' }]));
    const { result } = renderHook(() => useDesignLifecycle());

    await act(() => result.current.loadDesign('d-1'));
    await act(() => result.current.designUpdate());
    await act(() => result.current.designUpdate());

    expect(sentTimes()).toEqual(['t1', 't2']);
  });

  it('updates a design it has just created', async () => {
    updatePatternFile.mockReturnValue(answer([{ id: 'd-1', updatedAt: 't5' }]));
    const { result } = renderHook(() => useDesignLifecycle());

    await act(async () => result.current.designSave());
    await act(() => result.current.designUpdate());

    expect(sentTimes()).toEqual([undefined, 't5']);
  });

  it('keeps the edit and says why when the server refuses the update', async () => {
    updatePatternFile.mockReturnValue({
      unwrap: () => Promise.reject({ status: 412, data: { error: 'The design has changed' } }),
    });
    const { result } = renderHook(() => useDesignLifecycle());

    await act(() => result.current.loadDesign('d-1'));
    act(() => result.current.updateDesignName('edited'));
    await act(() => result.current.designUpdate());

    expect(result.current.designJson.name).toBe('edited');
    expect(notify).toHaveBeenLastCalledWith(
      expect.objectContaining({ message: expect.stringContaining('The design has changed') }),
    );
  });
});
