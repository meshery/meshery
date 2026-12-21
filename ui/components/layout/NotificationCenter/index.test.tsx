import React from 'react';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('../../shared/Modal/ConfirmModal', () => ({
  default: ({ isOpen, title, message, onClose, onConfirm, isConfirmDisabled }: any) =>
    isOpen ? (
      <div role="dialog" aria-label={title}>
        <p>{message}</p>
        <button onClick={onClose}>Cancel</button>
        <button onClick={onConfirm} disabled={isConfirmDisabled}>
          Delete
        </button>
      </div>
    ) : null,
}));

// jsdom does not implement IntersectionObserver; EventsView constructs one
// inline so we need a minimal polyfill.
class IntersectionObserverPolyfill {
  observe = vi.fn();
  unobserve = vi.fn();
  disconnect = vi.fn();
  takeRecords = () => [];
  root = null;
  rootMargin = '';
  thresholds = [];
  constructor() {}
}
(globalThis as any).IntersectionObserver =
  (globalThis as any).IntersectionObserver || IntersectionObserverPolyfill;

// Hoisted store-ish state we can swap between tests.
const markAllState = { isLoading: false };
const dispatchMock = vi.fn();
const notifyMock = vi.fn();
const fetchEventsMock = vi.fn();
const deleteEventsMutation = vi.fn();
const markAllEventsReadMutation = vi.fn(() => ({ unwrap: () => Promise.resolve({}) }));
const updateEventsMutation = vi.fn();
const selectedMutations = { deleting: false, updating: false };
const summaryQuery: { data: any; error: any; isLoading: boolean } = {
  data: { countBySeverityLevel: [], readCount: 0 },
  error: null,
  isLoading: false,
};

const sliceState = {
  isNotificationCenterOpen: true,
  events: [{ id: 'e1', description: 'Event 1', severity: 'informational', status: 'unread' }],
  areAllChecked: false,
  checkedEvents: [] as { id: string }[],
  selectedSeverity: 'informational',
  hasMore: false,
  loadError: false,
  filters: {} as Record<string, unknown>,
  view_to_fetch_on_open: { page: 0, filters: {} },
  uiConfig: { title: 'Notifications', history_mode: false, icon: null },
};

vi.mock('react-redux', () => ({
  useDispatch: () => dispatchMock,
  useStore: () => null,
  useSelector: (sel: any) =>
    sel({
      events: {
        ui: sliceState.uiConfig,
        isNotificationCenterOpen: sliceState.isNotificationCenterOpen,
        current_view: {
          has_more: sliceState.hasMore,
          page: 0,
          load_error: sliceState.loadError,
          filters: sliceState.filters,
        },
        view_to_fetch_on_open: sliceState.view_to_fetch_on_open,
      },
    }),
  Provider: ({ children }: any) => <>{children}</>,
}));

vi.mock('../../../store/slices/events', () => ({
  closeNotificationCenter: () => ({ type: 'events/closeNotificationCenter' }),
  loadEvents: (...args: unknown[]) => ({ type: 'events/loadEvents', args }),
  loadNextPage: (...args: unknown[]) => ({ type: 'events/loadNextPage', args }),
  retryCurrentPage: (...args: unknown[]) => ({ type: 'events/retryCurrentPage', args }),
  selectAreAllEventsChecked: () => sliceState.areAllChecked,
  selectCheckedEvents: () => sliceState.checkedEvents,
  selectEvents: () => sliceState.events,
  selectLoadError: () => sliceState.loadError,
  selectSeverity: () => sliceState.selectedSeverity,
  toggleNotificationCenter: () => ({ type: 'events/toggleNotificationCenter' }),
  updateCheckAllEvents: (payload: any) => ({
    type: 'events/updateCheckAllEvents',
    payload,
  }),
}));

