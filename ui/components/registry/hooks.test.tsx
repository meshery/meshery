import React from 'react';
import { render, renderHook, act } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const routerState = {
  query: {} as Record<string, any>,
  pathname: '/registry',
  asPath: '/registry',
  route: '/registry',
  push: vi.fn(),
};

vi.mock('next/router', () => ({
  useRouter: () => routerState,
}));

vi.mock('../../constants/navigator', () => ({
  OVERVIEW: 'Overview',
  MODELS: 'Models',
  GRAFANA: 'Grafana',
  PROMETHEUS: 'Prometheus',
  REGISTRY: 'Registry',
}));

import { useMeshModelComponentRouter, useInfiniteScrollRef, useRegistryRouter } from './hooks';

describe('useMeshModelComponentRouter', () => {
  beforeEach(() => {
    routerState.query = {};
    routerState.pathname = '/registry';
    routerState.asPath = '/registry';
    routerState.push = vi.fn();
  });

  it('redirects to tab=Models when settingsCategory is Registry and no tab is set', () => {
    routerState.query = { settingsCategory: 'Registry' };

    renderHook(() => useMeshModelComponentRouter());

    expect(routerState.push).toHaveBeenCalledWith(
      expect.objectContaining({
        query: expect.objectContaining({ tab: 'Models' }),
      }),
    );
  });

  it('does not redirect when a tab is already set', () => {
    routerState.query = { settingsCategory: 'Registry', tab: 'Components' };

    renderHook(() => useMeshModelComponentRouter());

    expect(routerState.push).not.toHaveBeenCalled();
  });

  it('returns OVERVIEW when tab is GRAFANA or PROMETHEUS', () => {
    routerState.query = { tab: 'Grafana' };
    const { result } = renderHook(() => useMeshModelComponentRouter());
    expect(result.current.selectedTab).toBe('Overview');

    routerState.query = { tab: 'Prometheus' };
    const { result: result2 } = renderHook(() => useMeshModelComponentRouter());
    expect(result2.current.selectedTab).toBe('Overview');
  });

  it('returns the tab as-is otherwise', () => {
    routerState.query = { tab: 'Models' };
    const { result } = renderHook(() => useMeshModelComponentRouter());
    expect(result.current.selectedTab).toBe('Models');
  });

  it('defaults page size to 25 when not in query', () => {
    routerState.query = {};
    const { result } = renderHook(() => useMeshModelComponentRouter());
    expect(result.current.selectedPageSize).toBe(25);
  });

  it('uses query.pagesize when set', () => {
    routerState.query = { pagesize: 100 };
    const { result } = renderHook(() => useMeshModelComponentRouter());
    expect(result.current.selectedPageSize).toBe(100);
  });

  it('returns null searchQuery by default', () => {
    routerState.query = {};
    const { result } = renderHook(() => useMeshModelComponentRouter());
    expect(result.current.searchQuery).toBeNull();
  });

  it('uses query.searchText for searchQuery when present', () => {
    routerState.query = { searchText: 'kube' };
    const { result } = renderHook(() => useMeshModelComponentRouter());
    expect(result.current.searchQuery).toBe('kube');
  });

  it('calls router.push only after commit and not during render when tab is omitted', () => {
    routerState.query = { settingsCategory: 'Registry', searchText: 'kube' };
    let isRendering = false;
    const callPhases: string[] = [];
    routerState.push = vi.fn(() => {
      callPhases.push(isRendering ? 'render' : 'post-commit');
    });

    function Probe() {
      isRendering = true;
      try {
        useMeshModelComponentRouter();
      } finally {
        isRendering = false;
      }
      return null;
    }

    render(
      <React.StrictMode>
        <Probe />
      </React.StrictMode>,
    );

    expect(callPhases).toEqual(['post-commit']);
    expect(callPhases.every((phase) => phase === 'post-commit')).toBe(true);
    expect(routerState.push).toHaveBeenCalledWith({
      pathname: '/registry',
      query: { settingsCategory: 'Registry', searchText: 'kube', tab: 'Models' },
    });
  });

  it('does not call router.push when render throws before commit', () => {
    routerState.query = { settingsCategory: 'Registry' };
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => {});

    function ThrowingProbe() {
      useMeshModelComponentRouter();
      throw new Error('render aborted');
    }

    try {
      expect(() => render(<ThrowingProbe />)).toThrow('render aborted');
    } finally {
      consoleError.mockRestore();
    }

    expect(routerState.push).not.toHaveBeenCalled();
  });

  it('does not re-fire router.push across re-renders while tab remains omitted', () => {
    routerState.query = { settingsCategory: 'Registry' };
    const { rerender } = renderHook(() => useMeshModelComponentRouter());

    expect(routerState.push).toHaveBeenCalledTimes(1);

    routerState.query = { settingsCategory: 'Registry', searchText: 'kube' };
    rerender();

    expect(routerState.push).toHaveBeenCalledTimes(1);
  });

  it('redirects once each time a previously present tab is removed', () => {
    routerState.query = { settingsCategory: 'Registry', tab: 'Components' };
    const { rerender } = renderHook(() => useMeshModelComponentRouter());

    expect(routerState.push).not.toHaveBeenCalled();

    routerState.query = { settingsCategory: 'Registry' };
    rerender();

    expect(routerState.push).toHaveBeenCalledTimes(1);
    expect(routerState.push).toHaveBeenCalledWith({
      pathname: '/registry',
      query: { settingsCategory: 'Registry', tab: 'Models' },
    });

    routerState.query = { settingsCategory: 'Registry', tab: 'Components' };
    rerender();
    routerState.query = { settingsCategory: 'Registry' };
    rerender();

    expect(routerState.push).toHaveBeenCalledTimes(2);
  });

  it('retries after router.push resolves false when asPath updates', async () => {
    routerState.query = { settingsCategory: 'Registry' };
    routerState.asPath = '/registry?settingsCategory=Registry';
    routerState.push = vi.fn().mockResolvedValueOnce(false).mockResolvedValueOnce(true);

    const { rerender } = renderHook(() => useMeshModelComponentRouter());
    expect(routerState.push).toHaveBeenCalledTimes(1);

    await act(async () => {
      await Promise.resolve();
    });

    routerState.query = { settingsCategory: 'Registry', searchText: 'kube' };
    routerState.asPath = '/registry?settingsCategory=Registry&searchText=kube';
    rerender();

    expect(routerState.push).toHaveBeenCalledTimes(2);
    expect(routerState.push).toHaveBeenLastCalledWith({
      pathname: '/registry',
      query: { settingsCategory: 'Registry', searchText: 'kube', tab: 'Models' },
    });
  });

  it('resets the guard without unhandled rejection when router.push rejects', async () => {
    routerState.query = { settingsCategory: 'Registry' };
    routerState.asPath = '/registry?settingsCategory=Registry';
    routerState.push = vi
      .fn()
      .mockRejectedValueOnce(new Error('route aborted'))
      .mockResolvedValueOnce(true);

    const { rerender } = renderHook(() => useMeshModelComponentRouter());
    expect(routerState.push).toHaveBeenCalledTimes(1);

    await act(async () => {
      await Promise.resolve();
    });

    routerState.query = { settingsCategory: 'Registry', searchText: 'mesh' };
    routerState.asPath = '/registry?settingsCategory=Registry&searchText=mesh';
    rerender();

    expect(routerState.push).toHaveBeenCalledTimes(2);
    expect(routerState.push).toHaveBeenLastCalledWith({
      pathname: '/registry',
      query: { settingsCategory: 'Registry', searchText: 'mesh', tab: 'Models' },
    });
  });

  it('does not reset the guard when router.push resolves undefined', async () => {
    routerState.query = { settingsCategory: 'Registry' };
    routerState.asPath = '/registry?settingsCategory=Registry';
    routerState.push = vi.fn();

    const { rerender } = renderHook(() => useMeshModelComponentRouter());
    expect(routerState.push).toHaveBeenCalledTimes(1);

    await act(async () => {
      await Promise.resolve();
    });

    routerState.query = { settingsCategory: 'Registry', searchText: 'kube' };
    routerState.asPath = '/registry?settingsCategory=Registry&searchText=kube';
    rerender();

    expect(routerState.push).toHaveBeenCalledTimes(1);
  });

  it('does not let a stale false push clear a newer pending redirect guard on the same pathname', async () => {
    let resolveFirst!: (navigated: boolean) => void;
    let resolveSecond!: (navigated: boolean) => void;
    const firstPush = new Promise<boolean>((resolve) => {
      resolveFirst = resolve;
    });
    const secondPush = new Promise<boolean>((resolve) => {
      resolveSecond = resolve;
    });

    routerState.query = { settingsCategory: 'Registry' };
    routerState.asPath = '/registry?settingsCategory=Registry';
    routerState.push = vi.fn().mockReturnValueOnce(firstPush).mockReturnValueOnce(secondPush);

    const { rerender } = renderHook(() => useMeshModelComponentRouter());
    expect(routerState.push).toHaveBeenCalledTimes(1);

    // Tab appears (resets guard) and is removed again (starts push B while push A is still pending).
    routerState.query = { settingsCategory: 'Registry', tab: 'Components' };
    routerState.asPath = '/registry?settingsCategory=Registry&tab=Components';
    rerender();

    routerState.query = { settingsCategory: 'Registry' };
    routerState.asPath = '/registry?settingsCategory=Registry';
    rerender();
    expect(routerState.push).toHaveBeenCalledTimes(2);

    // Stale push A resolves false while push B is still pending.
    await act(async () => {
      resolveFirst(false);
      await firstPush;
    });

    // Next asPath change on the same pathname must not fire a third push.
    routerState.query = { settingsCategory: 'Registry', searchText: 'kube' };
    routerState.asPath = '/registry?settingsCategory=Registry&searchText=kube';
    rerender();

    expect(routerState.push).toHaveBeenCalledTimes(2);

    await act(async () => {
      resolveSecond(true);
      await secondPush;
    });
  });

  it('does not let a stale rejected push clear a newer pending redirect guard on the same pathname', async () => {
    let rejectFirst!: (reason?: unknown) => void;
    let resolveSecond!: (navigated: boolean) => void;
    const firstPush = new Promise<boolean>((_, reject) => {
      rejectFirst = reject;
    });
    const secondPush = new Promise<boolean>((resolve) => {
      resolveSecond = resolve;
    });

    routerState.query = { settingsCategory: 'Registry' };
    routerState.asPath = '/registry?settingsCategory=Registry';
    routerState.push = vi.fn().mockReturnValueOnce(firstPush).mockReturnValueOnce(secondPush);

    const { rerender } = renderHook(() => useMeshModelComponentRouter());
    expect(routerState.push).toHaveBeenCalledTimes(1);

    routerState.query = { settingsCategory: 'Registry', tab: 'Components' };
    routerState.asPath = '/registry?settingsCategory=Registry&tab=Components';
    rerender();

    routerState.query = { settingsCategory: 'Registry' };
    routerState.asPath = '/registry?settingsCategory=Registry';
    rerender();
    expect(routerState.push).toHaveBeenCalledTimes(2);

    await act(async () => {
      rejectFirst(new Error('route aborted'));
      await firstPush.catch(() => {});
    });

    routerState.query = { settingsCategory: 'Registry', searchText: 'mesh' };
    routerState.asPath = '/registry?settingsCategory=Registry&searchText=mesh';
    rerender();

    expect(routerState.push).toHaveBeenCalledTimes(2);

    await act(async () => {
      resolveSecond(true);
      await secondPush;
    });
  });
});

