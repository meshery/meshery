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

  describe('after a save, while the refetch of the saved document is in flight', () => {
    const persisted = { schemaVersion: 'v1', meshsync: { version: 'v0.8.6', replicas: 1 } } as any;

    const renderDraft = (save: (body: unknown) => Promise<unknown>) =>
      renderHook(
        ({ source }: { source: any }) =>
          useControllersConfigDraft({
            isLoaded: true,
            source,
            loadError: null,
            save,
            messages: baseMessages,
          }),
        { initialProps: { source: persisted } },
      );

    const saveEditedDraft = async () => {
      const save = vi.fn().mockResolvedValue(undefined);
      const editor = renderDraft(save);
      const edited = { meshsync: { version: 'v0.8.6', replicas: 4 } };
      act(() => {
        editor.result.current.onChange(edited);
      });
      expect(editor.result.current.dirty).toBe(true);

      await act(async () => {
        await editor.result.current.save();
      });
      expect(save).toHaveBeenCalledWith(edited);
      expect(editor.result.current.dirty).toBe(false);
      return editor;
    };

    it('keeps an edit made before the refetched document lands', async () => {
      const { result, rerender } = await saveEditedDraft();

      // Return replicas to Inherit right after the save resolves.
      act(() => {
        result.current.onChange({ meshsync: { version: 'v0.8.6' } } as any);
      });

      // The refetch lands: same content, new object.
      rerender({ source: { schemaVersion: 'v1', meshsync: { version: 'v0.8.6', replicas: 4 } } });

      expect(result.current.dirty).toBe(true);
      expect(result.current.draft).toEqual({ meshsync: { version: 'v0.8.6' } });
    });

    it('still reseeds a clean draft when the refetched document differs', async () => {
      const { result, rerender } = await saveEditedDraft();

      rerender({ source: { schemaVersion: 'v2', meshsync: { version: 'v0.8.7', replicas: 2 } } });

      expect(result.current.dirty).toBe(false);
      expect(result.current.draft).toEqual({ meshsync: { version: 'v0.8.7', replicas: 2 } });
    });

    it('discards a kept edit back to the latest persisted document', async () => {
      const { result, rerender } = await saveEditedDraft();

      act(() => {
        result.current.onChange({ meshsync: { version: 'v0.8.6' } } as any);
      });
      rerender({ source: { schemaVersion: 'v1', meshsync: { version: 'v0.8.6', replicas: 3 } } });
      expect(result.current.dirty).toBe(true);
      expect(result.current.draft).toEqual({ meshsync: { version: 'v0.8.6' } });

      act(() => {
        result.current.discard();
      });

      expect(result.current.dirty).toBe(false);
      expect(result.current.draft).toEqual({ meshsync: { version: 'v0.8.6', replicas: 3 } });
    });

    it('stays dirty when the draft is edited while the save request is pending', async () => {
      let resolveSave: (value?: unknown) => void = () => {};
      const save = vi.fn(
        () =>
          new Promise((resolve) => {
            resolveSave = resolve;
          }),
      );
      const { result } = renderDraft(save);

      act(() => {
        result.current.onChange({ meshsync: { version: 'v0.8.6', replicas: 5 } } as any);
      });
      let pending: Promise<void> = Promise.resolve();
      act(() => {
        pending = result.current.save();
      });
      act(() => {
        result.current.onChange({ meshsync: { version: 'v0.8.6', replicas: 6 } } as any);
      });
      await act(async () => {
        resolveSave();
        await pending;
      });

      expect(save).toHaveBeenCalledWith({ meshsync: { version: 'v0.8.6', replicas: 5 } });
      expect(result.current.dirty).toBe(true);
      expect(result.current.draft).toEqual({ meshsync: { version: 'v0.8.6', replicas: 6 } });
    });
  });

  describe('error notifications', () => {
    const punctuatedMessages = {
      loadError: 'Failed to load controllers configuration defaults.',
      saveError: 'Failed to save controllers configuration defaults.',
      saveSuccess: 'Saved controllers config',
    };
    const stableSource = { meshsync: { version: 'v0.8.6' } } as any;

    it('surfaces the API error reason on save failure without trailing period before colon', async () => {
      const save = vi.fn().mockRejectedValue({
        status: 500,
        data: { message: 'database unavailable' },
      });
      const { result } = renderHook(() =>
        useControllersConfigDraft({
          isLoaded: true,
          source: stableSource,
          loadError: null,
          save,
          messages: punctuatedMessages,
        }),
      );

      await act(async () => {
        await result.current.save();
      });

      expect(notifyMock).toHaveBeenCalledTimes(1);
      expect(notifyMock).toHaveBeenCalledWith({
        message: 'Failed to save controllers configuration defaults: database unavailable',
        event_type: 'error',
      });
    });

    it('surfaces the API error reason on load failure without trailing period before colon', () => {
      const loadError = { status: 403, data: { message: 'permission denied' } };
      renderHook(() =>
        useControllersConfigDraft({
          isLoaded: false,
          source: null,
          loadError,
          save: vi.fn(),
          messages: punctuatedMessages,
        }),
      );

      expect(notifyMock).toHaveBeenCalledTimes(1);
      expect(notifyMock).toHaveBeenCalledWith({
        message: 'Failed to load controllers configuration defaults: permission denied',
        event_type: 'error',
      });
    });

    it('falls back cleanly without duplicate context for missing or malformed errors', async () => {
      const save = vi
        .fn()
        .mockRejectedValueOnce({ status: 500, data: {} })
        .mockRejectedValueOnce(null)
        .mockRejectedValueOnce('timeout')
        .mockRejectedValueOnce({
          data: { message: 'Failed to save controllers configuration defaults' },
        });
      const { result } = renderHook(() =>
        useControllersConfigDraft({
          isLoaded: true,
          source: stableSource,
          loadError: null,
          save,
          messages: punctuatedMessages,
        }),
      );

      await act(async () => {
        await result.current.save();
        await result.current.save();
        await result.current.save();
        await result.current.save();
      });

      expect(notifyMock).toHaveBeenNthCalledWith(1, {
        message: 'Failed to save controllers configuration defaults',
        event_type: 'error',
      });
      expect(notifyMock).toHaveBeenNthCalledWith(2, {
        message: 'Failed to save controllers configuration defaults',
        event_type: 'error',
      });
      expect(notifyMock).toHaveBeenNthCalledWith(3, {
        message: 'Failed to save controllers configuration defaults: timeout',
        event_type: 'error',
      });
      expect(notifyMock).toHaveBeenNthCalledWith(4, {
        message: 'Failed to save controllers configuration defaults',
        event_type: 'error',
      });
    });

    it('preserves context with MeshKit error markdown on save failure', async () => {
      const save = vi.fn().mockRejectedValue({
        status: 500,
        meshkit: {
          message: 'Unable to persist defaults',
          code: 'meshery-server-1001',
          suggestedRemediation: ['Retry the request'],
        },
      });
      const { result } = renderHook(() =>
        useControllersConfigDraft({
          isLoaded: true,
          source: stableSource,
          loadError: null,
          save,
          messages: punctuatedMessages,
        }),
      );

      await act(async () => {
        await result.current.save();
      });

      expect(notifyMock).toHaveBeenCalledWith({
        message:
          'Failed to save controllers configuration defaults: **Unable to persist defaults**\n\n*Try:*\n- Retry the request\n\n`meshery-server-1001`',
        event_type: 'error',
      });
    });
  });
});