const deleteAllRun = {
  deleteAll: vi.fn(),
  isPending: false,
  error: null as Error | null,
  onSettled: () => {},
};
vi.mock('./deleteAllNotifications', () => ({
  fetchAfterPendingRead: (_store: unknown, fetch: unknown) => fetch,
  useDeleteAllNotifications: (onSettled: () => void) => {
    deleteAllRun.onSettled = onSettled;
    return deleteAllRun;
  },
}));

vi.mock('../../../rtk-query/notificationCenter', () => ({
  useDeleteEventsMutation: () => [deleteEventsMutation, { isLoading: selectedMutations.deleting }],
  useGetEventsSummaryQuery: () => summaryQuery,
  useLazyGetEventsQuery: () => [fetchEventsMock, { isFetching: false }],
  useUpdateEventsMutation: () => [updateEventsMutation, { isLoading: selectedMutations.updating }],
  useMarkAllEventsReadMutation: () => [markAllEventsReadMutation, markAllState],
}));

vi.mock('@xstate/react', () => ({
  useActorRef: () => ({ send: vi.fn() }),
}));

vi.mock('machines/operationsCenter', () => ({
  operationsCenterActor: { id: 'ops' },
}));

vi.mock('../../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: notifyMock }),
}));

vi.mock('@sistent/sistent', () => ({
  alpha: (c: string) => c,
  Box: ({ children, ...props }: any) => <div {...props}>{children}</div>,
  Button: ({ children, onClick, ...props }: any) => (
    <button type="button" onClick={onClick} {...props}>
      {children}
    </button>
  ),
  Checkbox: ({ checked, onChange, disabled }: any) => (
    <input
      type="checkbox"
      data-testid="bulk-checkbox"
      disabled={disabled}
      checked={Boolean(checked)}
      readOnly
      onChange={(e) => onChange?.(e, e.target.checked)}
    />
  ),
  CircularProgress: () => <div data-testid="loading" />,
  ClickAwayListener: ({ children, onClickAway }: any) => (
    <>
      <div data-testid="outside-area" onClick={(e) => onClickAway?.(e)} />
      {children}
    </>
  ),
  Collapse: ({ in: open, children }: any) =>
    open ? <div data-testid="collapse-open">{children}</div> : null,
  CustomTooltip: ({ children, title }: any) => (
    <div data-testid="tooltip" data-title={title}>
      {children}
    </div>
  ),
  Divider: () => <hr />,
  ErrorBoundary: ({ children }: any) => <>{children}</>,
  IconButton: ({ children, onClick, disabled }: any) => (
    <button type="button" disabled={disabled} onClick={onClick}>
      {children}
    </button>
  ),
  NoSsr: ({ children }: any) => <>{children}</>,
  Typography: ({ children, ...props }: any) => <span {...props}>{children}</span>,
  useTheme: () => ({
    palette: {
      mode: 'light',
      icon: { secondary: '#888' },
      text: { primary: '#000' },
    },
  }),
  DeleteIcon: () => <svg data-testid="delete-icon" />,
}));

vi.mock('./filter', () => ({
  default: ({ handleFilter }: any) => (
    <button
      data-testid="filter-button"
      type="button"
      onClick={() => handleFilter({ status: 'read' })}
    >
      Filter
    </button>
  ),
}));

vi.mock('../../../assets/icons/BellIcon', () => ({
  default: () => <svg data-testid="bell-icon" />,
}));

vi.mock('../../../assets/icons/DoneIcon', () => ({
  default: () => <svg data-testid="done-icon" />,
}));

vi.mock('../../../assets/icons/ReadIcon', () => ({
  default: () => <svg data-testid="read-icon" />,
}));

vi.mock('../../../assets/icons/UnreadIcon', () => ({
  default: () => <svg data-testid="unread-icon" />,
}));

vi.mock('../../../css/icons.styles', () => ({
  iconMedium: { height: '20px' },
}));

