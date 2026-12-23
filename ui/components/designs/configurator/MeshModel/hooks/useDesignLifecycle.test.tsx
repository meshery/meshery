import { act, renderHook } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const mockUpdatePatternFile = vi.fn();
const mockDeletePatternFile = vi.fn();
const mockFetchDesign = vi.fn();
const mockNotify = vi.fn();

vi.mock('@/rtk-query/design', () => ({
  useUpdatePatternFileMutation: () => [mockUpdatePatternFile],
  useDeletePatternFileMutation: () => [mockDeletePatternFile],
  useLazyGetDesignQuery: () => [mockFetchDesign],
}));

vi.mock('../../../../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: mockNotify }),
}));

import useDesignLifecycle from './useDesignLifecycle';

function definition(overrides: Record<string, unknown> = {}) {
  return {
    schemaVersion: 'components.meshery.io/v1beta1',
    version: 'v1.0.0',
    component: { kind: 'VirtualService', version: 'networking.istio.io/v1alpha3', schema: '{}' },
    model: {
      name: 'istio-base',
      registrant: { kind: 'github' },
      version: 'v1.0.0',
      category: { name: 'Cloud Native Network' },
    },
    ...overrides,
  };
}

function saveWith(componentDefinition: Record<string, unknown>) {
  const { result } = renderHook(() => useDesignLifecycle());
  const formReference = { current: { referKey: 'ref-1' } };
  act(() => {
    result.current.onSettingsChange(
      componentDefinition,
      formReference,
    )({ name: 'reviews', namespace: 'default', labels: {}, annotations: {}, spec: {} });
  });
  return result.current.designJson.components[0];
}

