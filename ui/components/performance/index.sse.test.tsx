import React from 'react';
import { fireEvent, render, screen, act } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const {
  dispatch,
  notify,
  updateLoadTestSpy,
  getUserPrefQuerySpy,
  userPrefResult,
  chartProps,
  saveProfile,
} = vi.hoisted(() => ({
  saveProfile: vi.fn(),
  dispatch: vi.fn(),
  notify: vi.fn(),
  updateLoadTestSpy: vi.fn((payload) => ({ type: 'prefTest/updateLoadTest', payload })),
  getUserPrefQuerySpy: vi.fn(),
  userPrefResult: { data: {}, isSuccess: true },
  chartProps: { current: null as any },
}));

vi.mock('react-redux', () => ({
  useDispatch: () => dispatch,
  useSelector: (selector: (state: unknown) => unknown) =>
    selector({ ui: { selectedK8sContexts: [], k8sConfig: {} } }),
}));
vi.mock('@/store/slices/mesheryUi', () => ({ updateProgress: vi.fn() }));
vi.mock('@/store/slices/prefTest', () => ({ updateLoadTest: updateLoadTestSpy }));
vi.mock('../../utils/hooks/useNotification', () => ({ useNotification: () => ({ notify }) }));
vi.mock('@/rtk-query/user', () => ({
  useGetUserPrefWithContextQuery: (args: unknown, options: unknown) => {
    getUserPrefQuerySpy(args, options);
    return userPrefResult;
  },
}));
vi.mock('@/rtk-query/performance-profile', () => ({
  useSavePerformanceProfileMutation: () => [saveProfile],
}));
vi.mock('@/api/meshmodel', () => ({ getMeshModels: vi.fn().mockResolvedValue({ models: [] }) }));
vi.mock('../../rtk-query', () => ({ api: { util: { invalidateTags: vi.fn() } } }));
vi.mock('@meshery/schemas/permissions', () => ({
  Keys: new Proxy({}, { get: () => ({ id: 'id', function: 'fn' }) }),
}));
vi.mock('@/components/general/error-404/index', () => ({ default: () => null }));
vi.mock('@sistent/sistent', () => ({
  useHasPermission: () => true,
  Link: ({ children, ...rest }: any) => <a {...rest}>{children}</a>,
  Box: ({ children }: any) => <div>{children}</div>,
  IconButton: ({ children, ...props }: any) => <button {...props}>{children}</button>,
  Menu: () => null,
  MenuItem: () => null,
  Typography: ({ children, ...props }: any) => <div {...props}>{children}</div>,
  ModalBody: ({ children }: any) => <div>{children}</div>,
  ModalFooter: ({ children }: any) => <div>{children}</div>,
  NoSsr: ({ children }: any) => <>{children}</>,
}));
vi.mock('@/assets/icons', () => ({ ArrowBack: () => null, GetApp: () => null }));
vi.mock('../MesheryChart', () => ({
  default: (props: any) => {
    chartProps.current = props;
    return <div data-testid="meshery-chart" />;
  },
}));
vi.mock('../../css/icons.styles', () => ({ iconMedium: {} }));
vi.mock('./PerformanceForm', () => ({ default: () => null }));
vi.mock('./PerformanceFormActions', () => ({
  default: ({ blockRunTest, onRunTest, hasTestResult, onShowResults }: any) => (
    <div>
      <button data-testid="run-test" disabled={blockRunTest} onClick={onRunTest}>
        Run Test
      </button>
      {hasTestResult ? (
        <button data-testid="show-results" onClick={onShowResults}>
          Results
        </button>
      ) : null}
    </div>
  ),
}));
vi.mock('../load-test-timer-dialog', () => ({ default: () => <div data-testid="timer" /> }));
vi.mock('./style', () => ({ CenterTimer: ({ children }: any) => <div>{children}</div> }));

import MesheryPerformanceComponent from './index';

class MockEventSource {
  static instances: MockEventSource[] = [];
  onmessage: ((event: { data: string }) => void) | null = null;
  onerror: ((error: unknown) => void) | null = null;
  closeCalls = 0;

  constructor(public url: string) {
    MockEventSource.instances.push(this);
  }

  close() {
    this.closeCalls++;
  }

  send(data: unknown) {
    this.onmessage?.({ data: JSON.stringify(data) });
  }
}

