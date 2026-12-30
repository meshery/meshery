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

  it('saves a loaded design as a new one and leaves the original alone', async () => {
    // Behaves like the server: a save with an ID updates that row, one without
    // creates a row, and the stored file gets the ID of its row.
    const stored: Record<string, { file: any; updatedAt: string }> = {
      'd-1': { file: { id: 'd-1', name: 'web' }, updatedAt: 't1' },
    };
    let saves = 0;
    updatePatternFile.mockImplementation(({ updateBody }) => {
      const id = updateBody.id ?? updateBody.design_file.id ?? 'd-2';
      stored[id] = { file: { ...updateBody.design_file, id }, updatedAt: `s${++saves}` };
      return answer([{ id, updatedAt: stored[id].updatedAt }]);
    });
    fetchDesign.mockReturnValue(answer({ patternFile: 'id: d-1\nname: web', updatedAt: 't1' }));
    const { result } = renderHook(() => useDesignLifecycle());

    await act(() => result.current.loadDesign('d-1'));
    act(() => result.current.updateDesignName('copy'));
    await act(async () => result.current.designSave());

    expect(stored['d-1']).toEqual({ file: { id: 'd-1', name: 'web' }, updatedAt: 't1' });
    expect(stored['d-2'].file).toEqual({ id: 'd-2', name: 'copy' });
    expect(result.current.designId).toBe('d-2');

    // Later saves go to the new design.
    act(() => result.current.updateDesignName('copy edited'));
    await act(() => result.current.designUpdate());

    expect(updatePatternFile.mock.lastCall?.[0].updateBody).toMatchObject({
      id: 'd-2',
      design_file: { id: 'd-2', name: 'copy edited' },
      expectedUpdatedAt: 's1',
    });
    expect(stored['d-1'].file.name).toBe('web');
  });

  it('does not take over the design that was opened while a new one was being saved', async () => {
    let created: (saved: unknown) => void = () => {};
    updatePatternFile
      .mockReturnValueOnce({ unwrap: () => new Promise((resolve) => (created = resolve)) })
      .mockReturnValue(answer([{ id: 'd-1', updatedAt: 't2' }]));
    const { result } = renderHook(() => useDesignLifecycle());

    act(() => result.current.designSave());
    await act(() => result.current.loadDesign('d-1'));
    await act(async () => created([{ id: 'd-9', updatedAt: 't9' }]));
    await act(() => result.current.designUpdate());

    expect(updatePatternFile.mock.lastCall?.[0].updateBody).toMatchObject({
      id: 'd-1',
      expectedUpdatedAt: 't1',
    });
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
