import React from 'react';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { SistentThemeProvider } from '@sistent/sistent';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const {
  saveProfileMock,
  mockEventSources,
  dispatchSpy,
  fetchControlPlanesMock,
  USER_PREF_RESULT,
  MESH_QUERY_RESULT,
  reduxStateHolder,
} = vi.hoisted(() => ({
  saveProfileMock: vi.fn(),
  mockEventSources: [] as Array<{
    url: string;
    onmessage: ((e: MessageEvent) => void) | null;
    onerror: ((e: Event) => void) | null;
    close: ReturnType<typeof vi.fn>;
  }>,
  dispatchSpy: vi.fn(),
  fetchControlPlanesMock: vi.fn(),
  USER_PREF_RESULT: { data: undefined, isSuccess: false },
  MESH_QUERY_RESULT: { data: undefined, isSuccess: false, isError: false, error: undefined },
  reduxStateHolder: {
    current: {
      ui: {
        selectedK8sContexts: ['ctx-1'] as string[],
        k8sConfig: [{ id: 'ctx-1', kubernetesServerId: 'srv-1' }] as unknown,
      },
    },
  },
}));

vi.mock('react-redux', () => ({
  useDispatch: () => dispatchSpy,
  useSelector: (selector: (state: unknown) => unknown) => selector(reduxStateHolder.current),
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

import { getMeshModels } from '@/api/meshmodel';
import MesheryPerformanceComponent from './index';

const renderWithTheme = (ui: React.ReactElement) =>
  render(<SistentThemeProvider initialMode="light">{ui}</SistentThemeProvider>);

const getMeshInput = () => {
  const input = document.querySelector('input[name="meshName"]') as HTMLInputElement | null;
  if (!input) {
    throw new Error('Expected input[name="meshName"] to be rendered');
  }
  return input;
};

const getTechnologySelect = () => screen.getByRole('combobox', { name: /technology/i });

const selectTechnologyOption = (optionLabel: string) => {
  fireEvent.mouseDown(getTechnologySelect());
  const listbox = screen.getByRole('listbox');
  fireEvent.click(within(listbox).getByRole('option', { name: optionLabel }));
};

describe('MesheryPerformanceComponent service mesh payload resolution', () => {
  const originalEventSource = globalThis.EventSource;

  beforeEach(() => {
    reduxStateHolder.current = {
      ui: {
        selectedK8sContexts: ['ctx-1'],
        k8sConfig: [{ id: 'ctx-1', kubernetesServerId: 'srv-1' }],
      },
    };
    mockEventSources.length = 0;
    dispatchSpy.mockClear();
    vi.mocked(getMeshModels).mockClear();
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
      url: string;
      onmessage: ((e: MessageEvent) => void) | null = null;
      onerror: ((e: Event) => void) | null = null;
      close = vi.fn();
      constructor(url: string) {
        this.url = url;
        mockEventSources.push(this);
      }
    }
    globalThis.EventSource = MockEventSource as unknown as typeof EventSource;
  });

  afterEach(() => {
    globalThis.EventSource = originalEventSource;
  });

  it('persists, sends, and updates Redux loadTest with the discovered mesh when meshName is empty', async () => {
    renderWithTheme(<MesheryPerformanceComponent url="https://example.com" />);

    await waitFor(() => {
      expect(getMeshInput().value).toBe('istio');
      expect(getTechnologySelect()).toHaveTextContent('Istio');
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

    expect(mockEventSources).toHaveLength(1);
    const runUrl = new URL(mockEventSources[0].url, 'http://localhost');
    expect(runUrl.searchParams.get('mesh')).toBe('istio');
    expect(runUrl.searchParams.get('name')).toMatch(/^istio_/);

    await act(async () => {
      mockEventSources[0].onmessage?.({
        data: JSON.stringify({
          status: 'success',
          result: { runnerResults: { QPS: 42 } },
        }),
      } as MessageEvent);
    });

    expect(dispatchSpy).toHaveBeenCalledWith({
      type: 'updateLoadTest',
      payload: {
        loadTest: expect.objectContaining({
          meshName: 'istio',
        }),
      },
    });
  });

  it('respects an explicit None selection even when a mesh is discovered', async () => {
    renderWithTheme(<MesheryPerformanceComponent url="https://example.com" />);

    await waitFor(() => {
      expect(getMeshInput().value).toBe('istio');
      expect(getTechnologySelect()).toHaveTextContent('Istio');
    });

    selectTechnologyOption('None');
    expect(getMeshInput().value).toBe('None');
    expect(getTechnologySelect()).toHaveTextContent('None');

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

    expect(mockEventSources).toHaveLength(1);
    const runUrl = new URL(mockEventSources[0].url, 'http://localhost');
    expect(runUrl.searchParams.get('mesh')).toBe('');
    expect(runUrl.searchParams.get('name')).toMatch(/^No mesh_/);

    await act(async () => {
      mockEventSources[0].onmessage?.({
        data: JSON.stringify({
          status: 'success',
          result: { runnerResults: { QPS: 10 } },
        }),
      } as MessageEvent);
    });

    expect(dispatchSpy).toHaveBeenCalledWith({
      type: 'updateLoadTest',
      payload: {
        loadTest: expect.objectContaining({
          meshName: '',
        }),
      },
    });
  });

  it('respects an explicit non-default mesh selection when meshName prop is empty', async () => {
    renderWithTheme(<MesheryPerformanceComponent url="https://example.com" />);

    await waitFor(() => {
      expect(getMeshInput().value).toBe('istio');
      expect(getTechnologySelect()).toHaveTextContent('Istio');
    });

    selectTechnologyOption('Linkerd');
    expect(getMeshInput().value).toBe('linkerd');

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

    expect(mockEventSources).toHaveLength(1);
    const runUrl = new URL(mockEventSources[0].url, 'http://localhost');
    expect(runUrl.searchParams.get('mesh')).toBe('linkerd');
    expect(runUrl.searchParams.get('name')).toMatch(/^linkerd_/);
  });

  it('renders a matching fallback MenuItem for mixed-case meshName, unmatched discovered mesh, and null meshName without React or MUI warnings', async () => {
    const consoleErrorSpy = vi.spyOn(console, 'error').mockImplementation(() => {});
    const consoleWarnSpy = vi.spyOn(console, 'warn').mockImplementation(() => {});
    const unexpectedLogCalls = (spy: { mock: { calls: unknown[][] } }) =>
      spy.mock.calls.filter((args) => !args.some((arg) => String(arg).includes('loadGenerator')));
    try {
      const { unmount } = renderWithTheme(
        <MesheryPerformanceComponent url="https://example.com" meshName="Istio" />,
      );

      await act(async () => {
        await vi.mocked(getMeshModels).mock.results[0]?.value;
      });

      expect(getMeshInput().value).toBe('Istio');
      expect(getTechnologySelect()).toHaveTextContent('Istio');

      fireEvent.mouseDown(getTechnologySelect());
      const listbox = screen.getByRole('listbox');
      expect(within(listbox).getAllByRole('option', { name: 'Istio' })).toHaveLength(2);
      expect(unexpectedLogCalls(consoleErrorSpy)).toEqual([]);
      expect(unexpectedLogCalls(consoleWarnSpy)).toEqual([]);

      unmount();

      vi.mocked(getMeshModels).mockClear();
      fetchControlPlanesMock.mockImplementationOnce(() => ({
        subscribe: ({ next }: { next: (res: unknown) => void }) => {
          next({
            controlPlanesState: [{ name: 'cilium_service_mesh', members: [{ name: 'cilium' }] }],
          });
          return { unsubscribe: vi.fn() };
        },
      }));

      renderWithTheme(
        <MesheryPerformanceComponent
          url="https://example.com"
          meshName={null as unknown as string}
        />,
      );

      await act(async () => {
        await vi.mocked(getMeshModels).mock.results[0]?.value;
      });

      await waitFor(() => {
        expect(getMeshInput().value).toBe('cilium_service_mesh');
        expect(getTechnologySelect()).toHaveTextContent('cilium_service_mesh');
      });
      expect(unexpectedLogCalls(consoleErrorSpy)).toEqual([]);
      expect(unexpectedLogCalls(consoleWarnSpy)).toEqual([]);
    } finally {
      consoleErrorSpy.mockRestore();
      consoleWarnSpy.mockRestore();
    }
  });

  it('ignores control-plane entries without members and clears selectedMesh on the same instance when none have members', async () => {
    let emitControlPlanes: ((res: unknown) => void) | undefined;
    fetchControlPlanesMock.mockImplementationOnce(() => ({
      subscribe: ({ next }: { next: (res: unknown) => void }) => {
        emitControlPlanes = next;
        next({
          controlPlanesState: [
            { name: 'istio', members: [{ name: 'istiod' }] },
            { name: 'cilium_service_mesh', members: [] },
          ],
        });
        return { unsubscribe: vi.fn() };
      },
    }));

    renderWithTheme(<MesheryPerformanceComponent url="https://example.com" />);

    await waitFor(() => {
      expect(getMeshInput().value).toBe('istio');
    });

    await act(async () => {
      emitControlPlanes?.({
        controlPlanesState: [
          { name: 'istio', members: [] },
          { name: 'cilium_service_mesh', members: [] },
        ],
      });
    });

    await waitFor(() => {
      expect(getMeshInput().value).toBe('');
    });

    await act(async () => {
      emitControlPlanes?.({
        controlPlanesState: [{ name: 'istio', members: [{ name: 'istiod' }] }],
      });
    });

    await waitFor(() => {
      expect(getMeshInput().value).toBe('istio');
    });

    await act(async () => {
      emitControlPlanes?.({
        controlPlanesState: null,
      });
    });

    await waitFor(() => {
      expect(getMeshInput().value).toBe('');
    });

    await act(async () => {
      fireEvent.click(screen.getByText('Save Profile'));
    });

    expect(saveProfileMock).toHaveBeenCalledWith({
      body: expect.objectContaining({
        serviceMesh: '',
      }),
    });
  });

  it('reruns scanForMeshes and cancels the prior in-flight subscription when selectedK8sContexts or k8sConfig changes', async () => {
    const unsubscribeFirst = vi.fn();
    const unsubscribeSecond = vi.fn();
    let emitFirst: ((res: unknown) => void) | undefined;
    let emitSecond: ((res: unknown) => void) | undefined;

    reduxStateHolder.current = {
      ui: {
        selectedK8sContexts: ['ctx-1'],
        k8sConfig: [
          { id: 'ctx-1', kubernetesServerId: 'srv-1' },
          { id: 'ctx-2', kubernetesServerId: 'srv-2' },
        ],
      },
    };

    fetchControlPlanesMock
      .mockImplementationOnce(() => ({
        subscribe: ({ next }: { next: (res: unknown) => void }) => {
          emitFirst = next;
          return { unsubscribe: unsubscribeFirst };
        },
      }))
      .mockImplementationOnce(() => ({
        subscribe: ({ next }: { next: (res: unknown) => void }) => {
          emitSecond = next;
          return { unsubscribe: unsubscribeSecond };
        },
      }));

    const { rerender } = renderWithTheme(<MesheryPerformanceComponent url="https://example.com" />);

    expect(fetchControlPlanesMock).toHaveBeenCalledTimes(1);
    expect(fetchControlPlanesMock).toHaveBeenLastCalledWith({
      type: 'ALL_MESH',
      k8sClusterIDs: ['srv-1'],
    });

    reduxStateHolder.current = {
      ui: {
        selectedK8sContexts: ['ctx-2'],
        k8sConfig: reduxStateHolder.current.ui.k8sConfig,
      },
    };
    rerender(
      <SistentThemeProvider initialMode="light">
        <MesheryPerformanceComponent url="https://example.com" />
      </SistentThemeProvider>,
    );

    expect(unsubscribeFirst).toHaveBeenCalledTimes(1);
    expect(fetchControlPlanesMock).toHaveBeenCalledTimes(2);
    expect(fetchControlPlanesMock).toHaveBeenLastCalledWith({
      type: 'ALL_MESH',
      k8sClusterIDs: ['srv-2'],
    });

    await act(async () => {
      emitFirst?.({
        controlPlanesState: [{ name: 'istio', members: [{ name: 'istiod' }] }],
      });
    });
    expect(getMeshInput().value).toBe('');

    await act(async () => {
      emitSecond?.({
        controlPlanesState: [{ name: 'linkerd', members: [{ name: 'linkerd-dest' }] }],
      });
    });
    expect(getMeshInput().value).toBe('linkerd');

    reduxStateHolder.current = {
      ui: {
        selectedK8sContexts: ['all'],
        k8sConfig: [
          { id: 'ctx-1', kubernetesServerId: 'srv-1' },
          { id: 'ctx-3', kubernetesServerId: 'srv-3' },
        ],
      },
    };
    rerender(
      <SistentThemeProvider initialMode="light">
        <MesheryPerformanceComponent url="https://example.com" />
      </SistentThemeProvider>,
    );

    expect(unsubscribeSecond).toHaveBeenCalledTimes(1);
    expect(fetchControlPlanesMock).toHaveBeenCalledTimes(3);
    expect(fetchControlPlanesMock).toHaveBeenLastCalledWith({
      type: 'ALL_MESH',
      k8sClusterIDs: ['srv-1', 'srv-3'],
    });
  });

  it('skips fetchControlPlanes and clears selectedMesh when k8sConfig is non-array or resolved k8sClusterIDs is empty', async () => {
    reduxStateHolder.current = {
      ui: {
        selectedK8sContexts: ['all'],
        k8sConfig: { clusterConfigured: true },
      },
    };

    const { unmount } = renderWithTheme(<MesheryPerformanceComponent url="https://example.com" />);
    expect(fetchControlPlanesMock).not.toHaveBeenCalled();
    expect(getMeshInput().value).toBe('');
    unmount();

    reduxStateHolder.current = {
      ui: {
        selectedK8sContexts: ['ctx-1'],
        k8sConfig: [{ id: 'ctx-1', kubernetesServerId: 'srv-1' }],
      },
    };

    const { rerender } = renderWithTheme(<MesheryPerformanceComponent url="https://example.com" />);
    await waitFor(() => {
      expect(getMeshInput().value).toBe('istio');
    });
    expect(fetchControlPlanesMock).toHaveBeenCalledTimes(1);

    reduxStateHolder.current = {
      ui: {
        selectedK8sContexts: [],
        k8sConfig: [{ id: 'ctx-1', kubernetesServerId: 'srv-1' }],
      },
    };
    rerender(
      <SistentThemeProvider initialMode="light">
        <MesheryPerformanceComponent url="https://example.com" />
      </SistentThemeProvider>,
    );

    await waitFor(() => {
      expect(getMeshInput().value).toBe('');
    });
    expect(fetchControlPlanesMock).toHaveBeenCalledTimes(1);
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

    const { unmount } = renderWithTheme(<MesheryPerformanceComponent url="https://example.com" />);
    unmount();

    expect(unsubscribeSpy).toHaveBeenCalledTimes(1);
    expect(() =>
      emitLateResponse?.({
        controlPlanesState: [{ name: 'istio', members: [{ name: 'istiod' }] }],
      }),
    ).not.toThrow();
  });

  it('clears previously discovered mesh when switching clusters and the new scan errors', async () => {
    const errorSpy = vi.spyOn(console, 'error').mockImplementation(() => {});
    try {
      fetchControlPlanesMock
        .mockImplementationOnce(() => ({
          subscribe: ({ next }: { next: (res: unknown) => void }) => {
            next({ controlPlanesState: [{ name: 'istio', members: [{ name: 'istiod' }] }] });
            return { unsubscribe: vi.fn() };
          },
        }))
        .mockImplementationOnce(() => ({
          subscribe: ({ error }: { error?: (err: unknown) => void }) => {
            error?.(new Error('scan failed'));
            return { unsubscribe: vi.fn() };
          },
        }));

      const { rerender } = renderWithTheme(
        <MesheryPerformanceComponent url="https://example.com" />,
      );
      await waitFor(() => {
        expect(getMeshInput().value).toBe('istio');
      });

      reduxStateHolder.current = {
        ui: {
          selectedK8sContexts: ['ctx-2'],
          k8sConfig: [
            { id: 'ctx-1', kubernetesServerId: 'srv-1' },
            { id: 'ctx-2', kubernetesServerId: 'srv-2' },
          ],
        },
      };
      rerender(
        <SistentThemeProvider initialMode="light">
          <MesheryPerformanceComponent url="https://example.com" />
        </SistentThemeProvider>,
      );

      await waitFor(() => {
        expect(getMeshInput().value).toBe('');
      });
    } finally {
      errorSpy.mockRestore();
    }
  });
});
