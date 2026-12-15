import { act, renderHook } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import * as jsYaml from 'js-yaml';

vi.mock('@/rtk-query/design', () => ({
  useUpdatePatternFileMutation: () => [vi.fn()],
  useDeletePatternFileMutation: () => [vi.fn()],
  useLazyGetDesignQuery: () => [vi.fn()],
}));

vi.mock('../../../../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: vi.fn() }),
}));

import useDesignLifecycle from './useDesignLifecycle';

// The configurator's code editor is controlled by designYaml. When the text it
// receives differs from what the user just typed, CodeMirror replaces the whole
// document and the cursor moves away from where the user typed (#15199). js-yaml's dump() drops
// comments and normalizes spacing and quoting, so text the user typed is not
// what dump() produces from the parsed object.
const typed = [
  '# my design',
  'name:   "Untitled Design"',
  'components: []',
  "schemaVersion: 'designs.meshery.io/v1beta1'",
  '',
].join('\n');

describe('useDesignLifecycle YAML editing', () => {
  it('keeps the text the user typed instead of re-serializing it', () => {
    // Guard the premise: dump() really does rewrite this text.
    expect(jsYaml.dump(jsYaml.load(typed))).not.toBe(typed);

    const { result } = renderHook(() => useDesignLifecycle());
    act(() => {
      result.current.updateDesignData({ yamlData: typed });
    });

    expect(result.current.designYaml).toBe(typed);
    expect(result.current.designJson).toEqual({
      name: 'Untitled Design',
      components: [],
      schemaVersion: 'designs.meshery.io/v1beta1',
    });
  });

  it('keeps each intermediate keystroke, including text that does not parse yet', () => {
    const { result } = renderHook(() => useDesignLifecycle());
    const halfTyped = 'name: Untitled Design\ncomponents: [';
    act(() => {
      result.current.updateDesignData({ yamlData: typed });
    });
    act(() => {
      result.current.updateDesignData({ yamlData: halfTyped });
    });

    expect(result.current.designYaml).toBe(halfTyped);
    // The last valid design stays in place until the text parses again.
    expect(result.current.designJson.schemaVersion).toBe('designs.meshery.io/v1beta1');
  });

  it('regenerates from the last valid design when an outside change lands on half-typed text', () => {
    // Intended: a rename or settings-form edit applies to designJson, the last
    // valid design, which is what gets saved. Text that does not parse cannot
    // carry that change, so the editor shows the design that will be saved.
    const { result } = renderHook(() => useDesignLifecycle());
    act(() => {
      result.current.updateDesignData({ yamlData: typed });
    });
    act(() => {
      result.current.updateDesignData({ yamlData: 'name: Untitled Design\ncomponents: [' });
    });
    act(() => {
      result.current.updateDesignName('Renamed');
    });

    expect(jsYaml.load(result.current.designYaml)).toEqual({
      name: 'Renamed',
      components: [],
      schemaVersion: 'designs.meshery.io/v1beta1',
    });
  });

  it('still regenerates the YAML when the design changes outside the editor', () => {
    const { result } = renderHook(() => useDesignLifecycle());
    act(() => {
      result.current.updateDesignData({ yamlData: typed });
    });
    act(() => {
      result.current.updateDesignName('Renamed');
    });

    expect(jsYaml.load(result.current.designYaml)).toEqual({
      name: 'Renamed',
      components: [],
      schemaVersion: 'designs.meshery.io/v1beta1',
    });
  });
});
