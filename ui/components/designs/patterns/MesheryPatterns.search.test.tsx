import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

// Regression tests for issue #24810: Designs page must hydrate URL-backed
// search state (des_q) through useTableUrlState on initial Grid mount/refresh
// and preserve it when switching Table -> Grid.

const {
  getPatternsQuery,
  getMeshModels,
  routerPush,
  routerReplace,
  ROUTER_STATE,
  PATTERNS_QUERY_RESULT,
  REDUX_STATE,
} = vi.hoisted(() => {
  const routerPushMock = vi.fn();
  const state = {
    isReady: true,
    query: {} as Record<string, string>,
    pathname: '/configuration/designs',
    push: routerPushMock,
    replace: vi.fn(),
  };
  state.replace = vi.fn((url: { query?: Record<string, string> }) => {
    if (url?.query) {
      state.query = { ...url.query };
    }
  });
  return {
    getPatternsQuery: vi.fn(),
    getMeshModels: vi.fn(),
    routerPush: routerPushMock,
    routerReplace: state.replace,
    ROUTER_STATE: state,
    PATTERNS_QUERY_RESULT: {
      data: { patterns: [], totalCount: 0 },
      isLoading: false,
      refetch: () => {},
    },
    REDUX_STATE: { ui: { selectedK8sContexts: [], catalogVisibility: true, user: {} } },
  };
});

vi.mock('../../../api/meshmodel', () => ({ getMeshModels }));
vi.mock('../../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: vi.fn() }),
}));
vi.mock('@/rtk-query/design', () => {
  const mutation = () => [vi.fn()];
  return {
    useClonePatternMutation: mutation,
    useDeletePatternFileMutation: mutation,
    useDeletePatternMutation: mutation,
    useDeployPatternMutation: mutation,
    useGetPatternsQuery: (args: unknown) => {
      getPatternsQuery(args);
      return PATTERNS_QUERY_RESULT;
    },
    useImportDesignMutation: mutation,
    usePublishPatternMutation: mutation,
    useUndeployPatternMutation: mutation,
    useUnpublishPatternMutation: mutation,
    useUpdatePatternFileMutation: mutation,
    useUploadPatternFileMutation: mutation,
    useEvaluateRelationshipsMutation: mutation,
  };
});
vi.mock('@/rtk-query/user', () => ({ useGetProviderCapabilitiesQuery: () => ({ data: {} }) }));
vi.mock('@/utils/hooks/useColumnVisibilityPreference', () => {
  const visibility = {
    columnVisibility: {},
    setColumnVisibilityByUser: () => {},
    setColumnVisibilityByResponsive: () => {},
  };
  return { useColumnVisibilityPreference: () => visibility };
});
vi.mock('next/router', () => ({
  useRouter: () => ROUTER_STATE,
}));
vi.mock('react-redux', () => ({
  useSelector: (selector: (state: unknown) => unknown) => selector(REDUX_STATE),
  useDispatch: () => vi.fn(),
}));
vi.mock('@xstate/react', () => ({ useActorRef: () => ({}) }));
vi.mock('machines/validator/designValidator', () => ({ designValidationMachine: {} }));
vi.mock('@meshery/schemas/permissions', () => ({
  Keys: new Proxy({}, { get: () => ({ id: 'id', function: 'fn' }) }),
}));

vi.mock('./MesheryPatternGridView', () => ({
  default: () => <div data-testid="patterns-grid-view" />,
}));
vi.mock('./MesheryPatternsToolbar', () => ({
  default: ({ viewType, setViewType }: { viewType: string; setViewType: (v: string) => void }) => (
    <button
      type="button"
      data-testid="patterns-view-switch"
      data-view={viewType}
      onClick={() => setViewType(viewType === 'grid' ? 'table' : 'grid')}
    >
      {viewType}
    </button>
  ),
}));
vi.mock('./YAMLEditor', () => ({ default: () => null }));
vi.mock('../../general/PromptComponent', () => ({ default: React.forwardRef(() => null) }));
vi.mock('../../shared/LoadingState/LoadingComponent', () => ({ default: () => null }));
vi.mock('../../shared/Modal/Information/InfoModal', () => ({ default: () => null }));
vi.mock('../../general/error-404/index', () => ({ default: () => <div>no access</div> }));
vi.mock('../export/ExportDesignModal', () => ({ default: () => null }));
vi.mock('../ImportDesignModal', () => ({ ImportDesignModal: () => null }));
vi.mock('../PublishDesignModal', () => ({ PublishDesignModal: () => null }));
vi.mock('@/assets/icons/Pattern', () => ({ default: () => null }));
vi.mock('./MesheryPatterns.columns', () => ({
  buildPatternColumns: () => [],
  buildPatternsTableOptions: () => ({}),
  PATTERN_COL_VIEWS: [],
}));
vi.mock('./design-lifecycle-handlers', () => ({ buildDesignLifecycleHandlers: () => ({}) }));
vi.mock('../../../pages/_app', () => ({ mesheryExtensionRoute: '/' }));

