import React from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { Keys } from '@meshery/schemas/permissions';
import ConnectionTable from './ConnectionTable';

const notify = vi.fn();
const push = vi.fn();
const replace = vi.fn();
const ping = vi.fn();
const pingGrafana = vi.fn();
const pingPrometheus = vi.fn();
const modalShow = vi.fn();
const updateConnectionByIdMutator = vi.fn();
const addConnectionToEnvironmentMutator = vi.fn();
const removeConnectionFromEnvironmentMutator = vi.fn();
const saveEnvironmentMutator = vi.fn();
const refetchConnections = vi.fn();
const getConnectionsQuery = vi.fn();
const getEnvironmentsQuery = vi.fn();
const permissionOverrides = new Map<string, boolean>();
const useHasPermissionMock = vi.fn(
  (key?: { id?: string }) => permissionOverrides.get(key?.id ?? '') ?? true,
);
const updateVisibleColumns = vi.fn();
let dataTableProps: any;
let windowWidth = 1280;

const router = {
  pathname: '/management/connections',
  query: {} as Record<string, unknown>,
  push,
  replace,
};

vi.mock('next/router', () => ({
  useRouter: () => router,
}));

vi.mock('@sistent/sistent', () => ({
  CustomTooltip: ({ children, title }) => (
    <div data-testid="custom-tooltip" data-title={String(title)}>
      {children}
    </div>
  ),
  // Same helpers FormattedTime uses; identity stubs keep cell tests deterministic.
  getRelativeTime: (date: string) => `rel(${date})`,
  getFullFormattedTime: (date: string) => `full(${date})`,
  CustomColumnVisibilityControl: () => <div data-testid="column-visibility-control" />,
  SearchBar: () => <div data-testid="search-bar" />,
  UniversalFilter: () => <div data-testid="universal-filter" />,

  DataTableToolbar: ({
    primaryActions,
    search,
    filter,
    columnVisibility,
  }: {
    primaryActions?: React.ReactNode;
    search?: React.ReactNode;
    filter?: React.ReactNode;
    columnVisibility?: React.ReactNode;
  }) => (
    <div data-testid="data-table-toolbar">
      {primaryActions}
      {search}
      {filter}
      {columnVisibility}
    </div>
  ),
  ResponsiveDataTable: (props) => {
    dataTableProps = props;
    return <div data-testid="responsive-data-table" />;
  },
  MenuItem: ({ children }) => <div>{children}</div>,
  Box: ({ children }) => <div>{children}</div>,
  SyncAltIcon: () => <svg data-testid="sync-alt-icon" />,
  SettingsIcon: () => <svg data-testid="settings-icon" />,
  CopyLinkIcon: () => <svg data-testid="copy-link-icon" />,
  MoreVertIcon: () => <svg data-testid="more-vert-icon" />,
  InfoOutlinedIcon: () => <svg data-testid="info-outlined-icon" />,
  IconButton: ({ children, onClick, ...props }) => (
    <button onClick={onClick} type="button" {...props}>
      {children}
    </button>
  ),
  Typography: ({ children }) => <span>{children}</span>,
  useHasPermission: (...args: [{ id?: string }?]) => useHasPermissionMock(...args),
  Table: ({ children }) => <div>{children}</div>,
  Grid2: ({ children }) => <div>{children}</div>,
  Button: ({ children, onClick, disabled, ...props }) => (
    <button onClick={onClick} disabled={disabled} type="button" {...props}>
      {children}
    </button>
  ),
  ListItem: ({ children }) => <div>{children}</div>,
  FormControl: ({ children }) => <div>{children}</div>,
  styled: (Component) => () => {
    const StyledComponent = ({ children, ...props }) => (
      <Component {...props}>{children}</Component>
    );
    StyledComponent.displayName = 'StyledSistentMock';
    return StyledComponent;
  },
  accentGrey: 'gray',
  createTheme: () => ({ breakpoints: {} }),
  useTheme: () => ({
    palette: {
      error: { dark: 'darkred' },
      common: { white: 'white' },
    },
  }),
  TableCell: ({ children }) => <div>{children}</div>,
  TableRow: ({ children }) => <div>{children}</div>,
  Popover: ({ open, children }) => (open ? <div>{children}</div> : null),
  DeleteIcon: () => <svg data-testid="delete-icon" />,
}));

vi.mock('./styles', () => ({
  ContentContainer: ({ children }) => <div>{children}</div>,
  CreateButton: ({ children }) => <div>{children}</div>,
  InnerTableContainer: ({ children }) => <div>{children}</div>,
  ActionListItem: ({ children }) => <div>{children}</div>,
  ActionButton: ({ children, ...props }) => (
    <button type="button" {...props}>
      {children}
    </button>
  ),
  ConnectionStyledSelect: ({ children }) => <div>{children}</div>,
}));

vi.mock('../data-formatter', () => ({
  FormatId: ({ id }) => <span>{id}</span>,
}));

vi.mock('../../css/icons.styles', () => ({
  iconMedium: {},
  iconSmall: {},
}));

vi.mock('../shared/LoadingState/LoadingComponent', () => ({
  default: () => <div data-testid="loading-screen" />,
}));

vi.mock('@/assets/styles/general/tool.styles', () => ({
  ToolWrapper: ({ children }) => <div>{children}</div>,
}));

vi.mock('./ConnectionWizardLauncher', () => ({
  default: () => <div data-testid="connection-wizard-launcher" />,
}));

