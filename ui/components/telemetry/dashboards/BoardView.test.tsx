import React from 'react';
import { configureStore } from '@reduxjs/toolkit';
import { fireEvent, render, screen, within } from '@testing-library/react';
import { Provider } from 'react-redux';
import { afterAll, afterEach, expect, it, vi } from 'vitest';
import api, { PANEL_LOAD_ERROR } from '@/rtk-query/telemetryGrafana';
import BoardView from './BoardView';

vi.hoisted(() => vi.stubEnv('RTK_MESHERY_ENDPOINT_PREFIX', 'http://localhost'));
afterAll(() => vi.unstubAllEnvs());
afterEach(() => vi.unstubAllGlobals());

vi.mock('@sistent/sistent', () => {
  const Container = ({ children, role }: React.ComponentProps<'div'>) => (
    <div role={role}>{children}</div>
  );
  return {
    Box: Container,
    Button: ({ children, onClick, disabled }: React.ComponentProps<'button'>) => (
      <button type="button" onClick={onClick} disabled={disabled}>
        {children}
      </button>
    ),
    Card: ({ children }: React.PropsWithChildren) => <article>{children}</article>,
    CardContent: Container,
    CardHeader: () => null,
    Chip: () => null,
    CircularProgress: () => <div role="progressbar" />,
    Collapse: Container,
    DeleteIcon: () => null,
    ExpandMoreIcon: () => null,
    IconButton: Container,
    Tooltip: Container,
    Typography: Container,
    WarningIcon: () => null,
    styled: (component: React.ElementType) => () => component,
    useTheme: () => ({
      palette: {
        primary: { main: '#000' },
        secondary: { main: '#000' },
        success: { main: '#000' },
        error: { main: '#000' },
        info: { main: '#000' },
        warning: { main: '#000', default: '#000' },
        border: { default: '#000', strong: '#000' },
        text: { secondary: '#000' },
        background: { card: '#000' },
      },
    }),
  };
});

it.each([
  [1, 'empty body'],
  [2, 'empty body'],
  [1, 'per-query errors'],
  [2, 'per-query errors'],
  [1, 'omitted and ID-only results'],
] as const)('renders the surviving stat when batch %i returns %s', async (failAt, failure) => {
  const connectionId = '21dd6b64-38c6-410a-a061-e8da403cd3b9';
  const basePath = `/api/telemetry/grafana/${connectionId}`;
  const datasource = { uid: 'prom-node', name: 'Node metrics', type: 'prometheus' };
  const board = { uid: 'node', title: 'Node' };
  const target = (refId: string) => ({ refId, expr: 'up', datasourceUid: datasource.uid });
  const panels = [
    { id: 1, type: 'stat', targets: Array.from({ length: 199 }, (_, i) => target(String(i))) },
    { id: 42, type: 'stat', targets: [target('A'), target('B')] },
  ];
  let batches = 0;
  vi.stubGlobal('fetch', async (request: Request) => {
    const { pathname } = new URL(request.url);
    if (pathname === `${basePath}/datasources`) {
      return Response.json([
        { uid: 'prom-default', name: 'Default metrics', type: 'prometheus', isDefault: true },
        datasource,
      ]);
    }
    if (pathname === `${basePath}/boards/node`) return Response.json({ ...board, panels });
    expect(pathname).toBe(`${basePath}/query_range_batch`);
    const { queries } = await request.json();
    for (const { ds } of queries) expect(ds).toBe(datasource.uid);
    if (++batches === failAt) {
      if (failure === 'empty body') return new Response(null, { status: 200 });
      if (failure === 'omitted and ID-only results') {
        return Response.json({
          results: [{ id: '1:1', error: 'Datasource unavailable' }, { id: '42:A' }],
        });
      }
      return Response.json({
        results: queries.map(({ id }: { id: string }) => ({ id, error: 'Datasource unavailable' })),
      });
    }
    return Response.json({
      results: queries.map(({ id }: { id: string }) => ({
        id,
        response: {
          data: { result: [{ metric: { __name__: id }, values: [[100, '7']] }] },
        },
      })),
    });
  });
  const store = configureStore({
    reducer: { [api.reducerPath]: api.reducer },
    middleware: (defaults) => defaults().concat(api.middleware),
  });
  render(
    <Provider store={store}>
      <BoardView
        connectionID={connectionId}
        board={board}
        timeWindow={{ start: 100, end: 400, step: 15 }}
        onRemove={vi.fn()}
      />
    </Provider>,
  );

  const series = await screen.findByText(failAt === 1 ? '42:B' : '42:A');
  const panel = within(series.closest('article')!);
  expect(panel.getByText('7.00')).toBeVisible();
  expect(panel.getByRole('alert')).toHaveTextContent('Some panel queries failed.');
  if (failAt === 1 && failure !== 'empty body') {
    expect(screen.getByText('Datasource unavailable')).toBeVisible();
  }
  expect(batches).toBe(2);
});

