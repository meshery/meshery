import React from 'react';
import { configureStore } from '@reduxjs/toolkit';
import { Provider } from 'react-redux';
import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import { afterAll, afterEach, describe, expect, it, vi } from 'vitest';
import api from '@/rtk-query/telemetryPrometheus';
import MetricsGrid from './MetricsGrid';
import type { MetricPanel } from './types';
import type { ChartSeries, PanelMeta } from '../common/types';

vi.hoisted(() => vi.stubEnv('RTK_MESHERY_ENDPOINT_PREFIX', 'http://localhost'));
afterAll(() => vi.unstubAllEnvs());
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

vi.mock('@sistent/sistent', () => {
  const Container = ({ children }: React.PropsWithChildren) => <div>{children}</div>;
  return {
    Box: Container,
    DeleteIcon: () => null,
    IconButton: ({ children }: React.PropsWithChildren) => (
      <button type="button">{children}</button>
    ),
    Tooltip: Container,
    styled: (component: React.ElementType) => () => component,
  };
});

vi.mock('../common/Panel', () => ({
  default: ({
    panel,
    series,
    loading,
    error,
  }: {
    panel: PanelMeta;
    series: ChartSeries[];
    loading: boolean;
    error: string | null;
  }) => (
    <div data-testid={`panel-${panel.id}`} data-loading={String(loading)}>
      {error ? (
        <span role="alert">{error}</span>
      ) : (
        series.map((s) => <span key={s.name}>{`${s.name}=${s.points[0]?.[1] ?? 'empty'}`}</span>)
      )}
    </div>
  ),
}));

const connectionID = '21dd6b64-38c6-410a-a061-e8da403cd3b9';
const timeWindow = { start: 100, end: 400, step: 15 };

const makePanels = (count: number): MetricPanel[] =>
  Array.from({ length: count }, (_, i) => ({
    id: `panel-${i}`,
    title: `Panel ${i}`,
    expr: `metric_${i}`,
    type: 'timeseries',
    gridPos: { x: 0, y: i * 8, w: 12, h: 8 },
  }));

const promResult = (id: string, value: string) => ({
  id,
  response: {
    status: 'success',
    data: {
      resultType: 'matrix',
      result: [{ metric: { panel: id }, values: [[100, value]] }],
    },
  },
});

function renderGrid(panels: MetricPanel[]) {
  const store = configureStore({
    reducer: { [api.reducerPath]: api.reducer },
    middleware: (defaults) => defaults().concat(api.middleware),
  });
  return render(
    <Provider store={store}>
      <MetricsGrid
        connectionID={connectionID}
        panels={panels}
        timeWindow={timeWindow}
        onRemove={vi.fn()}
      />
    </Provider>,
  );
}

function stubBatchFetch(
  failAt: number[] = [],
  transform: (batch: Array<{ id: string }>) => unknown[] = (batch) =>
    batch.map(({ id }) => promResult(id, id.replace('panel-', ''))),
) {
  let callCount = 0;
  const batchSizes: number[] = [];
  vi.stubGlobal('fetch', async (request: Request) => {
    const body = await request.json();
    callCount += 1;
    batchSizes.push(body.queries.length);
    if (body.queries.length > 200 || failAt.includes(callCount)) {
      return Response.json({ error: 'Batch unavailable' }, { status: 400 });
    }
    return Response.json({ results: transform(body.queries) });
  });
  return { batchSizes };
}

describe('MetricsGrid batch failure isolation', () => {
  it('renders panel 200 when the first batch fails across 201 panels', async () => {
    const { batchSizes } = stubBatchFetch([1]);
    renderGrid(makePanels(201));

    await waitFor(
      () => {
        const last = screen.getByTestId('panel-panel-200');
        expect(last).toHaveAttribute('data-loading', 'false');
        expect(within(last).getByText('{panel="panel-200"}=200')).toBeInTheDocument();
      },
      { timeout: 10_000 },
    );
    expect(batchSizes).toEqual([200, 1]);
    expect(within(screen.getByTestId('panel-panel-0')).getByRole('alert')).toHaveTextContent(
      'Failed to load panel data',
    );
    expect(within(screen.getByTestId('panel-panel-199')).getByRole('alert')).toHaveTextContent(
      'Failed to load panel data',
    );
  }, 20_000);

  it('renders the first 200 panels when the second batch fails across 201 panels', async () => {
    stubBatchFetch([2]);
    renderGrid(makePanels(201));

    await waitFor(
      () => {
        const first = screen.getByTestId('panel-panel-0');
        expect(first).toHaveAttribute('data-loading', 'false');
        expect(within(first).getByText('{panel="panel-0"}=0')).toBeInTheDocument();
      },
      { timeout: 10_000 },
    );
    expect(
      within(screen.getByTestId('panel-panel-199')).getByText('{panel="panel-199"}=199'),
    ).toBeInTheDocument();
    expect(within(screen.getByTestId('panel-panel-200')).getByRole('alert')).toHaveTextContent(
      'Failed to load panel data',
    );
  }, 20_000);

  it('shows the generic error on every panel when all batches fail', async () => {
    stubBatchFetch([1, 2]);
    renderGrid(makePanels(201));

    await waitFor(
      () => {
        expect(screen.getAllByText('Failed to load panel data')).toHaveLength(201);
      },
      { timeout: 10_000 },
    );
  }, 20_000);

  it('maps reversed response results by panel id without mixing data', async () => {
    stubBatchFetch([], (batch) =>
      [...batch].reverse().map(({ id }) => promResult(id, id.replace('panel-', ''))),
    );
    renderGrid(makePanels(3));

    await waitFor(() => {
      expect(
        within(screen.getByTestId('panel-panel-0')).getByText('{panel="panel-0"}=0'),
      ).toBeInTheDocument();
    });
    expect(
      within(screen.getByTestId('panel-panel-1')).getByText('{panel="panel-1"}=1'),
    ).toBeInTheDocument();
    expect(
      within(screen.getByTestId('panel-panel-2')).getByText('{panel="panel-2"}=2'),
    ).toBeInTheDocument();
  });
});