describe('useDesignLifecycle onSettingsChange', () => {
  it('saves the apiVersion whose schema was loaded, not the stale nested version', () => {
    const saved = saveWith(definition({ apiVersion: 'networking.istio.io/v1' }));

    expect(saved.component.version).toBe('networking.istio.io/v1');
    expect(saved.component.kind).toBe('VirtualService');
  });

  it('keeps the saved output unchanged when the nested version already matches', () => {
    const matching = definition({ apiVersion: 'networking.istio.io/v1alpha3' });
    const saved = saveWith(matching);

    expect(saved.component).toEqual(matching.component);
  });

  it('falls back to the nested version when no apiVersion was chosen', () => {
    const plain = definition();
    const saved = saveWith(plain);

    expect(saved.component).toEqual(plain.component);
  });
  describe('useDesignLifecycle unsaved changes tracking', () => {
    beforeEach(() => {
      vi.clearAllMocks();
    });

    it('starts clean on initial mount', () => {
      const { result } = renderHook(() => useDesignLifecycle());

      expect(result.current.designJson).toEqual(result.current.savedDesignJson);
      expect(result.current.hasUnsavedYamlChanges).toBe(false);
    });

    it('marks the design dirty on name, settings, and YAML edits', () => {
      const { result } = renderHook(() => useDesignLifecycle());

      act(() => {
        result.current.updateDesignName('My Edited Design');
      });
      expect(result.current.designJson).not.toEqual(result.current.savedDesignJson);

      const { result: settingsResult } = renderHook(() => useDesignLifecycle());
      act(() => {
        settingsResult.current.onSettingsChange(definition(), { current: { referKey: 'ref-1' } })({
          name: 'reviews',
          namespace: 'default',
          labels: {},
          annotations: {},
          spec: {},
        });
      });
      expect(settingsResult.current.designJson).not.toEqual(settingsResult.current.savedDesignJson);

      const { result: yamlResult } = renderHook(() => useDesignLifecycle());
      act(() => {
        yamlResult.current.updateDesignData({ yamlData: 'name: Untitled Design\ncomponents: [' });
      });
      expect(yamlResult.current.hasUnsavedYamlChanges).toBe(true);
    });

    it('resets to clean after a successful save and returns true', async () => {
      mockUpdatePatternFile.mockReturnValue({
        unwrap: vi.fn().mockResolvedValue([{ id: 'design-1' }]),
      });

      const { result } = renderHook(() => useDesignLifecycle());
      act(() => {
        result.current.updateDesignName('Saved Design');
      });

      let saved = false;
      await act(async () => {
        saved = await result.current.designSave();
      });

      expect(saved).toBe(true);
      expect(result.current.designId).toBe('design-1');
      expect(result.current.designJson).toEqual(result.current.savedDesignJson);
      expect(result.current.hasUnsavedYamlChanges).toBe(false);
    });

    it('leaves the design dirty and returns false when save fails', async () => {
      mockUpdatePatternFile.mockReturnValue({
        unwrap: vi.fn().mockRejectedValue(new Error('network error')),
      });

      const { result } = renderHook(() => useDesignLifecycle());
      act(() => {
        result.current.updateDesignName('Unsaved Design');
      });

      let saved = true;
      await act(async () => {
        saved = await result.current.designSave();
      });

      expect(saved).toBe(false);
      expect(result.current.designJson).not.toEqual(result.current.savedDesignJson);
    });

    it('does not save or clear invalid YAML', async () => {
      const { result } = renderHook(() => useDesignLifecycle());
      act(() => {
        result.current.updateDesignData({ yamlData: 'name: Untitled Design\ncomponents: [' });
      });

      let saved = true;
      await act(async () => {
        saved = await result.current.designSave();
      });

      expect(saved).toBe(false);
      expect(mockUpdatePatternFile).not.toHaveBeenCalled();
      expect(result.current.hasUnsavedYamlChanges).toBe(true);
    });

    it('does not update or clear invalid YAML', async () => {
      mockUpdatePatternFile.mockReturnValue({
        unwrap: vi.fn().mockResolvedValue([{ id: 'design-1' }]),
      });
      mockFetchDesign.mockReturnValue({
        unwrap: vi.fn().mockResolvedValue({
          patternFile:
            'name: Loaded Design\ncomponents: []\nschemaVersion: designs.meshery.io/v1beta1\n',
        }),
      });

      const { result } = renderHook(() => useDesignLifecycle());
      await act(async () => {
        await result.current.loadDesign('design-1');
      });
      act(() => {
        result.current.updateDesignData({ yamlData: 'name: Loaded Design\ncomponents: [' });
      });
      mockUpdatePatternFile.mockClear();

      let updated = true;
      await act(async () => {
        updated = await result.current.designUpdate();
      });

      expect(updated).toBe(false);
      expect(mockUpdatePatternFile).not.toHaveBeenCalled();
      expect(result.current.hasUnsavedYamlChanges).toBe(true);
    });

    it('resets to clean after load, update, and delete', async () => {
      mockFetchDesign.mockReturnValue({
        unwrap: vi.fn().mockResolvedValue({
          patternFile:
            'name: Loaded Design\ncomponents: []\nschemaVersion: designs.meshery.io/v1beta1\n',
        }),
      });
      mockUpdatePatternFile.mockReturnValue({
        unwrap: vi.fn().mockResolvedValue([{ id: 'design-2' }]),
      });
      mockDeletePatternFile.mockReturnValue({
        unwrap: vi.fn().mockResolvedValue({}),
      });

      const { result } = renderHook(() => useDesignLifecycle());

      await act(async () => {
        await result.current.loadDesign('design-2');
      });
      expect(result.current.designId).toBe('design-2');
      expect(result.current.designJson).toEqual(result.current.savedDesignJson);
      expect(result.current.hasUnsavedYamlChanges).toBe(false);

      act(() => {
        result.current.updateDesignName('Updated Design');
      });
      expect(result.current.designJson).not.toEqual(result.current.savedDesignJson);

      let updated = false;
      await act(async () => {
        updated = await result.current.designUpdate();
      });
      expect(updated).toBe(true);
      expect(result.current.designJson).toEqual(result.current.savedDesignJson);
      expect(result.current.hasUnsavedYamlChanges).toBe(false);

      await act(async () => {
        await result.current.designDelete();
      });
      expect(result.current.designId).toBeUndefined();
      expect(result.current.designJson).toEqual(result.current.savedDesignJson);
      expect(result.current.hasUnsavedYamlChanges).toBe(false);
    });
  });
});