const renderBoard = (
  board: unknown,
  datasources: unknown[],
  onBatch: (queries: { id: string; ds: string; query: string }[]) => void,
) => {
  const connectionId = '21dd6b64-38c6-410a-a061-e8da403cd3b9';
  const basePath = `/api/telemetry/grafana/${connectionId}`;
  vi.stubGlobal('fetch', async (request: Request) => {
    const { pathname } = new URL(request.url);
    if (pathname === `${basePath}/datasources`) return Response.json(datasources);
    if (pathname === `${basePath}/boards/demo`) return Response.json(board);
    expect(pathname).toBe(`${basePath}/query_range_batch`);
    const { queries } = await request.json();
    onBatch(queries);
    return Response.json({
      results: queries.map(({ id }: { id: string }) => ({
        id,
        response: { data: { result: [] } },
      })),
    });
  });
  const store = configureStore({
    reducer: { [api.reducerPath]: api.reducer },
    middleware: (defaults) => defaults().concat(api.middleware),
  });
  render(
    <Provider store={store}>
      <BoardView
        connectionID={connectionId}
        board={{ uid: 'demo', title: 'Check' }}
        timeWindow={{ start: 100, end: 400, step: 15 }}
      />
    </Provider>,
  );
};

const demoBoard = {
  uid: 'demo',
  title: 'Check',
  templateVars: [{ name: 'source', type: 'datasource', query: 'prometheus' }],
  panels: [
    {
      id: 1,
      type: 'timeseries',
      title: 'Example',
      targets: [{ refId: 'A', expr: 'up', datasourceUid: '$source' }],
    },
  ],
};

it('resolves an unset datasource variable within its query type, not the default', async () => {
  const datasources = [
    { uid: 'logs-main', name: 'Loki', type: 'loki', isDefault: true },
    { uid: 'metrics-prod', name: 'Prometheus', type: 'prometheus' },
  ];
  const onBatch = vi.fn();
  renderBoard(demoBoard, datasources, onBatch);
  await vi.waitFor(() => expect(onBatch).toHaveBeenCalled());
  expect(onBatch.mock.calls[0][0]).toEqual([{ id: '1:A', ds: 'metrics-prod', query: 'up' }]);
});

it('shows a resolution error instead of querying an incompatible datasource', async () => {
  const onBatch = vi.fn();
  renderBoard(
    demoBoard,
    [{ uid: 'logs-main', name: 'Loki', type: 'loki', isDefault: true }],
    onBatch,
  );
  const alert = await screen.findByRole('alert');
  expect(alert).toHaveTextContent(/No datasource of type "prometheus"/);
  expect(onBatch).not.toHaveBeenCalled();
});

