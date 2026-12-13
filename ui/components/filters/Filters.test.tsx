import React from 'react';
import { render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const {
  notify,
  getMeshModels,
  filtersQueryResult,
  capabilitiesQueryResult,
  TABLE_STATE,
  REDUX_STATE,
} = vi.hoisted(() => ({
  notify: vi.fn(),
  getMeshModels: vi.fn(),
  filtersQueryResult: {
    current: {
      data: { filters: [], totalCount: 0 } as any,
      isLoading: false,
      refetch: vi.fn(),
    },
  },
  capabilitiesQueryResult: {
    current: {
      data: undefined as any,
    },
  },
  TABLE_STATE: {
    tableState: {
      page: 0,
      pageSize: 10,
      sortOrder: '',
      search: '',
      filters: { vis: '' },
    },
    updateTableState: vi.fn(),
  },
  REDUX_STATE: { ui: { catalogVisibility: false, user: {} } },
}));

vi.mock('../../api/meshmodel', () => ({ getMeshModels }));
vi.mock('../../utils/hooks/useNotification', () => ({ useNotification: () => ({ notify }) }));
vi.mock('@/graphql/queries/CatalogFilterQuery', () => ({
  default: () => ({
    subscribe: () => ({ unsubscribe: vi.fn() }),
  }),
}));
vi.mock('@/rtk-query/filter', () => {
  const mutation = () => [vi.fn()];
  return {
    useGetFiltersQuery: () => filtersQueryResult.current,
    useCloneFilterMutation: mutation,
    usePublishFilterMutation: mutation,
    useUnpublishFilterMutation: mutation,
    useDeleteFilterMutation: mutation,
    useUpdateFilterFileMutation: mutation,
    useUploadFilterFileMutation: mutation,
  };
});
vi.mock('@/rtk-query/user', () => ({
  useGetProviderCapabilitiesQuery: () => capabilitiesQueryResult.current,
}));
vi.mock('@/utils/hooks/useTableUrlState', () => ({ useTableUrlState: () => TABLE_STATE }));
vi.mock('@/utils/hooks/useColumnVisibilityPreference', () => {
  const visibility = {
    columnVisibility: {},
    setColumnVisibilityByUser: vi.fn(),
    setColumnVisibilityByResponsive: vi.fn(),
  };
  return { useColumnVisibilityPreference: () => visibility };
});
vi.mock('react-redux', () => ({
  useSelector: (selector: (state: unknown) => unknown) => selector(REDUX_STATE),
  useDispatch: () => vi.fn(),
}));
vi.mock('@meshery/schemas/permissions', () => ({
  Keys: new Proxy({}, { get: () => ({ id: 'id', function: 'fn' }) }),
}));
vi.mock('./FiltersGrid', () => ({
  default: ({ filters }: any) => (
    <div data-testid="filters-grid" data-filters-count={String(filters?.length ?? -1)} />
  ),
}));
vi.mock('./YAMLEditor', () => ({ default: () => null }));
vi.mock('./ImportModal', () => ({ default: () => null }));
vi.mock('./PublishModal', () => ({ default: () => null }));
vi.mock('../general/PromptComponent', () => ({ default: React.forwardRef(() => null) }));
vi.mock('../general/ViewSwitch', () => ({ default: () => null }));
vi.mock('../shared/LoadingState/LoadingComponent', () => ({ default: () => null }));
vi.mock('../shared/Modal/Information/InfoModal', () => ({ default: () => null }));
vi.mock('../general/error-404/index', () => ({ default: () => <div>no access</div> }));
vi.mock('@/assets/icons', () => ({ Publish: () => null }));
vi.mock('./Filters.columns', () => ({ buildFiltersColumns: () => [] }));
vi.mock('./Filters.tableOptions', () => ({ buildFiltersTableOptions: () => ({}) }));
vi.mock('../../pages/_app', () => ({ mesheryExtensionRoute: '/' }));

vi.mock('@sistent/sistent', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@sistent/sistent')>();
  return {
    ...actual,
    CustomColumnVisibilityControl: () => null,
    ResponsiveDataTable: () => null,
    SearchBar: () => null,
    UniversalFilter: () => null,
    useHasPermission: () => true,
  };
});

import MesheryFilters from './Filters';

describe('MesheryFilters nullish filters handling', () => {
  beforeEach(() => {
    notify.mockReset();
    getMeshModels.mockReset();
    getMeshModels.mockResolvedValue({ models: [] });
    filtersQueryResult.current = {
      data: { filters: [], totalCount: 0 },
      isLoading: false,
      refetch: vi.fn(),
    };
    capabilitiesQueryResult.current = { data: undefined };
  });

  it('does not crash when filtersData.filters is null or undefined', async () => {
    filtersQueryResult.current = {
      data: { filters: null, totalCount: 0 },
      isLoading: false,
      refetch: vi.fn(),
    };

    const { rerender } = render(<MesheryFilters />);
    await waitFor(() =>
      expect(screen.getByTestId('filters-grid').getAttribute('data-filters-count')).toBe('0'),
    );

    filtersQueryResult.current = {
      data: { filters: undefined, totalCount: 0 },
      isLoading: false,
      refetch: vi.fn(),
    };
    rerender(<MesheryFilters />);

    await waitFor(() =>
      expect(screen.getByTestId('filters-grid').getAttribute('data-filters-count')).toBe('0'),
    );

    filtersQueryResult.current = {
      data: {
        filters: [{ id: 'f1', name: 'Sample Filter', visibility: 'private' }],
        totalCount: 1,
      },
      isLoading: false,
      refetch: vi.fn(),
    };
    rerender(<MesheryFilters />);

    await waitFor(() =>
      expect(screen.getByTestId('filters-grid').getAttribute('data-filters-count')).toBe('1'),
    );
  });
});
