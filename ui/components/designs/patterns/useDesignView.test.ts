import { act, renderHook } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const router = vi.hoisted(() => ({
  pathname: '/configuration/designs',
  query: {} as Record<string, string>,
  push: vi.fn(),
}));

vi.mock('next/router', () => ({ useRouter: () => router }));

import { useDesignView } from './useDesignView';

describe('useDesignView', () => {
  beforeEach(() => {
    router.query = {};
    router.push.mockReset();
  });

  it('follows Back and Forward navigation without creating new history entries', () => {
    router.query = { view: 'grid', des_q: 'nginx' };
    const { result, rerender } = renderHook(() => useDesignView());
    expect(result.current.viewType).toBe('grid');

    act(() => result.current.setViewType('table'));
    expect(router.push).toHaveBeenCalledWith(
      { pathname: '/configuration/designs', query: { view: 'table', des_q: 'nginx' } },
      undefined,
      { shallow: true, scroll: false },
    );

    router.query = { view: 'table', des_q: 'nginx' };
    rerender();
    expect(result.current.viewType).toBe('table');

    router.query = { view: 'grid', des_q: 'nginx' };
    rerender();
    expect(result.current.viewType).toBe('grid');

    router.query = { view: 'table', des_q: 'nginx' };
    rerender();
    expect(result.current.viewType).toBe('table');
    expect(router.push).toHaveBeenCalledTimes(1);
  });

  it('clears the search and page in the same navigation when switching to grid', () => {
    router.query = { view: 'table', des_q: 'nginx', des_page: '2', des_vis: 'public' };
    const { result } = renderHook(() => useDesignView());
    act(() => result.current.setViewType('grid'));
    expect(router.push).toHaveBeenCalledWith(
      { pathname: '/configuration/designs', query: { view: 'grid', des_vis: 'public' } },
      undefined,
      { shallow: true, scroll: false },
    );
  });

  it('normalizes an invalid view when grid is explicitly requested', () => {
    router.query = { view: 'unknown', des_vis: 'public' };
    const { result } = renderHook(() => useDesignView());
    expect(result.current.viewType).toBe('grid');
    act(() => result.current.setViewType('grid'));
    expect(router.push).toHaveBeenCalledWith(
      { pathname: '/configuration/designs', query: { view: 'grid', des_vis: 'public' } },
      undefined,
      { shallow: true, scroll: false },
    );
  });

  it('defaults to grid for a missing or invalid view', () => {
    const { result, rerender } = renderHook(() => useDesignView());
    expect(result.current.viewType).toBe('grid');
    router.query = { view: 'unknown' };
    rerender();
    expect(result.current.viewType).toBe('grid');
    expect(router.push).not.toHaveBeenCalled();
  });
});
