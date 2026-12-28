import { act, renderHook } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

vi.mock('@/rtk-query/design', () => ({
  useUpdatePatternFileMutation: () => [vi.fn()],
  useDeletePatternFileMutation: () => [vi.fn()],
  useLazyGetDesignQuery: () => [vi.fn()],
}));

vi.mock('../../../../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: vi.fn() }),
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

  it('includes the component name in configuration.metadata.name', () => {
    const saved = saveWith(definition());

    expect(saved.displayName).toBe('reviews');
    expect(saved.configuration.metadata).toMatchObject({
      name: 'reviews',
      namespace: 'default',
    });
  });
});
