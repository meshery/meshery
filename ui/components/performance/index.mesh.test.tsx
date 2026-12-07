import React from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const {
  saveProfileMock,
  eventSourceUrls,
  dispatchSpy,
  fetchControlPlanesMock,
  USER_PREF_RESULT,
  MESH_QUERY_RESULT,
  REDUX_STATE,
} = vi.hoisted(() => ({
  saveProfileMock: vi.fn(),
  eventSourceUrls: [] as string[],
  dispatchSpy: vi.fn(),
  fetchControlPlanesMock: vi.fn(),
  USER_PREF_RESULT: { data: undefined, isSuccess: false },
  MESH_QUERY_RESULT: { data: undefined, isSuccess: false, isError: false, error: undefined },
  REDUX_STATE: {
    ui: {
      selectedK8sContexts: ['ctx-1'],
      k8sConfig: [{ id: 'ctx-1', kubernetesServerId: 'srv-1' }],
    },
  },
}));

vi.mock('react-redux', () => ({
  useDispatch: () => dispatchSpy,
  useSelector: (selector: (state: unknown) => unknown) => selector(REDUX_STATE),
}));

vi.mock('@/store/slices/mesheryUi', () => ({ updateProgress: vi.fn() }));
vi.mock('@/store/slices/prefTest', () => ({
  updateLoadTest: (payload: unknown) => ({ type: 'updateLoadTest', payload }),
}));

vi.mock('../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: vi.fn() }),
}));

vi.mock('@/rtk-query/user', () => ({
  useGetUserPrefWithContextQuery: () => USER_PREF_RESULT,
}));

vi.mock('@/rtk-query/performance-profile', () => ({
  useSavePerformanceProfileMutation: () => [saveProfileMock],
}));

vi.mock('@/rtk-query/mesh', () => ({
  useGetMeshQuery: () => MESH_QUERY_RESULT,
}));

vi.mock('../../rtk-query', () => ({ api: { util: { invalidateTags: vi.fn() } } }));

vi.mock('@/api/meshmodel', () => ({
  getMeshModels: vi
    .fn()
    .mockResolvedValue({ models: [{ displayName: 'Istio' }, { displayName: 'Linkerd' }] }),
}));

vi.mock('@/graphql/queries/ControlPlanesQuery', () => ({
  default: (vars: unknown) => fetchControlPlanesMock(vars),
}));

vi.mock('@meshery/schemas/permissions', () => ({
  Keys: new Proxy({}, { get: () => ({ id: 'id', function: 'fn' }) }),
}));

vi.mock('@/components/general/error-404/index', () => ({
  default: () => <div data-testid="default-error">no access</div>,
}));

vi.mock('../load-test-timer-dialog', () => ({ default: () => null }));
vi.mock('./PerformanceTestResults', () => ({ default: () => null }));
vi.mock('./style', () => ({ CenterTimer: ({ children }: any) => <div>{children}</div> }));

vi.mock('@sistent/sistent', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@sistent/sistent')>();
  return {
    ...actual,
    ModalBody: ({ children }: any) => <div>{children}</div>,
    ModalFooter: ({ children }: any) => <div>{children}</div>,
    NoSsr: ({ children }: any) => <>{children}</>,
    useHasPermission: () => true,
  };
});

vi.mock('./PerformanceForm', () => ({
  default: ({ meshName, selectedMesh, handleChange }: any) => (
    <div>
      <span data-testid="displayed-mesh">
        {meshName === '' && selectedMesh !== '' ? selectedMesh : meshName}
      </span>
      <select
        aria-label="Technology"
        value={meshName === '' && selectedMesh !== '' ? selectedMesh : meshName}
        onChange={handleChange('meshName')}
      >
        <option value="None">None</option>
        <option value="istio">Istio</option>
        <option value="linkerd">Linkerd</option>
      </select>
    </div>
  ),
}));

vi.mock('./PerformanceFormActions', () => ({
  default: ({ onSaveProfile, onRunTest }: any) => (
    <div>
      <button type="button" onClick={onSaveProfile}>
        Save Profile
      </button>
      <button type="button" onClick={onRunTest}>
        Run Test
      </button>
    </div>
  ),
}));

import MesheryPerformanceComponent from './index';

