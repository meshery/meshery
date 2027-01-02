import React from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

type K8sContextFixture = {
  id: string;
  name: string;
  kubernetesServerId?: string;
  connectionId?: string;
};

const {
  getUserPrefQuerySpy,
  canSpy,
  notifySpy,
  fetchControlPlanesSpy,
  performanceFormSpy,
  savePerformanceProfileSpy,
  USER_PREF_RESULT,
  REDUX_STATE,
} = vi.hoisted(() => ({
  getUserPrefQuerySpy: vi.fn(),
  canSpy: vi.fn(() => true),
  notifySpy: vi.fn(),
  fetchControlPlanesSpy: vi.fn(() => ({ subscribe: vi.fn() })),
  performanceFormSpy: vi.fn(),
  savePerformanceProfileSpy: vi.fn(),
  USER_PREF_RESULT: { data: {}, isSuccess: true },
  REDUX_STATE: {
    ui: {
      selectedK8sContexts: ['all'] as string[],
      k8sConfig: [] as K8sContextFixture[],
    },
  },
}));

vi.mock('react-redux', () => ({
  useDispatch: () => vi.fn(),
  useSelector: (fn: any) => fn(REDUX_STATE),
}));

vi.mock('@/store/slices/mesheryUi', () => ({ updateProgress: vi.fn() }));
vi.mock('@/store/slices/prefTest', () => ({ updateLoadTest: vi.fn() }));

vi.mock('../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: notifySpy }),
}));

vi.mock('@/graphql/queries/ControlPlanesQuery', () => ({
  default: fetchControlPlanesSpy,
}));

vi.mock('@/rtk-query/user', () => ({
  useGetUserPrefWithContextQuery: (args: unknown, options: unknown) => {
    getUserPrefQuerySpy(args, options);
    return USER_PREF_RESULT;
  },
}));

vi.mock('@/rtk-query/performance-profile', () => ({
  useSavePerformanceProfileMutation: () => [savePerformanceProfileSpy],
}));

vi.mock('@/api/meshmodel', () => ({
  getMeshModels: vi.fn().mockResolvedValue({ models: [] }),
}));

vi.mock('@meshery/schemas/permissions', () => ({
  Keys: new Proxy({}, { get: () => ({ id: 'id', function: 'fn' }) }),
}));

vi.mock('@/components/general/error-404/index', () => ({
  default: () => <div data-testid="default-error">no access</div>,
}));

vi.mock('@sistent/sistent', () => ({
  useHasPermission: (key: any) => canSpy(key),
  Link: ({ children, ...rest }: any) => <a {...rest}>{children}</a>,
  ModalBody: ({ children }: any) => <div>{children}</div>,
  ModalFooter: ({ children }: any) => <div>{children}</div>,
  NoSsr: ({ children }: any) => <>{children}</>,
}));

vi.mock('./PerformanceForm', () => ({
  default: (props: any) => {
    performanceFormSpy(props);
    return null;
  },
}));
vi.mock('./PerformanceFormActions', () => ({
  default: (props: any) => (
    <>
      <button
        data-testid="run-test-btn"
        data-blocked={String(Boolean(props.blockRunTest))}
        data-disabled={String(Boolean(props.disableTest))}
        onClick={props.onRunTest}
      >
        Run Test
      </button>
      <button data-testid="save-profile-btn" onClick={props.onSaveProfile}>
        Save Profile
      </button>
      <button data-testid="clear-btn" onClick={props.onAbort}>
        Clear
      </button>
      {props.hasTestResult ? (
        <button data-testid="show-results-btn" onClick={props.onShowResults}>
          Results
        </button>
      ) : null}
    </>
  ),
}));
vi.mock('./PerformanceTestResults', () => ({
  default: (props: any) => {
    const results = Array.isArray(props.testResult)
      ? props.testResult
      : props.testResult
        ? [props.testResult]
        : [];
    return (
      <div
        data-testid="performance-results"
        data-result-ids={results.map((result: any) => result?.mesheryId ?? '').join(',')}
      >
        <button data-testid="results-back-btn" onClick={props.onBack}>
          Back
        </button>
      </div>
    );
  },
}));
vi.mock('../load-test-timer-dialog', () => ({
  default: (props: any) => (
    <div data-testid="timer-dialog" data-open={String(Boolean(props.open))} />
  ),
}));
vi.mock('./style', () => ({ CenterTimer: ({ children }: any) => <div>{children}</div> }));