vi.mock('./constants', () => ({
  NOTIFICATION_CENTER_TOGGLE_CLASS: 'toggle-notification-center',
  SEVERITY: {
    INFO: 'informational',
    ERROR: 'error',
    WARNING: 'warning',
    SUCCESS: 'success',
  },
  STATUS: { READ: 'read', UNREAD: 'unread' },
  SEVERITY_STYLE: {
    informational: { icon: () => <svg data-testid="sev-info" />, color: '#info' },
    error: { icon: () => <svg data-testid="sev-error" />, color: '#err' },
    warning: { icon: () => <svg data-testid="sev-warning" />, color: '#warn' },
    success: { icon: () => <svg data-testid="sev-success" />, color: '#suc' },
  },
  getStatusStyle: () => ({
    read: { icon: () => <svg data-testid="status-read" />, color: '#read' },
  }),
}));

vi.mock('./notification', () => ({
  default: ({ event_id }: any) => (
    <div data-testid={`notification-${event_id}`}>notification {event_id}</div>
  ),
}));

vi.mock('./notificationCenter.style', () => ({
  Container: ({ children, ...props }: any) => <div {...props}>{children}</div>,
  DarkBackdrop: () => <div data-testid="backdrop" />,
  NotificationButton: ({ children, onClick, onMouseOver, onMouseLeave, ...props }: any) => (
    <button
      type="button"
      data-testid="notification-button"
      onClick={onClick}
      onMouseOver={onMouseOver}
      onMouseLeave={onMouseLeave}
      {...props}
    >
      {children}
    </button>
  ),
  NotificationContainer: ({ children, ...props }: any) => <div {...props}>{children}</div>,
  SeverityChips: ({ children, ...props }: any) => <div {...props}>{children}</div>,
  SeverityChip: ({ children, ...props }: any) => <div {...props}>{children}</div>,
  SideList: ({ children, ...props }: any) => <div {...props}>{children}</div>,
  StyledBadge: ({ children, badgeContent, badgeColor }: any) => (
    <div data-testid="styled-badge" data-content={badgeContent} data-color={badgeColor}>
      {children}
    </div>
  ),
  StyledNotificationDrawer: ({ children, open, ...rest }: any) => (
    <div data-testid="drawer" data-open={String(Boolean(open))}>
      {children}
    </div>
  ),
  Title: ({ children, ...props }: any) => <div {...props}>{children}</div>,
  TitleBellIcon: ({ children, onClick }: any) => (
    <button type="button" onClick={onClick} data-testid="title-bell">
      {children}
    </button>
  ),
}));

vi.mock('../../shared/ErrorBoundary/ErrorBoundary', () => ({
  default: () => <div data-testid="error-fallback" />,
}));

vi.mock('../../../utils/Elements', () => ({
  hasClass: () => false,
}));

import NotificationCenter, {
  NotificationCenterContext,
  NotificationCenterProvider,
  NotificationDrawerButton,
} from './index';

beforeEach(() => {
  dispatchMock.mockReset();
  notifyMock.mockReset();
  fetchEventsMock.mockReset();
  deleteEventsMutation.mockReset();
  updateEventsMutation.mockReset();
  markAllEventsReadMutation.mockClear();
  markAllState.isLoading = false;
  summaryQuery.data = { countBySeverityLevel: [], readCount: 0 };
  summaryQuery.error = null;
  summaryQuery.isLoading = false;
  sliceState.isNotificationCenterOpen = true;
  sliceState.events = [
    { id: 'e1', description: 'Event 1', severity: 'informational', status: 'unread' },
  ];
  sliceState.areAllChecked = false;
  sliceState.checkedEvents = [];
  sliceState.selectedSeverity = 'informational';
  sliceState.hasMore = false;
  sliceState.loadError = false;
  sliceState.filters = {};
  sliceState.view_to_fetch_on_open = { page: 0, filters: {} };
  sliceState.uiConfig = { title: 'Notifications', history_mode: false, icon: null };
  deleteAllRun.deleteAll.mockReset();
  deleteAllRun.isPending = false;
  deleteAllRun.error = null;
  selectedMutations.deleting = false;
  selectedMutations.updating = false;
});

