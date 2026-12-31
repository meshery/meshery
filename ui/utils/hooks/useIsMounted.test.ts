import { StrictMode, createElement } from 'react';
import { renderHook } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { useIsMounted } from './useIsMounted';

describe('useIsMounted', () => {
  it('reports mounted while rendered and unmounted afterwards', () => {
    const { result, unmount } = renderHook(() => useIsMounted());

    expect(result.current()).toBe(true);
    unmount();
    expect(result.current()).toBe(false);
  });

  it('stays mounted after the StrictMode effect re-run', () => {
    const { result } = renderHook(() => useIsMounted(), {
      wrapper: ({ children }) => createElement(StrictMode, null, children),
    });

    expect(result.current()).toBe(true);
  });

  it('returns a stable function across renders', () => {
    const { result, rerender } = renderHook(() => useIsMounted());
    const first = result.current;

    rerender();
    expect(result.current).toBe(first);
  });
});
