import React from 'react';
import { act, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const {
  getUserPrefQuerySpy,
  canSpy,
  fetchControlPlanesSpy,
  performanceFormSpy,
  USER_PREF_RESULT,
  REDUX_STATE,
} = vi.hoisted(() => ({
  getUserPrefQuerySpy: vi.fn(),
  canSpy: vi.fn(() => true),
  fetchControlPlanesSpy: vi.fn(() => ({ subscribe: vi.fn() })),
  performanceFormSpy: vi.fn(),
  USER_PREF_RESULT: { data: {}, isSuccess: true },
  REDUX_STATE: {
    ui: {
      selectedK8sContexts: [] as string[],
      k8sConfig: {} as { clusterConfigured?: boolean },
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
  useNotification: () => ({ notify: vi.fn() }),
}));

vi.mock('../../utils/multi-ctx', () => ({
  getK8sClusterIdsFromCtxId: vi.fn(() => ['cluster-1']),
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
  useSavePerformanceProfileMutation: () => [vi.fn()],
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
vi.mock('./PerformanceFormActions', () => ({ default: () => null }));
vi.mock('./PerformanceTestResults', () => ({ default: () => null }));
vi.mock('../load-test-timer-dialog', () => ({ default: () => null }));
vi.mock('./style', () => ({ CenterTimer: ({ children }: any) => <div>{children}</div> }));

import { getMeshModels } from '@/api/meshmodel';
import MesheryPerformanceComponent from './index';

describe('MesheryPerformanceComponent permission and query skipping', () => {
  beforeEach(() => {
    canSpy.mockReturnValue(true);
    REDUX_STATE.ui.k8sConfig = {};
    REDUX_STATE.ui.selectedK8sContexts = [];
    getUserPrefQuerySpy.mockClear();
    fetchControlPlanesSpy.mockReset();
    fetchControlPlanesSpy.mockReturnValue({ subscribe: vi.fn() });
    performanceFormSpy.mockClear();
    vi.mocked(getMeshModels).mockClear();
    vi.mocked(getMeshModels).mockResolvedValue({ models: [] });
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
  });

  it('populates selectedMesh from control planes and meshModels from meshmodel API', async () => {
    REDUX_STATE.ui.k8sConfig = { clusterConfigured: true };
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

    REDUX_STATE.ui.k8sConfig = { clusterConfigured: true };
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
      expect(performanceFormSpy).toHaveBeenLastCalledWith(
        expect.objectContaining({
          selectedMesh: 'linkerd',
        }),
      );
    });

    unmount();
    expect(unsubscribeSpy).toHaveBeenCalledTimes(1);
  });
});