const deleteAllButton = () => screen.getByRole('button', { name: /clear all notifications/i });
const selectedDeleteButton = () => screen.getByTestId('delete-icon').closest('button');
const lastLoadEventsArgs = () =>
  dispatchMock.mock.calls.filter(([action]) => action?.type === 'events/loadEvents').at(-1)?.[0]
    .args;

describe('Clear all notifications', () => {
  it('Clear all notifications: asks for confirmation before deleting hidden and unloaded notifications', () => {
    sliceState.events = [];
    render(<NotificationCenter />);

    fireEvent.click(deleteAllButton());

    expect(deleteAllRun.deleteAll).not.toHaveBeenCalled();
    expect(screen.getByRole('dialog').textContent).toContain(
      'Are you sure you want to delete all notifications, including read, unread, hidden and unloaded notifications? This action cannot be undone.',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
    expect(deleteAllRun.deleteAll).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.queryByTestId('bulk-checkbox')).not.toBeInTheDocument();
  });

  it('Clear all notifications: Cancel closes confirmation without deleting notifications', () => {
    render(<NotificationCenter />);
    fireEvent.click(deleteAllButton());
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(deleteAllRun.deleteAll).not.toHaveBeenCalled();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('blocks itself and the selection actions while it runs', () => {
    deleteAllRun.isPending = true;
    sliceState.checkedEvents = [{ id: 'e1' }];
    render(<NotificationCenter />);

    expect(deleteAllButton()).toBeDisabled();
    expect(deleteAllButton()).toHaveAttribute('aria-busy', 'true');
    expect(screen.getByTestId('bulk-checkbox')).toBeDisabled();
    expect(selectedDeleteButton()).toBeDisabled();
  });

  it('shows a failure with a retry', () => {
    deleteAllRun.error = new Error('Failed to fetch notifications. No notifications were deleted.');
    render(<NotificationCenter />);

    expect(screen.getByRole('alert')).toHaveTextContent(/No notifications were deleted/);
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(deleteAllRun.deleteAll).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
    expect(deleteAllRun.deleteAll).toHaveBeenCalledTimes(1);
  });

  it.each([
    { mutation: 'deleting', busy: { deleting: true, updating: false }, disabled: true },
    { mutation: 'updating', busy: { deleting: false, updating: true }, disabled: true },
    { mutation: 'idle', busy: { deleting: false, updating: false }, disabled: false },
  ])(
    'Clear all notifications: Retry disabled is $disabled while selected notifications are $mutation',
    ({ busy, disabled }) => {
      Object.assign(selectedMutations, busy);
      deleteAllRun.error = new Error(
        'Failed to fetch notifications. No notifications were deleted.',
      );
      render(<NotificationCenter />);
      const retry = screen.getByRole('button', { name: 'Retry' });

      expect(retry.hasAttribute('disabled')).toBe(disabled);
      fireEvent.click(retry);
      if (!disabled) fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
      expect(deleteAllRun.deleteAll).toHaveBeenCalledTimes(disabled ? 0 : 1);
    },
  );

  it('offers no retry when the listing was incomplete', () => {
    deleteAllRun.error = Object.assign(
      new Error('Clear all notifications: listing incomplete. No notifications were deleted.'),
      { stage: 'incomplete' },
    );
    render(<NotificationCenter />);

    expect(screen.getByRole('alert')).toHaveTextContent(/listing incomplete/);
    expect(screen.queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument();
  });

  it('reloads the first page with the filters last asked for once it settles', async () => {
    sliceState.view_to_fetch_on_open = { page: 0, filters: { status: 'unread' } };
    render(<NotificationCenter />);

    await act(async () => deleteAllRun.onSettled());
    expect(lastLoadEventsArgs()?.slice(1)).toEqual([0, { status: 'unread' }]);

    fireEvent.click(screen.getByTestId('filter-button'));
    await act(async () => deleteAllRun.onSettled());
    expect(lastLoadEventsArgs()?.slice(1)).toEqual([0, { status: 'read' }]);
  });

  it('keeps "delete selected" scoped to the checked notifications', async () => {
    sliceState.checkedEvents = [{ id: 'e1' }];
    deleteEventsMutation.mockReturnValue(Promise.resolve({ data: null }));
    render(<NotificationCenter />);

    await act(async () => {
      fireEvent.click(selectedDeleteButton()!);
    });

    expect(deleteEventsMutation).toHaveBeenCalledWith({ ids: ['e1'] });
    expect(deleteAllRun.deleteAll).not.toHaveBeenCalled();
    expect(dispatchMock).toHaveBeenCalledWith({
      type: 'events/updateCheckAllEvents',
      payload: false,
    });
  });

  it('preserves selection and notifies with server error detail when deleting selected notifications fails', async () => {
    sliceState.checkedEvents = [{ id: 'e1' }];
    deleteEventsMutation.mockReturnValue(
      Promise.resolve({ error: { status: 403, data: { error: 'Forbidden' } } }),
    );
    render(<NotificationCenter />);

    await act(async () => {
      fireEvent.click(selectedDeleteButton()!);
    });

    expect(dispatchMock).not.toHaveBeenCalledWith({
      type: 'events/updateCheckAllEvents',
      payload: false,
    });
    expect(notifyMock).toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'Failed to delete selected notifications: Forbidden',
        event_type: { type: 'error' },
      }),
    );
  });

  it('preserves selection on failed or rejected bulk status update and clears selection on success', async () => {
    sliceState.checkedEvents = [{ id: 'e1' }];
    updateEventsMutation.mockReturnValueOnce(Promise.resolve({ error: { status: 500 } }));
    render(<NotificationCenter />);

    const markReadBtn = screen.getByTestId('read-icon').closest('button')!;
    await act(async () => {
      fireEvent.click(markReadBtn);
    });

    expect(dispatchMock).not.toHaveBeenCalledWith({
      type: 'events/updateCheckAllEvents',
      payload: false,
    });
    expect(notifyMock).toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'Failed to mark selected notifications as read: status 500',
        event_type: { type: 'error' },
      }),
    );

    updateEventsMutation.mockReturnValueOnce(Promise.reject(new Error('Network offline')));
    await act(async () => {
      fireEvent.click(markReadBtn);
    });
    expect(notifyMock).toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'Failed to mark selected notifications as read: Network offline',
        event_type: { type: 'error' },
      }),
    );

    updateEventsMutation.mockReturnValueOnce(Promise.resolve({ data: {} }));
    await act(async () => {
      fireEvent.click(screen.getByTestId('read-icon').closest('button')!);
    });
    expect(dispatchMock).toHaveBeenCalledWith({
      type: 'events/updateCheckAllEvents',
      payload: false,
    });
  });
});

