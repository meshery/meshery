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
  canSpy,
  widthSpy,
  dataTableToolbarSpy,
  wizardProps,
  PROFILES_QUERY_RESULT,
  EMPTY_PROFILES_QUERY_RESULT,
  queryState,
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
  return {
    getProfilesQuery: vi.fn(),
    canSpy: vi.fn(() => true),
    widthSpy: vi.fn(() => 1024),
    dataTableToolbarSpy: vi.fn(),
    wizardProps: { current: null as any },
    PROFILES_QUERY_RESULT: populatedResult,
    EMPTY_PROFILES_QUERY_RESULT: emptyResult,
    queryState: { current: populatedResult },
  };
});

vi.mock('@/rtk-query/performance-profile', () => ({
  useDeletePerformanceProfileMutation: () => [vi.fn()],
  useGetPerformanceProfilesQuery: (args: unknown, options: unknown) => {
    getProfilesQuery(args, options);
    return queryState.current;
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
  default: ({ page, setPage }: any) => (
    <div>
      <span data-testid="grid-page">{page}</span>
      <button data-testid="go-to-page-3" onClick={() => setPage(2)}>
        page 3
      </button>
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
    Modal: ({ open, title, children }: any) =>
      open ? (
        <div data-testid={title === 'Performance Profile Wizard' ? 'profile-modal' : 'other-modal'}>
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
    getProfilesQuery.mockClear();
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

  it('shows a timer the user can hide after the wizard has closed on submit', async () => {
    const user = userEvent.setup();
    renderProfiles();
    await user.click(screen.getByRole('button', { name: 'Add Performance Profile' }));
    const { closeModal, onRunStart } = wizardProps.current;
    act(() => {
      onRunStart({ id: 'run-1', duration: '30s' });
      closeModal();
    });
    expect(screen.queryByTestId('profile-modal')).toBeNull();
    expect(screen.getByText('30')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Hide timer' }));
    expect(screen.queryByRole('button', { name: 'Hide timer' })).toBeNull();
  });

  it('closes the timer when its own run ends, not when an earlier run does', async () => {
    const user = userEvent.setup();
    renderProfiles();
    await user.click(screen.getByRole('button', { name: 'Add Performance Profile' }));
    const { onRunStart, onRunEnd } = wizardProps.current;
    const [first, second] = [
      { id: 'run-1', duration: '30s' },
      { id: 'run-2', duration: '30s' },
    ];
    act(() => onRunStart(first));
    act(() => onRunStart(second));

    act(() => onRunEnd(first));
    expect(screen.getByRole('button', { name: 'Hide timer' })).toBeInTheDocument();

    act(() => onRunEnd(second));
    expect(screen.queryByRole('button', { name: 'Hide timer' })).toBeNull();
  });

  it('keeps the timer at zero until the run ends', async () => {
    const user = userEvent.setup();
    renderProfiles();
    await user.click(screen.getByRole('button', { name: 'Add Performance Profile' }));
    const { onRunStart, onRunEnd } = wizardProps.current;
    const run = { id: 'run-1', duration: '2s' };
    vi.useFakeTimers();
    try {
      act(() => onRunStart(run));
      act(() => {
        vi.advanceTimersByTime(5000);
      });
      expect(within(screen.getByTestId('other-modal')).getByText('0')).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Hide timer' })).toBeInTheDocument();

      act(() => onRunEnd(run));
      expect(screen.queryByRole('button', { name: 'Hide timer' })).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });

  it('restarts the countdown when a new run of the same length replaces the one on display', async () => {
    const user = userEvent.setup();
    renderProfiles();
    await user.click(screen.getByRole('button', { name: 'Add Performance Profile' }));
    const { onRunStart } = wizardProps.current;
    vi.useFakeTimers();
    try {
      act(() => onRunStart({ id: 'run-1', duration: '30s' }));
      act(() => {
        vi.advanceTimersByTime(10000);
      });
      expect(screen.getByText('20')).toBeInTheDocument();

      act(() => onRunStart({ id: 'run-2', duration: '30s' }));
      expect(screen.getByText('30')).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });
});