it('sends only the executable target when a panel mixes resolvable and unresolvable targets', async () => {
  const board = {
    ...demoBoard,
    templateVars: [
      { name: 'metrics', type: 'datasource', query: 'prometheus' },
      { name: 'logs', type: 'datasource', query: 'loki' },
    ],
    panels: [
      {
        id: 1,
        type: 'timeseries',
        title: 'Mixed',
        targets: [
          { refId: 'A', expr: 'up', datasourceUid: '$metrics' },
          { refId: 'B', expr: 'up', datasourceUid: '$logs' },
        ],
      },
    ],
  };
  const onBatch = vi.fn();
  renderBoard(board, [{ uid: 'metrics-prod', name: 'Prometheus', type: 'prometheus' }], onBatch);
  await vi.waitFor(() => expect(onBatch).toHaveBeenCalled());
  expect(onBatch.mock.calls[0][0]).toEqual([{ id: '1:A', ds: 'metrics-prod', query: 'up' }]);
  const alert = await screen.findByRole('alert');
  expect(alert).toHaveTextContent(/No datasource of type "loki"/);
});

const CONNECTION = '21dd6b64-38c6-410a-a061-e8da403cd3b9';
const basePathFor = (connectionID: string) => `/api/telemetry/grafana/${connectionID}`;
const emptyBatch = (queries: { id: string }[]) =>
  Response.json({
    results: queries.map(({ id }) => ({ id, response: { data: { result: [] } } })),
  });

const renderBoardWith = (
  fetchImpl: (request: Request) => Promise<Response>,
  connectionID = CONNECTION,
) => {
  vi.stubGlobal('fetch', fetchImpl);
  const store = configureStore({
    reducer: { [api.reducerPath]: api.reducer },
    middleware: (defaults) => defaults().concat(api.middleware),
  });
  const view = (id: string) => (
    <Provider store={store}>
      <BoardView
        connectionID={id}
        board={{ uid: 'demo', title: 'Check' }}
        timeWindow={{ start: 100, end: 400, step: 15 }}
      />
    </Provider>
  );
  const result = render(view(connectionID));
  return { result, rerenderConnection: (id: string) => result.rerender(view(id)) };
};

it('waits for datasource discovery before resolving types', async () => {
  const datasources = [
    { uid: 'logs-main', name: 'Loki', type: 'loki', isDefault: true },
    { uid: 'metrics-prod', name: 'Prometheus', type: 'prometheus' },
  ];
  let resolveDatasources!: (response: Response) => void;
  const pending = new Promise<Response>((resolve) => {
    resolveDatasources = resolve;
  });
  const onBatch = vi.fn();
  renderBoardWith(async (request) => {
    const { pathname } = new URL(request.url);
    if (pathname === `${basePathFor(CONNECTION)}/datasources`) return pending;
    if (pathname === `${basePathFor(CONNECTION)}/boards/demo`) {
      return Response.json({ ...demoBoard, title: 'Loaded board' });
    }
    expect(pathname).toBe(`${basePathFor(CONNECTION)}/query_range_batch`);
    const { queries } = await request.json();
    onBatch(queries);
    return emptyBatch(queries);
  });

  await screen.findByText('Loaded board');
  expect(screen.queryByRole('alert')).toBeNull();
  expect(onBatch).not.toHaveBeenCalled();

  resolveDatasources(Response.json(datasources));
  await vi.waitFor(() => expect(onBatch).toHaveBeenCalled());
  expect(onBatch.mock.calls[0][0]).toEqual([{ id: '1:A', ds: 'metrics-prod', query: 'up' }]);
  expect(screen.queryByRole('alert')).toBeNull();
});

it('uses legacy resolution and shows a retryable error when the datasource catalog fails', async () => {
  const board = {
    ...demoBoard,
    panels: [
      {
        id: 1,
        type: 'timeseries',
        title: 'Legacy',
        targets: [{ refId: 'A', expr: 'up', datasourceUid: 'saved-uid' }],
      },
    ],
  };
  let datasourceRequests = 0;
  const onBatch = vi.fn();
  renderBoardWith(async (request) => {
    const { pathname } = new URL(request.url);
    if (pathname === `${basePathFor(CONNECTION)}/datasources`) {
      datasourceRequests += 1;
      if (datasourceRequests === 1) {
        return Response.json({ error: 'Datasources down' }, { status: 500 });
      }
      return Response.json([
        { uid: 'prom', name: 'Prometheus', type: 'prometheus', isDefault: true },
      ]);
    }
    if (pathname === `${basePathFor(CONNECTION)}/boards/demo`) return Response.json(board);
    expect(pathname).toBe(`${basePathFor(CONNECTION)}/query_range_batch`);
    const { queries } = await request.json();
    onBatch(queries);
    return emptyBatch(queries);
  });

  await vi.waitFor(() => expect(onBatch).toHaveBeenCalled());
  expect(onBatch.mock.calls[0][0]).toEqual([{ id: '1:A', ds: 'saved-uid', query: 'up' }]);
  expect(await screen.findByText('Datasources down')).toBeVisible();
  expect(screen.queryByText(/No datasource of type/)).toBeNull();

  fireEvent.click(screen.getByRole('button', { name: /retry/i }));
  await vi.waitFor(() => expect(datasourceRequests).toBe(2));
  await vi.waitFor(() => expect(screen.queryByText('Datasources down')).toBeNull());
});

