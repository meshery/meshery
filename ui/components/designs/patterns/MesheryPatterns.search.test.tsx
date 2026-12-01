import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

// Regression tests for issue #24810: Designs page must preserve URL-backed search
// state (des_q) on initial Grid mount/refresh and when switching Table -> Grid.

const {
  getPatternsQuery,
  getMeshModels,
  updateTableState,
  routerPush,
  routerReplace,
  ROUTER_STATE,
  PATTERNS_QUERY_RESULT,
  TABLE_STATE,
  REDUX_STATE,
} = vi.hoisted(() => {
  const updateTableStateMock = vi.fn();
  const routerPushMock = vi.fn();
  const routerReplaceMock = vi.fn();
  return {
    getPatternsQuery: vi.fn(),
    getMeshModels: vi.fn(),
    updateTableState: updateTableStateMock,
    routerPush: routerPushMock,
    routerReplace: routerReplaceMock,
    ROUTER_STATE: {
      query: { des_q: 'istio' } as Record<string, string>,
      pathname: '/configuration/designs',
      push: routerPushMock,
      replace: routerReplaceMock,
    },
    PATTERNS_QUERY_RESULT: {
      data: { patterns: [], totalCount: 0 },
      isLoading: false,
      refetch: () => {},
    },
    TABLE_STATE: {
      tableState: {
        page: 0,
        pageSize: 10,
        sortOrder: 'updated_at desc',
        search: 'istio',
        filters: { vis: '' },
      },
      updateTableState: updateTableStateMock,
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
vi.mock('@/utils/hooks/useTableUrlState', () => ({ useTableUrlState: () => TABLE_STATE }));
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
    updateTableState.mockReset();
    routerPush.mockReset();
    routerReplace.mockReset();
    TABLE_STATE.tableState.search = 'istio';
  });

  it('preserves des_q search query on initial Grid view mount without pushing history', async () => {
    ROUTER_STATE.query = { des_q: 'istio' };

    render(<MesheryPatterns />);

    await waitFor(() => expect(getMeshModels).toHaveBeenCalledTimes(1));
    expect(screen.getByTestId('patterns-grid-view')).toBeInTheDocument();
    expect(updateTableState).not.toHaveBeenCalled();
    expect(routerPush).not.toHaveBeenCalled();
    expect(routerReplace).not.toHaveBeenCalled();
    expect(getPatternsQuery).toHaveBeenCalledWith(expect.objectContaining({ search: 'istio' }));
  });

  it('preserves active search query when switching from Table view back to Grid view', async () => {
    ROUTER_STATE.query = { view: 'table', des_q: 'istio' };

    render(<MesheryPatterns />);

    await waitFor(() => expect(getMeshModels).toHaveBeenCalledTimes(1));
    expect(screen.getByTestId('patterns-table-view')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('patterns-view-switch'));

    expect(screen.getByTestId('patterns-grid-view')).toBeInTheDocument();
    expect(updateTableState).not.toHaveBeenCalled();
    expect(routerReplace).toHaveBeenCalledWith(
      {
        pathname: '/configuration/designs',
        query: { view: 'grid', des_q: 'istio' },
      },
      undefined,
      { shallow: true },
    );
    expect(getPatternsQuery).toHaveBeenLastCalledWith(expect.objectContaining({ search: 'istio' }));
  });
});
