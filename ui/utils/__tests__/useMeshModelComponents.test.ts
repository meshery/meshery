import { act, renderHook } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import {
  getProcessedComponentsData,
  removeDuplicatesAndSortByAlphabet,
  useMeshModelComponents,
} from '../hooks/useMeshModelComponents';
import { describeApiVersions } from '../versionSort';

const { getComponentFromModelApi, getVersionedComponentFromModel } = vi.hoisted(() => ({
  getComponentFromModelApi: vi.fn(),
  getVersionedComponentFromModel: vi.fn(),
}));

vi.mock('../../api/meshmodel', () => ({
  fetchCategories: vi.fn().mockResolvedValue({ categories: [] }),
  getComponentFromModelApi,
  getModelFromCategoryApi: vi.fn(),
  getVersionedComponentFromModel,
}));

const componentData = (kind: string) => ({
  components: [
    {
      component: { kind, version: 'v1' },
      model: { model: { version: '1.0.0' } },
    },
  ],
});

function deferred<T>() {
  let resolve: (value: T) => void = () => {};
  const promise = new Promise<T>((res) => {
    resolve = res;
  });
  return { promise, resolve };
}

const def = (kind: string, version: string) => ({ component: { kind, version } });

describe('removeDuplicatesAndSortByAlphabet apiVersion selection', () => {
  it('picks the most recent apiVersion within one API group', () => {
    const result = removeDuplicatesAndSortByAlphabet([
      def('VirtualService', 'networking.istio.io/v1alpha3'),
      def('VirtualService', 'networking.istio.io/v1'),
    ]);

    expect(result.map((c) => c.apiVersion)).toEqual([
      'networking.istio.io/v1',
      'networking.istio.io/v1',
    ]);
  });

  it('never assigns one API group the apiVersion of another group defining the same kind', () => {
    const result = removeDuplicatesAndSortByAlphabet([
      def('Event', 'v1'),
      def('Event', 'events.k8s.io/v1'),
      def('Ingress', 'extensions/v1beta1'),
      def('Ingress', 'networking.k8s.io/v1'),
    ]);

    expect(result.map((c) => [c.component.version, c.apiVersion])).toEqual([
      ['v1', 'v1'],
      ['events.k8s.io/v1', 'events.k8s.io/v1'],
      ['extensions/v1beta1', 'extensions/v1beta1'],
      ['networking.k8s.io/v1', 'networking.k8s.io/v1'],
    ]);
  });
});

describe('useMeshModelComponents getComponentsFromModel', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('keeps both models when the first fetch finishes last', async () => {
    const slow = deferred<ReturnType<typeof componentData>>();
    const fast = deferred<ReturnType<typeof componentData>>();
    getComponentFromModelApi.mockImplementation((modelName: string) =>
      modelName === 'slow-model' ? slow.promise : fast.promise,
    );

    const { result } = renderHook(() => useMeshModelComponents());
    let slowFetch: Promise<void>;
    let fastFetch: Promise<void>;
    act(() => {
      slowFetch = result.current.getComponentsFromModel('slow-model');
      fastFetch = result.current.getComponentsFromModel('fast-model');
    });

    await act(async () => {
      fast.resolve(componentData('FastKind'));
      await fastFetch;
    });
    await act(async () => {
      slow.resolve(componentData('SlowKind'));
      await slowFetch;
    });

    expect(Object.keys(result.current.meshmodelComponents).sort()).toEqual([
      'fast-model',
      'slow-model',
    ]);
  });

  it('keeps both models in the versioned branch when the first fetch finishes last', async () => {
    const slow = deferred<ReturnType<typeof componentData>>();
    const fast = deferred<ReturnType<typeof componentData>>();
    getVersionedComponentFromModel.mockImplementation((modelName: string) =>
      modelName === 'slow-model' ? slow.promise : fast.promise,
    );

    const { result } = renderHook(() => useMeshModelComponents());
    let slowFetch: Promise<void>;
    let fastFetch: Promise<void>;
    act(() => {
      slowFetch = result.current.getComponentsFromModel('slow-model', '1.0.0');
      fastFetch = result.current.getComponentsFromModel('fast-model', '1.0.0');
    });

    await act(async () => {
      fast.resolve(componentData('FastKind'));
      await fastFetch;
    });
    await act(async () => {
      slow.resolve(componentData('SlowKind'));
      await slowFetch;
    });

    expect(Object.keys(result.current.meshmodelComponents).sort()).toEqual([
      'fast-model',
      'slow-model',
    ]);
  });

  it('does not refetch when the same model version is requested again', async () => {
    getVersionedComponentFromModel.mockResolvedValue(componentData('Kind'));

    const { result } = renderHook(() => useMeshModelComponents());
    await act(async () => {
      await result.current.getComponentsFromModel('model', '1.0.0');
    });
    await act(async () => {
      await result.current.getComponentsFromModel('model', '1.0.0');
    });

    expect(getVersionedComponentFromModel).toHaveBeenCalledTimes(1);
  });
});