describe('useRegistryRouter', () => {
  beforeEach(() => {
    routerState.query = {};
    routerState.push = vi.fn();
    routerState.route = '/registry';
  });

  it('exposes query values directly', () => {
    routerState.query = {
      settingsCategory: 'Cat',
      tab: 'TabA',
      selectedItemUUID: 'u-1',
      searchText: 'find me',
    };

    const { result } = renderHook(() => useRegistryRouter());

    expect(result.current.settingsCategory).toBe('Cat');
    expect(result.current.tab).toBe('TabA');
    expect(result.current.selectedItemUUID).toBe('u-1');
    expect(result.current.filters).toEqual({ searchText: 'find me' });
  });

  it('defaults selectedItemUUID and searchText when not set', () => {
    const { result } = renderHook(() => useRegistryRouter());

    expect(result.current.selectedItemUUID).toBe('');
    expect(result.current.filters).toEqual({ searchText: null });
  });

  it('handleUpdateSelectedRoute pushes a constructed query string', () => {
    routerState.query = { settingsCategory: 'Reg', tab: 'Models' };

    const { result } = renderHook(() => useRegistryRouter());

    act(() => {
      result.current.handleUpdateSelectedRoute(['node-1'], { searchText: 'q' });
    });

    expect(routerState.push).toHaveBeenCalledTimes(1);
    const [path, , opts] = routerState.push.mock.calls[0];
    expect(typeof path).toBe('string');
    expect(path).toContain('settingsCategory=Reg');
    expect(path).toContain('tab=Models');
    expect(path).toContain('selectedItemUUID=node-1');
    expect(path).toContain('searchText=q');
    expect(opts).toEqual({ shallow: true });
  });

  it('falls back to Registry/Models when no settingsCategory/tab set', () => {
    routerState.query = {};

    const { result } = renderHook(() => useRegistryRouter());

    act(() => {
      result.current.handleUpdateSelectedRoute(['node-1'], {});
    });

    const [path] = routerState.push.mock.calls[0];
    expect(path).toContain('settingsCategory=Registry');
    expect(path).toContain('tab=Models');
  });
});

