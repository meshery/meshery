import * as jsYaml from 'js-yaml';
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

import { getProcessedComponentsData } from '../../../../../utils/hooks/useMeshModelComponents';
import useDesignLifecycle from './useDesignLifecycle';

function definition(overrides: Record<string, unknown> = {}) {
  return {
    schemaVersion: 'components.meshery.io/v1beta1',
    version: 'v1.0.0',
    component: {
      kind: 'VirtualService',
      version: 'networking.istio.io/v1alpha3',
      schema: '{}',
    },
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

  it('preserves the component name in configuration metadata', () => {
    const saved = saveWith(definition());

    expect(saved.displayName).toBe('reviews');
    expect(saved.configuration.metadata.name).toBe('reviews');
    expect(saved.configuration.metadata.namespace).toBe('default');
  });

  it('updates the metadata name when a component is renamed', () => {
    const { result } = renderHook(() => useDesignLifecycle());
    const formReference = { current: { referKey: 'ref-1' } };
    const componentDefinition = definition();

    act(() => {
      result.current.onSettingsChange(
        componentDefinition,
        formReference,
      )({ name: 'reviews', namespace: 'default', spec: {} });
    });

    act(() => {
      result.current.onSettingsChange(
        componentDefinition,
        formReference,
      )({ name: 'reviews-updated', namespace: 'default', spec: {} });
    });

    const components = result.current.designJson.components;

    expect(components).toHaveLength(1);
    expect(components[0].displayName).toBe('reviews-updated');
    expect(components[0].configuration.metadata.name).toBe('reviews-updated');

    expect(jsYaml.load(result.current.designYaml)).toMatchObject({
      components: [
        {
          displayName: 'reviews-updated',
          configuration: {
            metadata: {
              name: 'reviews-updated',
              namespace: 'default',
            },
          },
        },
      ],
    });
  });

  it('preserves the component name when form data includes metadata', () => {
    const { result } = renderHook(() => useDesignLifecycle());
    const formReference = { current: { referKey: 'ref-1' } };

    act(() => {
      result.current.onSettingsChange(
        definition(),
        formReference,
      )({
        name: 'reviews',
        namespace: 'default',
        metadata: {
          name: 'stale-name',
          annotations: {
            description: 'Reviews service',
          },
        },
        spec: {},
      });
    });

    const saved = result.current.designJson.components[0];

    expect(saved.displayName).toBe('reviews');
    expect(saved.configuration.metadata).toMatchObject({
      name: 'reviews',
      namespace: 'default',
      annotations: {
        description: 'Reviews service',
      },
    });
  });

  it.each([undefined, ''])(
    'preserves the nested metadata name when the form name is %s',
    (name) => {
      const { result } = renderHook(() => useDesignLifecycle());
      const formReference = { current: { referKey: 'ref-1' } };

      act(() => {
        result.current.onSettingsChange(
          definition(),
          formReference,
        )({
          name,
          namespace: 'default',
          metadata: {
            name: 'reviews',
          },
          spec: {},
        });
      });

      const saved = result.current.designJson.components[0];

      expect(saved.displayName).toBe('reviews');
      expect(saved.configuration.metadata.name).toBe('reviews');
    },
  );

  it('preserves the nested namespace instead of the form default', () => {
    const { result } = renderHook(() => useDesignLifecycle());
    const formReference = { current: { referKey: 'ref-1' } };

    act(() => {
      result.current.onSettingsChange(
        definition(),
        formReference,
      )({
        name: 'reviews',
        namespace: 'default',
        metadata: {
          namespace: 'production',
        },
        spec: {},
      });
    });

    const saved = result.current.designJson.components[0];

    expect(saved.configuration.metadata.name).toBe('reviews');
    expect(saved.configuration.metadata.namespace).toBe('production');
  });
  it.each([
    {
      description: 'merges form and nested metadata without losing keys',
      formData: {
        labels: { app: 'reviews', team: 'frontend' },
        annotations: { owner: 'platform', description: 'Reviews service' },
        metadata: {
          labels: { team: 'backend', environment: 'production' },
          annotations: { owner: 'operations', version: 'v1' },
        },
      },
      expected: {
        labels: {
          app: 'reviews',
          team: 'backend',
          environment: 'production',
        },
        annotations: {
          owner: 'operations',
          description: 'Reviews service',
          version: 'v1',
        },
      },
    },
    {
      description: 'preserves nested metadata when form maps are empty',
      formData: {
        labels: {},
        annotations: {},
        metadata: {
          labels: { environment: 'production' },
          annotations: { owner: 'operations' },
        },
      },
      expected: {
        labels: { environment: 'production' },
        annotations: { owner: 'operations' },
      },
    },
    {
      description: 'preserves metadata when only nested maps are provided',
      formData: {
        metadata: {
          labels: { app: 'reviews' },
          annotations: { owner: 'platform' },
        },
      },
      expected: {
        labels: { app: 'reviews' },
        annotations: { owner: 'platform' },
      },
    },
    {
      description: 'preserves metadata when only form maps are provided',
      formData: {
        labels: { app: 'reviews' },
        annotations: { owner: 'platform' },
      },
      expected: {
        labels: { app: 'reviews' },
        annotations: { owner: 'platform' },
      },
    },
  ])('$description', ({ formData, expected }) => {
    const { result } = renderHook(() => useDesignLifecycle());
    const formReference = { current: { referKey: 'ref-1' } };

    act(() => {
      result.current.onSettingsChange(
        definition(),
        formReference,
      )({
        name: 'reviews',
        namespace: 'default',
        spec: {},
        ...formData,
      });
    });

    const saved = result.current.designJson.components[0];

    expect(saved.configuration.metadata).toMatchObject(expected);

    expect(jsYaml.load(result.current.designYaml)).toMatchObject({
      components: [
        {
          configuration: {
            metadata: expected,
          },
        },
      ],
    });
  });
});

it('saves only the resolved API version from a registry comparison in JSON and YAML', () => {
  const model = {
    ...definition().model,
    registrant: { kind: 'github', hostname: 'github.com' },
    model: { version: '1' },
  };
  const [group] = getProcessedComponentsData([
    definition({ model }),
    definition({ model, component: { kind: 'VirtualService', version: 'networking.istio.io/v1' } }),
  ]);
  const selected = group.components[0];
  expect(group.versionsFor(selected)).toHaveLength(2);
  const { result } = renderHook(() => useDesignLifecycle());
  act(() => {
    result.current.onSettingsChange(selected, { current: { referKey: 'ref-1' } })({
      name: 'reviews',
    });
  });
  expect(result.current.designYaml).toContain('version: networking.istio.io/v1');
  for (const output of [result.current.designYaml, JSON.stringify(result.current.designJson)]) {
    expect(output).not.toMatch(/v1alpha3|versionsFor|stability|availableVersions/);
  }
});
