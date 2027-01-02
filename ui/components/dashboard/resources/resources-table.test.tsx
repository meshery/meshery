import React from 'react';
import { act, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

// Mock the leaf dependencies that the SUT pulls in. The SUT itself is NOT
// mocked — we import it and exercise its real exports below.
// The fetch echoes the requested page back, like the server does.
const { fetchResources, clusterIds, notify, tableOptions } = vi.hoisted(() => ({
  tableOptions: { current: undefined as any },
  fetchResources: vi.fn((args: { page: number }) => ({
    unsubscribe: vi.fn(),
    unwrap: () =>
      Promise.resolve({ resources: [], page: Number(args.page), totalCount: 40, pageSize: 10 }),
  })),
  clusterIds: { current: [] as string[] },
  notify: vi.fn(),
}));

vi.mock('@/rtk-query/meshsync', () => ({
  useLazyGetMeshSyncResourcesQuery: () => [fetchResources, { data: undefined, isFetching: false }],
  useGetMeshSyncResourceKindsQuery: () => ({ data: { kinds: [] } }),
}));

vi.mock('react-redux', () => ({
  useSelector: () => ({}),
}));

const routerState = { isReady: false, query: {}, push: vi.fn(), replace: vi.fn() };
vi.mock('next/router', () => ({
  useRouter: () => routerState,
}));

vi.mock('@/assets/styles/general/tool.styles', () => ({
  ToolWrapper: ({ children }: any) => <div data-testid="tool-wrapper">{children}</div>,
}));

vi.mock('../../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify }),
}));

vi.mock('../../../utils/multi-ctx', () => ({
  getK8sClusterIdsFromCtxId: () => clusterIds.current,
}));

vi.mock('../../../utils/responsive-column', () => ({
  updateVisibleColumns: vi.fn(() => ({})),
}));

vi.mock('../../../utils/dimension', () => ({
  useWindowDimensions: () => ({ width: 1024, height: 768 }),
}));

vi.mock('../../../utils/utils', () => ({
  camelcaseToSnakecase: (s?: string) => s?.replace(/([A-Z])/g, '_$1').toLowerCase(),
}));

vi.mock('../view', () => ({
  default: () => <div data-testid="view-component" />,
}));

vi.mock('./config', () => ({
  ALL_VIEW: 'all',
  SINGLE_VIEW: 'single',
}));

vi.mock('@sistent/sistent', () => ({
  CustomColumnVisibilityControl: () => <div data-testid="column-visibility" />,
  ResponsiveDataTable: ({ options }: any) => {
    tableOptions.current = options;
    return (
      <div data-testid="responsive-data-table">
        <button
          data-testid="go-to-page-3"
          onClick={() => options.onTableChange('changePage', { page: 2 })}
        >
          page 3
        </button>
      </div>
    );
  },
  SearchBar: ({ onSearch }: any) => (
    <button data-testid="search-nginx" onClick={() => onSearch('nginx')}>
      search
    </button>
  ),
  Slide: ({ children, in: visible }: any) =>
    visible ? <div data-testid="slide">{children}</div> : null,
  UniversalFilter: ({ setSelectedFilters, handleApplyFilter }: any) => (
    <div data-testid="universal-filter">
      <button
        data-testid="select-namespace"
        onClick={() => setSelectedFilters({ namespace: 'default' })}
      >
        select
      </button>
      <button data-testid="apply-filter" onClick={handleApplyFilter}>
        apply
      </button>
    </div>
  ),
}));

// Now import the real SUT.
import ResourcesTable, { ACTION_TYPES } from './resources-table';

describe('resources-table module', () => {
  beforeEach(() => {
    routerState.isReady = false;
  });

  it('exports the FETCH_MESHSYNC_RESOURCES action type', () => {
    expect(ACTION_TYPES.FETCH_MESHSYNC_RESOURCES).toBeDefined();
    expect(ACTION_TYPES.FETCH_MESHSYNC_RESOURCES.name).toBe('FETCH_MESHSYNC_RESOURCES');
    expect(ACTION_TYPES.FETCH_MESHSYNC_RESOURCES.error_msg).toBe(
      'Failed to fetch meshsync resources',
    );
  });

  it('renders nothing while next/router is not yet ready', () => {
    routerState.isReady = false;
    const { container } = render(
      <ResourcesTable
        updateProgress={vi.fn()}
        k8sConfig={{}}
        useResourceConfig={() => ({ columns: [], options: {} })}
        submenu={false}
        workloadType="pods"
        selectedK8sContexts={[]}
      />,
    );
    expect(container.firstChild).toBeNull();
  });

  it('mounts the inner table once next/router becomes ready', () => {
    routerState.isReady = true;
    render(
      <ResourcesTable
        updateProgress={vi.fn()}
        k8sConfig={{}}
        useResourceConfig={() => ({ columns: [], options: {} })}
        submenu={false}
        workloadType="pods"
        selectedK8sContexts={[]}
      />,
    );
    expect(screen.getByTestId('responsive-data-table')).toBeInTheDocument();
  });
});