vi.mock('@sistent/sistent', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@sistent/sistent')>();
  return {
    ...actual,
    ResponsiveDataTable: () => <div data-testid="patterns-table-view" />,
    useHasPermission: () => true,
  };
});

import MesheryPatterns from './MesheryPatterns';

describe('MesheryPatterns Grid search preservation', () => {
  beforeEach(() => {
    getPatternsQuery.mockReset();
    getMeshModels.mockReset().mockResolvedValue({ models: [] });
    routerPush.mockReset();
    routerReplace.mockClear();
    ROUTER_STATE.isReady = true;
    ROUTER_STATE.query = {};
  });

  it('hydrates des_q from the URL on initial Grid view mount without pushing history', async () => {
    ROUTER_STATE.query = { des_q: 'istio' };

    render(<MesheryPatterns />);

    await waitFor(() => expect(getMeshModels).toHaveBeenCalledTimes(1));
    expect(screen.getByTestId('patterns-grid-view')).toBeInTheDocument();
    expect(routerPush).not.toHaveBeenCalled();
    expect(routerReplace).not.toHaveBeenCalled();
    expect(ROUTER_STATE.query.des_q).toBe('istio');
    expect(getPatternsQuery).toHaveBeenCalledWith(expect.objectContaining({ search: 'istio' }));
  });

  it('preserves URL-hydrated des_q when switching from Table view back to Grid view', async () => {
    ROUTER_STATE.query = { view: 'table', des_q: 'istio' };

    render(<MesheryPatterns />);

    await waitFor(() => expect(getMeshModels).toHaveBeenCalledTimes(1));
    expect(screen.getByTestId('patterns-table-view')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('patterns-view-switch'));

    expect(screen.getByTestId('patterns-grid-view')).toBeInTheDocument();
    expect(routerReplace).toHaveBeenCalledTimes(1);
    expect(routerReplace).toHaveBeenCalledWith(
      {
        pathname: '/configuration/designs',
        query: { view: 'grid', des_q: 'istio' },
      },
      undefined,
      { shallow: true },
    );
    expect(ROUTER_STATE.query.des_q).toBe('istio');
    expect(getPatternsQuery).toHaveBeenLastCalledWith(expect.objectContaining({ search: 'istio' }));
  });

  it('hydrates view=table and des_q after static-export router readiness resolves', async () => {
    ROUTER_STATE.isReady = false;
    ROUTER_STATE.query = {};

    const { rerender } = render(<MesheryPatterns />);

    await waitFor(() => expect(getMeshModels).toHaveBeenCalledTimes(1));
    expect(screen.getByTestId('patterns-grid-view')).toBeInTheDocument();

    ROUTER_STATE.isReady = true;
    ROUTER_STATE.query = { view: 'table', des_q: 'istio' };
    rerender(<MesheryPatterns />);

    await waitFor(() => expect(screen.getByTestId('patterns-table-view')).toBeInTheDocument());
    expect(routerPush).not.toHaveBeenCalled();
    expect(routerReplace).not.toHaveBeenCalled();
    expect(getPatternsQuery).toHaveBeenLastCalledWith(expect.objectContaining({ search: 'istio' }));
  });

  it('syncs viewType on external query changes such as browser back/forward navigation', async () => {
    ROUTER_STATE.isReady = true;
    ROUTER_STATE.query = { view: 'table', des_q: 'istio' };

    const { rerender } = render(<MesheryPatterns />);

    await waitFor(() => expect(getMeshModels).toHaveBeenCalledTimes(1));
    expect(screen.getByTestId('patterns-table-view')).toBeInTheDocument();

    ROUTER_STATE.query = { des_q: 'istio' };
    rerender(<MesheryPatterns />);

    await waitFor(() => expect(screen.getByTestId('patterns-grid-view')).toBeInTheDocument());
    expect(getPatternsQuery).toHaveBeenLastCalledWith(expect.objectContaining({ search: 'istio' }));

    ROUTER_STATE.query = { view: 'table', des_q: 'istio' };
    rerender(<MesheryPatterns />);

    await waitFor(() => expect(screen.getByTestId('patterns-table-view')).toBeInTheDocument());
  });
});
