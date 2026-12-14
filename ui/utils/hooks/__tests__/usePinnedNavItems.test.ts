import { renderHook, act } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import usePinnedNavItems, {
  loadPinnedNavItems,
  savePinnedNavItems,
  PINNED_NAV_ITEMS_STORAGE_KEY,
} from '../usePinnedNavItems';

describe('pinned nav items storage helpers', () => {
  beforeEach(() => {
    window.localStorage.clear();
  });

  describe('loadPinnedNavItems', () => {
    it('returns empty array when nothing is stored or on read errors', () => {
      expect(loadPinnedNavItems()).toEqual([]);

      const getItemSpy = vi.spyOn(Storage.prototype, 'getItem').mockImplementationOnce(() => {
        throw new Error('Access denied');
      });
      expect(loadPinnedNavItems()).toEqual([]);
      getItemSpy.mockRestore();
    });

    it('loads valid unique IDs and filters non-string or blank entries', () => {
      window.localStorage.setItem(
        PINNED_NAV_ITEMS_STORAGE_KEY,
        JSON.stringify(['dashboard', 'designs', 'dashboard']),
      );
      expect(loadPinnedNavItems()).toEqual(['dashboard', 'designs']);

      window.localStorage.setItem(
        PINNED_NAV_ITEMS_STORAGE_KEY,
        JSON.stringify(['dashboard', 123, null, '', '   ', 'designs', undefined, {}]),
      );
      expect(loadPinnedNavItems()).toEqual(['dashboard', 'designs']);

      window.localStorage.setItem(PINNED_NAV_ITEMS_STORAGE_KEY, JSON.stringify([1, 2, 3]));
      expect(loadPinnedNavItems()).toEqual([]);
    });

    it.each([
      ['corrupt JSON', 'not-valid-json{['],
      ['object JSON', JSON.stringify({ id: 'dashboard' })],
      ['numeric JSON', JSON.stringify(12345)],
    ])('falls back to empty array on %s', (_label, stored) => {
      window.localStorage.setItem(PINNED_NAV_ITEMS_STORAGE_KEY, stored);
      expect(loadPinnedNavItems()).toEqual([]);
    });
  });

  describe('savePinnedNavItems', () => {
    it('persists deduplicated string IDs and filters non-strings', () => {
      savePinnedNavItems(['catalog', 'designs', 'catalog', 123 as any, null as any]);
      expect(JSON.parse(window.localStorage.getItem(PINNED_NAV_ITEMS_STORAGE_KEY)!)).toEqual([
        'catalog',
        'designs',
      ]);
    });

    it('ignores non-array inputs and degrades silently on write errors', () => {
      savePinnedNavItems('not-an-array' as any);
      expect(window.localStorage.getItem(PINNED_NAV_ITEMS_STORAGE_KEY)).toBeNull();

      const setItemSpy = vi.spyOn(Storage.prototype, 'setItem').mockImplementationOnce(() => {
        throw new Error('QuotaExceededError');
      });
      expect(() => savePinnedNavItems(['dashboard'])).not.toThrow();
      setItemSpy.mockRestore();
    });
  });
});

describe('usePinnedNavItems hook', () => {
  beforeEach(() => {
    window.localStorage.clear();
  });

  it('initializes from localStorage and unpins existing items', () => {
    window.localStorage.setItem(
      PINNED_NAV_ITEMS_STORAGE_KEY,
      JSON.stringify(['dashboard', 'environments']),
    );

    const { result } = renderHook(() => usePinnedNavItems());
    expect(result.current.pinnedItemIds).toEqual(['dashboard', 'environments']);
    expect(result.current.isPinned('dashboard')).toBe(true);
    expect(result.current.isPinned('catalog')).toBe(false);

    act(() => {
      result.current.togglePin('dashboard');
    });

    expect(result.current.pinnedItemIds).toEqual(['environments']);
    expect(result.current.isPinned('dashboard')).toBe(false);
    expect(JSON.parse(window.localStorage.getItem(PINNED_NAV_ITEMS_STORAGE_KEY)!)).toEqual([
      'environments',
    ]);
  });

  it('toggles an item on and off with localStorage persistence', () => {
    const { result } = renderHook(() => usePinnedNavItems());
    expect(result.current.pinnedItemIds).toEqual([]);

    act(() => {
      result.current.togglePin('designs');
    });
    expect(result.current.pinnedItemIds).toEqual(['designs']);
    expect(result.current.isPinned('designs')).toBe(true);
    expect(JSON.parse(window.localStorage.getItem(PINNED_NAV_ITEMS_STORAGE_KEY)!)).toEqual([
      'designs',
    ]);

    act(() => {
      result.current.togglePin('designs');
    });
    expect(result.current.pinnedItemIds).toEqual([]);
    expect(result.current.isPinned('designs')).toBe(false);
    expect(JSON.parse(window.localStorage.getItem(PINNED_NAV_ITEMS_STORAGE_KEY)!)).toEqual([]);
  });

  it('handles multiple togglePin calls in one act() cleanly', () => {
    const { result } = renderHook(() => usePinnedNavItems());

    act(() => {
      result.current.togglePin('designs');
      result.current.togglePin('catalog');
    });
    expect(result.current.pinnedItemIds).toEqual(['designs', 'catalog']);

    act(() => {
      result.current.togglePin('environments');
      result.current.togglePin('environments');
    });
    expect(result.current.pinnedItemIds).toEqual(['designs', 'catalog']);
  });

  it('ignores empty or non-string input to togglePin', () => {
    const { result } = renderHook(() => usePinnedNavItems());

    act(() => {
      result.current.togglePin('');
      result.current.togglePin(null as any);
      result.current.togglePin(undefined as any);
    });

    expect(result.current.pinnedItemIds).toEqual([]);
  });
});
