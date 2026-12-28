import React from 'react';
import { fireEvent, render, screen, act } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const { saveProfile } = vi.hoisted(() => ({ saveProfile: vi.fn() }));

vi.mock('react-redux', () => ({
  useDispatch: () => vi.fn(),
  useSelector: (selector: (state: unknown) => unknown) =>
    selector({ ui: { selectedK8sContexts: [], k8sConfig: {} } }),
}));
vi.mock('@/store/slices/mesheryUi', () => ({ updateProgress: vi.fn() }));
vi.mock('@/store/slices/prefTest', () => ({ updateLoadTest: vi.fn() }));
vi.mock('../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: vi.fn() }),
}));
vi.mock('@/rtk-query/user', () => ({
  useGetUserPrefWithContextQuery: () => ({ data: {}, isSuccess: true }),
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
vi.mock('../MesheryChart', () => ({ default: () => null }));
vi.mock('../../css/icons.styles', () => ({ iconMedium: {} }));
vi.mock('./PerformanceForm', () => ({ default: () => null }));
vi.mock('./PerformanceFormActions', () => ({
  default: ({ blockRunTest, onRunTest }: any) => (
    <button data-testid="run-test" disabled={blockRunTest} onClick={onRunTest}>
      Run Test
    </button>
  ),
}));
vi.mock('../load-test-timer-dialog', () => ({
  default: ({ onClose }: any) => (
    <div data-testid="timer">
      <button data-testid="hide-timer" onClick={onClose}>
        Hide timer
      </button>
    </div>
  ),
}));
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

beforeEach(() => {
  MockEventSource.instances = [];
  vi.stubGlobal('EventSource', MockEventSource);
});

describe('countdown timer of a saved profile', () => {
  it('shows the countdown timer as soon as Run Test is clicked, before any server event', () => {
    render(<MesheryPerformanceComponent url="https://example.com" performanceProfileID="p-1" />);
    expect(screen.queryByTestId('timer')).toBeNull();

    fireEvent.click(screen.getByTestId('run-test'));

    expect(MockEventSource.instances).toHaveLength(1);
    expect(screen.getByTestId('timer')).toBeInTheDocument();
  });

  it('keeps the test running when the timer is hidden, and shows the timer again on the next run', () => {
    render(<MesheryPerformanceComponent url="https://example.com" performanceProfileID="p-1" />);
    fireEvent.click(screen.getByTestId('run-test'));
    expect(MockEventSource.instances).toHaveLength(1);
    const stream = MockEventSource.instances[0];

    fireEvent.click(screen.getByTestId('hide-timer'));
    expect(screen.queryByTestId('timer')).toBeNull();
    expect(stream.closeCalls).toBe(0);
    expect(screen.getByTestId('run-test')).toBeDisabled();

    // A late server event must not bring back a timer the user has hidden.
    act(() => {
      stream.send({ status: 'info', message: 'starting' });
    });
    expect(screen.queryByTestId('timer')).toBeNull();

    act(() => {
      stream.send({ status: 'complete' });
    });
    expect(screen.getByTestId('run-test')).toBeEnabled();

    fireEvent.click(screen.getByTestId('run-test'));
    expect(MockEventSource.instances).toHaveLength(2);
    expect(screen.getByTestId('timer')).toBeInTheDocument();
  });

  it('does not start the timer when the run endpoint cannot run the duration', () => {
    const onRunStart = vi.fn();
    render(
      <MesheryPerformanceComponent
        url="https://example.com"
        t="1h30m"
        performanceProfileID="p-1"
        onRunStart={onRunStart}
      />,
    );
    fireEvent.click(screen.getByTestId('run-test'));

    expect(onRunStart).not.toHaveBeenCalled();
    expect(MockEventSource.instances).toHaveLength(0);
    expect(screen.queryByTestId('timer')).toBeNull();
  });

  it.each([
    ['completes without results', (stream: MockEventSource) => stream.send({ status: 'complete' })],
    ['disconnects', (stream: MockEventSource) => stream.onerror?.(new Event('error'))],
  ])('tells the host when a run starts and when it %s', (_name, endRun) => {
    const onRunStart = vi.fn();
    const onRunEnd = vi.fn();
    render(
      <MesheryPerformanceComponent
        url="https://example.com"
        t="45s"
        performanceProfileID="p-1"
        onRunStart={onRunStart}
        onRunEnd={onRunEnd}
      />,
    );
    fireEvent.click(screen.getByTestId('run-test'));
    expect(MockEventSource.instances).toHaveLength(1);
    expect(onRunStart).toHaveBeenCalledTimes(1);
    expect(onRunStart).toHaveBeenCalledWith(expect.objectContaining({ duration: '45s' }));
    expect(onRunEnd).not.toHaveBeenCalled();

    act(() => {
      endRun(MockEventSource.instances[0]);
    });
    expect(onRunEnd).toHaveBeenCalledTimes(1);
    expect(onRunEnd.mock.calls[0][0]).toBe(onRunStart.mock.calls[0][0]);
  });
});

describe('Run Test on a profile that is not saved yet', () => {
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
