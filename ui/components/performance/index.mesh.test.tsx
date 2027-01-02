import React from 'react';
import { fireEvent, render, screen, act } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const { dispatch, notify, updateLoadTestSpy, getUserPrefQuerySpy, userPrefResult, chartProps } =
  vi.hoisted(() => ({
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
  useSavePerformanceProfileMutation: () => [vi.fn()],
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
// The form only exposes the service mesh select: pick a mesh by name.
vi.mock('./PerformanceForm', () => ({
  default: ({ handleChange }: any) => (
    <>
      <button
        data-testid="pick-istio"
        onClick={() => handleChange('meshName')({ target: { value: 'istio' } })}
      />
      <button
        data-testid="pick-none"
        onClick={() => handleChange('meshName')({ target: { value: 'None' } })}
      />
    </>
  ),
}));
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
vi.mock('../load-test-timer-dialog', () => ({ default: () => null }));
vi.mock('./style', () => ({ CenterTimer: ({ children }: any) => <div>{children}</div> }));

import MesheryPerformanceComponent from './index';

class MockEventSource {
  static instances: MockEventSource[] = [];
  onmessage: ((event: { data: string }) => void) | null = null;
  onerror: ((error: unknown) => void) | null = null;

  constructor(public url: string) {
    MockEventSource.instances.push(this);
  }

  close() {}
}

// The mesh the run request names, as the server stores it on the result.
const runMesh = () => {
  const stream = MockEventSource.instances[0];
  expect(stream).toBeDefined();
  return new URL(stream.url, 'http://localhost').searchParams.get('mesh');
};

const renderTest = async (props: Record<string, unknown> = {}) => {
  render(
    <MesheryPerformanceComponent
      url="http://target.example"
      t="1s"
      performanceProfileID="profile-id"
      {...props}
    />,
  );
  await act(async () => {
    await Promise.resolve();
  });
};

describe('MesheryPerformanceComponent run mesh', () => {
  beforeEach(() => {
    MockEventSource.instances = [];
    vi.stubGlobal('EventSource', MockEventSource);
  });

  it('sends the service mesh picked for a new test', async () => {
    await renderTest();

    fireEvent.click(screen.getByTestId('pick-istio'));
    fireEvent.click(screen.getByTestId('run-test'));

    expect(runMesh()).toBe('istio');
  });

  it('sends no mesh when None is picked on a profile that had one', async () => {
    await renderTest({ meshName: 'linkerd' });

    fireEvent.click(screen.getByTestId('pick-none'));
    fireEvent.click(screen.getByTestId('run-test'));

    expect(runMesh()).toBe('');
  });

  it("sends the profile's service mesh when it is kept", async () => {
    await renderTest({ meshName: 'linkerd' });

    fireEvent.click(screen.getByTestId('run-test'));

    expect(runMesh()).toBe('linkerd');
  });

  it('sends no mesh when none is picked', async () => {
    await renderTest();

    fireEvent.click(screen.getByTestId('run-test'));

    expect(runMesh()).toBe('');
  });
});
