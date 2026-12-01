import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

// Regression tests for issue #24810: Filters page must preserve URL-backed search
// state (fil_q) on initial Grid mount/refresh and when switching Table -> Grid.

const {
  getFiltersQuery,
  getMeshModels,
  updateTableState,
  FILTERS_QUERY_RESULT,
  CAPABILITIES_RESULT,
  TABLE_STATE,
  REDUX_STATE,
} = vi.hoisted(() => {
  const updateTableStateMock = vi.fn();
  return {
    getFiltersQuery: vi.fn(),
    getMeshModels: vi.fn(),
    updateTableState: updateTableStateMock,
    FILTERS_QUERY_RESULT: {
      data: { filters: [], totalCount: 0 },
      isLoading: false,
      refetch: () => {},
    },
    CAPABILITIES_RESULT: { data: {} },
    TABLE_STATE: {
      tableState: {
        page: 0,
        pageSize: 10,
        sortOrder: 'updated_at desc',
        search: 'wasm',
        filters: { vis: '' },
      },
      updateTableState: updateTableStateMock,
    },
    REDUX_STATE: { ui: { catalogVisibility: true, user: {} } },
  };
});

vi.mock('../../api/meshmodel', () => ({ getMeshModels }));
vi.mock('../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: vi.fn() }),
}));
vi.mock('../../utils/dimension', () => ({ useWindowDimensions: () => ({ width: 1280 }) }));
vi.mock('@/utils/hooks/useTableUrlState', () => ({ useTableUrlState: () => TABLE_STATE }));
vi.mock('@/utils/hooks/useColumnVisibilityPreference', () => {
  const visibility = {
    columnVisibility: {},
    setColumnVisibilityByUser: () => {},
    setColumnVisibilityByResponsive: () => {},
  };
  return { useColumnVisibilityPreference: () => visibility };
});
vi.mock('@/rtk-query/filter', () => {
  const mutation = () => [vi.fn()];
  return {
    useGetFiltersQuery: (args: unknown) => {
      getFiltersQuery(args);
      return FILTERS_QUERY_RESULT;
    },
    useCloneFilterMutation: mutation,
    usePublishFilterMutation: mutation,
    useUnpublishFilterMutation: mutation,
    useDeleteFilterMutation: mutation,
    useUpdateFilterFileMutation: mutation,
    useUploadFilterFileMutation: mutation,
  };
});
vi.mock('@/rtk-query/user', () => ({ useGetProviderCapabilitiesQuery: () => CAPABILITIES_RESULT }));
vi.mock('@/utils/provider', () => ({ isLocalProvider: () => false }));
vi.mock('@/graphql/queries/CatalogFilterQuery', () => ({
  default: () => ({
    subscribe: () => ({ unsubscribe: () => {} }),
  }),
}));
vi.mock('react-redux', () => ({
  useSelector: (selector: (state: unknown) => unknown) => selector(REDUX_STATE),
}));
vi.mock('@meshery/schemas/permissions', () => ({
  Keys: new Proxy({}, { get: () => ({ id: 'id', function: 'fn' }) }),
}));
vi.mock('@/assets/icons', () => ({ Publish: () => null }));
vi.mock('../general/PromptComponent', () => ({ default: React.forwardRef(() => null) }));
vi.mock('../general/ViewSwitch', () => ({
  default: ({ view, changeView }: { view: string; changeView: (v: string) => void }) => (
    <button
      type="button"
      data-testid="filters-view-switch"
      data-view={view}
      onClick={() => changeView(view === 'grid' ? 'table' : 'grid')}
    >
      {view}
    </button>
  ),
}));
vi.mock('./FiltersGrid', () => ({
  default: () => <div data-testid="filters-grid-view" />,
}));
vi.mock('./Filters.styled', () => ({
  CreateButton: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  ViewSwitchButton: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  BtnText: ({ children }: { children: React.ReactNode }) => <span>{children}</span>,
}));
vi.mock('@/assets/styles/general/tool.styles', () => ({
  ToolWrapper: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
}));
vi.mock('../shared/Modal/Information/InfoModal', () => ({ default: () => null }));
vi.mock('../general/error-404/index', () => ({ default: () => <div>no access</div> }));
vi.mock('../shared/LoadingState/LoadingComponent', () => ({ default: () => null }));
vi.mock('./YAMLEditor', () => ({ default: () => null }));
vi.mock('./ImportModal', () => ({ default: () => null }));
vi.mock('./PublishModal', () => ({ default: () => null }));
vi.mock('./Filters.columns', () => ({ buildFiltersColumns: () => [] }));
vi.mock('./Filters.tableOptions', () => ({ buildFiltersTableOptions: () => ({}) }));
vi.mock('./Filters.constants', () => ({ COLUMN_VIEWS: {} }));
// utils/utils imports pages/_app, which pulls in JSX drawer icons (.js) that Vite won't parse.
vi.mock('../../pages/_app', () => ({ mesheryExtensionRoute: '/' }));

vi.mock('@sistent/sistent', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@sistent/sistent')>();
  return {
    ...actual,
    ResponsiveDataTable: () => <div data-testid="filters-table-view" />,
    CustomColumnVisibilityControl: () => null,
    UniversalFilter: () => null,
    SearchBar: () => null,
    Button: ({ children }: { children: React.ReactNode }) => <button>{children}</button>,
    useHasPermission: () => true,
  };
});

import MesheryFilters from './Filters';

describe('Filters Grid search preservation', () => {
  beforeEach(() => {
    getFiltersQuery.mockReset();
    getMeshModels.mockReset().mockResolvedValue({ models: [] });
    updateTableState.mockReset();
    TABLE_STATE.tableState.search = 'wasm';
  });

  it('preserves fil_q search query on initial Grid view mount', async () => {
    render(<MesheryFilters />);

    await waitFor(() => expect(getMeshModels).toHaveBeenCalledTimes(1));
    expect(screen.getByTestId('filters-grid-view')).toBeInTheDocument();
    expect(updateTableState).not.toHaveBeenCalled();
    expect(getFiltersQuery).toHaveBeenCalledWith(expect.objectContaining({ search: 'wasm' }));
  });

  it('preserves active search query when switching from Table view back to Grid view', async () => {
    render(<MesheryFilters />);

    await waitFor(() => expect(getMeshModels).toHaveBeenCalledTimes(1));
    expect(screen.getByTestId('filters-grid-view')).toBeInTheDocument();

    // Grid -> Table -> Grid
    fireEvent.click(screen.getByTestId('filters-view-switch'));
    expect(screen.getByTestId('filters-table-view')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('filters-view-switch'));
    expect(screen.getByTestId('filters-grid-view')).toBeInTheDocument();

    expect(updateTableState).not.toHaveBeenCalled();
    expect(getFiltersQuery).toHaveBeenLastCalledWith(expect.objectContaining({ search: 'wasm' }));
  });
});
