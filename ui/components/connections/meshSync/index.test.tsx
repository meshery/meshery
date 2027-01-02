import React from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import MeshSyncTable from './index';

const notify = vi.fn();
const refetchResources = vi.fn();
const refetchSummary = vi.fn();
const getK8sClusterIdsFromCtxId = vi.fn();
const useGetMeshSyncResourcesQuery = vi.fn();
const useGetMeshSyncResourceKindsQuery = vi.fn();
const getResponsiveColumnVisibility = vi.fn();
const getColumnValue = vi.fn();
let dataTableProps: any;
let searchBarProps: any;
let filterProps: any;
let visibilityControlProps: any;
let registerConnectionModalProps: any;
let statusSelectProps: any;
let windowWidth = 1200;

vi.mock('@sistent/sistent', () => ({
  Tooltip: ({ children }) => <div>{children}</div>,
  Grid2: ({ children }) => <div>{children}</div>,
  Box: ({ children }) => <div>{children}</div>,
  Typography: ({ children }) => <span>{children}</span>,
  FormControl: ({ children }) => <div>{children}</div>,
  MenuItem: ({ children }) => <div>{children}</div>,
  Table: ({ children }) => <div>{children}</div>,
  FormattedTime: ({ date }) => <span>{String(date)}</span>,
  CustomColumnVisibilityControl: (props) => {
    visibilityControlProps = props;
    return <div />;
  },
  ResponsiveDataTable: (props) => {
    dataTableProps = props;
    return <div data-testid="mesh-sync-table" />;
  },
  SearchBar: (props) => {
    searchBarProps = props;
    return <div />;
  },
  UniversalFilter: (props) => {
    filterProps = props;
    const { selectedFilters, setSelectedFilters, handleApplyFilter } = props;
    const apply = (patch: Record<string, string>) => {
      const next = { ...selectedFilters, ...patch };
      setSelectedFilters(next);
      handleApplyFilter(next);
    };
    return (
      <div data-testid="universal-filter">
        <button type="button" data-testid="apply-kind-pod" onClick={() => apply({ kind: 'Pod' })}>
          Apply Pod
        </button>
        <button type="button" data-testid="apply-kind-all" onClick={() => apply({ kind: 'All' })}>
          Apply kind All
        </button>
        <button
          type="button"
          data-testid="apply-model-core"
          onClick={() => apply({ model: 'core' })}
        >
          Apply model core
        </button>
        <button type="button" data-testid="apply-model-all" onClick={() => apply({ model: 'All' })}>
          Apply model All
        </button>
        <button
          type="button"
          data-testid="apply-namespace-default"
          onClick={() => apply({ namespace: 'default' })}
        >
          Apply namespace default
        </button>
        <button
          type="button"
          data-testid="apply-namespace-all"
          onClick={() => apply({ namespace: 'All' })}
        >
          Apply namespace All
        </button>
      </div>
    );
  },
  TableCell: ({ children }) => <div>{children}</div>,
  TableRow: ({ children }) => <div>{children}</div>,
  styled: (Component) => () => {
    const StyledComponent = ({ children, ...props }) => (
      <Component {...props}>{children}</Component>
    );
    StyledComponent.displayName = 'StyledSistentMock';
    return StyledComponent;
  },
  accentGrey: 'gray',
  IconButton: ({ children, ...props }) => (
    <button type="button" {...props}>
      {children}
    </button>
  ),
  CachedIcon: () => <svg />,
  CircularProgress: () => <span data-testid="refresh-spinner" />,
  DataTableToolbar: ({ secondaryActions, search, filter, columnVisibility }) => (
    <div data-testid="datatable-toolbar">
      {secondaryActions}
      {search}
      {filter}
      {columnVisibility}
    </div>
  ),
}));

vi.mock('../../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify }),
}));

vi.mock('../../../utils/multi-ctx', () => ({
  getK8sClusterIdsFromCtxId: (...args) => getK8sClusterIdsFromCtxId(...args),
}));

vi.mock('@/rtk-query/meshsync', () => ({
  useGetMeshSyncResourceKindsQuery: (...args) => useGetMeshSyncResourceKindsQuery(...args),
  useGetMeshSyncResourcesQuery: (...args) => useGetMeshSyncResourcesQuery(...args),
}));

vi.mock('../../../utils/dimension', () => ({
  useWindowDimensions: () => ({ width: windowWidth }),
}));