it('keeps scoped alternatives outside definitions even when All Versions drops them', () => {
  const entry = (api: string, name = 'kubernetes', version = '1', kind = 'Event') => ({
    ...def(kind, api),
    model: { name, model: { version }, registrant: { kind: 'github', hostname: 'github.com' } },
  });
  const first = entry('v1');
  const input = [
    first,
    entry('v2'),
    entry('v2'),
    entry('events.io/v3'),
    entry('v4', 'other'),
    entry('v5', 'kubernetes', '2'),
    entry('v6', 'kubernetes', '1', 'Pod'),
  ];
  const original = structuredClone(input);
  const groups = getProcessedComponentsData(input);
  const all = groups.find((group) => group.version === 'All Versions');
  const concrete = groups.find((group) => group.version === '1');
  expect(all.components[0]).toEqual({ ...first, apiVersion: 'v1' });
  expect(all.versionsFor(all.components[0])).toEqual(['v1', 'v2']);
  expect(concrete.versionsFor(concrete.components[0])).toEqual(['v1', 'v2']);
  expect(
    describeApiVersions(all.components[0].apiVersion, all.versionsFor(first), true).reason,
  ).toContain('first definition');
  expect(concrete.components[0].apiVersion).toBe('v4');
  expect(describeApiVersions('v4', concrete.versionsFor(first), false).reason).toContain(
    'registry data',
  );
  expect(input).toEqual(original);
});

it('isolates registrants and ignores absent versions in partial responses', () => {
  const entry = (version: string | null, registrantId: string) => ({
    component: { kind: 'Deployment', version },
    model: { name: 'kubernetes', registrantId, model: { version: '1' } },
  });
  const [group] = getProcessedComponentsData([
    entry('apps/v1', 'a'),
    entry(null, 'a'),
    entry('apps/v2', 'b'),
  ]);
  expect(group.versionsFor(group.components[0])).toEqual(['apps/v1']);
  expect(group.versionsFor(group.components[2])).toEqual(['apps/v2']);
  expect(getProcessedComponentsData(undefined)).toEqual([]);
});

it('normalizes registrant IDs without assuming missing identities match known ones', () => {
  const entry = (version: string, identity: object) => ({
    ...def('Event', version),
    model: { name: 'kubernetes', model: { version: '1' }, ...identity },
  });
  const first = entry('v1', { id: 'm', registrantId: 'a' });
  const [group] = getProcessedComponentsData([
    first,
    entry('v2', { id: 'm', registrant: { id: 'a' } }),
    entry('v4', { id: 'other', registrantId: 'a' }),
    entry('v5', { id: 'm' }),
    entry('v6', {}),
  ]);
  expect(group.versionsFor(first)).toEqual(['v1', 'v2']);
  expect(Object.isFrozen(group.versionsFor(first))).toBe(true);
  expect(group.versionsFor(group.components[3])).toEqual([]);
  expect(group.versionsFor(group.components[4])).toEqual([]);
});

it.each([
  {},
  { registrant: { kind: 'github' } },
  { registrant: { hostname: 'github.com' } },
  { registrantId: 'a', model: { version: '' } },
])('keeps the effective version without ranking incomplete scopes %j', (identity) => {
  const model = { name: 'kubernetes', model: { version: '1' }, ...identity };
  const [group] = getProcessedComponentsData(
    ['v1', 'v2'].map((version) => ({ ...def('Event', version), model })),
  );
  const selected = group.components[0];
  expect(selected.apiVersion).toBe('v2');
  const alternatives = group.versionsFor(selected);
  expect(alternatives).toEqual([]);
  expect(describeApiVersions(selected.apiVersion, alternatives, false).reason).toContain(
    'registry data',
  );
});