it('shows a type error only after a successful empty datasource catalog completes', async () => {
  let resolveDatasources!: (response: Response) => void;
  const pending = new Promise<Response>((resolve) => {
    resolveDatasources = resolve;
  });
  const onBatch = vi.fn();
  renderBoardWith(async (request) => {
    const { pathname } = new URL(request.url);
    if (pathname === `${basePathFor(CONNECTION)}/datasources`) return pending;
    if (pathname === `${basePathFor(CONNECTION)}/boards/demo`) {
      return Response.json({ ...demoBoard, title: 'Loaded board' });
    }
    expect(pathname).toBe(`${basePathFor(CONNECTION)}/query_range_batch`);
    const { queries } = await request.json();
    onBatch(queries);
    return emptyBatch(queries);
  });

  await screen.findByText('Loaded board');
  expect(screen.queryByRole('alert')).toBeNull();
  expect(onBatch).not.toHaveBeenCalled();

  resolveDatasources(Response.json([]));
  const alert = await screen.findByRole('alert');
  expect(alert).toHaveTextContent(/No datasource of type "prometheus"/);
  expect(onBatch).not.toHaveBeenCalled();
});

it('does not send a batch with the previous connection catalog while the new one is pending', async () => {
  const connectionA = 'aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa';
  const connectionB = 'bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb';
  let resolveB!: (response: Response) => void;
  const pendingB = new Promise<Response>((resolve) => {
    resolveB = resolve;
  });
  const onBatch = vi.fn();
  const { rerenderConnection } = renderBoardWith(async (request) => {
    const { pathname } = new URL(request.url);
    if (pathname === `${basePathFor(connectionA)}/datasources`) {
      return Response.json([
        { uid: 'metrics-a', name: 'Prometheus A', type: 'prometheus', isDefault: true },
      ]);
    }
    if (pathname === `${basePathFor(connectionB)}/datasources`) return pendingB;
    if (pathname === `${basePathFor(connectionA)}/boards/demo`) {
      return Response.json({ ...demoBoard, title: 'Board A' });
    }
    if (pathname === `${basePathFor(connectionB)}/boards/demo`) {
      return Response.json({ ...demoBoard, title: 'Board B' });
    }
    expect(pathname.endsWith('/query_range_batch')).toBe(true);
    const { queries } = await request.json();
    onBatch(queries);
    return emptyBatch(queries);
  }, connectionA);

  await screen.findByText('Board A');
  await vi.waitFor(() => expect(onBatch).toHaveBeenCalled());
  expect(onBatch.mock.calls.at(-1)![0]).toEqual([{ id: '1:A', ds: 'metrics-a', query: 'up' }]);
  onBatch.mockClear();

  rerenderConnection(connectionB);
  await screen.findByText('Board B');
  expect(onBatch).not.toHaveBeenCalled();

  resolveB(
    Response.json([
      { uid: 'metrics-b', name: 'Prometheus B', type: 'prometheus', isDefault: true },
    ]),
  );
  await vi.waitFor(() => expect(onBatch).toHaveBeenCalled());
  expect(onBatch.mock.calls.at(-1)![0]).toEqual([{ id: '1:A', ds: 'metrics-b', query: 'up' }]);
});