vi.mock('../../utils/utils', () => ({
  getVisibilityColums: (columns) => columns,
  getColumnValue: (rowData, columnName, columns) => {
    const columnIndex = columns.findIndex((column) => column.name === columnName);
    return columnIndex >= 0 ? rowData[columnIndex] : undefined;
  },
}));

vi.mock('@/utils/hooks/useKubernetesHook', () => ({
  default: () => ping,
}));

vi.mock('@/utils/hooks/useGrafanaPingHook', () => ({
  default: () => pingGrafana,
}));

vi.mock('@/utils/hooks/usePrometheusPingHook', () => ({
  default: () => pingPrometheus,
}));

const pingMeshery = vi.fn();

vi.mock('@/utils/hooks/useMesheryPingHook', () => ({
  default: () => pingMeshery,
}));

vi.mock('./ConnectionChip', () => ({
  ConnectionStateChip: () => <div />,
  TooltipWrappedConnectionChip: () => <div />,
}));

vi.mock('./common', () => ({
  DefaultTableCell: () => <div />,
  SortableTableCell: () => <div />,
}));

vi.mock('./metadata', () => ({
  default: () => <div data-testid="connection-metadata" />,
}));

vi.mock('../../utils/responsive-column', () => ({
  getResponsiveColumnVisibility: (...args) => updateVisibleColumns(...args),
}));

vi.mock('../../utils/dimension', () => ({
  useWindowDimensions: () => ({ width: windowWidth }),
}));

vi.mock('../general/multi-select-wrapper', () => ({
  default: () => <div data-testid="multi-select-wrapper" />,
}));

vi.mock('../../rtk-query/environments', () => ({
  useAddConnectionToEnvironmentMutation: () => [addConnectionToEnvironmentMutator],
  useGetEnvironmentsQuery: (...args) => getEnvironmentsQuery(...args),
  useRemoveConnectionFromEnvironmentMutation: () => [removeConnectionFromEnvironmentMutator],
  useSaveEnvironmentMutation: () => [saveEnvironmentMutator],
}));

vi.mock('../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify }),
}));

vi.mock('@/store/slices/mesheryUi', () => ({
  updateProgress: vi.fn(),
}));

vi.mock('@/utils/can', () => ({
  default: () => true,
}));

vi.mock('@/rtk-query/connection', () => ({
  useGetConnectionsQuery: (...args) => getConnectionsQuery(...args),
  useUpdateConnectionByIdMutation: () => [updateConnectionByIdMutator],
  usePerformConnectionActionMutation: () => [vi.fn(() => ({ unwrap: () => Promise.resolve({}) }))],
}));

vi.mock('@meshery/schemas/mesheryApi', () => ({
  useListConnectionDefinitionsQuery: () => ({ data: { connectionDefinitions: [] } }),
}));

vi.mock('../../assets/icons/disconnect', () => ({
  default: () => <svg />,
}));

vi.mock('./ConnectionStateTransitionModal', () => ({
  default: React.forwardRef(function ConnectionStateTransitionModalMock(_, ref) {
    React.useImperativeHandle(ref, () => ({
      show: modalShow,
    }));
    return <div data-testid="connection-transition-modal" />;
  }),
}));

// The real modals need providers and sistent exports this suite does not mock.
vi.mock('./ConnectionConfigureModal', () => ({
  default: ({ connection }) => <div data-testid="configure-modal">{connection.id}</div>,
}));

vi.mock('./ConnectionControllersConfigModal', () => ({
  default: ({ connectionId }) => <div data-testid="controllers-modal">{connectionId}</div>,
}));

// Mutable container so individual tests can flip `connectionMetadataState`
// (e.g., simulate the pre-hydration `null` state) without re-defining the
// mock between tests.
const uiState: {
  organization: { id: string };
  connectionMetadataState: Record<string, { transitions?: string[]; icon?: string }> | null;
  controllerState: Record<string, unknown> | null;
} = {
  organization: { id: 'org-1' },
  connectionMetadataState: {
    kubernetes: {
      transitions: ['connected'],
      icon: '/static/img/integrations/kubernetes.svg',
    },
  },
  controllerState: {},
};

vi.mock('react-redux', () => ({
  useSelector: (selector) => selector({ ui: uiState }),
}));

const makeConnection = (overrides = {}) => ({
  id: 'connection-1',
  name: 'cluster-a',
  kind: 'kubernetes',
  status: 'connected',
  type: 'cluster',
  // v1beta3 camelCase wire shape (subType/createdAt/updatedAt), matching what
  // GET /api/integrations/connections actually returns.
  subType: 'managed',
  metadata: {
    name: 'cluster-a',
    server: 'https://cluster-a.local',
  },
  environments: [],
  createdAt: '2026-05-08T12:00:00Z',
  updatedAt: '2026-05-09T12:00:00Z',
  ...overrides,
});