describe('MesheryPerformanceComponent SSE completion lifecycle', () => {
  beforeEach(() => {
    MockEventSource.instances = [];
    vi.stubGlobal('EventSource', MockEventSource);
    dispatch.mockClear();
    notify.mockClear();
    updateLoadTestSpy.mockClear();
    getUserPrefQuerySpy.mockClear();
    chartProps.current = null;
  });

  it('keeps the run open through result and target-error events, then closes on complete', async () => {
    render(
      <MesheryPerformanceComponent
        url="http://target.example"
        t="1s"
        performanceProfileID="profile-id"
      />,
    );
    await act(async () => {
      await Promise.resolve();
    });

    fireEvent.click(screen.getByTestId('run-test'));
    const stream = MockEventSource.instances[0];
    expect(stream).toBeDefined();
    expect(screen.getByTestId('run-test')).toBeDisabled();

    const firstResult = { mesheryId: 'result-1', runnerResults: { StartTime: 'one' } };
    const secondResult = { mesheryId: 'result-2', runnerResults: { StartTime: 'two' } };
    act(() => stream.send({ status: 'success', result: firstResult }));
    expect(stream.closeCalls).toBe(0);
    expect(screen.getByTestId('run-test')).toBeDisabled();
    expect(screen.queryByTestId('meshery-chart')).not.toBeInTheDocument();

    act(() => stream.send({ status: 'error', message: 'one target failed' }));
    act(() => stream.send({ status: 'success', result: secondResult }));
    expect(stream.closeCalls).toBe(0);
    expect(screen.getByTestId('run-test')).toBeDisabled();
    expect(screen.queryByTestId('meshery-chart')).not.toBeInTheDocument();
    expect(updateLoadTestSpy).toHaveBeenCalledTimes(2);
    expect(updateLoadTestSpy.mock.calls[1][0].loadTest.result).toEqual(secondResult);
    expect(updateLoadTestSpy.mock.calls[1][0].loadTest).not.toHaveProperty('results');

    act(() => stream.send({ status: 'complete' }));
    expect(stream.closeCalls).toBe(1);
    expect(screen.getByTestId('meshery-chart')).toBeInTheDocument();
    expect(chartProps.current.rawdata).toBeUndefined();
    expect(chartProps.current.data).toEqual([
      firstResult.runnerResults,
      secondResult.runnerResults,
    ]);
    fireEvent.click(screen.getAllByRole('button')[0]);
    expect(screen.getByTestId('run-test')).toBeEnabled();
    expect(MockEventSource.instances).toHaveLength(1);

    act(() => stream.send({ status: 'success', result: firstResult }));
    act(() => stream.onerror?.(new Error('late transport error')));
    expect(updateLoadTestSpy).toHaveBeenCalledTimes(2);
    expect(stream.closeCalls).toBe(1);

    const errorCount = notify.mock.calls.filter(
      ([event]) => event.event_type?.type === 'error',
    ).length;
    fireEvent.click(screen.getByTestId('run-test'));
    const failedStream = MockEventSource.instances[1];

    act(() => failedStream.onerror?.(new Error('connection lost')));
    act(() => failedStream.onerror?.(new Error('connection lost again')));

    expect(failedStream.closeCalls).toBe(1);
    expect(screen.getByTestId('run-test')).toBeEnabled();
    expect(notify.mock.calls.filter(([event]) => event.event_type?.type === 'error')).toHaveLength(
      errorCount + 1,
    );
    expect(MockEventSource.instances).toHaveLength(2);
  });

  it('keeps streaming after the wizard closes on submit and hands over the results', async () => {
    const onRunComplete = vi.fn();
    const Wizard = () => {
      const [open, setOpen] = React.useState(true);
      return open ? (
        <MesheryPerformanceComponent
          url="http://target.example"
          t="1s"
          performanceProfileID="profile-id"
          closeModal={() => setOpen(false)}
          onRunComplete={onRunComplete}
        />
      ) : (
        <div data-testid="wizard-closed" />
      );
    };
    render(<Wizard />);
    await act(async () => {
      await Promise.resolve();
    });

    fireEvent.click(screen.getByTestId('run-test'));
    expect(screen.getByTestId('wizard-closed')).toBeInTheDocument();
    const stream = MockEventSource.instances[0];
    expect(stream).toBeDefined();
    expect(stream.closeCalls).toBe(0);

    const result = { mesheryId: 'result-1', runnerResults: { StartTime: 'one' } };
    act(() => stream.send({ status: 'success', result }));
    expect(updateLoadTestSpy).toHaveBeenCalledTimes(1);
    expect(updateLoadTestSpy.mock.calls[0][0].loadTest.result).toEqual(result);
    expect(stream.closeCalls).toBe(0);
    const secondResult = { mesheryId: 'result-2', runnerResults: { StartTime: 'two' } };
    act(() => stream.send({ status: 'success', result: secondResult }));
    expect(onRunComplete).not.toHaveBeenCalled();

    act(() => stream.send({ status: 'complete' }));
    expect(stream.closeCalls).toBe(1);
    expect(onRunComplete).toHaveBeenCalledTimes(1);
    expect(onRunComplete).toHaveBeenCalledWith([result, secondResult]);
  });

  it('closes the stream, re-enables Run Test, and notifies on malformed SSE JSON frame', async () => {
    render(
      <MesheryPerformanceComponent
        url="http://target.example"
        t="1s"
        performanceProfileID="profile-id"
      />,
    );
    await act(async () => {
      await Promise.resolve();
    });

    fireEvent.click(screen.getByTestId('run-test'));
    const stream = MockEventSource.instances[0];
    expect(stream).toBeDefined();
    expect(screen.getByTestId('run-test')).toBeDisabled();

    expect(() => {
      act(() => stream.onmessage?.({ data: 'not-valid-json' }));
    }).not.toThrow();

    expect(stream.closeCalls).toBe(1);
    expect(screen.getByTestId('run-test')).toBeEnabled();
    expect(notify.mock.calls.filter(([event]) => event.event_type?.type === 'error')).toHaveLength(
      1,
    );
  });

  it('ignores non-object JSON SSE frames without throwing or closing the stream', async () => {
    render(
      <MesheryPerformanceComponent
        url="http://target.example"
        t="1s"
        performanceProfileID="profile-id"
      />,
    );
    await act(async () => {
      await Promise.resolve();
    });

    fireEvent.click(screen.getByTestId('run-test'));
    const stream = MockEventSource.instances[0];
    expect(stream).toBeDefined();

    expect(() => {
      act(() => stream.onmessage?.({ data: 'null' }));
    }).not.toThrow();

    expect(stream.closeCalls).toBe(0);
    expect(screen.getByTestId('run-test')).toBeDisabled();
    expect(notify.mock.calls.filter(([event]) => event.event_type?.type === 'error')).toHaveLength(
      0,
    );
  });
});