it('reports every distinct missing datasource type on a panel', async () => {
  const board = {
    ...demoBoard,
    templateVars: [
      { name: 'metrics', type: 'datasource', query: 'prometheus' },
      { name: 'logs', type: 'datasource', query: 'loki' },
    ],
    panels: [
      {
        id: 1,
        type: 'timeseries',
        title: 'Missing types',
        targets: [
          { refId: 'A', expr: 'up', datasourceUid: '$metrics' },
          { refId: 'B', expr: 'up', datasourceUid: '$logs' },
        ],
      },
    ],
  };
  const onBatch = vi.fn();
  renderBoardWith(async (request) => {
    const { pathname } = new URL(request.url);
    if (pathname === `${basePathFor(CONNECTION)}/datasources`) {
      return Response.json([{ uid: 'traces-main', name: 'Tempo', type: 'tempo', isDefault: true }]);
    }
    if (pathname === `${basePathFor(CONNECTION)}/boards/demo`) return Response.json(board);
    expect(pathname).toBe(`${basePathFor(CONNECTION)}/query_range_batch`);
    const { queries } = await request.json();
    onBatch(queries);
    return emptyBatch(queries);
  });

  const alert = await screen.findByRole('alert');
  const text = alert.textContent ?? '';
  expect(text).toContain('No datasource of type "prometheus"');
  expect(text).toContain('No datasource of type "loki"');
  expect(text.indexOf('prometheus')).toBeLessThan(text.indexOf('loki'));
  expect(text.match(/No datasource of type/g)).toHaveLength(2);
  expect(onBatch).not.toHaveBeenCalled();
});

it('reports every distinct per-target batch error on a panel', async () => {
  const onBatch = vi.fn();
  renderBoardWith(async (request) => {
    const { pathname } = new URL(request.url);
    if (pathname === `${basePathFor(CONNECTION)}/datasources`) {
      return Response.json([
        { uid: 'prom', name: 'Prometheus', type: 'prometheus', isDefault: true },
      ]);
    }
    if (pathname === `${basePathFor(CONNECTION)}/boards/demo`) {
      return Response.json({
        ...demoBoard,
        panels: [
          {
            id: 1,
            type: 'timeseries',
            title: 'Two failures',
            targets: [
              { refId: 'A', expr: 'up', datasourceUid: 'ghost-a' },
              { refId: 'B', expr: 'up', datasourceUid: 'ghost-b' },
            ],
          },
        ],
      });
    }
    expect(pathname).toBe(`${basePathFor(CONNECTION)}/query_range_batch`);
    const { queries } = await request.json();
    expect(queries).toEqual([
      { id: '1:A', ds: 'ghost-a', query: 'up' },
      { id: '1:B', ds: 'ghost-b', query: 'up' },
    ]);
    onBatch(queries);
    return Response.json({
      results: [
        { id: '1:A', error: 'Datasource ghost-a unavailable' },
        { id: '1:B', error: 'Datasource ghost-b unavailable' },
      ],
    });
  });

  const alert = await screen.findByRole('alert');
  expect(alert).toHaveTextContent('Datasource ghost-a unavailable');
  expect(alert).toHaveTextContent('Datasource ghost-b unavailable');
});

it('reports an unset datasource variable when the catalog fails instead of sending an empty uid', async () => {
  const onBatch = vi.fn();
  renderBoardWith(async (request) => {
    const { pathname } = new URL(request.url);
    if (pathname === `${basePathFor(CONNECTION)}/datasources`) {
      return Response.json({ error: 'Datasources down' }, { status: 500 });
    }
    if (pathname === `${basePathFor(CONNECTION)}/boards/demo`) return Response.json(demoBoard);
    expect(pathname).toBe(`${basePathFor(CONNECTION)}/query_range_batch`);
    const { queries } = await request.json();
    onBatch(queries);
    return emptyBatch(queries);
  });

  const message = await screen.findByText(
    /Could not resolve a datasource for the "source" variable/,
  );
  expect(message).toBeVisible();
  expect(onBatch).not.toHaveBeenCalled();
});

