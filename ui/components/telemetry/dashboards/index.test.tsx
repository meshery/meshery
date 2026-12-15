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
  default: ({ value, onChange }: { value: string; onChange: (id: string) => void }) => (
    <select aria-label="Connection" value={value} onChange={(e) => onChange(e.target.value)}>
      <option value="a">A</option>
      <option value="b">B</option>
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
vi.mock('@sistent/sistent', () => {
  const Container = ({ children, role }: React.ComponentProps<'div'>) => (
    <div role={role}>{children}</div>
  );
  const Button = ({ children, onClick, disabled }: React.ComponentProps<'button'>) => (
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
const stores: ReturnType<typeof createStore>[] = [];
const createStore = () =>
  configureStore({
    reducer: { [api.reducerPath]: api.reducer, pinWrites },
    middleware: (defaults) => defaults().concat(api.middleware),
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
}: {
  saved?: Record<string, PinnedBoard[]>;
  read?: (id: string, count: number) => Response | Promise<Response> | undefined;
  write?: () => Response | Promise<Response> | undefined;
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
        const response = write();
        if (response) return response;
        saved[connectionID] = boards;
        return Response.json(boards);
      }
      reads[connectionID] = (reads[connectionID] ?? 0) + 1;
      return read(connectionID, reads[connectionID]) ?? Response.json(saved[connectionID] ?? []);
    }
    expect(path.endsWith('/boards')).toBe(true);
    return Response.json([addition]);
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
  return { store, posts, reads, saved, unmount: rendered.unmount, remount: view };
}

const addControl = () => screen.getByTitle('Add to telemetry').querySelector('button')!;
const ready = async () =>
  waitFor(() => expect(screen.getByRole('button', { name: 'Add dashboards' })).toBeEnabled());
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
      { kind: 'grafana', pageSize: 100 },
      { skip: false },
    );
  });

  it('skips saved-dashboard requests when permission is denied', () => {
    mocks.allowed.mockReturnValue(false);
    const { reads } = mount();
    expect(screen.getByTestId('default-error')).toBeInTheDocument();
    expect(reads).toEqual({});
  });

  it('waits for the initial list, then adds without losing saved pins', async () => {
    const pending = deferred();
    const { posts } = mount({ read: (_id, count) => (count === 1 ? pending.promise : undefined) });
    expect(screen.getByRole('button', { name: 'Add dashboards' })).toBeDisabled();
    await act(async () => pending.resolve(Response.json(existing)));
    await ready();
    openLibrary();
    await screen.findByText(addition.title);
    fireEvent.click(addControl());
    await waitFor(() =>
      expect(posts).toEqual([{ connectionID: 'a', boards: [...existing, addition] }]),
    );
  });

  it.each([
    [503, { error: 'Pins unavailable' }],
    [200, { error: 'Pins unavailable' }],
  ])('blocks edits after a %i read error and recovers through Retry', async (status, body) => {
    const { posts } = mount({
      read: (_id, count) => (count === 1 ? Response.json(body, { status }) : undefined),
    });
    await screen.findByRole('button', { name: 'Retry' });
    expect(screen.getByRole('button', { name: 'Add dashboards' })).toBeDisabled();
    expect(posts).toEqual([]);
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await ready();
    openLibrary();
    await screen.findByText(addition.title);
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
    const { posts, reads, unmount, remount } = mount({
      write: () => pendingSave.promise.then((response) => response.clone()),
      read: (_id, count) =>
        count > 2 ? pendingRead.promise.then((response) => response.clone()) : undefined,
    });
    await ready();
    fireEvent.click(screen.getByRole('button', { name: 'Remove saved-1' }));
    await waitFor(() => expect(posts).toHaveLength(1));
    fireEvent.click(screen.getByRole('button', { name: 'Remove saved-2' }));
    expect(posts).toHaveLength(1);
    unmount();
    const mounted = remount();
    await waitFor(() => expect(reads.a).toBe(2));
    await screen.findByRole('button', { name: 'Remove saved-1' });
    expect(screen.getByRole('button', { name: 'Add dashboards' })).toBeDisabled();
    fireEvent.click(screen.getByRole('button', { name: 'Remove saved-2' }));
    expect(posts).toHaveLength(1);
    await act(async () => pendingSave.resolve(Response.json([existing[1]])));
    expect(screen.getByRole('button', { name: 'Add dashboards' })).toBeDisabled();
    mounted.unmount();
    remount();
    expect(screen.getByRole('button', { name: 'Add dashboards' })).toBeDisabled();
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
    expect(screen.getByRole('button', { name: 'Add dashboards' })).toBeDisabled();
    await act(async () => fresh.resolve(Response.json([existing[1]])));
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