describe('NotificationCenter (default export)', () => {
  it('renders nothing when notification center is closed', () => {
    sliceState.isNotificationCenterOpen = false;
    const { container } = render(<NotificationCenter />);
    expect(container).toBeEmptyDOMElement();
  });

  it('renders the drawer when the notification center is open', () => {
    render(<NotificationCenter />);
    expect(screen.getByTestId('drawer')).toBeInTheDocument();
    // The mocked summary returns empty so default bell icon should render.
    expect(screen.getByTestId('notification-e1')).toBeInTheDocument();
  });

  it('dispatches loadEvents on initial mount', () => {
    render(<NotificationCenter />);
    expect(dispatchMock.mock.calls.some(([action]) => action?.type === 'events/loadEvents')).toBe(
      true,
    );
  });

  it('clicking the title bell icon closes the center', () => {
    render(<NotificationCenter />);
    fireEvent.click(screen.getByTestId('title-bell'));
    expect(
      dispatchMock.mock.calls.some(([action]) => action?.type === 'events/closeNotificationCenter'),
    ).toBe(true);
  });

  it('clicking the filter button reloads events with new filters', () => {
    render(<NotificationCenter />);
    fireEvent.click(screen.getByTestId('filter-button'));
    expect(dispatchMock.mock.calls.some(([action]) => action?.type === 'events/loadEvents')).toBe(
      true,
    );
  });

  it('shows a retry control and re-requests the page after a failed load', () => {
    sliceState.loadError = true;
    render(<NotificationCenter />);
    const retry = screen.getByText('Retry');
    expect(retry).toBeInTheDocument();
    fireEvent.click(retry);
    expect(dispatchMock).toHaveBeenCalledWith(
      expect.objectContaining({ type: 'events/retryCurrentPage' }),
    );
  });

  it('renders an empty state when there are no events', () => {
    sliceState.events = [];
    render(<NotificationCenter />);
    expect(screen.getByText(/No notifications to show/i)).toBeInTheDocument();
  });

  it('handles click-away safely when toggleButtonRef and drawerRef are null', () => {
    render(
      <NotificationCenterContext.Provider
        value={{
          drawerAnchorEl: null,
          setDrawerAnchor: vi.fn(),
          toggleButtonRef: null,
          operationsCenterActorRef: null,
        }}
      >
        <NotificationCenter />
      </NotificationCenterContext.Provider>,
    );
    fireEvent.click(screen.getByTestId('outside-area'));
    expect(
      dispatchMock.mock.calls.some(([action]) => action?.type === 'events/closeNotificationCenter'),
    ).toBe(true);
  });
});