import { getMeshModels } from '@/api/meshmodel';
import MesheryPerformanceComponent from './index';

const eventSources: FakeEventSource[] = [];

class FakeEventSource {
  onmessage: ((event: { data: string }) => void) | null = null;
  onerror: ((event: Event) => void) | null = null;
  close = vi.fn();

  constructor(public url: string) {
    eventSources.push(this);
  }
}

describe('MesheryPerformanceComponent permission and query skipping', () => {
  beforeEach(() => {
    canSpy.mockReturnValue(true);
    REDUX_STATE.ui.k8sConfig = [];
    REDUX_STATE.ui.selectedK8sContexts = ['all'];
    getUserPrefQuerySpy.mockClear();
    notifySpy.mockClear();
    fetchControlPlanesSpy.mockReset();
    fetchControlPlanesSpy.mockReturnValue({ subscribe: vi.fn() });
    performanceFormSpy.mockClear();
    savePerformanceProfileSpy.mockReset();
    vi.mocked(getMeshModels).mockClear();
    vi.mocked(getMeshModels).mockResolvedValue({ models: [] });
    eventSources.length = 0;
    (globalThis as any).EventSource = FakeEventSource;
  });

  it('renders 404 fallback and skips queries and background mesh model fetch when permission is denied', () => {
    canSpy.mockReturnValue(false);
    render(<MesheryPerformanceComponent />);

    expect(screen.getByTestId('default-error')).toBeInTheDocument();
    expect(getUserPrefQuerySpy).toHaveBeenCalledWith(
      expect.anything(),
      expect.objectContaining({ skip: true }),
    );
    expect(getMeshModels).not.toHaveBeenCalled();
  });

  it('executes queries without skip when permission is granted', async () => {
    canSpy.mockReturnValue(true);
    render(<MesheryPerformanceComponent />);

    await act(async () => {
      await Promise.resolve();
    });

    expect(getUserPrefQuerySpy).toHaveBeenCalledWith(
      expect.anything(),
      expect.objectContaining({ skip: false }),
    );
    expect(getMeshModels).toHaveBeenCalled();
    expect(fetchControlPlanesSpy).not.toHaveBeenCalled();
  });

  it.each(['abcm', 'xs', '0s', '30', '1.5m', '1h30m'])(
    'refuses to run the duration %s and keeps the form open',
    async (duration) => {
      const closeModal = vi.fn();
      render(
        <MesheryPerformanceComponent
          url="https://example.com"
          performanceProfileID="profile-1"
          t={duration}
          closeModal={closeModal}
          runTestOnMount
        />,
      );

      await waitFor(() =>
        expect(performanceFormSpy).toHaveBeenLastCalledWith(
          expect.objectContaining({ tError: 'error-autocomplete-value' }),
        ),
      );
      expect(eventSources).toHaveLength(0);
      expect(closeModal).not.toHaveBeenCalled();
    },
  );

  it.each(['90s', '5M', '2h'])('runs the duration %s', async (duration) => {
    render(
      <MesheryPerformanceComponent
        url="https://example.com"
        performanceProfileID="profile-1"
        t={duration}
        runTestOnMount
      />,
    );

    await waitFor(() => expect(eventSources).toHaveLength(1));
  });

  it('does not save a profile with an invalid duration', () => {
    render(
      <MesheryPerformanceComponent
        url="https://example.com"
        performanceProfileID="profile-1"
        t="abcm"
      />,
    );

    fireEvent.click(screen.getByTestId('save-profile-btn'));

    expect(savePerformanceProfileSpy).not.toHaveBeenCalled();
    expect(performanceFormSpy).toHaveBeenLastCalledWith(
      expect.objectContaining({ tError: 'error-autocomplete-value' }),
    );
  });

  it('clears the duration error once the duration is edited', async () => {
    render(
      <MesheryPerformanceComponent
        url="https://example.com"
        performanceProfileID="profile-1"
        t="abcm"
      />,
    );

    fireEvent.click(screen.getByTestId('save-profile-btn'));
    expect(performanceFormSpy).toHaveBeenLastCalledWith(
      expect.objectContaining({ tError: 'error-autocomplete-value' }),
    );

    act(() => {
      performanceFormSpy.mock.lastCall[0].handleInputDurationChange(null, '90s');
    });
    expect(performanceFormSpy).toHaveBeenLastCalledWith(expect.objectContaining({ tError: '' }));
  });

  it('saves a profile with a valid duration', () => {
    savePerformanceProfileSpy.mockReturnValue({ unwrap: () => new Promise(() => {}) });
    render(
      <MesheryPerformanceComponent
        url="https://example.com"
        performanceProfileID="profile-1"
        t="90s"
      />,
    );

    fireEvent.click(screen.getByTestId('save-profile-btn'));

    expect(savePerformanceProfileSpy).toHaveBeenCalledTimes(1);
  });

  it('accumulates every success event from a run and opens them together on complete', async () => {
    render(
      <MesheryPerformanceComponent
        url="https://example.com"
        performanceProfileID="profile-1"
        runTestOnMount
      />,
    );

    await waitFor(() => expect(eventSources).toHaveLength(1));
    const stream = eventSources[0];
    const successEvent = (result: Record<string, unknown>) => ({
      data: JSON.stringify({ status: 'success', result }),
    });

    act(() => {
      stream.onmessage?.(
        successEvent({
          mesheryId: 'res-1',
          name: 'load-test',
          runnerResults: { URL: 'https://example.com', StartTime: '2026-01-01T00:00:00Z' },
        }),
      );
    });
    expect(screen.queryByTestId('performance-results')).toBeNull();
    expect(stream.close).not.toHaveBeenCalled();

    act(() => {
      stream.onmessage?.(
        successEvent({
          mesheryId: 'res-2',
          name: 'load-test',
          runnerResults: { URL: 'https://example.com', StartTime: '2026-01-01T00:00:00Z' },
        }),
      );
    });
    expect(screen.queryByTestId('performance-results')).toBeNull();
    expect(stream.close).not.toHaveBeenCalled();

    act(() => {
      stream.onmessage?.({ data: JSON.stringify({ status: 'complete' }) });
    });
    expect(stream.close).toHaveBeenCalled();
    expect(screen.getByTestId('performance-results').getAttribute('data-result-ids')).toBe(
      'res-1,res-2',
    );
    const notifiedTypes = notifySpy.mock.calls.map(([arg]: any[]) => arg?.event_type?.type);
    expect(notifiedTypes).not.toContain('error');
  });

  it('keeps stream open on post-success error, announces results once, and resets them on a second run', async () => {
    render(
      <MesheryPerformanceComponent
        url="https://example.com"
        performanceProfileID="profile-1"
        runTestOnMount
      />,
    );

    await waitFor(() => expect(eventSources).toHaveLength(1));
    const streamA = eventSources[0];
    const makeSuccess = (id: string) => ({
      data: JSON.stringify({
        status: 'success',
        result: {
          mesheryId: id,
          name: 'load-test',
          runnerResults: { URL: 'https://example.com', StartTime: '2026-01-01T00:00:00Z' },
        },
      }),
    });

    act(() => {
      streamA.onmessage?.(makeSuccess('res-a1'));
    });
    expect(screen.queryByTestId('performance-results')).toBeNull();

    // In-band error after first success should notify error but keep stream open
    act(() => {
      streamA.onmessage?.({
        data: JSON.stringify({ status: 'error', message: 'context B failed' }),
      });
    });
    expect(streamA.close).not.toHaveBeenCalled();
    expect(notifySpy).toHaveBeenCalledWith(
      expect.objectContaining({ message: 'Load test did not run with msg: context B failed' }),
    );

    expect(screen.getByTestId('run-test-btn').getAttribute('data-blocked')).toBe('true');

    const fetchNotifyCountBefore = notifySpy.mock.calls.filter(
      ([arg]: any[]) => arg?.dataTestID === 'notify-fetch-data',
    ).length;

    act(() => {
      streamA.onmessage?.(makeSuccess('res-a3'));
    });
    expect(screen.queryByTestId('performance-results')).toBeNull();
    const fetchNotifyCountAfter = notifySpy.mock.calls.filter(
      ([arg]: any[]) => arg?.dataTestID === 'notify-fetch-data',
    ).length;
    expect(fetchNotifyCountAfter).toBe(fetchNotifyCountBefore);
    expect(screen.getByTestId('run-test-btn').getAttribute('data-blocked')).toBe('true');

    act(() => {
      streamA.onmessage?.({ data: JSON.stringify({ status: 'complete' }) });
    });
    expect(streamA.close).toHaveBeenCalled();
    expect(screen.getByTestId('performance-results').getAttribute('data-result-ids')).toBe(
      'res-a1,res-a3',
    );
    fireEvent.click(screen.getByTestId('results-back-btn'));
    expect(screen.getByTestId('run-test-btn').getAttribute('data-blocked')).toBe('false');

    // Starting run B without remounting should replace run A's results instead of appending
    fireEvent.click(screen.getByTestId('run-test-btn'));
    await waitFor(() => expect(eventSources).toHaveLength(2));
    const streamB = eventSources[1];

    act(() => {
      streamB.onmessage?.(makeSuccess('res-b1'));
      streamB.onmessage?.({ data: JSON.stringify({ status: 'complete' }) });
    });
    expect(screen.getByTestId('performance-results').getAttribute('data-result-ids')).toBe(
      'res-b1',
    );
  });

  it('clears previous run results when a rerun produces no success', async () => {
    render(
      <MesheryPerformanceComponent
        url="https://example.com"
        performanceProfileID="profile-1"
        runTestOnMount
      />,
    );

    await waitFor(() => expect(eventSources).toHaveLength(1));
    const streamA = eventSources[0];

    act(() => {
      streamA.onmessage?.({
        data: JSON.stringify({
          status: 'success',
          result: {
            mesheryId: 'res-a1',
            name: 'load-test',
            runnerResults: { URL: 'https://example.com', StartTime: '2026-01-01T00:00:00Z' },
          },
        }),
      });
      streamA.onmessage?.({ data: JSON.stringify({ status: 'complete' }) });
    });
    expect(screen.getByTestId('performance-results').getAttribute('data-result-ids')).toBe(
      'res-a1',
    );

    fireEvent.click(screen.getByTestId('results-back-btn'));
    expect(screen.getByTestId('show-results-btn')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('run-test-btn'));
    await waitFor(() => expect(eventSources).toHaveLength(2));
    const streamB = eventSources[1];

    expect(screen.queryByTestId('show-results-btn')).toBeNull();
    expect(screen.queryByTestId('performance-results')).toBeNull();

    act(() => {
      streamB.onmessage?.({
        data: JSON.stringify({ status: 'error', message: 'context A failed' }),
      });
      streamB.onmessage?.({ data: JSON.stringify({ status: 'complete' }) });
    });

    expect(screen.queryByTestId('show-results-btn')).toBeNull();
    expect(screen.queryByTestId('performance-results')).toBeNull();
    expect(screen.getByTestId('run-test-btn').getAttribute('data-blocked')).toBe('false');
  });

  it('keeps stream open on error before first success so later context results arrive', async () => {
    render(
      <MesheryPerformanceComponent
        url="https://example.com"
        performanceProfileID="profile-1"
        runTestOnMount
      />,
    );

    await waitFor(() => expect(eventSources).toHaveLength(1));
    const stream = eventSources[0];

    act(() => {
      stream.onmessage?.({
        data: JSON.stringify({ status: 'error', message: 'context A failed' }),
      });
    });
    expect(stream.close).not.toHaveBeenCalled();
    expect(notifySpy).toHaveBeenCalledWith(
      expect.objectContaining({ message: 'Load test did not run with msg: context A failed' }),
    );

    act(() => {
      stream.onmessage?.({
        data: JSON.stringify({
          status: 'success',
          result: {
            mesheryId: 'res-b',
            name: 'load-test',
            runnerResults: { URL: 'https://example.com', StartTime: '2026-01-01T00:00:00Z' },
          },
        }),
      });
      stream.onmessage?.({ data: JSON.stringify({ status: 'complete' }) });
    });
    expect(screen.getByTestId('performance-results').getAttribute('data-result-ids')).toBe('res-b');
  });

  it('unblocks UI and closes timer dialog without disconnect toast when an all-error run ends', async () => {
    render(
      <MesheryPerformanceComponent
        url="https://example.com"
        performanceProfileID="profile-1"
        runTestOnMount
      />,
    );

    await waitFor(() => expect(eventSources).toHaveLength(1));
    const stream = eventSources[0];

    expect(screen.getByTestId('run-test-btn').getAttribute('data-blocked')).toBe('true');

    act(() => {
      stream.onmessage?.({ data: JSON.stringify({ status: 'info', message: 'starting' }) });
      stream.onmessage?.({
        data: JSON.stringify({ status: 'error', message: 'context A failed' }),
      });
    });
    expect(screen.getByTestId('timer-dialog').getAttribute('data-open')).toBe('true');

    act(() => {
      stream.onmessage?.({ data: JSON.stringify({ status: 'complete' }) });
    });

    expect(stream.close).toHaveBeenCalled();
    expect(screen.getByTestId('run-test-btn').getAttribute('data-blocked')).toBe('false');
    expect(screen.queryByTestId('timer-dialog')).toBeNull();
    const errorMessages = notifySpy.mock.calls
      .filter(([arg]: any[]) => arg?.event_type?.type === 'error')
      .map(([arg]: any[]) => arg?.message);
    expect(errorMessages).toEqual(['Load test did not run with msg: context A failed']);
  });

  it('reports a disconnect before complete even after a result arrived', async () => {
    render(
      <MesheryPerformanceComponent
        url="https://example.com"
        performanceProfileID="profile-1"
        runTestOnMount
      />,
    );

    await waitFor(() => expect(eventSources).toHaveLength(1));
    const stream = eventSources[0];

    act(() => {
      stream.onmessage?.({
        data: JSON.stringify({
          status: 'success',
          result: { mesheryId: 'res-1', runnerResults: { URL: 'https://example.com' } },
        }),
      });
      stream.onerror?.(new Event('error'));
    });

    expect(stream.close).toHaveBeenCalled();
    expect(notifySpy).toHaveBeenCalledWith(
      expect.objectContaining({
        message: expect.stringContaining('Connection to the server got disconnected'),
      }),
    );
    expect(screen.getByTestId('run-test-btn').getAttribute('data-blocked')).toBe('false');
    expect(screen.getByTestId('show-results-btn')).toBeInTheDocument();
  });

  it('populates selectedMesh from control planes and meshModels from meshmodel API', async () => {
    REDUX_STATE.ui.k8sConfig = [
      { id: 'ctx-1', name: 'kind-cluster', kubernetesServerId: 'srv-1', connectionId: 'conn-1' },
    ];
    fetchControlPlanesSpy.mockReturnValueOnce({
      subscribe: ({ next }: { next: (res: any) => void }) => {
        next({
          controlPlanesState: [{ name: 'istio', members: [{ name: 'istiod' }] }],
        });
      },
    });
    vi.mocked(getMeshModels).mockResolvedValueOnce({
      models: [{ displayName: 'Istio' }, { displayName: 'Linkerd' }],
    });

    render(<MesheryPerformanceComponent />);

    await waitFor(() => {
      expect(fetchControlPlanesSpy).toHaveBeenCalledWith({
        type: 'ALL_MESH',
        k8sClusterIDs: ['srv-1'],
      });
      expect(performanceFormSpy).toHaveBeenLastCalledWith(
        expect.objectContaining({
          selectedMesh: 'istio',
          meshModels: ['Istio', 'Linkerd'],
        }),
      );
    });
  });

  it('re-scans for meshes when k8sConfig becomes configured after mount', async () => {
    const unsubscribeSpy = vi.fn();
    const { rerender, unmount } = render(<MesheryPerformanceComponent />);

    await act(async () => {
      await Promise.resolve();
    });
    expect(fetchControlPlanesSpy).not.toHaveBeenCalled();

    REDUX_STATE.ui.k8sConfig = [
      { id: 'ctx-2', name: 'prod-cluster', kubernetesServerId: 'srv-2', connectionId: 'conn-2' },
    ];
    fetchControlPlanesSpy.mockReturnValueOnce({
      subscribe: ({ next }: { next: (res: any) => void }) => {
        next({
          controlPlanesState: [{ name: 'linkerd', members: [{ name: 'linkerd-controller' }] }],
        });
        return { unsubscribe: unsubscribeSpy };
      },
    });

    rerender(<MesheryPerformanceComponent />);

    await waitFor(() => {
      expect(fetchControlPlanesSpy).toHaveBeenCalledTimes(1);
      expect(fetchControlPlanesSpy).toHaveBeenCalledWith({
        type: 'ALL_MESH',
        k8sClusterIDs: ['srv-2'],
      });
      expect(performanceFormSpy).toHaveBeenLastCalledWith(
        expect.objectContaining({
          selectedMesh: 'linkerd',
        }),
      );
    });

    unmount();
    expect(unsubscribeSpy).toHaveBeenCalledTimes(1);
  });

  it('respects selectedK8sContexts when resolving cluster IDs for scanForMeshes', async () => {
    REDUX_STATE.ui.k8sConfig = [
      { id: 'ctx-1', name: 'kind-cluster', kubernetesServerId: 'srv-1', connectionId: 'conn-1' },
      { id: 'ctx-2', name: 'prod-cluster', kubernetesServerId: 'srv-2', connectionId: 'conn-2' },
    ];
    REDUX_STATE.ui.selectedK8sContexts = [];

    const { rerender } = render(<MesheryPerformanceComponent />);

    await act(async () => {
      await Promise.resolve();
    });
    expect(fetchControlPlanesSpy).not.toHaveBeenCalled();

    REDUX_STATE.ui.selectedK8sContexts = ['ctx-2'];
    rerender(<MesheryPerformanceComponent />);

    await waitFor(() => {
      expect(fetchControlPlanesSpy).toHaveBeenCalledTimes(1);
      expect(fetchControlPlanesSpy).toHaveBeenCalledWith({
        type: 'ALL_MESH',
        k8sClusterIDs: ['srv-2'],
      });
    });
  });

  it('ignores a pending additional_options FileReader result after Clear is clicked', () => {
    const originalFileReader = globalThis.FileReader;
    const readers: Array<{ onload: ((event: any) => void) | null }> = [];
    class PendingFileReaderMock {
      onload: ((event: any) => void) | null = null;
      readAsText() {
        readers.push(this);
      }
    }
    globalThis.FileReader = PendingFileReaderMock as any;

    try {
      render(<MesheryPerformanceComponent url="https://example.com" />);

      const initialFormProps = performanceFormSpy.mock.calls.at(-1)?.[0];
      act(() => {
        initialFormProps.handleChange('additional_options')({
          target: {
            value: '',
            files: [{ name: 'options.json' }],
            getAttribute: () => 'file',
          },
        });
      });

      expect(readers).toHaveLength(1);

      act(() => {
        fireEvent.click(screen.getByTestId('clear-btn'));
      });

      act(() => {
        readers[0].onload?.({ target: { result: '{"requestPerSecond":20}' } });
      });

      const latestFormProps = performanceFormSpy.mock.calls.at(-1)?.[0];
      expect(latestFormProps.additionalOptions).toBe('');
      expect(latestFormProps.jsonError).toBe(false);
      expect(screen.getByTestId('run-test-btn').getAttribute('data-disabled')).toBe('true');
    } finally {
      globalThis.FileReader = originalFileReader;
    }
  });

  it('resets CA certificate and restores default fortio load generator on clear', async () => {
    savePerformanceProfileSpy.mockReturnValue({
      unwrap: () => Promise.resolve({ id: 'prof-2', name: 'second' }),
    });

    render(
      <MesheryPerformanceComponent
        url="https://first.example.com"
        metadata={{ ca_certificate: { name: 'ca.crt', file: 'CERTDATA' } }}
      />,
    );

    await waitFor(() => {
      expect(performanceFormSpy).toHaveBeenLastCalledWith(
        expect.objectContaining({
          loadGenerator: 'fortio',
          caCertificate: { name: 'ca.crt', file: 'CERTDATA' },
          metadata: expect.objectContaining({
            ca_certificate: { name: 'ca.crt', file: 'CERTDATA' },
          }),
        }),
      );
    });

    const initialFormProps = performanceFormSpy.mock.calls.at(-1)?.[0];
    act(() => {
      initialFormProps.handleChange('loadGenerator')({ target: { value: 'wrk2' } });
    });

    expect(performanceFormSpy).toHaveBeenLastCalledWith(
      expect.objectContaining({
        loadGenerator: 'wrk2',
      }),
    );

    fireEvent.click(screen.getByTestId('clear-btn'));

    expect(performanceFormSpy).toHaveBeenLastCalledWith(
      expect.objectContaining({
        url: '',
        loadGenerator: 'fortio',
        caCertificate: {},
        metadata: expect.objectContaining({
          ca_certificate: {},
        }),
      }),
    );

    const clearedFormProps = performanceFormSpy.mock.calls.at(-1)?.[0];
    act(() => {
      clearedFormProps.handleChange('url')({ target: { value: 'https://second.example.com' } });
    });

    fireEvent.click(screen.getByTestId('save-profile-btn'));

    await waitFor(() => {
      expect(savePerformanceProfileSpy).toHaveBeenCalledTimes(1);
    });

    expect(savePerformanceProfileSpy).toHaveBeenCalledWith({
      body: expect.objectContaining({
        endpoints: ['https://second.example.com'],
        loadGenerators: ['fortio'],
        metadata: expect.objectContaining({
          ca_certificate: { file: undefined, name: undefined },
        }),
      }),
    });
  });

  it.each([
    [
      'RTK Query 500 error',
      { status: 500, data: { message: 'database unavailable' } },
      'Failed to create performance profile: database unavailable',
    ],
    [
      'MeshKit error envelope',
      {
        status: 500,
        meshkit: {
          message: 'Unable to save profile',
          code: 'meshery-server-1002',
          suggestedRemediation: ['Retry the request'],
        },
      },
      'Failed to create performance profile: **Unable to save profile**\n\n*Try:*\n- Retry the request\n\n`meshery-server-1002`',
    ],
    [
      'standard JS Error',
      new Error('network failure'),
      'Failed to create performance profile: network failure',
    ],
    [
      'string rejection',
      'request timed out',
      'Failed to create performance profile: request timed out',
    ],
    ['error without message', { status: 500, data: {} }, 'Failed to create performance profile'],
    [
      'MeshKit envelope with a blank message',
      { status: 500, meshkit: { message: ' ', code: '' } },
      '**Failed to create performance profile**',
    ],
    [
      'MeshKit envelope with remediation but no message',
      {
        status: 500,
        meshkit: {
          message: '',
          code: 'meshery-server-1002',
          suggestedRemediation: ['Retry the request'],
        },
      },
      '**Failed to create performance profile**\n\n*Try:*\n- Retry the request\n\n`meshery-server-1002`',
    ],
  ])(
    'shows the reason from a %s in the toast when saving a profile fails',
    async (_label, err, expectedMessage) => {
      const consoleErrorSpy = vi.spyOn(console, 'error').mockImplementation(() => {});
      savePerformanceProfileSpy.mockReturnValueOnce({
        unwrap: () => Promise.reject(err),
      });

      try {
        render(<MesheryPerformanceComponent url="https://example.com" />);
        fireEvent.click(screen.getByTestId('save-profile-btn'));

        await waitFor(() => {
          expect(notifySpy).toHaveBeenCalledWith({
            message: expectedMessage,
            event_type: { type: 'error' },
          });
        });
      } finally {
        consoleErrorSpy.mockRestore();
      }
    },
  );
});