vi.mock('react-redux', () => ({
  useSelector: (selector) =>
    selector({
      ui: {
        k8sConfig: { currentContext: 'dev' },
        selectedK8sContexts: ['all'],
      },
    }),
}));

vi.mock('../metadata', () => ({
  MeshSyncDataFormatter: () => <div />,
}));

vi.mock('../common', () => ({
  DefaultTableCell: () => <div />,
  SortableTableCell: (props) => (
    <div data-testid={`sort-cell-${props.columnData?.name}`} onClick={props.onSort} />
  ),
}));

vi.mock('../../../utils/utils', () => ({
  JsonParse: (item) => (typeof item === 'string' ? JSON.parse(item || '{}') : item),
  camelcaseToSnakecase: (value) =>
    typeof value === 'string' ? value.replace(/([A-Z])/g, '_$1').toLowerCase() : value,
  getColumnValue: (...args) => getColumnValue(...args),
  getVisibilityColums: (columns) => columns.filter((col) => col.options?.display !== false),
}));

vi.mock('../../../utils/responsive-column', () => ({
  getResponsiveColumnVisibility: (...args) => getResponsiveColumnVisibility(...args),
}));

vi.mock('../RegisterConnectionModal', () => ({
  default: (props) => {
    registerConnectionModalProps = props;
    return <div />;
  },
}));

vi.mock('../ConnectionChip', () => ({
  ConnectionStateChip: () => <div />,
}));

vi.mock('../styles', () => ({
  ContentContainer: ({ children }) => <div>{children}</div>,
  ConnectionStyledSelect: ({ children, ...props }) => {
    statusSelectProps = props;
    return <div>{children}</div>;
  },
  InnerTableContainer: ({ children }) => <div>{children}</div>,
}));

vi.mock('./MeshSyncEmptyState', () => ({
  default: () => <div data-testid="mesh-sync-empty-state" />,
}));

