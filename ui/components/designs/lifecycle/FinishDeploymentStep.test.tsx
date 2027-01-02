import React from 'react';
import { render, screen, fireEvent, act } from '@testing-library/react';
import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest';

const { Dummy, mockDispatch, mockOpenView } = vi.hoisted(() => ({
  Dummy: ({ children }: any) => <div>{children}</div>,
  mockDispatch: vi.fn(),
  mockOpenView: vi.fn(),
}));

vi.mock('@sistent/sistent', () => ({
  EventBus: class {
    on = vi.fn(() => ({ subscribe: vi.fn() }));
  },
  MESHERY_EXTENSION_EVENT: { DispatchToMesheryStore: 'DispatchToMesheryStore' },
  Box: Dummy,
  Typography: Dummy,
  ModalBody: Dummy,
  ModalFooter: Dummy,
  CustomizedStepper: Dummy,
  Button: ({ children, onClick }: any) => <button onClick={onClick}>{children}</button>,
  // Renders the raw markdown source so assertions can read errorText verbatim.
  BasicMarkdown: ({ content }: any) => <div data-testid="error-markdown">{content}</div>,
  ModalButtonPrimary: Dummy,
  ModalButtonSecondary: Dummy,
  styled: () => () => Dummy,
  useTheme: () => ({ palette: { background: { default: '#fff' } } }),
  useStepper: () => ({ activeStep: 0, steps: [] }),
  InfoIcon: () => <svg />,
  notificationColors: { info: {}, error: {}, warning: {}, success: {} },
  EnvironmentIcon: () => <svg />,
}));

vi.mock('./ValidateDesign', () => ({}));
vi.mock('./DryRun', () => ({}));
vi.mock('./SelectDeploymentTarget', () => ({ DeploymentTargetContext: React.createContext({}) }));
vi.mock('./finalizeDeployment', () => ({}));
vi.mock('machines/validator/designValidator', () => ({}));
vi.mock('../../environments/EnvironmentFormModal', () => ({}));
vi.mock('./common', () => ({
  Loading: ({ message }: any) => <div data-testid="loading-spinner">{message}</div>,
  DEPLOYMENT_TYPE: { DEPLOY: 'deploy', UNDEPLOY: 'undeploy' },
  CheckBoxField: () => <div />,
}));
vi.mock('./DeploymentSummary', () => ({
  DeploymentSummaryFormatter: ({ event }: any) => (
    <div data-testid="deployment-summary">{event.description}</div>
  ),
}));
vi.mock('@/utils/utils', () => ({
  openViewScopedToDesignInOperator: (...args: any[]) => mockOpenView(...args),
  useIsOperatorEnabled: () => false,
}));
vi.mock('next/router', () => ({ useRouter: () => ({ push: vi.fn() }) }));
vi.mock('react-redux', () => ({ useSelector: vi.fn(), useDispatch: () => mockDispatch }));
vi.mock('@/store/slices/events', () => ({
  default: (s = {}) => s,
  openNotificationCenter: (payload: any) => ({ type: 'events/openNotificationCenter', payload }),
}));
vi.mock('@/components/layout/NotificationCenter', () => ({
  NotificationCenterContext: React.createContext({ operationsCenterActorRef: null }),
}));

import { NotificationCenterContext } from '@/components/layout/NotificationCenter';
import {
  FinishDeploymentStep,
  DEPLOYMENT_EVENT_TIMEOUT_MS,
  EVENT_CLOCK_SKEW_TOLERANCE_MS,
  isStaleDeploymentEvent,
} from './DeployStepper';