it('keeps a resolver error when another panel batch fails', async () => {
  const board = {
    ...demoBoard,
    templateVars: [
      { name: 'metrics', type: 'datasource', query: 'prometheus' },
      { name: 'logs', type: 'datasource', query: 'loki' },
    ],
    panels: [
      {
        id: 1,
        type: 'timeseries',
        title: 'Unresolved only',
        targets: [{ refId: 'A', expr: 'up', datasourceUid: '$logs' }],
      },
      {
        id: 2,
        type: 'timeseries',
        title: 'Executable',
        targets: [{ refId: 'A', expr: 'up', datasourceUid: '$metrics' }],
      },
    ],
  };
  renderBoardWith(async (request) => {
    const { pathname } = new URL(request.url);
    if (pathname === `${basePathFor(CONNECTION)}/datasources`) {
      return Response.json([
        { uid: 'metrics-prod', name: 'Prometheus', type: 'prometheus', isDefault: true },
      ]);
    }
    if (pathname === `${basePathFor(CONNECTION)}/boards/demo`) return Response.json(board);
    expect(pathname).toBe(`${basePathFor(CONNECTION)}/query_range_batch`);
    const { queries } = await request.json();
    expect(queries).toEqual([{ id: '2:A', ds: 'metrics-prod', query: 'up' }]);
    return Response.json({ error: 'Batch failed' }, { status: 500 });
  });

  const lokiMessage = await screen.findByText(/No datasource of type "loki"/);
  const unresolvedPanel = within(lokiMessage.closest('article')!);
  expect(unresolvedPanel.getByRole('alert')).toHaveTextContent(
    'No datasource of type "loki" is available for the "logs" variable.',
  );
  expect(unresolvedPanel.getByRole('alert')).not.toHaveTextContent(PANEL_LOAD_ERROR);
  const batchMessage = await screen.findByText(PANEL_LOAD_ERROR);
  expect(batchMessage).toBeVisible();
});

it('shows a resolver-only panel error while another panel batch is pending', async () => {
  const board = {
    ...demoBoard,
    templateVars: [
      { name: 'metrics', type: 'datasource', query: 'prometheus' },
      { name: 'logs', type: 'datasource', query: 'loki' },
    ],
    panels: [
      {
        id: 1,
        type: 'timeseries',
        title: 'Unresolved only',
        targets: [{ refId: 'A', expr: 'up', datasourceUid: '$logs' }],
      },
      {
        id: 2,
        type: 'timeseries',
        title: 'Executable',
        targets: [{ refId: 'A', expr: 'up', datasourceUid: '$metrics' }],
      },
    ],
  };
  let resolveBatch!: (response: Response) => void;
  const pendingBatch = new Promise<Response>((resolve) => {
    resolveBatch = resolve;
  });
  let batchQueries: { id: string }[] = [];
  let batchStarted = false;
  renderBoardWith(async (request) => {
    const { pathname } = new URL(request.url);
    if (pathname === `${basePathFor(CONNECTION)}/datasources`) {
      return Response.json([
        { uid: 'metrics-prod', name: 'Prometheus', type: 'prometheus', isDefault: true },
      ]);
    }
    if (pathname === `${basePathFor(CONNECTION)}/boards/demo`) return Response.json(board);
    expect(pathname).toBe(`${basePathFor(CONNECTION)}/query_range_batch`);
    const { queries } = await request.json();
    batchQueries = queries;
    batchStarted = true;
    return pendingBatch;
  });

  await vi.waitFor(() => expect(batchStarted).toBe(true));
  expect(batchQueries).toEqual([{ id: '2:A', ds: 'metrics-prod', query: 'up' }]);
  const articles = screen.getAllByRole('article');
  expect(articles).toHaveLength(2);
  const resolverPanel = within(articles[0]!);
  const executablePanel = within(articles[1]!);
  expect(resolverPanel.getByRole('alert')).toHaveTextContent(
    'No datasource of type "loki" is available for the "logs" variable.',
  );
  expect(resolverPanel.queryByRole('progressbar')).toBeNull();
  expect(executablePanel.getByRole('progressbar')).toBeVisible();

  resolveBatch(emptyBatch(batchQueries));
  await vi.waitFor(() => expect(executablePanel.queryByRole('progressbar')).toBeNull());
});