describe('MeshSyncTable', () => {
  beforeEach(() => {
    dataTableProps = undefined;
    searchBarProps = undefined;
    filterProps = undefined;
    visibilityControlProps = undefined;
    registerConnectionModalProps = undefined;
    statusSelectProps = undefined;
    notify.mockReset();
    refetchResources.mockReset().mockResolvedValue({});
    refetchSummary.mockReset().mockResolvedValue({});
    getColumnValue.mockReset();
    getColumnValue.mockReturnValue(null);
    getK8sClusterIdsFromCtxId.mockReset();
    useGetMeshSyncResourcesQuery.mockReset();
    useGetMeshSyncResourceKindsQuery.mockReset();
    getResponsiveColumnVisibility.mockReset();
    windowWidth = 1200;

    getK8sClusterIdsFromCtxId.mockReturnValue(['cluster-a', 'cluster-b']);
    useGetMeshSyncResourcesQuery.mockReturnValue({
      data: {
        resources: [
          {
            id: 'resource-1',
            metadata: { name: 'pod-a', namespace: 'default', creationTimestamp: '2026-05-08' },
            apiVersion: 'v1',
            kind: 'Pod',
            model: 'core',
            cluster_id: 'cluster-a',
            pattern_resource: 'pattern-resource-1',
            status: 'discovered',
          },
        ],
        totalCount: 1,
      },
      isError: false,
      error: undefined,
      refetch: refetchResources,
    });
    useGetMeshSyncResourceKindsQuery.mockReturnValue({
      data: { kinds: [], namespaces: [] },
      refetch: refetchSummary,
    });
    getResponsiveColumnVisibility.mockImplementation((columnNames, _colViews, width) =>
      Object.fromEntries(
        columnNames.map((columnName) => [
          columnName,
          columnName === 'model' ? width >= 1000 : true,
        ]),
      ),
    );
  });

  it('passes stable cluster ids to both queries', () => {
    render(<MeshSyncTable />);

    expect(useGetMeshSyncResourcesQuery).toHaveBeenCalledWith(
      expect.objectContaining({
        clusterIds: JSON.stringify(['cluster-a', 'cluster-b']),
      }),
    );
    expect(useGetMeshSyncResourceKindsQuery).toHaveBeenCalledWith(
      expect.objectContaining({
        clusterIds: ['cluster-a', 'cluster-b'],
      }),
    );
  });

  it('reads and sorts the pattern resources column by the key the API sends', () => {
    render(<MeshSyncTable />);

    const { columns, data, options } = dataTableProps;
    const index = columns.findIndex(({ label }) => label === 'Pattern resources');
    expect(data[0][columns[index].name]).toBe('pattern-resource-1');
    // The visibility map is keyed by the same names.
    expect(dataTableProps.columnVisibility).toHaveProperty(columns[index].name);

    act(() => {
      options.onTableChange('sort', {
        activeColumn: index,
        announceText: 'Table now sorted by Pattern resources : descending',
      });
    });

    expect(useGetMeshSyncResourcesQuery).toHaveBeenLastCalledWith(
      expect.objectContaining({ order: 'pattern_resource desc' }),
    );
  });

  it('returns to the default Discovered At sort on the third header click', () => {
    render(<MeshSyncTable />);

    const index = dataTableProps.columns.findIndex(({ name }) => name === 'kind');
    const sortBy = (direction) =>
      act(() => {
        dataTableProps.options.onTableChange('sort', {
          activeColumn: index,
          announceText: `Table now sorted by Kind : ${direction}`,
        });
      });

    sortBy('ascending');
    expect(useGetMeshSyncResourcesQuery).toHaveBeenLastCalledWith(
      expect.objectContaining({ order: 'kind asc' }),
    );

    sortBy('descending');
    expect(useGetMeshSyncResourcesQuery).toHaveBeenLastCalledWith(
      expect.objectContaining({ order: 'kind desc' }),
    );

    // sortThirdClickReset columns announce "none" on the third click; the
    // table must return to the order it opens with (newest first).
    sortBy('none');
    expect(useGetMeshSyncResourcesQuery).toHaveBeenLastCalledWith(
      expect.objectContaining({ order: 'creation_timestamp desc' }),
    );
  });

  it('offers the pattern resources column in the column visibility menu', () => {
    render(<MeshSyncTable />);

    expect(visibilityControlProps.columns.map(({ label }) => label)).toContain('Pattern resources');
  });

  it('keeps the pattern resources column hidden until it is turned on', async () => {
    const { getResponsiveColumnVisibility: actual } = await vi.importActual<any>(
      '../../../utils/responsive-column',
    );
    getResponsiveColumnVisibility.mockImplementation(actual);

    render(<MeshSyncTable />);

    expect(dataTableProps.columnVisibility.pattern_resource).toBe(false);
  });

  it('resets to the first page when the search changes', () => {
    render(<MeshSyncTable />);

    act(() => {
      dataTableProps.options.onTableChange('changePage', { page: 2 });
    });
    expect(useGetMeshSyncResourcesQuery).toHaveBeenLastCalledWith(
      expect.objectContaining({ page: '2' }),
    );

    act(() => {
      searchBarProps.onSearch('cor');
    });

    expect(useGetMeshSyncResourcesQuery).toHaveBeenLastCalledWith(
      expect.objectContaining({ page: 0, search: 'cor' }),
    );
  });

  it('resets to the first page when rows per page changes', () => {
    render(<MeshSyncTable />);

    act(() => {
      dataTableProps.options.onTableChange('changePage', { page: 2 });
    });
    expect(useGetMeshSyncResourcesQuery).toHaveBeenLastCalledWith(
      expect.objectContaining({ page: '2' }),
    );

    // The datatable clamps its own page here; keeping page 2 with 25 rows
    // would ask for a page past the end and show an empty table.
    act(() => {
      dataTableProps.options.onTableChange('changeRowsPerPage', { rowsPerPage: 25, page: 0 });
    });

    expect(useGetMeshSyncResourcesQuery).toHaveBeenLastCalledWith(
      expect.objectContaining({ page: 0, pagesize: '25' }),
    );
  });

  it('resets to the first page when filters are applied', () => {
    render(<MeshSyncTable />);

    act(() => {
      dataTableProps.options.onTableChange('changePage', { page: 2 });
    });

    act(() => {
      filterProps.setSelectedFilters({ kind: 'Pod', model: 'All', namespace: 'All' });
    });
    act(() => {
      filterProps.handleApplyFilter();
    });

    expect(useGetMeshSyncResourcesQuery).toHaveBeenLastCalledWith(
      expect.objectContaining({ page: 0, kind: 'Pod' }),
    );
  });

  it('resets to the first page when the selected clusters change', () => {
    const { rerender } = render(<MeshSyncTable />);

    act(() => {
      dataTableProps.options.onTableChange('changePage', { page: 2 });
    });
    expect(useGetMeshSyncResourcesQuery).toHaveBeenLastCalledWith(
      expect.objectContaining({ page: '2' }),
    );

    getK8sClusterIdsFromCtxId.mockReturnValue(['cluster-c']);
    rerender(<MeshSyncTable />);

    expect(useGetMeshSyncResourcesQuery).toHaveBeenLastCalledWith(
      expect.objectContaining({
        page: 0,
        clusterIds: JSON.stringify(['cluster-c']),
      }),
    );
  });

  it('clears kind from the MeshSync query when kind is reset to All', async () => {
    const user = userEvent.setup();
    const { rerender } = render(<MeshSyncTable />);

    await user.click(screen.getByTestId('apply-kind-pod'));
    rerender(<MeshSyncTable />);

    await waitFor(() => {
      expect(useGetMeshSyncResourcesQuery).toHaveBeenLastCalledWith(
        expect.objectContaining({ kind: 'Pod' }),
      );
    });

    await user.click(screen.getByTestId('apply-kind-all'));
    rerender(<MeshSyncTable />);

    await waitFor(() => {
      expect(useGetMeshSyncResourcesQuery).toHaveBeenLastCalledWith(
        expect.objectContaining({ kind: null }),
      );
    });
  });

  it('clears model from the MeshSync query when model is reset to All', async () => {
    const user = userEvent.setup();
    const { rerender } = render(<MeshSyncTable />);

    await user.click(screen.getByTestId('apply-model-core'));
    rerender(<MeshSyncTable />);

    await waitFor(() => {
      expect(useGetMeshSyncResourcesQuery).toHaveBeenLastCalledWith(
        expect.objectContaining({ model: 'core' }),
      );
    });

    await user.click(screen.getByTestId('apply-model-all'));
    rerender(<MeshSyncTable />);

    await waitFor(() => {
      expect(useGetMeshSyncResourcesQuery).toHaveBeenLastCalledWith(
        expect.objectContaining({ model: null }),
      );
    });
  });

  it('clears namespace from the MeshSync query when namespace is reset to All', async () => {
    const user = userEvent.setup();
    const { rerender } = render(<MeshSyncTable />);

    await user.click(screen.getByTestId('apply-namespace-default'));
    rerender(<MeshSyncTable />);

    await waitFor(() => {
      expect(useGetMeshSyncResourcesQuery).toHaveBeenLastCalledWith(
        expect.objectContaining({ namespace: 'default' }),
      );
    });

    await user.click(screen.getByTestId('apply-namespace-all'));
    rerender(<MeshSyncTable />);

    await waitFor(() => {
      expect(useGetMeshSyncResourcesQuery).toHaveBeenLastCalledWith(
        expect.objectContaining({ namespace: null }),
      );
    });
  });

  it('notifies when fetching mesh sync resources fails', () => {
    useGetMeshSyncResourcesQuery.mockReturnValue({
      data: { resources: [], totalCount: 0 },
      isError: true,
      error: { data: 'MeshSync unavailable' },
    });

    render(<MeshSyncTable />);

    expect(notify).toHaveBeenNthCalledWith(
      1,
      expect.objectContaining({
        message: 'Error fetching MeshSync Resources',
        event_type: expect.objectContaining({ type: 'error' }),
        details: 'MeshSync unavailable',
      }),
    );
    expect(notify).toHaveBeenCalledTimes(1);
  });

  it('recomputes responsive column visibility when the window width changes', async () => {
    const { rerender } = render(<MeshSyncTable />);

    expect(dataTableProps.columnVisibility.model).toBe(true);

    windowWidth = 900;
    rerender(<MeshSyncTable />);

    await waitFor(() => {
      expect(dataTableProps.columnVisibility.model).toBe(false);
    });
  });

  it('resolves resourceID from the id column instead of the trailing metadata column when registering', () => {
    getColumnValue.mockImplementation((rowData, columnName, cols) => {
      const idx = cols.findIndex((col) => col?.name === columnName);
      return idx === -1 ? undefined : rowData[idx];
    });

    render(<MeshSyncTable />);

    const statusCol = dataTableProps.columns.find((col) => col.name === 'status');
    const rowData = dataTableProps.columns.map((col) => {
      if (col.name === 'id') return 'resource-uuid-123';
      if (col.name === 'metadata') return { name: 'pod-a', uid: 'k8s-uid' };
      if (col.name === 'component_metadata') {
        return {
          capabilities: [{ kind: 'action' }],
          connectionCapabilities: { connection: true, urls: ['http://10.0.0.1:9090'] },
          metadata: '{"host":"10.0.0.1"}',
        };
      }
      return null;
    });

    render(statusCol.options.customBodyRender('discovered', { rowData, rowIndex: 0 }));

    act(() => {
      statusSelectProps.onChange();
    });

    expect(registerConnectionModalProps.connectionData).toEqual({
      capabilities: { connection: true, urls: ['http://10.0.0.1:9090'] },
      metadata: { host: '10.0.0.1' },
      resourceID: 'resource-uuid-123',
    });
  });

  it('enables the status dropdown only for resources MeshSync marked as connectable', () => {
    const registryCapabilities = [{ kind: 'action' }];
    render(<MeshSyncTable />);
    const statusCol = dataTableProps.columns.find((col) => col.name === 'status');

    getColumnValue.mockReturnValue({
      capabilities: registryCapabilities,
      connectionCapabilities: { connection: true, urls: [] },
    });
    render(statusCol.options.customBodyRender('discovered', { rowData: [], rowIndex: 0 }));
    expect(statusSelectProps.disabled).toBe(false);

    getColumnValue.mockReturnValue({ capabilities: registryCapabilities });
    render(statusCol.options.customBodyRender('discovered', { rowData: [], rowIndex: 0 }));
    expect(statusSelectProps.disabled).toBe(true);
  });

  it('does not throw when componentMetadata is undefined during status onChange', () => {
    getColumnValue.mockImplementation((rowData, columnName, cols) => {
      const idx = cols.findIndex((col) => col?.name === columnName);
      return idx === -1 ? undefined : rowData[idx];
    });

    render(<MeshSyncTable />);

    const statusCol = dataTableProps.columns.find((col) => col.name === 'status');
    const rowData = dataTableProps.columns.map((col) =>
      col.name === 'id' ? 'resource-uuid-456' : undefined,
    );

    render(statusCol.options.customBodyRender('discovered', { rowData, rowIndex: 0 }));

    expect(() => {
      act(() => {
        statusSelectProps.onChange();
      });
    }).not.toThrow();

    expect(registerConnectionModalProps.connectionData).toEqual({
      capabilities: undefined,
      metadata: undefined,
      resourceID: 'resource-uuid-456',
    });
  });

  const resourcesResult = (ids, extra = {}) => ({
    data: { resources: ids.map((id) => ({ id, metadata: { name: id } })), totalCount: ids.length },
    isError: false,
    isFetching: false,
    refetch: refetchResources,
    ...extra,
  });
  const refreshButton = () => screen.getByRole('button', { name: 'Refresh resources' });

  it('refetches once on rapid clicks and resets the loading state', async () => {
    let resolve;
    refetchResources.mockReturnValue(new Promise((done) => (resolve = done)));
    render(<MeshSyncTable />);

    fireEvent.click(refreshButton());
    fireEvent.click(refreshButton());

    expect(refetchResources).toHaveBeenCalledTimes(1);
    expect(refetchSummary).toHaveBeenCalledTimes(1);
    expect(refreshButton()).toBeDisabled();
    expect(screen.getByTestId('refresh-spinner')).toBeInTheDocument();

    await act(async () => resolve({}));

    expect(refreshButton()).toBeEnabled();
    expect(screen.queryByTestId('refresh-spinner')).toBeNull();
  });

  it('keeps search, filters, sorting, column visibility and page across a refresh', async () => {
    render(<MeshSyncTable />);
    act(() => searchBarProps.onSearch('pod'));
    act(() => filterProps.setSelectedFilters({ kind: 'Pod', model: 'All', namespace: 'All' }));
    act(() => filterProps.handleApplyFilter());
    act(() => {
      const index = dataTableProps.columns.findIndex(({ name }) => name === 'kind');
      dataTableProps.options.onTableChange('sort', {
        activeColumn: index,
        announceText: 'Table now sorted by Kind : ascending',
      });
    });
    act(() => dataTableProps.options.onTableChange('changePage', { page: 2 }));
    act(() => visibilityControlProps.customToolsProps.setColumnVisibility({ kind: false }));
    const before = useGetMeshSyncResourcesQuery.mock.lastCall[0];

    await act(async () => fireEvent.click(refreshButton()));

    expect(useGetMeshSyncResourcesQuery.mock.lastCall[0]).toEqual(before);
    expect(dataTableProps.columnVisibility).toEqual({ kind: false });
  });

  it('shows new data and keeps the same resource expanded when rows shift', async () => {
    let result = resourcesResult(['a', 'b']);
    useGetMeshSyncResourcesQuery.mockImplementation(() => result);
    const { rerender } = render(<MeshSyncTable />);
    act(() => dataTableProps.options.onRowExpansionChange(null, [{ index: 1 }]));

    result = resourcesResult(['new', 'a', 'b']);
    rerender(<MeshSyncTable />);

    expect(dataTableProps.data.map(({ id }) => id)).toEqual(['new', 'a', 'b']);
    expect(dataTableProps.options.rowsExpanded).toEqual([2]);
  });

  it('steps back when a delete empties the current page', () => {
    let result = resourcesResult(['a']);
    useGetMeshSyncResourcesQuery.mockImplementation(() => result);
    const { rerender } = render(<MeshSyncTable />);
    act(() => dataTableProps.options.onTableChange('changePage', { page: 1 }));

    result = resourcesResult([], {
      currentData: { resources: [], totalCount: 10 },
    });
    rerender(<MeshSyncTable />);

    expect(useGetMeshSyncResourcesQuery).toHaveBeenLastCalledWith(
      expect.objectContaining({ page: 0 }),
    );
  });

  it('notifies and re-enables the button when the summary refetch fails', async () => {
    refetchSummary.mockResolvedValue({ isError: true, error: { data: 'boom' } });
    render(<MeshSyncTable />);

    await act(async () => fireEvent.click(refreshButton()));

    expect(notify).toHaveBeenCalledWith(expect.objectContaining({ details: 'boom' }));
    expect(refreshButton()).toBeEnabled();
  });

  it('maps API sort keys back to column names in options.sortOrder for nested metadata columns', () => {
    render(<MeshSyncTable />);

    // Initial sortOrder is 'creation_timestamp desc' -> must match 'metadata.creationTimestamp'
    expect(dataTableProps.options.sortOrder).toEqual({
      name: 'metadata.creationTimestamp',
      direction: 'desc',
    });

    const cases = [
      { label: 'Name', columnName: 'metadata.name', apiKey: 'name' },
      { label: 'Namespace', columnName: 'metadata.namespace', apiKey: 'namespace' },
      {
        label: 'Discovered At',
        columnName: 'metadata.creationTimestamp',
        apiKey: 'creation_timestamp',
      },
      { label: 'API version', columnName: 'apiVersion', apiKey: 'api_version' },
    ];

    for (const { label, columnName, apiKey } of cases) {
      const index = dataTableProps.columns.findIndex((col) => col.label === label);

      act(() => {
        dataTableProps.options.onTableChange('sort', {
          activeColumn: index,
          announceText: `Table now sorted by ${label} : ascending`,
        });
      });

      expect(useGetMeshSyncResourcesQuery).toHaveBeenLastCalledWith(
        expect.objectContaining({ order: `${apiKey} asc` }),
      );
      expect(dataTableProps.options.sortOrder).toEqual({
        name: columnName,
        direction: 'asc',
      });

      act(() => {
        dataTableProps.options.onTableChange('sort', {
          activeColumn: index,
          announceText: `Table now sorted by ${label} : descending`,
        });
      });

      expect(useGetMeshSyncResourcesQuery).toHaveBeenLastCalledWith(
        expect.objectContaining({ order: `${apiKey} desc` }),
      );
      expect(dataTableProps.options.sortOrder).toEqual({
        name: columnName,
        direction: 'desc',
      });

      const sortColumn = vi.fn();
      const column = dataTableProps.columns[index];
      const { unmount } = render(
        column.options.customHeadRender(
          { index, name: column.name, label: column.label },
          sortColumn,
          dataTableProps.options.sortOrder,
        ),
      );
      const sortCell = screen.getByTestId(`sort-cell-${columnName}`);
      expect(sortCell).toBeInTheDocument();
      fireEvent.click(sortCell);
      expect(sortColumn).toHaveBeenCalledWith(index);
      unmount();
    }
  });
});
