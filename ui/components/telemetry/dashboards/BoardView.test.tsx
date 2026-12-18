import React from 'react';
import { configureStore } from '@reduxjs/toolkit';
import { render, screen, within } from '@testing-library/react';
import { Provider } from 'react-redux';
import { afterAll, afterEach, expect, it, vi } from 'vitest';
import api from '@/rtk-query/telemetryGrafana';
import BoardView from './BoardView';

vi.hoisted(() => vi.stubEnv('RTK_MESHERY_ENDPOINT_PREFIX', 'http://localhost'));
afterAll(() => vi.unstubAllEnvs());
afterEach(() => vi.unstubAllGlobals());

vi.mock('@sistent/sistent', () => {
  const Container = ({ children, role }: React.ComponentProps<'div'>) => (
    <div role={role}>{children}</div>
  );
  const IconButton = ({
    children,
    onClick,
    disabled,
    'aria-label': ariaLabel,
  }: React.ComponentProps<'button'>) => (
    <button type="button" aria-label={ariaLabel} disabled={disabled} onClick={onClick}>
      {children}
    </button>
  );
  return {
    Box: Container,
    Card: ({ children }: React.PropsWithChildren) => <article>{children}</article>,
    CardContent: Container,
    CardHeader: () => null,
    Chip: () => null,
    CircularProgress: () => null,
    Collapse: Container,
    DeleteIcon: () => null,
    ExpandMoreIcon: () => null,
    IconButton,
    Tooltip: Container,
    Typography: Container,
    WarningIcon: () => null,
    styled: (component: React.ElementType) => () => component,
    useTheme: () => ({ palette: { warning: {} } }),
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

it('exposes accessible name on the remove button', () => {
  vi.stubGlobal('fetch', async () => Response.json([]));
  const store = configureStore({
    reducer: { [api.reducerPath]: api.reducer },
    middleware: (defaults) => defaults().concat(api.middleware),
  });
  render(
    <Provider store={store}>
      <BoardView
        connectionID="21dd6b64-38c6-410a-a061-e8da403cd3b9"
        board={{ uid: 'node', title: 'Node' }}
        timeWindow={{ start: 100, end: 400, step: 15 }}
        onRemove={vi.fn()}
      />
    </Provider>,
  );

  expect(screen.getByRole('button', { name: 'Remove from telemetry' })).toBeInTheDocument();
});