it('shows resolution details with surviving series on partial failure', async () => {
  const board = {
    ...demoBoard,
    templateVars: [
      { name: 'metrics', type: 'datasource', query: 'prometheus' },
      { name: 'logs', type: 'datasource', query: 'loki' },
    ],
    panels: [
      {
        id: 1,
        type: 'stat',
        title: 'Mixed',
        targets: [
          { refId: 'A', expr: 'up', datasourceUid: '$metrics' },
          { refId: 'B', expr: 'up', datasourceUid: '$logs' },
        ],
      },
    ],
  };
  renderBoardWith(async (request) => {
    const { pathname } = new URL(request.url);
    if (pathname === `${basePathFor(CONNECTION)}/datasources`) {
      return Response.json([
        { uid: 'metrics-prod', name: 'Prometheus', type: 'prometheus', isDefault: true },
      ]);
    }
    if (pathname === `${basePathFor(CONNECTION)}/boards/demo`) return Response.json(board);
    expect(pathname).toBe(`${basePathFor(CONNECTION)}/query_range_batch`);
    const { queries } = await request.json();
    expect(queries).toEqual([{ id: '1:A', ds: 'metrics-prod', query: 'up' }]);
    return Response.json({
      results: [
        {
          id: '1:A',
          response: {
            data: { result: [{ metric: { __name__: 'up' }, values: [[100, '1']] }] },
          },
        },
      ],
    });
  });

  const series = await screen.findByText('1.00');
  const panel = within(series.closest('article')!);
  expect(series).toBeVisible();
  const alert = panel.getByRole('alert');
  expect(alert).toHaveTextContent('Some panel queries failed.');
  expect(alert).toHaveTextContent(
    'No datasource of type "loki" is available for the "logs" variable.',
  );
});

it('renders saved stat calculations per series and reports unsupported settings', async () => {
  const matrix = (...series: [string, string[]][]) => ({
    resultType: 'matrix',
    result: series.map(([name, samples]) => ({
      metric: { __name__: name },
      values: samples.map((sample, index) => [60 * (index + 1), sample]),
    })),
  });
  const replicas = matrix(['primary', ['3', '0', '3']], ['secondary', ['6', '4', '5']]);
  const trailingNaN = matrix(['primary', ['3', '0', '3', 'NaN']]);
  const positiveInfinity = matrix(['primary', ['3', '+Inf']]);
  const cases = [
    { calc: 'min', data: replicas, expected: ['0.00', '4.00'] },
    { calc: 'last', data: replicas, expected: ['3.00', '5.00'] },
    { calc: 'last', data: trailingNaN, expected: ['—'] },
    { calc: 'lastNotNull', data: trailingNaN, expected: ['3.00'] },
    { calc: 'max', data: matrix(['primary', ['3', '+Inf', '4']]), expected: ['+∞'] },
    {
      calc: 'min',
      data: matrix(['primary', ['3', '-Inf']]),
      expected: ['−∞'],
    },
    {
      calc: 'lastNotNull',
      data: matrix(['primary', ['3', '+Inf', 'NaN']]),
      expected: ['+∞'],
    },
    {
      calc: 'last',
      data: { resultType: 'vector', result: [{ metric: {}, value: [60, '-Inf'] }] },
      expected: ['−∞'],
    },
    { calc: undefined, data: positiveInfinity, expected: ['—'] },
    { calc: 'min', data: matrix(), expected: ['No data'] },
    { calc: 'unsupported', data: replicas, expected: [] },
    { calc: 'unsupported', data: matrix(), expected: [] },
    { calc: 'unsupported', error: 'Datasource unavailable', expected: [] },
  ];
  renderBoardWith(async (request) => {
    const { pathname } = new URL(request.url);
    if (pathname.endsWith('/datasources')) {
      return Response.json([{ uid: 'metrics', type: 'prometheus', isDefault: true }]);
    }
    if (pathname.endsWith('/boards/demo')) {
      return Response.json({
        uid: 'demo',
        panels: cases.map(({ calc }, id) => ({
          id,
          type: 'stat',
          statCalculation: calc,
          targets: [{ refId: 'A', expr: 'available_replicas', datasourceUid: 'metrics' }],
        })),
      });
    }
    const { queries } = await request.json();
    return Response.json({
      results: queries.map(({ id }: { id: string }) => {
        const entry = cases[Number(id.split(':')[0])];
        return entry.error ? { id, error: entry.error } : { id, response: { data: entry.data } };
      }),
    });
  });
  await screen.findByText('0.00');
  const cards = screen.getAllByRole('article');
  expect(cards).toHaveLength(cases.length);
  for (const [i, { expected, error }] of cases.entries()) {
    const card = within(cards[i]);
    if (error) {
      expect(card.getByRole('alert')).toHaveTextContent(error);
      expect(card.queryByText('This Grafana stat calculation is unsupported.')).toBeNull();
    } else if (expected.length === 0) {
      expect(card.getByRole('status')).toHaveTextContent(
        'This Grafana stat calculation is unsupported.',
      );
    } else if (expected.length === 2) {
      expect(within(card.getByText('primary').parentElement!).getByText(expected[0])).toBeVisible();
      expect(
        within(card.getByText('secondary').parentElement!).getByText(expected[1]),
      ).toBeVisible();
    } else {
      expect(card.getByText(expected[0])).toBeVisible();
    }
  }
});

