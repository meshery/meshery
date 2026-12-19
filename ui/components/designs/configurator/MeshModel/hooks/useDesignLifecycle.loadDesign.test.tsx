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
  fetchDesign.mockReturnValue({ unwrap: () => Promise.resolve({ patternFile }) });
  const { result } = renderHook(() => useDesignLifecycle());
  return {
    result,
    run: async () => {
      await act(async () => {
        await result.current.loadDesign('design-1');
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
  });
});