describe('NotificationDrawerButton', () => {
  it('dispatches toggle when clicked and renders the navbar icon', () => {
    render(<NotificationDrawerButton />);
    fireEvent.click(screen.getByTestId('notification-button'));
    expect(
      dispatchMock.mock.calls.some(
        ([action]) => action?.type === 'events/toggleNotificationCenter',
      ),
    ).toBe(true);
  });

  it('shows a colored badge when there is an error-severity event', () => {
    summaryQuery.data = {
      countBySeverityLevel: [{ severity: 'error', count: 3 }],
      readCount: 0,
    };
    render(<NotificationDrawerButton />);
    expect(screen.getByTestId('styled-badge')).toHaveAttribute('data-content', '3');
  });

  it('shows a warning badge when only warnings are present', () => {
    summaryQuery.data = {
      countBySeverityLevel: [{ severity: 'warning', count: 2 }],
      readCount: 0,
    };
    render(<NotificationDrawerButton />);
    expect(screen.getByTestId('styled-badge')).toHaveAttribute('data-content', '2');
  });

  it('falls back to the bell icon when there are no errors or warnings', () => {
    summaryQuery.data = { countBySeverityLevel: [], readCount: 0 };
    render(<NotificationDrawerButton />);
    expect(screen.getByTestId('bell-icon')).toBeInTheDocument();
  });
});

describe('NotificationCenterProvider', () => {
  it('renders children and the drawer in the same tree', () => {
    sliceState.isNotificationCenterOpen = false;
    render(
      <NotificationCenterProvider>
        <span data-testid="child">child</span>
      </NotificationCenterProvider>,
    );
    expect(screen.getByTestId('child')).toBeInTheDocument();
  });

  it('exposes a context default with null refs', () => {
    const Spy = () => {
      const ctx = React.useContext(NotificationCenterContext);
      return <div data-testid="ctx-keys">{Object.keys(ctx).sort().join(',')}</div>;
    };
    render(<Spy />);
    expect(screen.getByTestId('ctx-keys')).toHaveTextContent(
      'drawerAnchorEl,operationsCenterActorRef,setDrawerAnchor,toggleButtonRef',
    );
  });
});