it('keeps Prometheus capture references when sending a Grafana dashboard batch', async () => {
  const expr =
    'sum by (service) (label_replace(rate(requests_total{env="$env"}[$__rate_interval]), ' +
    '"service", "$app", "job", "(?P<app>[^:]+):.*"))';
  const onBatch = vi.fn();
  renderBoard(
    {
      uid: 'demo',
      templateVars: [{ name: 'env', type: 'query', current: ['prod'] }],
      panels: [{ id: 1, type: 'stat', targets: [{ refId: 'A', expr, datasourceUid: 'metrics' }] }],
    },
    [{ uid: 'metrics', type: 'prometheus', isDefault: true }],
    (queries) => onBatch(queries[0]!.query),
  );

  await vi.waitFor(() => expect(onBatch).toHaveBeenCalled());
  expect(onBatch).toHaveBeenCalledWith(
    expr.replace('$env', 'prod').replace('$__rate_interval', '60s'),
  );
});

it.each([
  { label: 'single-value', current: ['a`b'], multi: false },
  { label: 'multi-value', current: ['a`b', 'c'], multi: true },
])(
  'isolates a resolveExpr error for a $label backtick variable without crashing sibling targets',
  async ({ current, multi }) => {
    const board = {
      uid: 'demo',
      title: 'Backtick',
      templateVars: [{ name: 'env', type: 'query', current, multi }],
      panels: [
        {
          id: 1,
          type: 'timeseries',
          title: 'Mixed targets',
          targets: [
            {
              refId: 'A',
              expr: 'label_replace(up, "service", `$env`, "job", ".*")',
              datasourceUid: 'metrics',
            },
            { refId: 'B', expr: 'up', datasourceUid: 'metrics' },
          ],
        },
        {
          id: 2,
          type: 'stat',
          title: 'Healthy panel',
          targets: [{ refId: 'A', expr: 'up', datasourceUid: 'metrics' }],
        },
      ],
    };
    const onBatch = vi.fn();
    renderBoard(board, [{ uid: 'metrics', type: 'prometheus', isDefault: true }], onBatch);

    await vi.waitFor(() => expect(onBatch).toHaveBeenCalled());
    expect(onBatch.mock.calls[0][0]).toEqual([
      { id: '1:B', ds: 'metrics', query: 'up' },
      { id: '2:A', ds: 'metrics', query: 'up' },
    ]);
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('PromQL raw string replacement cannot contain a backtick');
  },
);
