/* eslint-disable max-lines */
import React from 'react';
import { configureStore } from '@reduxjs/toolkit';
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { Provider } from 'react-redux';
import { afterAll, afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import api, { pinWrites } from '@/rtk-query/telemetryGrafana';
import TelemetryDashboards from './index';
import type { PinnedBoard } from './types';

const mocks = vi.hoisted(() => {
  vi.stubEnv('RTK_MESHERY_ENDPOINT_PREFIX', 'http://localhost');
  return { connections: vi.fn(), allowed: vi.fn() };
});
vi.mock('@/rtk-query/connection', () => ({
  useGetConnectionsQuery: (...args: unknown[]) => mocks.connections(...args),
}));
vi.mock('@/utils/context/ConnectionWizardContextProvider', () => ({
  useConnectionWizardModal: () => ({ openCreateConnection: vi.fn() }),
}));
vi.mock('../../general/error-404/index', () => ({
  default: () => <div data-testid="default-error" />,
}));
vi.mock('../common/ConnectionPicker', () => ({
  default: ({
    connections,
    value,
    onChange,
  }: {
    connections: { id: string; name: string }[];
    value: string;
    onChange: (id: string) => void;
  }) => (
    <select aria-label="Connection" value={value} onChange={(e) => onChange(e.target.value)}>
      {connections.map((connection) => (
        <option key={connection.id} value={connection.id}>
          {connection.name}
        </option>
      ))}
    </select>
  ),
}));
vi.mock('../common/PingStatus', () => ({ default: () => null }));
vi.mock('../common/TimeRangePicker', () => ({ default: () => null }));
vi.mock('../common/RefreshControl', () => ({ default: () => null }));
vi.mock('./BoardView', () => ({
  default: ({ board, onRemove }: { board: PinnedBoard; onRemove?: (b: PinnedBoard) => void }) => (
    <div>
      {board.title}
      <button disabled={!onRemove} onClick={() => onRemove?.(board)}>
        Remove {board.uid}
      </button>
    </div>
  ),
}));
vi.mock('@/components/shared/Modal/ConfirmModal', () => ({
  default: ({ isOpen, message, onClose, onConfirm, isConfirmDisabled }: any) =>
    isOpen ? (
      <div role="dialog">
        {message}
        <button onClick={onClose}>Cancel repair</button>
        <button disabled={isConfirmDisabled} onClick={onConfirm}>
          Remove invalid pins
        </button>
      </div>
    ) : null,
}));
vi.mock('@sistent/sistent', () => {
  const Container = ({ children, role }: React.ComponentProps<'div'>) => (
    <div role={role}>{children}</div>
  );
  const Button = ({
    children,
    onClick,
    disabled,
    component,
    href,
    'aria-label': label,
  }: React.ComponentProps<'button'> & { component?: string; href?: string }) =>
    component === 'a' ? (
      <a href={href} aria-label={label}>
        {children}
      </a>
    ) : (
      <button onClick={onClick} disabled={disabled}>
        {children}
      </button>
    );
  return {
    AddIcon: () => <span>+</span>,
    DoneIcon: () => <span>Added</span>,
    Box: ({ children, role, 'data-testid': testId }: React.ComponentProps<'div'>) => (
      <div role={role} data-testid={testId}>
        {children}
      </div>
    ),
    Button,
    IconButton: Button,
    CircularProgress: () => null,
    Drawer: ({ children, open }: React.PropsWithChildren<{ open: boolean }>) =>
      open ? <div>{children}</div> : null,
    InsertChartIcon: () => null,
    LaunchIcon: () => null,
    SearchIcon: () => null,
    WarningIcon: () => null,
    Chip: () => null,
    InputAdornment: Container,
    Typography: Container,
    Tooltip: ({ title, children }: React.PropsWithChildren<{ title: string }>) => (
      <span title={title}>{children}</span>
    ),
    TextField: ({ value, onChange }: React.ComponentProps<'input'>) => (
      <input value={value} onChange={onChange} />
    ),
    styled: (component: React.ElementType) => () => component,
    useHasPermission: () => mocks.allowed(),
    useTheme: () => ({ palette: { icon: { secondary: '#888' } } }),
  };
});

const existing = [
  { uid: 'saved-1', title: 'Saved 1' },
  { uid: 'saved-2', title: 'Saved 2' },
];
const addition = { uid: 'new', title: 'New dashboard' };
const pinWriteStarted = vi.fn();
const stores: ReturnType<typeof createStore>[] = [];
const createStore = () =>
  configureStore({
    reducer: { [api.reducerPath]: api.reducer, pinWrites },
    middleware: (defaults) =>
      defaults().concat(api.middleware, () => (next) => (action) => {
        if (api.endpoints.updatePinnedBoards.matchPending(action)) pinWriteStarted();
        return next(action);
      }),
  });
const deferred = () => {
  let resolve!: (response: Response) => void;
  const promise = new Promise<Response>((done) => (resolve = done));
  return { promise, resolve };
};

function mount({
  saved = { a: existing },
  read = () => undefined,
  write = () => undefined,
  panel = () => undefined,
  searchBoards = [{ ...addition, url: '/d/new' }],
}: {
  saved?: Record<string, PinnedBoard[]>;
  read?: (id: string, count: number) => Response | Promise<Response> | undefined;
  write?: (id: string) => Response | Promise<Response> | undefined;
  panel?: () => Response | Promise<Response> | undefined;
  searchBoards?: unknown[];
} = {}) {
  const posts: { connectionID: string; boards: PinnedBoard[] }[] = [];
  const reads: Record<string, number> = {};
  vi.stubGlobal('fetch', async (request: Request) => {
    const path = new URL(request.url).pathname;
    const connectionID = path.split('/')[4];
    if (path.endsWith('/pinned')) {
      if (request.method === 'POST') {
        const boards = (await request.json()) as PinnedBoard[];
        posts.push({ connectionID, boards });
        const response = write(connectionID);
        if (response) return response;
        saved[connectionID] = boards;
        return Response.json(boards);
      }
      reads[connectionID] = (reads[connectionID] ?? 0) + 1;
      return read(connectionID, reads[connectionID]) ?? Response.json(saved[connectionID] ?? []);
    }
    if (path.endsWith('/query_range_batch')) return panel();
    expect(path.endsWith('/boards')).toBe(true);
    return Response.json(searchBoards);
  });
  const store = createStore();
  stores.push(store);
  const view = () =>
    render(
      <Provider store={store}>
        <TelemetryDashboards />
      </Provider>,
    );
  const rendered = view();
  return {
    store,
    posts,
    reads,
    saved,
    unmount: rendered.unmount,
    remount: view,
    rerender: () =>
      rendered.rerender(
        <Provider store={store}>
          <TelemetryDashboards />
        </Provider>,
      ),
  };
}

const addControl = () => screen.getByTitle('Add to telemetry').querySelector('button')!;
const ready = async () =>
  waitFor(() => {
    const store = stores[stores.length - 1];
    const connectionID = (screen.getByLabelText('Connection') as HTMLSelectElement).value;
    expect(api.endpoints.getPinnedBoards.select({ connectionID })(store.getState()).isSuccess).toBe(
      true,
    );
    expect(store.getState().pinWrites[connectionID]).toBeUndefined();
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
  });
const openLibrary = () => fireEvent.click(screen.getByRole('button', { name: 'Add dashboards' }));

beforeEach(() => {
  mocks.allowed.mockReturnValue(true);
  mocks.connections.mockReturnValue({
    data: {
      connections: ['a', 'b'].map((id) => ({
        id,
        name: id.toUpperCase(),
        kind: 'grafana',
        status: 'connected',
        metadata: { url: 'https://grafana.example' },
      })),
    },
    isLoading: false,
  });
});
afterEach(() => {
  cleanup();
  for (const store of stores.splice(0)) store.dispatch(api.util.resetApiState());
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});
afterAll(() => vi.unstubAllEnvs());

describe('TelemetryDashboards', () => {
  it('shows the empty state and uses a plain kind filter', () => {
    mocks.connections.mockReturnValue({ data: { connections: [] }, isLoading: false });
    mount();
    expect(screen.getByTestId('telemetry-grafana-empty')).toBeInTheDocument();
    expect(mocks.connections).toHaveBeenCalledWith(
      { kind: 'grafana', pageSize: 'all' },
      { skip: false },
    );
  });

  it('skips saved-dashboard requests when permission is denied', () => {
    mocks.allowed.mockReturnValue(false);
    const { reads } = mount();
    expect(screen.getByTestId('default-error')).toBeInTheDocument();
    expect(reads).toEqual({});
    expect(mocks.connections).toHaveBeenCalledWith(
      { kind: 'grafana', pageSize: 'all' },
      { skip: true },
    );
  });

  it('shows connection loading and error states and retries the connection query', () => {
    const retry = vi.fn();
    mocks.connections.mockReturnValue({
      data: undefined,
      isFetching: true,
      isError: false,
      refetch: retry,
    });
    const { rerender } = mount();
    expect(screen.queryByTestId('telemetry-grafana-empty')).not.toBeInTheDocument();
    expect(screen.queryByText('Could not load Grafana connections')).not.toBeInTheDocument();

    mocks.connections.mockReturnValue({
      data: undefined,
      isFetching: false,
      isError: true,
      refetch: retry,
    });
    rerender();
    expect(screen.getByText('Could not load Grafana connections')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(retry).toHaveBeenCalledTimes(1);
  });

  it('offers connections beyond the first 100 for selection', async () => {
    const connections = Array.from({ length: 101 }, (_, index) => ({
      id: `conn-${index + 1}`,
      name: `Connection ${index + 1}`,
      kind: 'grafana',
      status: 'connected',
      metadata: { url: 'https://grafana.example' },
    }));
    mocks.connections.mockReturnValue({ data: { connections }, isLoading: false });
    const { reads } = mount();

    const select = screen.getByLabelText('Connection') as HTMLSelectElement;
    expect(select.options).toHaveLength(101);
    await waitFor(() => expect(select.value).toBe('conn-1'));

    fireEvent.change(select, { target: { value: 'conn-101' } });
    await waitFor(() => expect(reads['conn-101']).toBeGreaterThan(0));
    expect(select.value).toBe('conn-101');
    expect(mocks.connections).toHaveBeenCalledWith(
      { kind: 'grafana', pageSize: 'all' },
      { skip: false },
    );
  });

  it('waits for the initial list, then adds without losing saved pins', async () => {
    const pending = deferred();
    const { posts } = mount({ read: (_id, count) => (count === 1 ? pending.promise : undefined) });
    expect(screen.getByRole('button', { name: 'Add dashboards' })).toBeEnabled();
    openLibrary();
    await screen.findByText(addition.title);
    expect(addControl()).toBeDisabled();
    await act(async () => pending.resolve(Response.json(existing)));
    await ready();
    fireEvent.click(addControl());
    await waitFor(() =>
      expect(posts).toEqual([{ connectionID: 'a', boards: [...existing, addition] }]),
    );
  });

  it.each([
    [503, { error: 'Pins unavailable' }],
    [200, { error: 'Pins unavailable' }],
    [200, [null]],
    [200, [{ uid: '', title: '' }]],
    [200, [{ uid: ' ', title: 'Missing UID' }]],
    [200, [{ uid: 'missing-title' }]],
    [200, [{ uid: 42, title: 'Wrong UID type' }]],
    [200, [existing[0], { uid: 'invalid-title', title: 42 }]],
  ])('blocks edits after a %i read error and recovers through Retry', async (status, body) => {
    const { posts } = mount({
      read: (_id, count) => (count === 1 ? Response.json(body, { status }) : undefined),
    });
    await screen.findByRole('button', { name: 'Retry' });
    expect(screen.getByRole('button', { name: 'Add dashboards' })).toBeEnabled();
    openLibrary();
    await screen.findByText(addition.title);
    expect(screen.getByRole('link', { name: 'Open dashboard in Grafana' })).toHaveAttribute(
      'href',
      'https://grafana.example/d/new',
    );
    expect(addControl()).toBeDisabled();
    fireEvent.click(addControl());
    expect(posts).toEqual([]);
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await ready();
    fireEvent.click(addControl());
    await waitFor(() => expect(posts[0]?.boards).toEqual([...existing, addition]));
  });

  it('allows the first pin after a confirmed empty list', async () => {
    const { posts } = mount({ saved: { a: [] } });
    await ready();
    openLibrary();
    await screen.findByText(addition.title);
    fireEvent.click(addControl());
    await waitFor(() => expect(posts[0]?.boards).toEqual([addition]));
  });

  it('uses the new connection list after switching with the library open', async () => {
    const pending = deferred();
    const fromA = [{ uid: 'from-a', title: 'Board A' }];
    const { posts } = mount({
      saved: { a: fromA, b: existing },
      read: (id, count) => (id === 'b' && count === 1 ? pending.promise : undefined),
    });
    await ready();
    openLibrary();
    await screen.findByText(addition.title);
    fireEvent.change(screen.getByLabelText('Connection'), { target: { value: 'b' } });
    expect(screen.queryByText('Board A')).not.toBeInTheDocument();
    await waitFor(() => expect(addControl()).toBeDisabled());
    fireEvent.click(addControl());
    expect(posts).toEqual([]);
    await act(async () => pending.resolve(Response.json(existing)));
    await ready();
    fireEvent.click(addControl());
    await waitFor(() =>
      expect(posts).toEqual([{ connectionID: 'b', boards: [...existing, addition] }]),
    );
  });

  it('blocks a real Remove click while the mounted query refetches', async () => {
    const pending = deferred();
    const { store, posts } = mount({
      read: (_id, count) => (count === 2 ? pending.promise : undefined),
    });
    await ready();
    act(() => {
      store.dispatch(api.util.invalidateTags([{ type: 'GrafanaPinnedBoards', id: 'a' }]));
      fireEvent.click(screen.getByRole('button', { name: 'Remove saved-1' }));
    });
    expect(posts).toEqual([]);
    await act(async () => pending.resolve(Response.json(existing)));
    await ready();
    fireEvent.click(screen.getByRole('button', { name: 'Remove saved-1' }));
    await waitFor(() => expect(posts[0]?.boards).toEqual([existing[1]]));
  });

  it('blocks replacements across remounts until the save and fresh read finish', async () => {
    const pendingSave = deferred();
    const pendingRead = deferred();
    const staleRead = deferred();
    const { posts, reads, unmount, remount } = mount({
      write: () => pendingSave.promise.then((response) => response.clone()),
      read: (_id, count) =>
        count === 2
          ? staleRead.promise
          : count > 2
            ? pendingRead.promise.then((response) => response.clone())
            : undefined,
    });
    await ready();
    fireEvent.click(screen.getByRole('button', { name: 'Remove saved-1' }));
    await waitFor(() => expect(posts).toHaveLength(1));
    fireEvent.click(screen.getByRole('button', { name: 'Remove saved-2' }));
    expect(posts).toHaveLength(1);
    unmount();
    const mounted = remount();
    await waitFor(() => expect(reads.a).toBe(2));
    mounted.unmount();
    const returned = remount();
    await screen.findByRole('button', { name: 'Remove saved-1' });
    expect(screen.getByRole('button', { name: 'Remove saved-2' })).toBeDisabled();
    fireEvent.click(screen.getByRole('button', { name: 'Remove saved-2' }));
    expect(posts).toHaveLength(1);
    await act(async () => pendingSave.resolve(Response.json([existing[1]])));
    expect(screen.getByRole('button', { name: 'Remove saved-2' })).toBeDisabled();
    await act(async () => staleRead.resolve(Response.json(existing)));
    await waitFor(() => expect(reads.a).toBeGreaterThan(2));
    returned.unmount();
    remount();
    expect(screen.getByRole('button', { name: 'Remove saved-2' })).toBeDisabled();
    await act(async () => pendingRead.resolve(Response.json([existing[1]])));
    await ready();
    fireEvent.click(screen.getByRole('button', { name: 'Remove saved-2' }));
    await waitFor(() => expect(posts[1]?.boards).toEqual([]));
  });

  it('rejects a pre-save read before accepting the fresh replacement list', async () => {
    const pendingSave = deferred();
    const stale = deferred();
    const fresh = deferred();
    const { store, posts, reads } = mount({
      write: () => pendingSave.promise.then((response) => response.clone()),
      read: (_id, count) =>
        count === 2
          ? stale.promise
          : count > 2
            ? fresh.promise.then((response) => response.clone())
            : undefined,
    });
    await ready();
    fireEvent.click(screen.getByRole('button', { name: 'Remove saved-1' }));
    await waitFor(() => expect(posts).toHaveLength(1));
    act(() => {
      store.dispatch(
        api.endpoints.getPinnedBoards.initiate(
          { connectionID: 'a' },
          { subscribe: false, forceRefetch: true },
        ),
      );
    });
    await waitFor(() => expect(reads.a).toBe(2));
    await act(async () => pendingSave.resolve(Response.json([existing[1]])));
    await act(async () => stale.resolve(Response.json(existing)));
    await waitFor(() => expect(reads.a).toBeGreaterThan(2));
    expect(screen.getByRole('button', { name: 'Remove saved-2' })).toBeDisabled();
    await act(async () => fresh.resolve(Response.json([existing[1]])));
    await ready();
    fireEvent.click(screen.getByRole('button', { name: 'Remove saved-2' }));
    await waitFor(() => expect(posts[1]?.boards).toEqual([]));
  });

  it('refreshes pins without waiting for an unrelated panel query', async () => {
    const pendingPanel = deferred();
    const { store, reads } = mount({ panel: () => pendingPanel.promise });
    await ready();
    const query = store.dispatch(
      api.endpoints.queryGrafanaRangeBatch.initiate({
        connectionID: 'a',
        start: '100',
        end: '200',
        step: '15',
        queries: [{ id: 'panel-1', ds: 'prometheus', query: 'up' }],
      }),
    );
    fireEvent.click(screen.getByRole('button', { name: 'Remove saved-1' }));
    await waitFor(() => expect(reads.a).toBeGreaterThan(1));
    await ready();
    expect(screen.getByRole('button', { name: 'Remove saved-2' })).toBeEnabled();
    await act(async () =>
      pendingPanel.resolve(
        Response.json({ results: [{ id: 'panel-1', response: { data: { result: [] } } }] }),
      ),
    );
    await query;
  });

  it('preserves overlapping save errors independently for each connection', async () => {
    const failureA = deferred();
    const failureB = deferred();
    const retryB = deferred();
    let attemptsB = 0;
    const { posts, store, unmount, remount } = mount({
      saved: { a: existing, b: existing },
      write: (id) =>
        id === 'a' ? failureA.promise : ++attemptsB === 1 ? failureB.promise : retryB.promise,
    });
    await ready();
    fireEvent.click(screen.getByRole('button', { name: 'Remove saved-1' }));
    await waitFor(() => expect(posts).toHaveLength(1));
    fireEvent.change(screen.getByLabelText('Connection'), { target: { value: 'b' } });
    await ready();
    fireEvent.click(screen.getByRole('button', { name: 'Remove saved-1' }));
    await waitFor(() => expect(posts).toHaveLength(2));
    await act(async () =>
      failureB.resolve(Response.json({ error: 'B save failed' }, { status: 500 })),
    );
    await screen.findByText('B save failed');
    await ready();
    unmount();
    await act(async () =>
      failureA.resolve(Response.json({ error: 'A save failed' }, { status: 500 })),
    );
    await waitFor(() =>
      expect(
        api.endpoints.getPinnedBoards.select({ connectionID: 'a' })(store.getState()).isSuccess,
      ).toBe(true),
    );
    remount();
    await screen.findByText('A save failed');
    await ready();
    fireEvent.change(screen.getByLabelText('Connection'), { target: { value: 'b' } });
    await screen.findByText('B save failed');
    fireEvent.change(screen.getByLabelText('Connection'), { target: { value: 'a' } });
    await screen.findByText('A save failed');
    await ready();
    fireEvent.change(screen.getByLabelText('Connection'), { target: { value: 'b' } });
    await ready();
    expect(screen.getByText('B save failed')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Remove saved-1' }));
    await waitFor(() => expect(posts).toHaveLength(3));
    expect(screen.queryByText('B save failed')).not.toBeInTheDocument();
    fireEvent.change(screen.getByLabelText('Connection'), { target: { value: 'a' } });
    expect(screen.getByText('A save failed')).toBeInTheDocument();
    await act(async () => retryB.resolve(Response.json([existing[1]])));
  });

  it('offers Retry when the read following a save fails', async () => {
    const { posts } = mount({
      read: (_id, count) =>
        count === 2 ? Response.json({ error: 'Refresh failed' }, { status: 503 }) : undefined,
    });
    await ready();
    fireEvent.click(screen.getByRole('button', { name: 'Remove saved-1' }));
    await screen.findByText('Refresh failed');
    expect(screen.getByRole('button', { name: 'Remove saved-2' })).toBeDisabled();
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await ready();
    fireEvent.click(screen.getByRole('button', { name: 'Remove saved-2' }));
    await waitFor(() => expect(posts[1]?.boards).toEqual([]));
  });

  it('surfaces a save failure and reloads pins before another edit', async () => {
    const { posts } = mount({
      write: () => Response.json({ error: 'Save rejected' }, { status: 500 }),
    });
    await ready();
    fireEvent.click(screen.getByRole('button', { name: 'Remove saved-1' }));
    await screen.findByText('Save rejected');
    await ready();
    expect(screen.getByRole('button', { name: 'Remove saved-1' })).toBeEnabled();
    expect(posts).toHaveLength(1);
  });
});

describe('legacy blank-UID pin repair', () => {
  const legacy = [...existing, { uid: ' ', title: 'Invalid' }];
  const openRepair = async () => {
    fireEvent.click(await screen.findByRole('button', { name: 'Repair saved dashboards' }));
  };
  it('confirms and freshly reads before preserving every valid pin in order', async () => {
    const { posts, reads } = mount({ saved: { a: legacy } });
    await openRepair();
    expect(posts).toEqual([]);
    fireEvent.click(screen.getByRole('button', { name: 'Remove invalid pins' }));
    await ready();
    expect(reads.a).toBeGreaterThanOrEqual(3);
    expect(posts).toEqual([{ connectionID: 'a', boards: existing }]);
  });
  it('does not write when cancelled', async () => {
    const { posts } = mount({ saved: { a: legacy } });
    await openRepair();
    fireEvent.click(screen.getByRole('button', { name: 'Cancel repair' }));
    expect(posts).toEqual([]);
  });
  it('requires a new confirmation if the freshly read list changed', async () => {
    const { posts } = mount({
      read: (_id, count) => Response.json(count === 1 ? legacy : [...legacy, addition]),
    });
    await openRepair();
    fireEvent.click(screen.getByRole('button', { name: 'Remove invalid pins' }));
    await screen.findByText(/Saved pins changed/);
    expect(posts).toEqual([]);
    fireEvent.click(screen.getByRole('button', { name: 'Remove invalid pins' }));
    await waitFor(() =>
      expect(posts).toEqual([{ connectionID: 'a', boards: [...existing, addition] }]),
    );
  });
  it('does not write if the verification read fails', async () => {
    const { posts } = mount({
      read: (_id, count) =>
        count === 1 ? Response.json(legacy) : new Response('unavailable', { status: 503 }),
    });
    await openRepair();
    fireEvent.click(screen.getByRole('button', { name: 'Remove invalid pins' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(posts).toEqual([]);
  });
  it('cancels an in-flight verification when switching connections', async () => {
    const pending = deferred();
    const { posts } = mount({
      read: (id, count) =>
        id === 'a' ? (count === 1 ? Response.json(legacy) : pending.promise) : Response.json([]),
    });
    await openRepair();
    fireEvent.click(screen.getByRole('button', { name: 'Remove invalid pins' }));
    fireEvent.change(screen.getByLabelText('Connection'), { target: { value: 'b' } });
    await act(async () => pending.resolve(Response.json(legacy)));
    await ready();
    expect(posts).toEqual([]);
  });
});

it('refuses a blank UID returned by dashboard search before writing', async () => {
  const { posts } = mount({
    searchBoards: [{ uid: '\u0085', title: 'Invalid', url: '/d/invalid' }],
  });
  await ready();
  openLibrary();
  await screen.findByText('Invalid');
  fireEvent.click(addControl());
  expect(pinWriteStarted).not.toHaveBeenCalled();
  expect(posts).toEqual([]);
});
it('allows an explicit all-invalid repair to clear the saved list', async () => {
  const { posts } = mount({ saved: { a: [{ uid: '', title: 'Invalid' }] } });
  fireEvent.click(await screen.findByRole('button', { name: 'Repair saved dashboards' }));
  fireEvent.click(screen.getByRole('button', { name: 'Remove invalid pins' }));
  await ready();
  expect(posts).toEqual([{ connectionID: 'a', boards: [] }]);
});

it('treats Go-only Unicode whitespace UIDs as blank throughout repair and writes', async () => {
  const legacy = [{ ...existing[0] }, { uid: '\u0085', title: 'Invalid' }];
  const { posts } = mount({ saved: { a: legacy } });
  await screen.findByRole('button', { name: 'Repair saved dashboards' });
  fireEvent.click(screen.getByRole('button', { name: 'Repair saved dashboards' }));
  fireEvent.click(screen.getByRole('button', { name: 'Remove invalid pins' }));
  await ready();
  expect(posts).toEqual([{ connectionID: 'a', boards: [existing[0]] }]);
});

it('cancels repair verification when metrics permission is revoked', async () => {
  const pending = deferred();
  const { posts, rerender } = mount({
    read: (_id, count) =>
      count === 1 ? Response.json([{ uid: '', title: 'Invalid' }]) : pending.promise,
  });
  fireEvent.click(await screen.findByRole('button', { name: 'Repair saved dashboards' }));
  fireEvent.click(screen.getByRole('button', { name: 'Remove invalid pins' }));
  mocks.allowed.mockReturnValue(false);
  rerender();
  await act(async () => pending.resolve(Response.json([{ uid: '', title: 'Invalid' }])));
  expect(pinWriteStarted).not.toHaveBeenCalled();
  expect(posts).toEqual([]);
});