describe('resources-table paging', () => {
  const renderTable = () =>
    render(
      <ResourcesTable
        updateProgress={vi.fn()}
        k8sConfig={{}}
        useResourceConfig={() => ({ name: 'Pod', columns: [], options: {} })}
        submenu={false}
        workloadType="pods"
        selectedK8sContexts={[]}
      />,
    );

  const lastFetchArgs = () => fetchResources.mock.calls.at(-1)?.[0];

  const goToPage3 = async (user: ReturnType<typeof userEvent.setup>) => {
    await user.click(screen.getByTestId('go-to-page-3'));
    await waitFor(() => expect(Number(lastFetchArgs()?.page)).toBe(2));
  };

  beforeEach(() => {
    routerState.isReady = true;
    routerState.query = {};
    clusterIds.current = ['cluster-1'];
    fetchResources.mockClear();
  });

  afterEach(() => {
    clusterIds.current = [];
  });

  it('goes back to the first page when the search changes', async () => {
    const user = userEvent.setup();
    renderTable();
    await goToPage3(user);

    await user.click(screen.getByTestId('search-nginx'));

    await waitFor(() => expect(lastFetchArgs()).toMatchObject({ page: 0, search: 'nginx' }));
  });

  it('goes back to the first page when a namespace filter is applied', async () => {
    const user = userEvent.setup();
    renderTable();
    await goToPage3(user);

    await user.click(screen.getByTestId('select-namespace'));
    await user.click(screen.getByTestId('apply-filter'));

    await waitFor(() => expect(lastFetchArgs()).toMatchObject({ page: 0, namespace: 'default' }));
  });
});

describe('resources-table fetch errors', () => {
  beforeEach(() => {
    routerState.isReady = true;
    routerState.query = {};
    clusterIds.current = ['cluster-1'];
    fetchResources.mockClear();
    notify.mockClear();
  });

  afterEach(() => {
    clusterIds.current = [];
  });

  it('shows the server error message instead of [object Object]', async () => {
    // unwrap() rejects with an RTK Query error object, not an Error.
    fetchResources.mockImplementationOnce(() => ({
      unsubscribe: vi.fn(),
      unwrap: () => Promise.reject({ status: 500, data: 'cluster is unreachable' }),
    }));

    render(
      <ResourcesTable
        updateProgress={vi.fn()}
        k8sConfig={{}}
        useResourceConfig={() => ({ name: 'Pod', columns: [], options: {} })}
        submenu={false}
        workloadType="pods"
        selectedK8sContexts={[]}
      />,
    );

    await waitFor(() => expect(notify).toHaveBeenCalled());
    const { message, details } = notify.mock.calls[0][0];
    expect(message).toBe('cluster is unreachable');
    expect(`${message} ${details ?? ''}`).not.toContain('[object Object]');
  });

  it('falls back to the action error message when the response has no text', async () => {
    fetchResources.mockImplementationOnce(() => ({
      unsubscribe: vi.fn(),
      unwrap: () => Promise.reject({ status: 'FETCH_ERROR' }),
    }));

    render(
      <ResourcesTable
        updateProgress={vi.fn()}
        k8sConfig={{}}
        useResourceConfig={() => ({ name: 'Pod', columns: [], options: {} })}
        submenu={false}
        workloadType="pods"
        selectedK8sContexts={[]}
      />,
    );

    await waitFor(() => expect(notify).toHaveBeenCalled());
    expect(notify.mock.calls[0][0].message).toBe(ACTION_TYPES.FETCH_MESHSYNC_RESOURCES.error_msg);
  });

  it.each([
    ['an empty server message', { status: 500, data: { message: '' } }],
    [
      'a throwing error payload',
      Object.defineProperty({}, 'meshkit', {
        get() {
          throw new Error('unexpected getter failure');
        },
      }),
    ],
  ])('falls back to the action error message for %s', async (_label, rejection) => {
    fetchResources.mockImplementationOnce(() => ({
      unsubscribe: vi.fn(),
      unwrap: () => Promise.reject(rejection),
    }));

    render(
      <ResourcesTable
        updateProgress={vi.fn()}
        k8sConfig={{}}
        useResourceConfig={() => ({ name: 'Pod', columns: [], options: {} })}
        submenu={false}
        workloadType="pods"
        selectedK8sContexts={[]}
      />,
    );

    await waitFor(() => expect(notify).toHaveBeenCalled());
    expect(notify.mock.calls[0][0].message).toBe(ACTION_TYPES.FETCH_MESHSYNC_RESOURCES.error_msg);
  });

  it('preserves the MeshKit message when suggestedRemediation is malformed', async () => {
    fetchResources.mockImplementationOnce(() => ({
      unsubscribe: vi.fn(),
      unwrap: () =>
        Promise.reject({
          status: 500,
          meshkit: { message: 'boom', suggestedRemediation: 'not a list' },
        }),
    }));

    render(
      <ResourcesTable
        updateProgress={vi.fn()}
        k8sConfig={{}}
        useResourceConfig={() => ({ name: 'Pod', columns: [], options: {} })}
        submenu={false}
        workloadType="pods"
        selectedK8sContexts={[]}
      />,
    );

    await waitFor(() => expect(notify).toHaveBeenCalled());
    expect(notify.mock.calls[0][0].message).toBe('**boom**');
  });
});