describe('MesheryPerformanceComponent service mesh payload resolution', () => {
  const originalEventSource = globalThis.EventSource;

  beforeEach(() => {
    eventSourceUrls.length = 0;
    dispatchSpy.mockClear();
    fetchControlPlanesMock.mockReset();
    fetchControlPlanesMock.mockImplementation(() => ({
      subscribe: ({ next }: { next: (res: unknown) => void }) => {
        next({
          controlPlanesState: [{ name: 'istio', members: [{ name: 'istiod' }] }],
        });
        return { unsubscribe: vi.fn() };
      },
    }));
    saveProfileMock.mockReset();
    saveProfileMock.mockImplementation(() => ({
      unwrap: () => Promise.resolve({ id: 'profile-1', name: 'perf-profile' }),
    }));

    class MockEventSource {
      onmessage: ((e: MessageEvent) => void) | null = null;
      onerror: ((e: Event) => void) | null = null;
      close = vi.fn();
      constructor(url: string) {
        eventSourceUrls.push(url);
      }
    }
    globalThis.EventSource = MockEventSource as unknown as typeof EventSource;
  });

  afterEach(() => {
    globalThis.EventSource = originalEventSource;
  });

  it('persists and sends the displayed discovered mesh when meshName is empty', async () => {
    render(<MesheryPerformanceComponent url="https://example.com" />);

    await waitFor(() => {
      expect(screen.getByTestId('displayed-mesh')).toHaveTextContent('istio');
    });

    await act(async () => {
      fireEvent.click(screen.getByText('Save Profile'));
    });

    expect(saveProfileMock).toHaveBeenCalledWith({
      body: expect.objectContaining({
        serviceMesh: 'istio',
      }),
    });

    await act(async () => {
      fireEvent.click(screen.getByText('Run Test'));
    });

    expect(eventSourceUrls).toHaveLength(1);
    const runUrl = new URL(eventSourceUrls[0], 'http://localhost');
    expect(runUrl.searchParams.get('mesh')).toBe('istio');
    expect(runUrl.searchParams.get('name')).toMatch(/^istio_/);
  });

  it('respects an explicit None selection even when a mesh is discovered', async () => {
    render(<MesheryPerformanceComponent url="https://example.com" />);

    await waitFor(() => {
      expect(screen.getByTestId('displayed-mesh')).toHaveTextContent('istio');
    });

    fireEvent.change(screen.getByLabelText('Technology'), { target: { value: 'None' } });
    expect(screen.getByTestId('displayed-mesh')).toHaveTextContent('None');

    await act(async () => {
      fireEvent.click(screen.getByText('Save Profile'));
    });

    expect(saveProfileMock).toHaveBeenCalledWith({
      body: expect.objectContaining({
        serviceMesh: 'None',
      }),
    });

    await act(async () => {
      fireEvent.click(screen.getByText('Run Test'));
    });

    expect(eventSourceUrls).toHaveLength(1);
    const runUrl = new URL(eventSourceUrls[0], 'http://localhost');
    expect(runUrl.searchParams.get('mesh')).toBe('');
    expect(runUrl.searchParams.get('name')).toMatch(/^No mesh_/);
  });

  it('respects an explicit non-default mesh selection when meshName prop is empty', async () => {
    render(<MesheryPerformanceComponent url="https://example.com" />);

    await waitFor(() => {
      expect(screen.getByTestId('displayed-mesh')).toHaveTextContent('istio');
    });

    fireEvent.change(screen.getByLabelText('Technology'), { target: { value: 'linkerd' } });
    expect(screen.getByTestId('displayed-mesh')).toHaveTextContent('linkerd');

    await act(async () => {
      fireEvent.click(screen.getByText('Save Profile'));
    });

    expect(saveProfileMock).toHaveBeenCalledWith({
      body: expect.objectContaining({
        serviceMesh: 'linkerd',
      }),
    });

    await act(async () => {
      fireEvent.click(screen.getByText('Run Test'));
    });

    expect(eventSourceUrls).toHaveLength(1);
    const runUrl = new URL(eventSourceUrls[0], 'http://localhost');
    expect(runUrl.searchParams.get('mesh')).toBe('linkerd');
    expect(runUrl.searchParams.get('name')).toMatch(/^linkerd_/);
  });

  it('ignores control-plane entries without members and clears selectedMesh when none have members', async () => {
    fetchControlPlanesMock.mockImplementationOnce(() => ({
      subscribe: ({ next }: { next: (res: unknown) => void }) => {
        next({
          controlPlanesState: [
            { name: 'istio', members: [{ name: 'istiod' }] },
            { name: 'cilium_service_mesh', members: [] },
          ],
        });
        return { unsubscribe: vi.fn() };
      },
    }));

    const { unmount } = render(<MesheryPerformanceComponent url="https://example.com" />);

    await waitFor(() => {
      expect(screen.getByTestId('displayed-mesh')).toHaveTextContent('istio');
    });

    unmount();

    fetchControlPlanesMock.mockImplementationOnce(() => ({
      subscribe: ({ next }: { next: (res: unknown) => void }) => {
        next({
          controlPlanesState: [
            { name: 'istio', members: [] },
            { name: 'cilium_service_mesh', members: [] },
          ],
        });
        return { unsubscribe: vi.fn() };
      },
    }));

    render(<MesheryPerformanceComponent url="https://example.com" />);

    await act(async () => {
      fireEvent.click(screen.getByText('Save Profile'));
    });

    expect(saveProfileMock).toHaveBeenCalledWith({
      body: expect.objectContaining({
        serviceMesh: '',
      }),
    });
  });

  it('cancels the in-flight mesh scan subscription on unmount', () => {
    const unsubscribeSpy = vi.fn();
    let emitLateResponse: ((res: unknown) => void) | undefined;

    fetchControlPlanesMock.mockImplementationOnce(() => ({
      subscribe: ({ next }: { next: (res: unknown) => void }) => {
        emitLateResponse = next;
        return { unsubscribe: unsubscribeSpy };
      },
    }));

    const { unmount } = render(<MesheryPerformanceComponent url="https://example.com" />);
    unmount();

    expect(unsubscribeSpy).toHaveBeenCalledTimes(1);
    // Calling the stale callback after unmount must not throw or update state.
    expect(() =>
      emitLateResponse?.({
        controlPlanesState: [{ name: 'istio', members: [{ name: 'istiod' }] }],
      }),
    ).not.toThrow();
  });
});
