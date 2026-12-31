import React from 'react';
import { act, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { SistentThemeProvider } from '@sistent/sistent';

// PerformanceProfiles is the table+grid view manager for performance
// profiles. Its children (grid, table, modals, the performance wizard) are
// stubbed here; the grid itself is unit-tested in
// PerformanceProfileGrid.test.tsx and the full page is covered by the
// playwright performance suite. These tests cover the page's own state:
// the page and search values it sends to the profiles query and its
// DataTableToolbar integration.

// Query results must be referentially stable across renders: the component
// copies them into state inside an effect keyed on the data object.
const {
  getProfilesQuery,
  getProfileByIdQuery,
  refetchProfileById,
  canSpy,
  widthSpy,
  dataTableToolbarSpy,
  wizardProps,
  PROFILES_QUERY_RESULT,
  EMPTY_PROFILES_QUERY_RESULT,
  queryState,
  profileDetailsQueryState,
} = vi.hoisted(() => {
  const populatedResult = {
    data: {
      profiles: [{ id: 'p1', name: 'profile-1' }],
      totalCount: 40,
      pageSize: 10,
    },
    isFetching: false,
    isError: false,
    error: undefined,
    refetch: () => {},
  };
  const emptyResult = {
    data: {
      profiles: [],
      totalCount: 0,
      pageSize: 10,
    },
    isFetching: false,
    isError: false,
    error: undefined,
    refetch: () => {},
  };
  const refetchProfileById = vi.fn(() => ({ unwrap: () => Promise.resolve({}) }));
  const defaultProfileDetailsResult = {
    currentData: undefined as any,
    isFetching: false,
    isError: false,
    requestId: undefined as string | undefined,
    refetch: refetchProfileById,
  };
  return {
    getProfilesQuery: vi.fn(),
    getProfileByIdQuery: vi.fn(),
    refetchProfileById,
    canSpy: vi.fn(() => true),
    widthSpy: vi.fn(() => 1024),
    dataTableToolbarSpy: vi.fn(),
    wizardProps: { current: null as any },
    PROFILES_QUERY_RESULT: populatedResult,
    EMPTY_PROFILES_QUERY_RESULT: emptyResult,
    queryState: { current: populatedResult },
    profileDetailsQueryState: { current: defaultProfileDetailsResult },
  };
});

vi.mock('@/rtk-query/performance-profile', () => ({
  useDeletePerformanceProfileMutation: () => [vi.fn()],
  useGetPerformanceProfilesQuery: (args: unknown, options: unknown) => {
    getProfilesQuery(args, options);
    return queryState.current;
  },
  useGetPerformanceProfileByIdQuery: (args: unknown, options: unknown) => {
    getProfileByIdQuery(args, options);
    return profileDetailsQueryState.current;
  },
}));

vi.mock('react-redux', () => ({
  useDispatch: () => vi.fn(),
  useSelector: (selector: (state: unknown) => unknown) =>
    selector({ ui: { providerCapabilities: {} } }),
}));

vi.mock('@/store/slices/mesheryUi', () => ({ updateProgressAction: vi.fn() }));
vi.mock('@/utils/hooks/useNotification', () => ({ useNotification: () => ({ notify: vi.fn() }) }));
vi.mock('@/utils/dimension', () => ({ useWindowDimensions: () => ({ width: widthSpy() }) }));
vi.mock('@/utils/responsive-column', () => ({ updateVisibleColumns: () => ({}) }));
vi.mock('@/utils/provider', () => ({ isLocalProvider: () => false }));
vi.mock('@/utils/utils', () => ({ ConditionalTooltip: ({ children }: any) => <>{children}</> }));
vi.mock('@meshery/schemas/permissions', () => ({
  Keys: new Proxy({}, { get: () => ({ id: 'id', function: 'fn' }) }),
}));

vi.mock('./index', () => ({
  default: (props: any) => {
    wizardProps.current = props;
    return null;
  },
}));
vi.mock('./PerformanceTestResults', () => ({
  default: ({ testResult, onBack }: any) => (
    <button data-testid="run-results" onClick={onBack}>
      {testResult.map((result: any) => result.mesheryId).join(',')}
    </button>
  ),
}));
vi.mock('./PerformanceResults', () => ({ default: () => null }));
vi.mock('../general/PromptComponent', () => ({ default: React.forwardRef(() => null) }));
vi.mock('../general/error-404', () => ({ default: () => <div>no access</div> }));
vi.mock('../connections/common', () => ({
  DefaultTableCell: () => null,
  SortableTableCell: () => null,
}));
vi.mock('./style', () => ({
  ButtonTextWrapper: ({ children }: any) => <span>{children}</span>,
  ProfileContainer: ({ children }: any) => <div>{children}</div>,
}));
vi.mock('./PerformanceProfileGrid', () => ({
  default: ({ profiles, setProfileForModal, page, setPage }: any) => (
    <div>
      <span data-testid="grid-page">{page}</span>
      <button data-testid="go-to-page-3" onClick={() => setPage(2)}>
        page 3
      </button>
      {profiles?.[0] ? (
        <button data-testid="edit-first-profile" onClick={() => setProfileForModal(profiles[0])}>
          edit first
        </button>
      ) : null}
    </div>
  ),
}));

vi.mock('@sistent/sistent', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@sistent/sistent')>();
  return {
    ...actual,
    DataTableToolbar: (props: any) => {
      dataTableToolbarSpy(props);
      return <actual.DataTableToolbar {...props} />;
    },
    ResponsiveDataTable: () => <div data-testid="profiles-table" />,
    CustomColumnVisibilityControl: () => <button data-testid="column-visibility-control" />,
    Modal: ({ open, title, closeModal, children }: any) =>
      open ? (
        <div data-testid={title === 'Performance Profile Wizard' ? 'profile-modal' : 'other-modal'}>
          {title === 'Performance Profile Wizard' ? (
            <button data-testid="close-profile-modal" onClick={closeModal}>
              close
            </button>
          ) : null}
          {children}
        </div>
      ) : null,
    SearchBar: ({ onSearch, expanded, setExpanded }: any) => (
      <div>
        <button data-testid="search-load" onClick={() => onSearch('load')}>
          search
        </button>
        <button data-testid="toggle-search-expand" onClick={() => setExpanded(!expanded)}>
          expand
        </button>
      </div>
    ),
    useHasPermission: (key: any) => canSpy(key),
  };
});