describe('resources-table sorting', () => {
  const columns = [
    { name: 'metadata.name' },
    { name: 'apiVersion' },
    { name: 'metadata.namespace' },
  ];

  const renderTable = () =>
    render(
      <ResourcesTable
        updateProgress={vi.fn()}
        k8sConfig={{}}
        useResourceConfig={() => ({ name: 'Pod', columns, options: {} })}
        submenu={false}
        workloadType="pods"
        selectedK8sContexts={[]}
      />,
    );

  const lastFetchArgs = () => fetchResources.mock.calls.at(-1)?.[0];

  // The table announces the new direction as "<text> : ascending|descending|none".
  const sortBy = (activeColumn: number, direction: string) =>
    act(() =>
      tableOptions.current.onTableChange('sort', {
        activeColumn,
        announceText: `Table now sorted by ${columns[activeColumn].name} : ${direction}`,
      }),
    );

  beforeEach(() => {
    routerState.isReady = true;
    routerState.query = {};
    clusterIds.current = ['cluster-1'];
    fetchResources.mockClear();
  });

  afterEach(() => {
    clusterIds.current = [];
  });

  it('clears the order on the third click instead of keeping it descending', async () => {
    renderTable();

    sortBy(1, 'ascending');
    await waitFor(() => expect(lastFetchArgs()).toMatchObject({ order: 'api_version asc' }));

    sortBy(1, 'descending');
    await waitFor(() => expect(lastFetchArgs()).toMatchObject({ order: 'api_version desc' }));

    sortBy(1, 'none');
    await waitFor(() => expect(lastFetchArgs()).toMatchObject({ order: '' }));
  });

  it('clears the order on the third click even while the earlier fetches are pending', async () => {
    // Pending fetches never update the resources, so the table options (and the
    // sortOrder they captured on the first render) are not rebuilt between clicks.
    const echoPage = fetchResources.getMockImplementation();
    fetchResources.mockImplementation(() => ({
      unsubscribe: vi.fn(),
      unwrap: () => new Promise(() => {}),
    }));
    try {
      renderTable();

      sortBy(1, 'ascending');
      sortBy(1, 'descending');
      await waitFor(() => expect(lastFetchArgs()).toMatchObject({ order: 'api_version desc' }));

      sortBy(1, 'none');
      await waitFor(() => expect(lastFetchArgs()).toMatchObject({ order: '' }));
    } finally {
      fetchResources.mockImplementation(echoPage);
    }
  });

  it('sorts metadata columns by the column name the server accepts', async () => {
    // The server only orders by its own columns (e.g. "namespace"), so a
    // "metadata.namespace" order is dropped and the rows come back unsorted.
    renderTable();

    sortBy(2, 'ascending');
    await waitFor(() => expect(lastFetchArgs()).toMatchObject({ order: 'namespace asc' }));

    sortBy(2, 'descending');
    await waitFor(() => expect(lastFetchArgs()).toMatchObject({ order: 'namespace desc' }));

    sortBy(2, 'none');
    await waitFor(() => expect(lastFetchArgs()).toMatchObject({ order: '' }));
  });

  it('reads the direction from the end of the announcement when the label holds the separator', async () => {
    renderTable();

    const announce = (direction: string) =>
      act(() =>
        tableOptions.current.onTableChange('sort', {
          activeColumn: 1,
          announceText: `Table now sorted by Version : API : ${direction}`,
        }),
      );

    announce('ascending');
    await waitFor(() => expect(lastFetchArgs()).toMatchObject({ order: 'api_version asc' }));

    announce('descending');
    await waitFor(() => expect(lastFetchArgs()).toMatchObject({ order: 'api_version desc' }));

    announce('none');
    await waitFor(() => expect(lastFetchArgs()).toMatchObject({ order: '' }));
  });
});