describe('Run Test on a profile that is not saved yet', () => {
  beforeEach(() => {
    MockEventSource.instances = [];
    vi.stubGlobal('EventSource', MockEventSource);
  });

  const runNewProfile = () => {
    let settleSave!: { resolve: (value: unknown) => void; reject: (error: Error) => void };
    saveProfile.mockReturnValue({
      unwrap: () =>
        new Promise((resolve, reject) => {
          settleSave = { resolve, reject };
        }),
    });
    const onRunStart = vi.fn();
    const onRunEnd = vi.fn();
    render(
      <MesheryPerformanceComponent
        url="http://target.example"
        onRunStart={onRunStart}
        onRunEnd={onRunEnd}
      />,
    );
    fireEvent.click(screen.getByTestId('run-test'));
    return { onRunStart, onRunEnd, settleSave };
  };

  it('shows the timer while the profile is being saved, and starts the run once', async () => {
    const { onRunStart, onRunEnd, settleSave } = runNewProfile();
    expect(MockEventSource.instances).toHaveLength(0);
    expect(onRunStart).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId('timer')).toBeInTheDocument();
    expect(screen.getByTestId('run-test')).toBeDisabled();

    await act(async () => settleSave.resolve({ id: 'p-new', name: 'new' }));
    expect(MockEventSource.instances).toHaveLength(1);
    expect(onRunStart).toHaveBeenCalledTimes(1);
    expect(onRunEnd).not.toHaveBeenCalled();
  });

  it.each([
    ['fails', (save: any) => save.reject(new Error('save failed'))],
    ['returns nothing', (save: any) => save.resolve(null)],
  ])('closes the timer and unblocks Run Test when the save %s', async (_name, finish) => {
    const { onRunStart, onRunEnd, settleSave } = runNewProfile();

    await act(async () => finish(settleSave));
    expect(MockEventSource.instances).toHaveLength(0);
    expect(onRunEnd).toHaveBeenCalledTimes(1);
    expect(onRunEnd.mock.calls[0][0]).toBe(onRunStart.mock.calls[0][0]);
    expect(screen.queryByTestId('timer')).toBeNull();
    expect(screen.getByTestId('run-test')).toBeEnabled();
  });
});
