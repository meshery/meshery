import { renderHook } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { useGuardedDesignSave } from './useGuardedDesignSave';

const setup = (updatedAt?: string) =>
  renderHook(({ at, dirty }) => useGuardedDesignSave({ id: 'd-1', updatedAt: at }, dirty), {
    initialProps: { at: updatedAt, dirty: false },
  });

describe('useGuardedDesignSave', () => {
  it('sends the time of the copy it was given, then the time of its own last save', async () => {
    const save = vi.fn().mockResolvedValueOnce({ updatedAt: 't2' }).mockResolvedValue(undefined);
    const { result } = setup('t1');

    await result.current.guardedSave(save);
    await result.current.guardedSave(save);

    expect(save.mock.calls).toEqual([['t1'], ['t2']]);
  });

  it('starts a second save only after the first one answered', async () => {
    let answer: (saved: { updatedAt: string }) => void = () => {};
    const save = vi
      .fn()
      .mockReturnValueOnce(new Promise((resolve) => (answer = resolve)))
      .mockResolvedValue(undefined);
    const { result } = setup('t1');

    const first = result.current.guardedSave(save);
    const second = result.current.guardedSave(save);
    expect(save).toHaveBeenCalledTimes(1);

    answer({ updatedAt: 't2' });
    await Promise.all([first, second]);
    expect(save.mock.calls).toEqual([['t1'], ['t2']]);
  });

  it('keeps the old time after a refused save, and saves again after a rejected one', async () => {
    const save = vi.fn().mockRejectedValueOnce(new Error('412')).mockResolvedValue(undefined);
    const { result } = setup('t1');

    await expect(result.current.guardedSave(save)).rejects.toThrow('412');
    await result.current.guardedSave(save);

    expect(save.mock.calls).toEqual([['t1'], ['t1']]);
  });

  it('follows a refreshed design, but not while there is an unsaved edit', async () => {
    const save = vi.fn().mockResolvedValue(undefined);
    const { result, rerender } = setup('t1');

    rerender({ at: 't2', dirty: false });
    await result.current.guardedSave(save);
    rerender({ at: 't2', dirty: true });
    rerender({ at: 't3', dirty: true });
    await result.current.guardedSave(save);
    rerender({ at: 't3', dirty: false });
    await result.current.guardedSave(save);

    expect(save.mock.calls).toEqual([['t2'], ['t2'], ['t3']]);
  });

  it('does not take the time of a save made before another design was loaded', async () => {
    let answer: (saved: { updatedAt: string }) => void = () => {};
    const save = vi
      .fn()
      .mockReturnValueOnce(new Promise((resolve) => (answer = resolve)))
      .mockResolvedValue(undefined);
    const { result } = setup('t1');

    const first = result.current.guardedSave(save);
    result.current.startFrom({ id: 'd-2', updatedAt: 'other' });
    answer({ updatedAt: 't2' });
    await first;
    await result.current.guardedSave(save);

    expect(save.mock.calls).toEqual([['t1'], ['other']]);
  });

  it.each([
    ['another design with the same time', 'd-2', 't1'],
    ['the same design', 'd-1', 't2'],
  ])('after a save, %s is saved from its own time', async (_, id, expected) => {
    let answer: (saved: { updatedAt: string }) => void = () => {};
    const save = vi
      .fn()
      .mockReturnValueOnce(new Promise((resolve) => (answer = resolve)))
      .mockResolvedValue(undefined);
    const { result } = setup('t1');

    const first = result.current.guardedSave(save);
    result.current.startFrom({ id, updatedAt: 't1' });
    answer({ updatedAt: 't2' });
    await first;
    await result.current.guardedSave(save);

    expect(save.mock.calls).toEqual([['t1'], [expected]]);
  });

  it('follows another design that was given with the same time', async () => {
    let answer: (saved: { updatedAt: string }) => void = () => {};
    const save = vi
      .fn()
      .mockReturnValueOnce(new Promise((resolve) => (answer = resolve)))
      .mockResolvedValue(undefined);
    const { result, rerender } = renderHook(
      ({ id }) => useGuardedDesignSave({ id, updatedAt: 't1' }),
      { initialProps: { id: 'd-1' } },
    );

    const first = result.current.guardedSave(save);
    rerender({ id: 'd-2' });
    answer({ updatedAt: 't2' });
    await first;
    await result.current.guardedSave(save);

    expect(save.mock.calls).toEqual([['t1'], ['t1']]);
  });

  it.each([
    ['deleted', undefined],
    ['loaded again from another tab', 't9'],
  ])('keeps a waiting save on its own copy when the design is %s', async (_, loaded) => {
    let answer: (saved: { updatedAt: string }) => void = () => {};
    const save = vi
      .fn()
      .mockReturnValueOnce(new Promise((resolve) => (answer = resolve)))
      .mockResolvedValue(undefined);
    const { result } = setup('t1');

    const first = result.current.guardedSave(save);
    const second = result.current.guardedSave(save);
    result.current.startFrom({ id: 'd-1', updatedAt: loaded });
    answer({ updatedAt: 't2' });
    await Promise.all([first, second]);

    expect(save.mock.calls).toEqual([['t1'], ['t2']]);
  });
});
