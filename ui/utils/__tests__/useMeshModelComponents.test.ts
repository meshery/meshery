import { act, renderHook } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import {
  removeDuplicatesAndSortByAlphabet,
  useMeshModelComponents,
} from '../hooks/useMeshModelComponents';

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