describe('ConnectionTable', () => {
  beforeEach(() => {
    dataTableProps = undefined;
    notify.mockReset();
    push.mockReset();
    replace.mockReset();
    ping.mockReset();
    pingMeshery.mockReset();
    modalShow.mockReset();
    refetchConnections.mockReset();

    updateConnectionByIdMutator.mockReset();
    addConnectionToEnvironmentMutator.mockReset();
    removeConnectionFromEnvironmentMutator.mockReset();
    saveEnvironmentMutator.mockReset();
    getConnectionsQuery.mockReset();
    getEnvironmentsQuery.mockReset();
    permissionOverrides.clear();
    useHasPermissionMock.mockReset();
    useHasPermissionMock.mockImplementation(
      (key?: { id?: string }) => permissionOverrides.get(key?.id ?? '') ?? true,
    );
    updateVisibleColumns.mockReset();
    windowWidth = 1280;

    // Restore the populated Redux state — individual tests below flip
    // `connectionMetadataState` to `null` to exercise the pre-hydration path.
    uiState.organization = { id: 'org-1' };
    uiState.connectionMetadataState = {
      kubernetes: {
        transitions: ['connected'],
        icon: '/static/img/integrations/kubernetes.svg',
      },
    };
    uiState.controllerState = {};

    updateConnectionByIdMutator.mockImplementation(({ connectionId, body }) => ({
      unwrap: () => Promise.resolve({ connectionId, body }),
    }));
    addConnectionToEnvironmentMutator.mockImplementation(() => ({
      unwrap: () => Promise.resolve({}),
    }));
    removeConnectionFromEnvironmentMutator.mockImplementation(() => ({
      unwrap: () => Promise.resolve({}),
    }));
    saveEnvironmentMutator.mockImplementation(() => ({
      unwrap: () => Promise.resolve({ id: 'env-1', name: 'dev' }),
    }));
    // The transition modal resolves `true` when the user confirms.
    modalShow.mockResolvedValue(true);

    router.query = {};

    getConnectionsQuery.mockReturnValue({
      data: {
        connections: [
          makeConnection(),
          makeConnection({
            id: 'connection-2',
            name: 'cluster-b',
            metadata: { name: 'cluster-b', server: 'https://cluster-b.local' },
          }),
        ],
        totalCount: 2,
      },
      isError: false,
      error: undefined,
      refetch: refetchConnections,
      isLoading: false,
    });

    getEnvironmentsQuery.mockReturnValue({
      data: { environments: [{ id: 'env-1', name: 'dev' }] },
      isSuccess: true,
      isError: false,
      error: undefined,
    });
    updateVisibleColumns.mockImplementation((columnNames, _colViews, width) =>
      Object.fromEntries(
        columnNames.map((columnName) => [columnName, columnName === 'kind' ? width >= 1000 : true]),
      ),
    );
  });

  it('hydrates search from a string router query and passes it to the connections query', async () => {
    router.query = { con_q: 'cluster-a' };

    render(<ConnectionTable />);

    await waitFor(() => {
      expect(getConnectionsQuery).toHaveBeenLastCalledWith(
        expect.objectContaining({ search: 'cluster-a' }),
        undefined,
      );
    });
  });

  it('passes a search containing a literal % to the connections query as typed', async () => {
    // Regression for #22148: decoding the already-decoded query threw URIError.
    router.query = { con_q: '100%' };

    render(<ConnectionTable />);

    await waitFor(() => {
      expect(getConnectionsQuery).toHaveBeenLastCalledWith(
        expect.objectContaining({ search: '100%' }),
        undefined,
      );
    });
  });

  it('goes back to the first page in the same URL update when rows per page changes', async () => {
    router.query = { con_page: '2' };

    render(<ConnectionTable />);

    await waitFor(() => {
      expect(getConnectionsQuery).toHaveBeenLastCalledWith(
        expect.objectContaining({ page: 2, pageSize: 10 }),
        undefined,
      );
    });

    dataTableProps.options.onTableChange('changeRowsPerPage', { rowsPerPage: 25, page: 0 });

    // One replace carrying both changes: two replaces built from the same
    // query would let the second one drop the new page size.
    expect(replace).toHaveBeenCalledTimes(1);
    const [{ query }] = replace.mock.calls[0];
    expect(query).toEqual({ con_ps: '25' });
  });

  it('defaults to Discovered At (createdAt) descending, mapped to the server sort column', async () => {
    render(<ConnectionTable />);

    await waitFor(() => {
      expect(dataTableProps).toBeDefined();
    });

    // The server's order param addresses the DB column...
    expect(getConnectionsQuery).toHaveBeenLastCalledWith(
      expect.objectContaining({ order: 'created_at desc' }),
      undefined,
    );
    // ...while the table's active-sort indicator uses the wire/column name.
    expect(dataTableProps.options.sortOrder).toEqual({ name: 'createdAt', direction: 'desc' });
  });

  it('keeps a bookmarked snake_case sort working, indicator included', async () => {
    // A URL bookmarked before the columns moved to the camelCase wire shape.
    router.query = { con_sort: 'created_at desc' };

    render(<ConnectionTable />);

    await waitFor(() => {
      expect(dataTableProps).toBeDefined();
    });

    // The server column is already snake_case, so it passes straight through...
    expect(getConnectionsQuery).toHaveBeenLastCalledWith(
      expect.objectContaining({ order: 'created_at desc' }),
      undefined,
    );
    // ...and the indicator resolves to a real column rather than silently
    // matching nothing.
    expect(dataTableProps.options.sortOrder).toEqual({ name: 'createdAt', direction: 'desc' });
  });

  it('shows the Discovered At column by default and renders a shrink-wrapped timestamp cell', async () => {
    render(<ConnectionTable />);

    await waitFor(() => {
      expect(dataTableProps).toBeDefined();
    });

    // The responsive defaults are computed from colViews; 'xs' marks the
    // column visible at every breakpoint (previously 'na' = always hidden).
    const colViewsArg = updateVisibleColumns.mock.calls[0][1];
    expect(colViewsArg).toContainEqual(['createdAt', 'xs']);

    const discoveredAtColumn = dataTableProps.tableCols.find((col) => col.name === 'createdAt');
    expect(discoveredAtColumn?.label).toBe('Discovered At');
    // Header carries an info tooltip explaining Discovered At.
    expect(discoveredAtColumn.options.customHeadRender).toEqual(expect.any(Function));

    const { container, unmount } = render(
      <>{discoveredAtColumn.options.customBodyRender('2026-05-08T12:00:00Z')}</>,
    );
    const stamp = container.querySelector('[data-testid="formatted-time"]') as HTMLElement;
    expect(stamp).toHaveTextContent('rel(2026-05-08T12:00:00Z)');
    // Inline shrink-wrap so the full-datetime tooltip anchors on the text,
    // not the full table-cell width (Sistent FormattedTime uses a block div).
    expect(stamp.style.display).toBe('inline-block');
    expect(container.querySelector('[data-testid="custom-tooltip"]')).toHaveAttribute(
      'data-title',
      'full(2026-05-08T12:00:00Z)',
    );
    unmount();

    // Empty and Go zero-time sentinel render as '-' (not "2025 years ago").
    const { container: emptyContainer, unmount: unmountEmpty } = render(
      <>{discoveredAtColumn.options.customBodyRender(undefined)}</>,
    );
    expect(emptyContainer.textContent).toBe('-');
    unmountEmpty();

    const { container: zeroContainer, unmount: unmountZero } = render(
      <>{discoveredAtColumn.options.customBodyRender('0001-01-01T00:00:00Z')}</>,
    );
    expect(zeroContainer.textContent).toBe('-');
    unmountZero();

    // Updated At shares the same cell renderer when enabled via View Columns.
    const updatedAtColumn = dataTableProps.tableCols.find((col) => col.name === 'updatedAt');
    const { container: updatedContainer, unmount: unmountUpdated } = render(
      <>{updatedAtColumn.options.customBodyRender('2026-05-09T12:00:00Z')}</>,
    );
    expect(updatedContainer.querySelector('[data-testid="formatted-time"]')).toHaveTextContent(
      'rel(2026-05-09T12:00:00Z)',
    );
    unmountUpdated();
  });

  it('surfaces query failures through notifications', async () => {
    getConnectionsQuery.mockReturnValue({
      data: { connections: [], totalCount: 0 },
      isError: true,
      error: { data: 'connections unavailable' },
      refetch: refetchConnections,
      isLoading: false,
    });
    getEnvironmentsQuery.mockReturnValue({
      data: { environments: [] },
      isSuccess: false,
      isError: true,
      error: { message: 'environments unavailable' },
    });

    render(<ConnectionTable />);

    await waitFor(() => {
      expect(notify).toHaveBeenCalledWith(
        expect.objectContaining({
          message: 'Failed to fetch environment: environments unavailable',
        }),
      );
      expect(notify).toHaveBeenCalledWith(
        expect.objectContaining({
          message: 'Failed to fetch connections: connections unavailable',
        }),
      );
    });
  });

  it('deletes the selected connections through the toolbar action', async () => {
    const user = userEvent.setup();

    render(<ConnectionTable />);

    const toolbar = dataTableProps.options.customToolbarSelect({
      data: [{ index: 0 }, { index: 1 }],
    });
    render(toolbar);

    await user.click(screen.getByRole('button', { name: /delete/i }));

    await waitFor(() => {
      expect(modalShow).toHaveBeenCalledWith(
        expect.objectContaining({
          targetStatus: 'deleted',
          kind: 'kubernetes',
          connections: [
            expect.objectContaining({ id: 'connection-1', name: 'cluster-a' }),
            expect.objectContaining({ id: 'connection-2', name: 'cluster-b' }),
          ],
        }),
      );
      expect(updateConnectionByIdMutator).toHaveBeenCalledTimes(2);
    });

    expect(updateConnectionByIdMutator).toHaveBeenNthCalledWith(1, {
      connectionId: 'connection-1',
      body: { status: 'deleted' },
    });
    expect(updateConnectionByIdMutator).toHaveBeenNthCalledWith(2, {
      connectionId: 'connection-2',
      body: { status: 'deleted' },
    });

    // Both succeeded → one consolidated success notification, no error toast.
    await waitFor(() => {
      expect(notify).toHaveBeenCalledWith(
        expect.objectContaining({
          message: '2 Connections deleted',
          event_type: expect.objectContaining({ type: 'success' }),
        }),
      );
    });
    expect(notify).not.toHaveBeenCalledWith(
      expect.objectContaining({ event_type: expect.objectContaining({ type: 'error' }) }),
    );
  });

  it('emits consolidated success and failure counts on partial bulk-delete failure', async () => {
    const user = userEvent.setup();

    // First call rejects (network error), second succeeds.
    updateConnectionByIdMutator
      .mockImplementationOnce(() => ({ unwrap: () => Promise.reject(new Error('server error')) }))
      .mockImplementationOnce(({ connectionId, body }) => ({
        unwrap: () => Promise.resolve({ connectionId, body }),
      }));

    render(<ConnectionTable />);

    const toolbar = dataTableProps.options.customToolbarSelect({
      data: [{ index: 0 }, { index: 1 }],
    });
    render(toolbar);

    await user.click(screen.getByRole('button', { name: /delete/i }));

    await waitFor(() => {
      // 1 success, 1 failure → both notifications fired.
      expect(notify).toHaveBeenCalledWith(
        expect.objectContaining({
          message: '1 Connection deleted',
          event_type: expect.objectContaining({ type: 'success' }),
        }),
      );
      expect(notify).toHaveBeenCalledWith(
        expect.objectContaining({
          message: 'Failed to delete 1 Connection',
          event_type: expect.objectContaining({ type: 'error' }),
        }),
      );
    });
  });

  it('emits only a failure notification when all bulk deletions fail', async () => {
    const user = userEvent.setup();

    // Both calls reject.
    updateConnectionByIdMutator.mockImplementation(() => ({
      unwrap: () => Promise.reject(new Error('server error')),
    }));

    render(<ConnectionTable />);

    const toolbar = dataTableProps.options.customToolbarSelect({
      data: [{ index: 0 }, { index: 1 }],
    });
    render(toolbar);

    await user.click(screen.getByRole('button', { name: /delete/i }));

    await waitFor(() => {
      expect(notify).toHaveBeenCalledWith(
        expect.objectContaining({
          message: 'Failed to delete 2 Connections',
          event_type: expect.objectContaining({ type: 'error' }),
        }),
      );
    });
    // No success notification at all.
    expect(notify).not.toHaveBeenCalledWith(
      expect.objectContaining({ event_type: expect.objectContaining({ type: 'success' }) }),
    );
  });

  it('applies no transition when the bulk delete confirmation is cancelled', async () => {
    const user = userEvent.setup();
    modalShow.mockResolvedValue(false);

    render(<ConnectionTable />);

    const toolbar = dataTableProps.options.customToolbarSelect({
      data: [{ index: 0 }, { index: 1 }],
    });
    render(toolbar);

    await user.click(screen.getByRole('button', { name: /delete/i }));

    await waitFor(() => {
      expect(modalShow).toHaveBeenCalled();
    });
    expect(updateConnectionByIdMutator).not.toHaveBeenCalled();
  });

  it('recomputes responsive column visibility when the window width changes', async () => {
    const { rerender } = render(<ConnectionTable />);

    expect(dataTableProps.columnVisibility.kind).toBe(true);

    windowWidth = 800;
    rerender(<ConnectionTable />);

    await waitFor(() => {
      expect(dataTableProps.columnVisibility.kind).toBe(false);
    });
  });

  // Regression: the Environments select disappeared from the table. The cells
  // come from a memoized `columns` whose `customBodyRender` closes over
  // `isEnvironmentsSuccess` at definition time, and ResponsiveDataTable renders
  // from a `tableCols` *snapshot* that it only re-syncs to the live `columns`
  // when `columnVisibility` identity changes. On first render the environments
  // query is still pending (isEnvironmentsSuccess=false), so the snapshot froze
  // a cell that renders nothing; once the query resolved the snapshot was never
  // refreshed and the select never reappeared. ConnectionTable now keeps
  // `tableCols` following `columns`, so the resolved cell reaches the table.
  // The server returns only its default page of 10 environments when no page
  // size is sent, so any environment past the tenth could not be selected.
  it('requests every environment of the organization for the Environments select', () => {
    render(<ConnectionTable />);

    expect(getEnvironmentsQuery).toHaveBeenCalledWith(
      { orgId: 'org-1', pagesize: 'all' },
      expect.objectContaining({ skip: false }),
    );
  });

  it('re-renders the Environments select once the environments query resolves', async () => {
    getEnvironmentsQuery.mockReturnValue({
      data: { environments: [] },
      isSuccess: false,
      isError: false,
      error: undefined,
    });

    const { rerender } = render(<ConnectionTable />);

    // Render the snapshot's environments cell and report whether the select
    // (mocked as `multi-select-wrapper`) is present.
    const environmentsSelectIsRendered = () => {
      const envColumn = dataTableProps.tableCols.find((col) => col.name === 'environments');
      const { container, unmount } = render(
        <>{envColumn.options.customBodyRender([], { rowData: [] })}</>,
      );
      const present = !!container.querySelector('[data-testid="multi-select-wrapper"]');
      unmount();
      return present;
    };

    expect(environmentsSelectIsRendered()).toBe(false);

    getEnvironmentsQuery.mockReturnValue({
      data: { environments: [{ id: 'env-1', name: 'dev' }] },
      isSuccess: true,
      isError: false,
      error: undefined,
    });
    // Re-render under act() so the tableCols-sync effect flushes; then assert
    // once (no render() inside waitFor, so a regression fails fast instead of
    // looping the snapshot render until timeout).
    rerender(<ConnectionTable />);

    expect(environmentsSelectIsRendered()).toBe(true);
  });

  // Regression for issue #19405 — `/management/connections` crashes with
  // "React error #185" / a `TypeError: Cannot read properties of null` in
  // production. The Redux slice (`store/slices/mesheryUi.ts`) initialises
  // `connectionMetadataState` to `null` and `_app.tsx` only populates it after
  // `getMeshModelComponentByName` resolves. The pages-router renders the
  // connections page before that promise settles, so the `enhancedConnections`
  // memo must tolerate a null map. The pre-fix code wrote
  // `connectionMetadataState[connection.kind]?.transitions` which protected
  // the property access but not the lookup itself.
  it('renders without throwing when connectionMetadataState is null (pre-hydration state)', () => {
    uiState.connectionMetadataState = null;

    expect(() => render(<ConnectionTable />)).not.toThrow();
  });

  it('falls back to undefined nextStatus/kindLogo when metadata is null', async () => {
    uiState.connectionMetadataState = null;

    render(<ConnectionTable />);

    await waitFor(() => {
      expect(dataTableProps).toBeDefined();
    });
    // The rows still render even though metadata is unavailable. Downstream
    // columns/cells handle the missing transitions gracefully.
    expect(dataTableProps.data).toHaveLength(2);
  });

  // Regression for the URL-clear loop described in issue #19405. The
  // pre-fix effect listed `filteredConnections` in its deps and called
  // `updateUrlWithConnectionId('')` when the selected id wasn't on the
  // current page. RTK Query returns a fresh array reference on every cache
  // hit, so this fired on every refetch, pushing a new URL, re-rendering the
  // parent, minting another RTK array — a textbook React #185 update-depth
  // loop. The effect now reads `filteredConnections` via a ref and never
  // clears the URL.
  it('does not clear the connectionId URL param when the connection is not on the current page', async () => {
    const updateUrlWithConnectionId = vi.fn();

    render(
      <ConnectionTable
        selectedConnectionId="connection-not-on-this-page"
        updateUrlWithConnectionId={updateUrlWithConnectionId}
      />,
    );

    await waitFor(() => {
      expect(dataTableProps).toBeDefined();
    });

    // Wait an extra tick to make sure no deferred call clears the URL.
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(updateUrlWithConnectionId).not.toHaveBeenCalledWith('');
  });

  // Regression for the Copilot review feedback on PR #19544: the prior shape
  // of this effect listed `filteredConnections` in its deps (loop-prone, was
  // the cause of issue #19405) and the intermediate fix moved it to a ref
  // and dropped the dep entirely, but set `lastProcessedId` *before*
  // confirming the row was found — locking the effect out for the rest of
  // the session whenever the user landed on a page that didn't contain the
  // deep-linked id (slow network, page 2, filtered view).
  it('still expands the row when the deep-linked id arrives on a later page', async () => {
    const setRowsExpandedSpy = vi.fn();

    // First load: deep-linked id is NOT in the visible page.
    getConnectionsQuery.mockReturnValue({
      data: {
        connections: [
          makeConnection({ id: 'page-1-conn-a' }),
          makeConnection({ id: 'page-1-conn-b' }),
        ],
        totalCount: 4,
      },
      isError: false,
      error: undefined,
      refetch: refetchConnections,
      isLoading: false,
    });

    const { rerender } = render(<ConnectionTable selectedConnectionId="deep-link-target" />);

    await waitFor(() => {
      expect(dataTableProps).toBeDefined();
    });

    // The row isn't on this page, so nothing should be expanded yet.
    const initialRowsExpanded = dataTableProps.options.rowsExpanded;
    expect(initialRowsExpanded).toEqual([]);

    // User paginates and the deep-linked id is now in the visible set.
    getConnectionsQuery.mockReturnValue({
      data: {
        connections: [
          makeConnection({ id: 'page-2-conn-a' }),
          makeConnection({ id: 'deep-link-target', name: 'cluster-deep' }),
        ],
        totalCount: 4,
      },
      isError: false,
      error: undefined,
      refetch: refetchConnections,
      isLoading: false,
    });

    rerender(<ConnectionTable selectedConnectionId="deep-link-target" />);

    // The effect must re-fire and expand index 1 now that the id is visible.
    await waitFor(() => {
      expect(dataTableProps.options.rowsExpanded).toEqual([1]);
    });

    // Sanity check that the linter isn't optimizing the spy away.
    expect(setRowsExpandedSpy).not.toHaveBeenCalled();
  });

  it('copies the link of the connection whose menu was opened, even if the rows change', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    const originalClipboard = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });
    try {
      const { rerender } = render(<ConnectionTable />);
      await waitFor(() => expect(dataTableProps).toBeDefined());

      // Open the menu on the second row, connection-2.
      const actionsColumn = dataTableProps.tableCols.find((col) => col.name === 'Actions');
      const rowData = dataTableProps.tableCols.map((col) =>
        col.name === 'kind' ? 'kubernetes' : undefined,
      );
      const cell = render(
        <>{actionsColumn.options.customBodyRender(undefined, { rowIndex: 1, rowData })}</>,
      );
      fireEvent.click(cell.getByLabelText('more'));
      cell.unmount();

      // A refetch while the menu is open puts another connection at that index.
      getConnectionsQuery.mockReturnValue({
        data: {
          connections: [
            makeConnection({ id: 'connection-new', name: 'cluster-new' }),
            makeConnection({ id: 'connection-other', name: 'cluster-other' }),
          ],
          totalCount: 2,
        },
        isError: false,
        error: undefined,
        refetch: refetchConnections,
        isLoading: false,
      });
      rerender(<ConnectionTable />);

      fireEvent.click(await screen.findByText('Copy link'));
      await waitFor(() => expect(writeText).toHaveBeenCalledTimes(1));
      expect(writeText.mock.calls[0][0]).toContain('connection-2');
    } finally {
      if (originalClipboard) Object.defineProperty(navigator, 'clipboard', originalClipboard);
      else delete (navigator as { clipboard?: unknown }).clipboard;
    }
  });

  it.each([
    ['Configure', 'configure-modal'],
    ['Configure Controllers', 'controllers-modal'],
  ])(
    '%s opens the modal of the connection whose menu was opened, even if the rows change',
    async (action, modalTestId) => {
      const { rerender } = render(<ConnectionTable />);
      await waitFor(() => expect(dataTableProps).toBeDefined());

      const actionsColumn = dataTableProps.tableCols.find((col) => col.name === 'Actions');
      const rowData = dataTableProps.tableCols.map((col) =>
        col.name === 'kind' ? 'kubernetes' : undefined,
      );
      const cell = render(
        <>{actionsColumn.options.customBodyRender(undefined, { rowIndex: 1, rowData })}</>,
      );
      fireEvent.click(cell.getByLabelText('more'));
      cell.unmount();

      // Keep connection-2 in the data so it can still be found by id.
      // Place two other Kubernetes connections before it so the opened row
      // ends at an index that is neither 0 nor the original 1.
      getConnectionsQuery.mockReturnValue({
        data: {
          connections: [
            makeConnection({ id: 'connection-3', name: 'cluster-c' }),
            makeConnection({ id: 'connection-4', name: 'cluster-d' }),
            makeConnection({ id: 'connection-2', name: 'cluster-b' }),
          ],
          totalCount: 3,
        },
        isError: false,
        error: undefined,
        refetch: refetchConnections,
        isLoading: false,
      });
      rerender(<ConnectionTable />);

      fireEvent.click(await screen.findByText(action));
      expect(await screen.findByTestId(modalTestId)).toHaveTextContent('connection-2');
    },
  );

  it('opens neither modal when the connection whose menu was opened is removed', async () => {
    const { rerender } = render(<ConnectionTable />);
    await waitFor(() => expect(dataTableProps).toBeDefined());

    const actionsColumn = dataTableProps.tableCols.find((col) => col.name === 'Actions');
    const rowData = dataTableProps.tableCols.map((col) =>
      col.name === 'kind' ? 'kubernetes' : undefined,
    );
    const cell = render(
      <>{actionsColumn.options.customBodyRender(undefined, { rowIndex: 1, rowData })}</>,
    );
    fireEvent.click(cell.getByLabelText('more'));
    cell.unmount();
    expect(await screen.findByText('Configure Controllers')).toBeInTheDocument();

    // Drop connection-2 and put another kubernetes connection at its old index.
    getConnectionsQuery.mockReturnValue({
      data: {
        connections: [makeConnection(), makeConnection({ id: 'connection-3', name: 'cluster-c' })],
        totalCount: 2,
      },
      isError: false,
      error: undefined,
      refetch: refetchConnections,
      isLoading: false,
    });
    rerender(<ConnectionTable />);

    expect(screen.queryByText('Configure Controllers')).not.toBeInTheDocument();
    fireEvent.click(screen.getByText('Configure'));
    // The configure modal is loaded with next/dynamic, so wait until that load
    // can finish before asserting that neither modal opened.
    await act(async () => {
      await Promise.all([
        import('./ConnectionConfigureModal'),
        import('./ConnectionControllersConfigModal'),
      ]);
    });
    expect(screen.queryByTestId('configure-modal')).not.toBeInTheDocument();
    expect(screen.queryByTestId('controllers-modal')).not.toBeInTheDocument();
  });

  it('keeps Configure Controllers shown for the kubernetes connection whose menu was opened, even if the rows change', async () => {
    const github = makeConnection({ id: 'connection-gh', name: 'repo-a', kind: 'github' });
    const kubernetes = makeConnection();
    const query = {
      data: { connections: [github, kubernetes], totalCount: 2 },
      isError: false,
      error: undefined,
      refetch: refetchConnections,
      isLoading: false,
    };
    getConnectionsQuery.mockReturnValue(query);

    const { rerender } = render(<ConnectionTable />);
    await waitFor(() => expect(dataTableProps).toBeDefined());

    const actionsColumn = dataTableProps.tableCols.find((col) => col.name === 'Actions');
    const rowData = dataTableProps.tableCols.map((col) =>
      col.name === 'kind' ? 'kubernetes' : undefined,
    );
    const cell = render(
      <>{actionsColumn.options.customBodyRender(undefined, { rowIndex: 1, rowData })}</>,
    );
    fireEvent.click(cell.getByLabelText('more'));
    cell.unmount();
    expect(await screen.findByText('Configure Controllers')).toBeInTheDocument();

    getConnectionsQuery.mockReturnValue({
      ...query,
      data: { connections: [kubernetes, github], totalCount: 2 },
    });
    rerender(<ConnectionTable />);

    expect(screen.getByText('Configure Controllers')).toBeInTheDocument();
  });

  it('keeps the ResponsiveDataTable options referentially stable across rerenders', () => {
    const { rerender } = render(<ConnectionTable />);

    const firstOptions = dataTableProps.options;

    rerender(<ConnectionTable />);

    expect(dataTableProps.options).toBe(firstOptions);
  });

  // Every data column's header carries an info affordance explaining what the
  // column means and how to read its values, so the table is self-describing.
  // `Actions` is excluded: it holds controls rather than values.
  it('gives every data column an info icon and tooltip in its header', () => {
    render(<ConnectionTable />);

    // Internal metadata columns and control columns that do not require tooltips.
    const internalColumns = [
      'id',
      'metadata.server_location',
      'metadata.serverLocation',
      'metadata.server',
      'nextStatus',
      'kindLogo',
      'metadata.name',
      'Actions',
    ];

    const dataColumns = dataTableProps.columns.filter((c) => !internalColumns.includes(c.name));

    dataColumns.forEach((col) => {
      const name = col.name;
      expect(
        typeof col.options?.customHeadRender,
        `column "${name}" is missing customHeadRender`,
      ).toBe('function');

      const head = col.options.customHeadRender({ index: 0, label: col.label, name }, () => {}, {});

      expect(head.props.icon, `column "${name}" has no info icon`).toBeTruthy();
      expect(
        typeof head.props.tooltip === 'string' && head.props.tooltip.length > 0,
        `column "${name}" has no info tooltip`,
      ).toBe(true);
    });
  });
  // Regression coverage: the Connections/MeshSync tab switcher must render
  // above the toolbar (not inside it), ahead of the data table (#20791).
  it('renders the tabs prop above the toolbar, ahead of the data table', () => {
    render(<ConnectionTable tabs={<div data-testid="connection-tabs">tabs</div>} />);

    // Tabs should NOT be inside the toolbar — they are a sibling rendered before it.
    const toolbar = screen.getByTestId('data-table-toolbar');
    const tabs = screen.getByTestId('connection-tabs');
    expect(toolbar).not.toContainElement(tabs);

    // Tabs should appear before the toolbar in DOM order.
    const tabsBeforeToolbar = tabs.compareDocumentPosition(toolbar);
    expect(tabsBeforeToolbar & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();

    // Tabs should appear before the data table in DOM order.
    const tabsBeforeTable = tabs.compareDocumentPosition(
      screen.getByTestId('responsive-data-table'),
    );
    expect(tabsBeforeTable & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it('does not let placeholder kindLogo values shadow connectionMetadataState icons', async () => {
    uiState.connectionMetadataState = {
      github: {
        transitions: ['connected'],
        icon: 'static/img/meshmodels/github/color/github-color.svg',
      },
      kubernetes: {
        transitions: ['connected'],
        icon: 'static/img/meshmodels/kubernetes/color/kubernetes-color.svg',
      },
    };

    getConnectionsQuery.mockReturnValue({
      data: {
        connections: [
          makeConnection({ id: 'conn-gh', kind: 'github', kindLogo: 'null' }),
          makeConnection({ id: 'conn-k8s-blank', kind: 'kubernetes', kindLogo: '  ' }),
          makeConnection({
            id: 'conn-k8s-custom',
            kind: 'kubernetes',
            kindLogo: 'static/img/custom-k8s.svg',
          }),
          makeConnection({ id: 'conn-unknown', kind: 'custom-kind', kindLogo: 'undefined' }),
        ],
        totalCount: 4,
      },
      isError: false,
      error: undefined,
      refetch: refetchConnections,
      isLoading: false,
    });

    render(<ConnectionTable />);

    await waitFor(() => {
      expect(dataTableProps?.data).toHaveLength(4);
    });

    expect(dataTableProps.data[0].kindLogo).toBe(
      'static/img/meshmodels/github/color/github-color.svg',
    );
    expect(dataTableProps.data[1].kindLogo).toBe(
      'static/img/meshmodels/kubernetes/color/kubernetes-color.svg',
    );
    expect(dataTableProps.data[2].kindLogo).toBe('static/img/custom-k8s.svg');
    expect(dataTableProps.data[3].kindLogo).toBeUndefined();
  });

  it('skips useGetEnvironmentsQuery and renders the connections table when WorkspaceManagementViewEnvironment is denied', async () => {
    permissionOverrides.set(Keys.WorkspaceManagementViewEnvironment.id, false);
    getEnvironmentsQuery.mockReturnValue({
      data: undefined,
      isSuccess: false,
      isError: false,
      error: undefined,
    });

    render(<ConnectionTable />);

    await waitFor(() => {
      expect(dataTableProps?.data).toHaveLength(2);
    });

    expect(getEnvironmentsQuery).toHaveBeenCalledWith(
      { orgId: 'org-1', pagesize: 'all' },
      expect.objectContaining({ skip: true }),
    );
    expect(screen.getByTestId('responsive-data-table')).toBeInTheDocument();
    expect(notify).not.toHaveBeenCalled();
  });

  it('runs useGetEnvironmentsQuery without skip when WorkspaceManagementViewEnvironment and orgId are present', () => {
    render(<ConnectionTable />);

    expect(getEnvironmentsQuery).toHaveBeenCalledWith(
      { orgId: 'org-1', pagesize: 'all' },
      expect.objectContaining({ skip: false }),
    );
  });

  it('hides the Environments select and clears cached options when permission is revoked after a successful fetch', () => {
    getEnvironmentsQuery.mockReturnValue({
      data: { environments: [{ id: 'env-1', name: 'dev' }] },
      isSuccess: true,
      isError: false,
      error: undefined,
    });

    const { rerender } = render(<ConnectionTable />);

    const environmentsSelectIsRendered = () => {
      const envColumn = dataTableProps.tableCols.find((col) => col.name === 'environments');
      const { container, unmount } = render(
        <>{envColumn.options.customBodyRender([], { rowData: [] })}</>,
      );
      const present = !!container.querySelector('[data-testid="multi-select-wrapper"]');
      unmount();
      return present;
    };

    expect(environmentsSelectIsRendered()).toBe(true);

    // Simulate RTK Query keeping cached data/isSuccess after `skip` turns true.
    permissionOverrides.set(Keys.WorkspaceManagementViewEnvironment.id, false);
    rerender(<ConnectionTable />);

    expect(getEnvironmentsQuery).toHaveBeenLastCalledWith(
      { orgId: 'org-1', pagesize: 'all' },
      expect.objectContaining({ skip: true }),
    );
    expect(environmentsSelectIsRendered()).toBe(false);
  });
});
