import { act, renderHook } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

let notifyMock = vi.fn();

vi.mock('@/utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: notifyMock }),
}));

vi.mock('lib/event-types', () => ({
  EVENT_TYPES: { ERROR: 'error', SUCCESS: 'success' },
}));

import { useControllersConfigDraft } from './useControllersConfigDraft';

const baseMessages = {
  loadError: 'Failed to load controllers config',
  saveError: 'Failed to save controllers config',
  saveSuccess: 'Saved controllers config',
};

describe('useControllersConfigDraft', () => {
  beforeEach(() => {
    notifyMock = vi.fn();
  });

  it('notifies once per loadError across notify identity changes and resets only after isLoaded', () => {
    const firstError = { status: 500 };
    const secondError = { status: 502 };
    const save = vi.fn().mockResolvedValue(undefined);

    const { rerender } = renderHook(
      ({ isLoaded, loadError }: { isLoaded: boolean; loadError: unknown }) =>
        useControllersConfigDraft({
          isLoaded,
          source: null,
          loadError,
          save,
          messages: baseMessages,
        }),
      { initialProps: { isLoaded: false, loadError: firstError as unknown } },
    );

    expect(notifyMock).toHaveBeenCalledTimes(1);
    expect(notifyMock).toHaveBeenLastCalledWith({
      message: baseMessages.loadError,
      event_type: 'error',
    });

    // Changing notify identity while loadError is unchanged must not re-notify.
    const nextNotify = vi.fn();
    notifyMock = nextNotify;
    rerender({ isLoaded: false, loadError: firstError });
    expect(nextNotify).not.toHaveBeenCalled();

    // A transient loading state (loadError cleared, isLoaded still false) must not reset the ref.
    rerender({ isLoaded: false, loadError: null });
    rerender({ isLoaded: false, loadError: firstError });
    expect(nextNotify).not.toHaveBeenCalled();

    // A distinct error object notifies once.
    rerender({ isLoaded: false, loadError: secondError });
    expect(nextNotify).toHaveBeenCalledTimes(1);

    // Once isLoaded becomes true, replaying secondError notifies again.
    rerender({ isLoaded: true, loadError: null });
    rerender({ isLoaded: false, loadError: secondError });
    expect(nextNotify).toHaveBeenCalledTimes(2);
  });

  it('keeps draft clean until onChange and saves successfully', async () => {
    const save = vi.fn().mockResolvedValue(undefined);
    const source = { schemaVersion: 'v1', meshsync: { default_mode: 'operator' } } as any;
    const { result } = renderHook(() =>
      useControllersConfigDraft({
        isLoaded: true,
        source,
        loadError: null,
        save,
        messages: baseMessages,
      }),
    );

    expect(result.current.dirty).toBe(false);
    expect(result.current.draft).toEqual({ meshsync: { default_mode: 'operator' } });

    act(() => {
      result.current.onChange({ meshsync: { default_mode: 'embedded' } } as any);
    });
    expect(result.current.dirty).toBe(true);

    await act(async () => {
      await result.current.save();
    });
    expect(save).toHaveBeenCalledWith({ meshsync: { default_mode: 'embedded' } });
    expect(result.current.dirty).toBe(false);
    expect(notifyMock).toHaveBeenCalledWith({
      message: baseMessages.saveSuccess,
      event_type: 'success',
    });
  });
});
