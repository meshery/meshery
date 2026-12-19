import { act, renderHook } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

const { fetchDesign } = vi.hoisted(() => ({ fetchDesign: vi.fn() }));

vi.mock('@/rtk-query/design', () => ({
  useUpdatePatternFileMutation: () => [vi.fn()],
  useDeletePatternFileMutation: () => [vi.fn()],
  useLazyGetDesignQuery: () => [fetchDesign],
}));

vi.mock('../../../../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: vi.fn() }),
}));

import useDesignLifecycle from './useDesignLifecycle';

const DEFAULT_DESIGN = {
  name: 'Untitled Design',
  components: [],
  schemaVersion: 'designs.meshery.io/v1beta1',
};

function loadWith(patternFile: unknown) {
  const { result } = renderHook(() => useDesignLifecycle());
  return {
    result,
    run: async () => {
      fetchDesign.mockReturnValue({ unwrap: () => Promise.resolve({ patternFile }) });
      await act(async () => {
        await result.current.loadDesign('design-1');
      });
    },
    load: async (id: string, file: unknown) => {
      fetchDesign.mockReturnValue({ unwrap: () => Promise.resolve({ patternFile: file }) });
      await act(async () => {
        await result.current.loadDesign(id);
      });
    },
  };
}

describe('useDesignLifecycle loadDesign', () => {
  it('keeps the default design when the stored pattern file parses to null', async () => {
    // A design is a mapping. "null" and "~" parse to null, and the page reads
    // designJson.name, so a stored file of either would blank the page (#25359).
    const { result, run } = loadWith('null');
    await run();

    expect(result.current.designJson).toEqual(DEFAULT_DESIGN);
  });

  it('loads a design that parses to a mapping', async () => {
    const { result, run } = loadWith('name: My design\ncomponents: []');
    await run();

    expect(result.current.designJson.name).toBe('My design');
    expect(result.current.designId).toBe('design-1');
  });

  it('keeps the previous design and its id when a later load is rejected', async () => {
    // Update and Delete act on designId while the page shows designJson, so a
    // rejected load must not move one without the other.
    const { result, load } = loadWith('name: My design\ncomponents: []');
    await load('design-1', 'name: My design\ncomponents: []');
    expect(result.current.designId).toBe('design-1');

    await load('design-2', '~');

    expect(result.current.designId).toBe('design-1');
    expect(result.current.designJson.name).toBe('My design');
  });
});
