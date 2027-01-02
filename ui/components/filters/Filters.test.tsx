import React from 'react';
import { render } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

const { notify, subscribe, unsubscribe } = vi.hoisted(() => ({
  notify: vi.fn(),
  subscribe: vi.fn(),
  unsubscribe: vi.fn(),
}));

vi.mock('@/graphql/queries/CatalogFilterQuery', () => ({ default: () => ({ subscribe }) }));
vi.mock('../../utils/hooks/useNotification', () => ({ useNotification: () => ({ notify }) }));
vi.mock('@/utils/hooks/useTableUrlState', () => ({
  useTableUrlState: () => ({
    tableState: { page: 0, pageSize: 10, sortOrder: '', search: '', filters: { vis: '' } },
    updateTableState: vi.fn(),
    setPageSize: vi.fn(),
  }),
}));
vi.mock('@/utils/hooks/useColumnVisibilityPreference', () => ({
  useColumnVisibilityPreference: () => ({
    columnVisibility: {},
    setColumnVisibilityByUser: vi.fn(),
    setColumnVisibilityByResponsive: vi.fn(),
  }),
}));
vi.mock('react-redux', async (importOriginal) => ({
  ...(await importOriginal<typeof import('react-redux')>()),
  useSelector: () => ({ user: {}, catalogVisibility: false }),
}));
vi.mock('@/rtk-query/filter', () => {
  const mutation = () => [vi.fn()];
  return {
    // Loading state keeps the render small; effects still run
    useGetFiltersQuery: () => ({ data: undefined, isLoading: true, refetch: vi.fn() }),
    useCloneFilterMutation: mutation,
    usePublishFilterMutation: mutation,
    useUnpublishFilterMutation: mutation,
    useDeleteFilterMutation: mutation,
    useUpdateFilterFileMutation: mutation,
    useUploadFilterFileMutation: mutation,
  };
});
vi.mock('@/rtk-query/user', () => ({
  useGetProviderCapabilitiesQuery: () => ({ data: undefined }),
}));
vi.mock('../shared/LoadingState/LoadingComponent', () => ({ default: () => null }));
vi.mock('../general/PromptComponent', () => ({ default: () => null }));
vi.mock('../general/ViewSwitch', () => ({ default: () => null }));
vi.mock('./FiltersGrid', () => ({ default: () => null }));
vi.mock('../shared/Modal/Information/InfoModal', () => ({ default: () => null }));
vi.mock('../general/error-404/index', () => ({ default: () => null }));
vi.mock('./YAMLEditor', () => ({ default: () => null }));
vi.mock('./ImportModal', () => ({ default: () => null }));
vi.mock('./PublishModal', () => ({ default: () => null }));
vi.mock('./Filters.columns', () => ({ buildFiltersColumns: () => [] }));
vi.mock('./Filters.tableOptions', () => ({ buildFiltersTableOptions: () => ({}) }));
vi.mock('@/assets/icons', () => ({ Publish: () => null }));
vi.mock('../../utils/utils', () => ({ modifyRJSFSchema: vi.fn() }));
vi.mock('../../api/meshmodel', () => ({ getMeshModels: vi.fn() }));
vi.mock('../../utils/dimension', () => ({ useWindowDimensions: () => ({ width: 1200 }) }));
vi.mock('../../utils/responsive-column', () => ({ updateVisibleColumns: () => ({}) }));
vi.mock('./Filters.fileActions', () => {
  const factory = () => vi.fn();
  return {
    createDeleteFilter: factory,
    createErrorHandler: factory,
    createFetchSchemaData: factory,
    createHandleClone: factory,
    createHandleDownload: factory,
    createHandleImportFilter: factory,
    createHandlePublish: factory,
    createHandleSubmit: factory,
    createHandleUnpublishModal: factory,
    createUploadHandler: factory,
  };
});

import MesheryFilters from './Filters';
import { EVENT_TYPES } from '../../lib/event-types';

describe('MesheryFilters catalog fetch', () => {
  afterEach(() => {
    vi.clearAllMocks();
    vi.restoreAllMocks();
  });

  it('reports a failed fetch without console.log', () => {
    subscribe.mockReturnValue({ unsubscribe });
    const log = vi.spyOn(console, 'log').mockImplementation(() => {});
    const error = vi.spyOn(console, 'error').mockImplementation(() => {});

    const { unmount } = render(<MesheryFilters />);
    const failure = new Error('boom');
    subscribe.mock.calls[0][0].error(failure);

    expect(error).toHaveBeenCalledWith('There was an error fetching Catalog Filter: ', failure);
    expect(notify).toHaveBeenCalledWith({
      message: 'Failed to fetch catalog filters',
      event_type: EVENT_TYPES.ERROR,
    });
    expect(log).not.toHaveBeenCalled();

    unmount();
    expect(unsubscribe).toHaveBeenCalled();
  });
});