import PerformanceProfiles from './PerformanceProfiles';

const lastQueryArgs = () => getProfilesQuery.mock.calls.at(-1)?.[0];

const renderProfiles = () =>
  render(
    <SistentThemeProvider initialMode="light">
      <PerformanceProfiles />
    </SistentThemeProvider>,
  );

describe('PerformanceProfiles', () => {
  beforeEach(() => {
    canSpy.mockReturnValue(true);
    widthSpy.mockReturnValue(1024);
    queryState.current = PROFILES_QUERY_RESULT;
    profileDetailsQueryState.current = {
      currentData: undefined,
      isFetching: false,
      isError: false,
      requestId: undefined,
      refetch: refetchProfileById,
    };
    wizardProps.current = null;
    getProfilesQuery.mockClear();
    getProfileByIdQuery.mockClear();
    refetchProfileById.mockClear();
    dataTableToolbarSpy.mockClear();
  });

  it('goes back to the first page when the search changes', async () => {
    const user = userEvent.setup();
    renderProfiles();

    await user.click(screen.getByTestId('go-to-page-3'));
    expect(lastQueryArgs()).toMatchObject({ page: 2, search: '' });
    expect(screen.getByTestId('grid-page')).toHaveTextContent('2');

    await user.click(screen.getByTestId('search-load'));
    expect(lastQueryArgs()).toMatchObject({ page: 0, search: 'load' });
    expect(screen.getByTestId('grid-page')).toHaveTextContent('0');
  });

  it('renders 404 fallback and skips query when view permission is denied', () => {
    canSpy.mockReturnValue(false);
    renderProfiles();

    expect(screen.getByText('no access')).toBeInTheDocument();
    expect(getProfilesQuery).toHaveBeenCalledWith(
      expect.anything(),
      expect.objectContaining({ skip: true }),
    );
    expect(getProfileByIdQuery).toHaveBeenCalledWith(
      expect.anything(),
      expect.objectContaining({ skip: true }),
    );
  });

  it('loads profile details once per open, waits past stale cache, and retries only on click', async () => {
    const staleProfile = {
      id: 'p1',
      name: 'stale-profile',
      endpoints: ['https://stale.example.com'],
      schedule: 'stale-schedule',
    };
    const freshProfile = {
      id: 'p1',
      name: 'fresh-profile',
      endpoints: ['https://one.example.com', 'https://two.example.com'],
      schedule: 'schedule-uuid-123',
    };
    profileDetailsQueryState.current = {
      currentData: staleProfile,
      isFetching: false,
      isError: false,
      requestId: 'req-1',
      refetch: refetchProfileById,
    };
    const user = userEvent.setup();
    const { rerender } = renderProfiles();

    await user.click(screen.getByTestId('edit-first-profile'));
    expect(getProfileByIdQuery).toHaveBeenLastCalledWith(
      { id: 'p1' },
      { skip: false, refetchOnMountOrArgChange: true },
    );
    expect(refetchProfileById).not.toHaveBeenCalled();
    expect(screen.getByText('Loading performance profile...')).toBeInTheDocument();
    expect(wizardProps.current).toBeNull();

    profileDetailsQueryState.current = {
      currentData: staleProfile,
      isFetching: false,
      isError: true,
      requestId: 'req-2',
      refetch: refetchProfileById,
    };
    rerender(
      <SistentThemeProvider initialMode="light">
        <PerformanceProfiles />
      </SistentThemeProvider>,
    );
    await user.click(screen.getByRole('button', { name: 'Retry' }));
    expect(refetchProfileById).toHaveBeenCalledTimes(1);

    profileDetailsQueryState.current = {
      currentData: freshProfile,
      isFetching: false,
      isError: false,
      requestId: 'req-3',
      refetch: refetchProfileById,
    };
    rerender(
      <SistentThemeProvider initialMode="light">
        <PerformanceProfiles />
      </SistentThemeProvider>,
    );
    expect(wizardProps.current).toMatchObject({
      performanceProfileID: 'p1',
      profileName: 'fresh-profile',
      url: 'https://one.example.com',
      endpoints: freshProfile.endpoints,
      schedule: 'schedule-uuid-123',
    });
  });

  it('reuses an in-flight profile detail request when reopened before it settles', async () => {
    const freshProfile = {
      id: 'p1',
      name: 'fresh-profile',
      endpoints: ['https://one.example.com', 'https://two.example.com'],
      schedule: 'schedule-uuid-123',
    };
    profileDetailsQueryState.current = {
      currentData: undefined,
      isFetching: true,
      isError: false,
      requestId: 'req-1',
      refetch: refetchProfileById,
    };
    const user = userEvent.setup();
    const { rerender } = renderProfiles();

    await user.click(screen.getByTestId('edit-first-profile'));
    expect(screen.getByText('Loading performance profile...')).toBeInTheDocument();

    await user.click(screen.getByTestId('close-profile-modal'));
    expect(screen.queryByTestId('profile-modal')).toBeNull();

    await user.click(screen.getByTestId('edit-first-profile'));
    expect(screen.getByText('Loading performance profile...')).toBeInTheDocument();

    profileDetailsQueryState.current = {
      currentData: freshProfile,
      isFetching: false,
      isError: false,
      requestId: 'req-1',
      refetch: refetchProfileById,
    };
    rerender(
      <SistentThemeProvider initialMode="light">
        <PerformanceProfiles />
      </SistentThemeProvider>,
    );

    expect(wizardProps.current).toMatchObject({
      performanceProfileID: 'p1',
      profileName: 'fresh-profile',
      endpoints: freshProfile.endpoints,
      schedule: 'schedule-uuid-123',
    });
  });

  it('shows Retry when a reused in-flight request fails after reopen', async () => {
    profileDetailsQueryState.current = {
      currentData: undefined,
      isFetching: true,
      isError: false,
      requestId: 'req-1',
      refetch: refetchProfileById,
    };
    const user = userEvent.setup();
    const { rerender } = renderProfiles();

    await user.click(screen.getByTestId('edit-first-profile'));
    await user.click(screen.getByTestId('close-profile-modal'));
    await user.click(screen.getByTestId('edit-first-profile'));

    profileDetailsQueryState.current = {
      currentData: undefined,
      isFetching: false,
      isError: true,
      requestId: 'req-1',
      refetch: refetchProfileById,
    };
    rerender(
      <SistentThemeProvider initialMode="light">
        <PerformanceProfiles />
      </SistentThemeProvider>,
    );

    expect(screen.getByText('Failed to load performance profile details.')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Retry' }));
    expect(refetchProfileById).toHaveBeenCalledTimes(1);
  });

  it('reuses an in-flight profile detail request across a permission toggle', async () => {
    const freshProfile = {
      id: 'p1',
      name: 'fresh-profile',
      endpoints: ['https://one.example.com'],
      schedule: 'schedule-uuid-123',
    };
    profileDetailsQueryState.current = {
      currentData: undefined,
      isFetching: true,
      isError: false,
      requestId: 'req-1',
      refetch: refetchProfileById,
    };
    const user = userEvent.setup();
    const { rerender } = renderProfiles();

    await user.click(screen.getByTestId('edit-first-profile'));
    expect(screen.getByText('Loading performance profile...')).toBeInTheDocument();

    canSpy.mockReturnValue(false);
    rerender(
      <SistentThemeProvider initialMode="light">
        <PerformanceProfiles />
      </SistentThemeProvider>,
    );
    expect(screen.getByText('no access')).toBeInTheDocument();

    canSpy.mockReturnValue(true);
    rerender(
      <SistentThemeProvider initialMode="light">
        <PerformanceProfiles />
      </SistentThemeProvider>,
    );
    expect(screen.getByText('Loading performance profile...')).toBeInTheDocument();

    profileDetailsQueryState.current = {
      currentData: freshProfile,
      isFetching: false,
      isError: false,
      requestId: 'req-1',
      refetch: refetchProfileById,
    };
    rerender(
      <SistentThemeProvider initialMode="light">
        <PerformanceProfiles />
      </SistentThemeProvider>,
    );

    expect(wizardProps.current).toMatchObject({
      performanceProfileID: 'p1',
      profileName: 'fresh-profile',
      endpoints: freshProfile.endpoints,
      schedule: 'schedule-uuid-123',
    });
  });

  it('skips the profile detail query if view permission is revoked while a modal is open', async () => {
    const user = userEvent.setup();
    const { rerender } = renderProfiles();

    await user.click(screen.getByTestId('edit-first-profile'));
    expect(getProfileByIdQuery).toHaveBeenLastCalledWith(
      { id: 'p1' },
      { skip: false, refetchOnMountOrArgChange: true },
    );

    canSpy.mockReturnValue(false);
    rerender(
      <SistentThemeProvider initialMode="light">
        <PerformanceProfiles />
      </SistentThemeProvider>,
    );

    expect(screen.getByText('no access')).toBeInTheDocument();
    expect(getProfileByIdQuery).toHaveBeenLastCalledWith(
      { id: undefined },
      { skip: true, refetchOnMountOrArgChange: true },
    );
    expect(refetchProfileById).not.toHaveBeenCalled();
  });

  it('renders DataTableToolbar controls for grid and table views', async () => {
    const user = userEvent.setup();
    renderProfiles();

    const toolbar = screen.getByTestId('data-table-toolbar');
    const leftSection = within(toolbar).getByTestId('data-table-toolbar-left-section');
    const trailingControls = within(toolbar).getByTestId('data-table-toolbar-trailing-controls');

    expect(
      within(leftSection).getByRole('button', { name: 'Add Performance Profile' }),
    ).toBeInTheDocument();
    expect(within(trailingControls).getByLabelText('Switch View')).toBeInTheDocument();
    expect(within(trailingControls).queryByTestId('column-visibility-control')).toBeNull();

    await user.click(within(trailingControls).getByLabelText('Switch View'));

    expect(screen.getByTestId('profiles-table')).toBeInTheDocument();
    expect(within(trailingControls).getByTestId('column-visibility-control')).toBeInTheDocument();
    expect(within(trailingControls).getByLabelText('Switch View')).toBeInTheDocument();
  });

  it('passes compactTrailing={false} to DataTableToolbar on narrow mobile viewports', async () => {
    widthSpy.mockReturnValue(480);
    const user = userEvent.setup();
    renderProfiles();

    expect(dataTableToolbarSpy).toHaveBeenLastCalledWith(
      expect.objectContaining({ compactTrailing: false }),
    );

    const trailingControls = screen.getByTestId('data-table-toolbar-trailing-controls');
    const switchViewButton = within(trailingControls).getByLabelText('Switch View');
    expect(switchViewButton).toBeInTheDocument();

    await user.click(switchViewButton);

    expect(dataTableToolbarSpy).toHaveBeenLastCalledWith(
      expect.objectContaining({ compactTrailing: false }),
    );
    expect(within(trailingControls).getByTestId('column-visibility-control')).toBeInTheDocument();
    expect(within(trailingControls).getByLabelText('Switch View')).toBeInTheDocument();
  });

  it('hides toolbar Add button while search is expanded on narrow viewports', async () => {
    widthSpy.mockReturnValue(400);
    const user = userEvent.setup();
    renderProfiles();

    expect(screen.getByTestId('data-table-toolbar-left-section')).toBeInTheDocument();
    await user.click(screen.getByTestId('toggle-search-expand'));

    expect(screen.queryByTestId('data-table-toolbar-left-section')).toBeNull();
    expect(screen.getByTestId('data-table-toolbar-trailing-controls')).toBeInTheDocument();
  });

  it('omits toolbar Add button in empty grid view and opens wizard when clicked', async () => {
    queryState.current = EMPTY_PROFILES_QUERY_RESULT;
    const user = userEvent.setup();
    renderProfiles();

    expect(screen.queryByTestId('data-table-toolbar-left-section')).toBeNull();

    const addButtons = screen.getAllByRole('button', { name: 'Add Performance Profile' });
    expect(addButtons).toHaveLength(1);

    await user.click(screen.getByLabelText('Switch View'));
    expect(
      within(screen.getByTestId('data-table-toolbar-left-section')).getByRole('button', {
        name: 'Add Performance Profile',
      }),
    ).toBeInTheDocument();

    await user.click(
      within(screen.getByTestId('data-table-toolbar-left-section')).getByRole('button', {
        name: 'Add Performance Profile',
      }),
    );
    expect(screen.getByTestId('profile-modal')).toBeInTheDocument();
  });

  it('shows the results of a run that completes after the wizard has closed', async () => {
    const user = userEvent.setup();
    renderProfiles();

    await user.click(screen.getByRole('button', { name: 'Add Performance Profile' }));
    const { closeModal, onRunComplete } = wizardProps.current;
    act(() => closeModal());
    expect(screen.queryByTestId('profile-modal')).toBeNull();
    expect(screen.queryByTestId('run-results')).toBeNull();

    act(() => onRunComplete([{ mesheryId: 'result-1' }, { mesheryId: 'result-2' }]));
    expect(screen.getByTestId('run-results')).toHaveTextContent('result-1,result-2');

    await user.click(screen.getByTestId('run-results'));
    expect(screen.queryByTestId('run-results')).toBeNull();
  });

  it('queues a run that completes while another run is on display', async () => {
    const user = userEvent.setup();
    renderProfiles();
    await user.click(screen.getByRole('button', { name: 'Add Performance Profile' }));
    const { closeModal, onRunComplete } = wizardProps.current;
    act(() => closeModal());

    act(() => onRunComplete([{ mesheryId: 'run-a' }]));
    act(() => onRunComplete([{ mesheryId: 'run-b' }]));
    expect(screen.getByTestId('run-results')).toHaveTextContent('run-a');

    await user.click(screen.getByTestId('run-results'));
    expect(screen.getByTestId('run-results')).toHaveTextContent('run-b');

    await user.click(screen.getByTestId('run-results'));
    expect(screen.queryByTestId('run-results')).toBeNull();
  });
});