describe('NotificationCenter – "Mark all as read" button', () => {
  beforeEach(() => {
    summaryQuery.data = {
      countBySeverityLevel: [{ severity: 'informational', count: 1 }],
      readCount: 0,
    };
  });
  const MARK_ALL_TITLE = 'Mark all notifications as read';

  const findMarkAllButton = () => {
    const tooltip = screen
      .queryAllByTestId('tooltip')
      .find((el) => el.getAttribute('data-title') === MARK_ALL_TITLE);
    return tooltip ? within(tooltip).getByRole('button') : null;
  };

  it('is visible when nothing is selected', () => {
    render(<NotificationCenter />);
    expect(screen.queryByTestId('collapse-open')).not.toBeInTheDocument();
    expect(findMarkAllButton()).toBeInTheDocument();
  });

  it('stays visible next to the selection actions when notifications are checked', () => {
    sliceState.checkedEvents = [{ id: 'e1' }] as any;
    render(<NotificationCenter />);
    expect(screen.getByTestId('collapse-open')).toBeInTheDocument();
    expect(screen.getByTestId('delete-icon')).toBeInTheDocument();
    expect(findMarkAllButton()).toBeInTheDocument();
  });

  it('is hidden in the read view', () => {
    sliceState.filters = { status: 'read' };
    render(<NotificationCenter />);
    expect(findMarkAllButton()).not.toBeInTheDocument();
  });

  it('calls the mutation, clears the selection and reloads from page 0', async () => {
    render(<NotificationCenter />);
    dispatchMock.mockClear();

    fireEvent.click(findMarkAllButton() as HTMLElement);

    await waitFor(() => expect(markAllEventsReadMutation).toHaveBeenCalledTimes(1));
    await waitFor(() =>
      expect(dispatchMock).toHaveBeenCalledWith({
        type: 'events/loadEvents',
        args: [fetchEventsMock, 0, {}],
      }),
    );
    expect(dispatchMock).toHaveBeenCalledWith({
      type: 'events/updateCheckAllEvents',
      payload: false,
    });
  });

  it('does not reload the list when the request fails', async () => {
    markAllEventsReadMutation.mockImplementationOnce(() => ({
      unwrap: () => Promise.reject({ status: 405 }),
    }));
    render(<NotificationCenter />);
    dispatchMock.mockClear();

    await act(async () => {
      fireEvent.click(findMarkAllButton() as HTMLElement);
    });

    expect(markAllEventsReadMutation).toHaveBeenCalledTimes(1);
    expect(dispatchMock.mock.calls.some(([action]) => action?.type === 'events/loadEvents')).toBe(
      false,
    );
  });

  it('stays available when the filtered list is empty but unread notifications exist', () => {
    sliceState.events = [];
    render(<NotificationCenter />);
    expect(screen.queryByTestId('bulk-checkbox')).not.toBeInTheDocument();
    expect(findMarkAllButton()).toBeInTheDocument();
  });

  it('is not shown when there are no unread notifications at all', () => {
    sliceState.events = [];
    summaryQuery.data = { countBySeverityLevel: [], readCount: 0 };
    render(<NotificationCenter />);
    expect(findMarkAllButton()).not.toBeInTheDocument();
  });

  it('is hidden while a filter request is pending', async () => {
    let release: () => void = () => {};
    const pending = new Promise<void>((resolve) => {
      release = () => resolve();
    });
    dispatchMock.mockImplementation((action: any) =>
      action?.type === 'events/loadEvents' ? pending : undefined,
    );
    render(<NotificationCenter />);
    expect(findMarkAllButton()).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('filter-button'));
    expect(findMarkAllButton()).not.toBeInTheDocument();

    await act(async () => {
      release();
    });
    expect(findMarkAllButton()).toBeInTheDocument();
  });

  it('shows a spinner and disables the other bulk actions while the request is pending', () => {
    markAllState.isLoading = true;
    sliceState.checkedEvents = [{ id: 'e1' }] as any;
    render(<NotificationCenter />);

    expect(findMarkAllButton()).not.toBeInTheDocument();
    expect(screen.getAllByTestId('loading').length).toBeGreaterThan(0);
    expect(screen.getByTestId('delete-icon').closest('button')).toBeDisabled();
  });
});