describe('FinishDeploymentStep', () => {
  let eventCallback: ((event: any) => void) | null = null;
  const unsubscribeMock = vi.fn();
  const mockOperationsCenterActorRef = {
    on: vi.fn((_type: string, cb: any) => {
      eventCallback = cb;
      return { unsubscribe: unsubscribeMock };
    }),
  };

  const defaultProps = {
    design: { id: 'd-1', name: 'my-design' },
    perform_deployment: vi.fn().mockResolvedValue({}),
    deployment_type: 'deploy',
    autoOpenView: false,
  };

  const emit = (e: any) =>
    act(() => eventCallback?.({ data: { event: { action: 'deploy', ...e } } }));

  const renderWithContext = (props = {}, strict = false) => {
    const el = (p: any) => (
      <NotificationCenterContext.Provider
        value={{ operationsCenterActorRef: mockOperationsCenterActorRef } as any}
      >
        <FinishDeploymentStep {...defaultProps} {...p} />
      </NotificationCenterContext.Provider>
    );
    const content = el(props);
    const res = render(strict ? <React.StrictMode>{content}</React.StrictMode> : content);
    return { ...res, rerenderStep: (p = {}) => res.rerender(el(p)) };
  };

  beforeEach(() => {
    vi.clearAllMocks();
    eventCallback = null;
  });
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it('renders summary when event arrives before or after HTTP response resolves, and ignores other designs', async () => {
    let resolveHttp: any;
    const { unmount } = renderWithContext({
      perform_deployment: vi.fn(() => new Promise((res) => (resolveHttp = res))),
    });
    expect(screen.getByTestId('loading-spinner')).toBeInTheDocument();
    emit({ actedUpon: 'd-1', description: 'Early event' });
    expect(screen.getByTestId('deployment-summary')).toHaveTextContent('Early event');
    await act(async () => resolveHttp({}));
    expect(screen.getByTestId('deployment-summary')).toBeInTheDocument();
    unmount();

    renderWithContext();
    await act(async () => {});
    expect(screen.getByTestId('loading-spinner')).toBeInTheDocument();
    emit({ actedUpon: 'other', description: 'Other' });
    expect(screen.getByTestId('loading-spinner')).toBeInTheDocument();
    emit({ metadata: { designId: 'd-1' }, description: 'Late event' });
    expect(screen.getByTestId('deployment-summary')).toHaveTextContent('Late event');
  });

  const errData = { error: 'Failed to deploy design', code: 'meshery-server-1234' };
  it.each([
    [401, 'Auth', 'Your session has expired. Please log in again.', 'Log In', true],
    // A 403 is a signed-in user without permission, not an expired session.
    [403, 'Forbidden', 'Error 403: Forbidden', 'Retry', false],
    [500, errData, 'Error 500: Failed to deploy design', 'Retry', false],
    [
      'PARSER',
      '<html><body><h1>502 Bad Gateway</h1></body></html>',
      'Error 502: An unexpected error occurred.',
      'Retry',
      false,
    ],
    ['NO_FIELD', { code: '1' }, 'Error 500: An unexpected error occurred.', 'Retry', false],
    [0, 'Network fail', 'Network fail', 'Retry', false],
    [
      'FETCH_ERROR',
      'TypeError: Failed to fetch',
      'A network error occurred. Please check your connection and try again.',
      'Retry',
      false,
    ],
    [
      'TIMEOUT_ERROR',
      'AbortError: The operation was aborted.',
      'A network error occurred. Please check your connection and try again.',
      'Retry',
      false,
    ],
  ])('handles rejection: %s', async (code, data, exp, btn, isLogin) => {
    const err =
      code === 'PARSER'
        ? {
            status: 'PARSING_ERROR',
            originalStatus: 502,
            data,
            error: "SyntaxError: Unexpected token '<'",
          }
        : code === 'FETCH_ERROR' || code === 'TIMEOUT_ERROR'
          ? { status: code, error: data }
          : code === 0
            ? new Error(data as string)
            : { status: typeof code === 'number' ? code : 500, data };

    renderWithContext({ perform_deployment: vi.fn().mockRejectedValue(err) });
    expect(await screen.findByText(exp)).toBeInTheDocument();
    expect(screen.getByText(btn)).toBeInTheDocument();

    if (isLogin) {
      vi.stubGlobal('location', { host: 'localhost:3000', href: 'http://localhost:3000/' });
      fireEvent.click(screen.getByText('Log In'));
      expect(window.location.href).toBe('/user/login');
    } else {
      expect(screen.queryByText('Log In')).not.toBeInTheDocument();
      expect(screen.queryByText(/session has expired/i)).not.toBeInTheDocument();
    }
  });

  it('ignores a late event from an earlier attempt after Retry and shows the current one', async () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-11-12T10:00:00Z'));
    let calls = 0;
    const perform = vi.fn(() =>
      calls++ === 0
        ? Promise.reject({ status: 504, data: { error: 'Gateway Timeout' } })
        : new Promise(() => {}),
    );
    renderWithContext({ perform_deployment: perform });
    await act(async () => {});
    expect(screen.getByText('Error 504: Gateway Timeout')).toBeInTheDocument();

    vi.setSystemTime(new Date('2026-11-12T10:00:30Z'));
    fireEvent.click(screen.getByText('Retry'));
    expect(perform).toHaveBeenCalledTimes(2);

    // The server finished attempt 1 after the gateway gave up on it.
    emit({ actedUpon: 'd-1', description: 'Attempt 1', createdAt: '2026-11-12T10:00:20Z' });
    expect(screen.getByTestId('loading-spinner')).toBeInTheDocument();
    expect(screen.queryByTestId('deployment-summary')).not.toBeInTheDocument();

    emit({ actedUpon: 'd-1', description: 'Attempt 2', createdAt: '2026-11-12T10:00:31Z' });
    expect(screen.getByTestId('deployment-summary')).toHaveTextContent('Attempt 2');
  });

  it.each([
    ['created after the attempt started', '2026-11-12T10:00:01.000Z', false],
    ['created within the clock-skew allowance before it', '2026-11-12T09:59:58.500Z', false],
    ['created earlier than the clock-skew allowance', '2026-11-12T09:59:57.999Z', true],
    ['without createdAt', undefined, false],
    ['with an unparseable createdAt', 'not-a-date', false],
  ])('isStaleDeploymentEvent: an event %s', (_name, createdAt, stale) => {
    const attemptStartedAt = Date.parse('2026-11-12T10:00:00.000Z');
    expect(attemptStartedAt - EVENT_CLOCK_SKEW_TOLERANCE_MS).toBe(
      Date.parse('2026-11-12T09:59:58.000Z'),
    );
    expect(isStaleDeploymentEvent({ createdAt }, attemptStartedAt)).toBe(stale);
  });

  it('handles timeout: fires after rerender with new perform_deployment, opens notification center, and late event recovers', async () => {
    vi.useFakeTimers();
    const [p1, p2] = [vi.fn().mockResolvedValue({}), vi.fn()];
    const { rerenderStep } = renderWithContext({ perform_deployment: p1 });
    rerenderStep({ perform_deployment: p2 });
    await act(async () => {});

    act(() => vi.advanceTimersByTime(DEPLOYMENT_EVENT_TIMEOUT_MS));
    expect(screen.getByText(/Deployment status unknown/i)).toBeInTheDocument();
    expect(p1).toHaveBeenCalledTimes(1);
    expect(p2).not.toHaveBeenCalled();

    fireEvent.click(screen.getByText('Open Notification Center'));
    expect(mockDispatch).toHaveBeenCalledWith({
      type: 'events/openNotificationCenter',
      payload: {},
    });

    emit({ actedUpon: 'd-1', description: 'Arrived after timeout' });
    expect(screen.getByTestId('deployment-summary')).toHaveTextContent('Arrived after timeout');
  });

  it('clears timer and unsubscribes on unmount without state update', async () => {
    vi.useFakeTimers();
    const { unmount } = renderWithContext();
    await act(async () => {});
    unmount();
    expect(unsubscribeMock).toHaveBeenCalled();
    act(() => vi.advanceTimersByTime(DEPLOYMENT_EVENT_TIMEOUT_MS));
    expect(screen.queryByText(/Deployment status unknown/i)).not.toBeInTheDocument();
  });

  it('resets state, restarts timer and sends second request on Retry', async () => {
    let calls = 0;
    const perform = vi.fn(() =>
      calls++ === 0 ? Promise.reject({ status: 500, data: 'Failed' }) : new Promise(() => {}),
    );
    renderWithContext({ perform_deployment: perform });
    expect(await screen.findByText('Error 500: Failed')).toBeInTheDocument();

    fireEvent.click(screen.getByText('Retry'));
    expect(perform).toHaveBeenCalledTimes(2);
    expect(screen.getByTestId('loading-spinner')).toBeInTheDocument();
  });

  it('times only the wait for the event: a request slower than the timeout succeeds and then waits', async () => {
    vi.useFakeTimers();
    let resolveHttp: any;
    renderWithContext({
      perform_deployment: vi.fn(() => new Promise((res) => (resolveHttp = res))),
    });

    act(() => vi.advanceTimersByTime(DEPLOYMENT_EVENT_TIMEOUT_MS * 2));
    expect(screen.getByTestId('loading-spinner')).toBeInTheDocument();
    expect(screen.queryByText(/Deployment status unknown/i)).not.toBeInTheDocument();

    await act(async () => resolveHttp({}));
    act(() => vi.advanceTimersByTime(DEPLOYMENT_EVENT_TIMEOUT_MS - 1));
    expect(screen.getByTestId('loading-spinner')).toBeInTheDocument();
    act(() => vi.advanceTimersByTime(1));
    expect(screen.getByText(/Deployment status unknown/i)).toBeInTheDocument();
  });

  it('starts no timer when the event arrives before the response', async () => {
    vi.useFakeTimers();
    let resolveHttp: any;
    renderWithContext({
      perform_deployment: vi.fn(() => new Promise((res) => (resolveHttp = res))),
    });
    emit({ actedUpon: 'd-1', description: 'Early event' });
    await act(async () => resolveHttp({}));

    expect(vi.getTimerCount()).toBe(0);
    expect(screen.getByTestId('deployment-summary')).toHaveTextContent('Early event');
  });

  it('shows error and Retry when a request still in flight after the timeout rejects', async () => {
    vi.useFakeTimers();
    let rejectHttp: any;
    renderWithContext({
      perform_deployment: vi.fn(() => new Promise((_, rej) => (rejectHttp = rej))),
    });

    act(() => vi.advanceTimersByTime(DEPLOYMENT_EVENT_TIMEOUT_MS));
    expect(screen.getByTestId('loading-spinner')).toBeInTheDocument();

    await act(async () => {
      rejectHttp({ status: 504, data: { error: 'Gateway Timeout' } });
    });

    expect(screen.getByText('Error 504: Gateway Timeout')).toBeInTheDocument();
    expect(screen.getByText('Retry')).toBeInTheDocument();
    expect(screen.queryByText(/Deployment status unknown/i)).not.toBeInTheDocument();
  });

  it('calls new perform_deployment on Retry after rerender with error', async () => {
    const p1 = vi.fn().mockRejectedValue({ status: 500, data: { error: 'Initial fail' } });
    const p2 = vi.fn().mockReturnValue(new Promise(() => {}));
    const { rerenderStep } = renderWithContext({ perform_deployment: p1 });

    expect(await screen.findByText('Error 500: Initial fail')).toBeInTheDocument();
    rerenderStep({ perform_deployment: p2 });

    fireEvent.click(screen.getByText('Retry'));
    expect(p2).toHaveBeenCalledTimes(1);
    expect(p1).toHaveBeenCalledTimes(1);
  });

  it('sends exactly one request under React StrictMode and fires timeout after DEPLOYMENT_EVENT_TIMEOUT_MS', async () => {
    vi.useFakeTimers();
    const perform = vi.fn().mockResolvedValue({});
    renderWithContext({ perform_deployment: perform }, true);
    expect(perform).toHaveBeenCalledTimes(1);
    await act(async () => {});

    act(() => vi.advanceTimersByTime(DEPLOYMENT_EVENT_TIMEOUT_MS));
    expect(screen.getByText(/Deployment status unknown/i)).toBeInTheDocument();
  });

  it('handles auto-open: fires for deploy+Informational, skips for Warning/Error/undeploy', () => {
    const send = (severity: string, action = 'deploy') =>
      emit({ action, actedUpon: 'd-1', severity, metadata: { designName: 'd', designId: 'd-1' } });
    renderWithContext({ autoOpenView: true, deployment_type: 'deploy' });
    send('warning');
    send('error');
    expect(mockOpenView).not.toHaveBeenCalled();

    send('informational');
    expect(mockOpenView).toHaveBeenCalledWith('d', 'd-1', expect.anything());

    mockOpenView.mockClear();
    renderWithContext({ autoOpenView: true, deployment_type: 'undeploy' });
    send('success', 'undeploy');
    expect(mockOpenView).not.toHaveBeenCalled();
  });

  it.each([
    ['a design without an id', { name: 'unsaved' }],
    ['no design', undefined],
  ])('accepts no event for %s: stays loading, then times out', async (_name, design) => {
    vi.useFakeTimers();
    renderWithContext({ design });
    await act(async () => {});

    // Without the Boolean(design?.id) guard, undefined === undefined would match these.
    emit({ description: 'No identity' });
    emit({ actedUpon: undefined, metadata: {}, description: 'Undefined identity' });
    emit({ actedUpon: 'd-1', metadata: { designId: 'd-1' }, description: 'Some design' });
    expect(screen.getByTestId('loading-spinner')).toBeInTheDocument();
    expect(screen.queryByTestId('deployment-summary')).not.toBeInTheDocument();

    act(() => vi.advanceTimersByTime(DEPLOYMENT_EVENT_TIMEOUT_MS));
    expect(screen.getByText(/Deployment status unknown/i)).toBeInTheDocument();
    expect(screen.getByText('Open Notification Center')).toBeInTheDocument();

    emit({ description: 'Still no identity' });
    expect(screen.queryByTestId('deployment-summary')).not.toBeInTheDocument();
  });

  it('after a request failure ignores non-error events and lets a matching error event explain it, keeping Retry', async () => {
    renderWithContext({
      autoOpenView: true,
      perform_deployment: vi.fn().mockRejectedValue({ status: 500, data: { error: 'Boom' } }),
    });
    expect(await screen.findByText('Error 500: Boom')).toBeInTheDocument();
    expect(screen.getByText('Error deploying design')).toBeInTheDocument();

    for (const severity of ['informational', 'success', 'warning']) {
      emit({
        actedUpon: 'd-1',
        severity,
        description: `Ignored ${severity}`,
        metadata: { designId: 'd-1', designName: 'my-design' },
      });
      expect(screen.queryByTestId('deployment-summary')).not.toBeInTheDocument();
      expect(screen.getByText('Error 500: Boom')).toBeInTheDocument();
      expect(screen.getByText('Retry')).toBeInTheDocument();
    }
    expect(mockOpenView).not.toHaveBeenCalled();

    emit({ actedUpon: 'other', severity: 'error', description: 'Other design error' });
    expect(screen.queryByTestId('deployment-summary')).not.toBeInTheDocument();

    emit({ metadata: { designId: 'd-1' }, severity: 'error', description: 'Server error event' });
    expect(screen.getByTestId('deployment-summary')).toHaveTextContent('Server error event');
    expect(screen.queryByText('Error 500: Boom')).not.toBeInTheDocument();
    expect(screen.getByText('Retry')).toBeInTheDocument();
    expect(mockOpenView).not.toHaveBeenCalled();
  });

  it('keeps Retry under the summary when the server error event arrives before the rejection', async () => {
    let rejectHttp: any;
    const perform = vi.fn(() => new Promise((_, rej) => (rejectHttp = rej)));
    renderWithContext({ perform_deployment: perform });

    emit({ actedUpon: 'd-1', severity: 'error', description: 'Cluster unreachable' });
    expect(screen.getByTestId('deployment-summary')).toHaveTextContent('Cluster unreachable');
    expect(screen.queryByText('Retry')).not.toBeInTheDocument();

    await act(async () => rejectHttp({ status: 500, data: { error: 'Boom' } }));
    expect(screen.getByTestId('deployment-summary')).toHaveTextContent('Cluster unreachable');
    fireEvent.click(screen.getByText('Retry'));
    expect(perform).toHaveBeenCalledTimes(2);
  });

  it('accepts the first attempt event even when the server clock runs behind the browser', async () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-11-12T10:00:30Z'));
    renderWithContext({ autoOpenView: true });
    await act(async () => {});

    emit({
      actedUpon: 'd-1',
      severity: 'informational',
      description: 'Deployed',
      createdAt: '2026-11-12T10:00:00Z',
    });
    expect(screen.getByTestId('deployment-summary')).toHaveTextContent('Deployed');
    // The event's metadata lacks the identity, so the design's own is used.
    expect(mockOpenView).toHaveBeenCalledWith('my-design', 'd-1', expect.anything());
  });

  it('shows the text of a rejection that is a plain string', async () => {
    renderWithContext({
      perform_deployment: vi.fn().mockRejectedValue('No Kubernetes context selected'),
    });
    expect(await screen.findByText('No Kubernetes context selected')).toBeInTheDocument();
    expect(screen.getByText('Retry')).toBeInTheDocument();
  });

  const meshkit = {
    message: 'Unable to deploy design',
    code: 'meshery-server-1234',
    suggestedRemediation: ['Check the cluster connection', 'Retry the deployment'],
  };

  it('renders a MeshKit rejection as formatApiError markdown and keeps Retry', async () => {
    const perform = vi.fn().mockRejectedValue({
      status: 500,
      data: { error: 'raw body error', code: 'meshery-server-1234' },
      meshkit,
    });
    renderWithContext({ perform_deployment: perform });

    const markdown = await screen.findByTestId('error-markdown');
    expect(markdown.textContent).toBe(
      [
        '**Unable to deploy design**',
        '',
        '*Try:*',
        '- Check the cluster connection',
        '- Retry the deployment',
        '',
        '`meshery-server-1234`',
      ].join('\n'),
    );
    expect(screen.getByText('Error deploying design')).toBeInTheDocument();
    expect(screen.queryByText(/Error 500/)).not.toBeInTheDocument();
    expect(screen.getByText('Retry')).toBeInTheDocument();
    expect(screen.queryByText('Log In')).not.toBeInTheDocument();

    fireEvent.click(screen.getByText('Retry'));
    expect(perform).toHaveBeenCalledTimes(2);
  });

  it('uses the deployment type in the MeshKit fallback title when the message is blank', async () => {
    renderWithContext({
      deployment_type: 'undeploy',
      perform_deployment: vi
        .fn()
        .mockRejectedValue({ status: 500, data: {}, meshkit: { message: ' ' } }),
    });
    const markdown = await screen.findByTestId('error-markdown');
    expect(markdown.textContent).toBe('**Failed to undeploy design**');
    expect(screen.getByText('Error undeploying design')).toBeInTheDocument();
  });

  it('shows the session-expired text and Log In for a 401 MeshKit rejection', async () => {
    renderWithContext({
      perform_deployment: vi.fn().mockRejectedValue({ status: 401, data: {}, meshkit }),
    });
    expect(
      await screen.findByText('Your session has expired. Please log in again.'),
    ).toBeInTheDocument();
    expect(screen.getByText('Log In')).toBeInTheDocument();
    expect(screen.queryByText('Retry')).not.toBeInTheDocument();
    expect(screen.queryByText(/Unable to deploy design/)).not.toBeInTheDocument();
  });

  it('clears a stale summary on Retry after an event arrived and the request then failed', async () => {
    let calls = 0;
    let rejectFirst: any;
    const perform = vi.fn(() =>
      calls++ === 0 ? new Promise((_, rej) => (rejectFirst = rej)) : new Promise(() => {}),
    );
    renderWithContext({ perform_deployment: perform });

    emit({ actedUpon: 'd-1', severity: 'informational', description: 'Old event' });
    expect(screen.getByTestId('deployment-summary')).toHaveTextContent('Old event');

    await act(async () => rejectFirst({ status: 502, data: { error: 'Bad Gateway' } }));
    // A non-error event does not hide the request error.
    expect(screen.getByText('Error 502: Bad Gateway')).toBeInTheDocument();
    expect(screen.queryByTestId('deployment-summary')).not.toBeInTheDocument();

    fireEvent.click(screen.getByText('Retry'));
    expect(perform).toHaveBeenCalledTimes(2);
    expect(screen.getByTestId('loading-spinner')).toHaveTextContent('Deploying design');
    expect(screen.queryByTestId('deployment-summary')).not.toBeInTheDocument();
    expect(screen.queryByText('Error 502: Bad Gateway')).not.toBeInTheDocument();
  });
});
