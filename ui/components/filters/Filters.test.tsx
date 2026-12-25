import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

// Regression tests for issue #24810: Filters page must hydrate URL-backed
// search state (fil_q) through useTableUrlState on initial Grid mount/refresh
// and preserve it when switching Table -> Grid.

const {
  getFiltersQuery,
  getMeshModels,
  routerPush,
  routerReplace,
  ROUTER_STATE,
  FILTERS_QUERY_RESULT,
  CAPABILITIES_RESULT,
  REDUX_STATE,
} = vi.hoisted(() => {
  const routerPushMock = vi.fn();
  const state = {
    isReady: true,
    query: {} as Record<string, string>,
    pathname: '/configuration/filters',
    push: routerPushMock,
    replace: vi.fn(),
  };
  state.replace = vi.fn((url: { query?: Record<string, string> }) => {
    if (url?.query) {
      state.query = { ...url.query };
    }
  });
  return {
    getFiltersQuery: vi.fn(),
    getMeshModels: vi.fn(),
    routerPush: routerPushMock,
    routerReplace: state.replace,
    ROUTER_STATE: state,
    FILTERS_QUERY_RESULT: {
      data: { filters: [], totalCount: 0 },
      isLoading: false,
      refetch: () => {},
    },
    CAPABILITIES_RESULT: { data: {} },
    REDUX_STATE: { ui: { catalogVisibility: true, user: {} } },
  };
});

vi.mock('next/router', () => ({
  useRouter: () => ROUTER_STATE,
}));
vi.mock('../../api/meshmodel', () => ({ getMeshModels }));
vi.mock('../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: vi.fn() }),
}));
vi.mock('../../utils/dimension', () => ({ useWindowDimensions: () => ({ width: 1280 }) }));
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
    routerPush.mockReset();
    routerReplace.mockClear();
    ROUTER_STATE.isReady = true;
    ROUTER_STATE.query = {};
  });

  it('hydrates fil_q from the URL on initial Grid view mount without pushing history', async () => {
    ROUTER_STATE.query = { fil_q: 'wasm' };

    render(<MesheryFilters />);

    await waitFor(() => expect(getMeshModels).toHaveBeenCalledTimes(1));
    expect(screen.getByTestId('filters-grid-view')).toBeInTheDocument();
    expect(routerPush).not.toHaveBeenCalled();
    expect(routerReplace).not.toHaveBeenCalled();
    expect(ROUTER_STATE.query.fil_q).toBe('wasm');
    expect(getFiltersQuery).toHaveBeenCalledWith(expect.objectContaining({ search: 'wasm' }));
  });

  it('preserves URL-hydrated fil_q when switching from Table view back to Grid view', async () => {
    ROUTER_STATE.query = { view: 'table', fil_q: 'wasm' };

    render(<MesheryFilters />);

    await waitFor(() => expect(getMeshModels).toHaveBeenCalledTimes(1));
    expect(screen.getByTestId('filters-table-view')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('filters-view-switch'));

    expect(screen.getByTestId('filters-grid-view')).toBeInTheDocument();
    expect(routerReplace).toHaveBeenCalledTimes(1);
    expect(routerReplace).toHaveBeenCalledWith(
      {
        pathname: '/configuration/filters',
        query: { view: 'grid', fil_q: 'wasm' },
      },
      undefined,
      { shallow: true },
    );
    expect(ROUTER_STATE.query.fil_q).toBe('wasm');
    expect(getFiltersQuery).toHaveBeenLastCalledWith(expect.objectContaining({ search: 'wasm' }));
  });

  it('hydrates view=table and fil_q after static-export router readiness resolves', async () => {
    ROUTER_STATE.isReady = false;
    ROUTER_STATE.query = {};

    const { rerender } = render(<MesheryFilters />);

    await waitFor(() => expect(getMeshModels).toHaveBeenCalledTimes(1));
    expect(screen.getByTestId('filters-grid-view')).toBeInTheDocument();

    ROUTER_STATE.isReady = true;
    ROUTER_STATE.query = { view: 'table', fil_q: 'wasm' };
    rerender(<MesheryFilters />);

    await waitFor(() => expect(screen.getByTestId('filters-table-view')).toBeInTheDocument());
    expect(routerPush).not.toHaveBeenCalled();
    expect(routerReplace).not.toHaveBeenCalled();
    expect(getFiltersQuery).toHaveBeenLastCalledWith(expect.objectContaining({ search: 'wasm' }));
  });

  it('syncs viewType on external query changes such as browser back/forward navigation', async () => {
    ROUTER_STATE.isReady = true;
    ROUTER_STATE.query = { view: 'table', fil_q: 'wasm' };

    const { rerender } = render(<MesheryFilters />);

    await waitFor(() => expect(getMeshModels).toHaveBeenCalledTimes(1));
    expect(screen.getByTestId('filters-table-view')).toBeInTheDocument();

    ROUTER_STATE.query = { fil_q: 'wasm' };
    rerender(<MesheryFilters />);

    await waitFor(() => expect(screen.getByTestId('filters-grid-view')).toBeInTheDocument());
    expect(getFiltersQuery).toHaveBeenLastCalledWith(expect.objectContaining({ search: 'wasm' }));

    ROUTER_STATE.query = { view: 'table', fil_q: 'wasm' };
    rerender(<MesheryFilters />);

    await waitFor(() => expect(screen.getByTestId('filters-table-view')).toBeInTheDocument());
  });
});