describe('useInfiniteScrollRef', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('returns a triggerRef without crashing when no DOM target is attached', () => {
    const cb = vi.fn();
    const { result } = renderHook(() => useInfiniteScrollRef(cb));

    expect(result.current).toEqual({ current: null });
    // Run pending setTimeout
    act(() => {
      vi.advanceTimersByTime(0);
    });
    // callback should not yet be invoked because triggerRef is unattached
    expect(cb).not.toHaveBeenCalled();
    vi.useRealTimers();
  });

  it('observes the trigger element when it is set', () => {
    const observe = vi.fn();
    const disconnect = vi.fn();
    const recorded: Array<(entries: any[]) => void> = [];
    class ObserverMock {
      observe = observe;
      disconnect = disconnect;
      _cb: (entries: any[]) => void;
      constructor(cbFn: (entries: any[]) => void) {
        this._cb = cbFn;
        recorded.push(cbFn);
      }
    }
    // @ts-expect-error – overriding for the test
    globalThis.IntersectionObserver = ObserverMock;

    const cb = vi.fn();
    const { result } = renderHook(() => useInfiniteScrollRef(cb));

    const el = document.createElement('div');
    document.body.appendChild(el);
    (result.current as any).current = el;

    // Effect uses a 0ms setTimeout to ensure the DOM has been attached.
    act(() => {
      vi.advanceTimersByTime(1);
    });

    expect(observe).toHaveBeenCalledWith(el);

    // Simulate intersection -> callback fires.
    recorded[0]([{ isIntersecting: true }]);
    expect(cb).toHaveBeenCalled();

    document.body.removeChild(el);
    vi.useRealTimers();
  });
});
