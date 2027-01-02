import React from 'react';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { configureStore } from '@reduxjs/toolkit';
import { Provider } from 'react-redux';
import { SistentThemeProvider } from '@sistent/sistent';
import { afterAll, afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import MetricExplorer from './MetricExplorer';
import MetricsGrid from './MetricsGrid';

vi.hoisted(() => vi.stubEnv('RTK_MESHERY_ENDPOINT_PREFIX', 'http://localhost'));
const { previewHook, metricsHook, metadataHook, batchHook } = vi.hoisted(() => ({
  previewHook: vi.fn(),
  metricsHook: vi.fn(),
  metadataHook: vi.fn(() => ({})),
  batchHook: vi.fn(() => ({})),
}));
vi.mock('@/rtk-query/telemetryPrometheus', () => ({
  useLazyQueryPrometheusRangeQuery: previewHook,
  useQueryPrometheusRangeBatchQuery: batchHook,
  useListPrometheusMetricsQuery: metricsHook,
  usePrometheusMetricMetadataQuery: metadataHook,
}));
vi.mock('../common/TimeSeriesChart', () => ({
  default: ({ series }: { series: { name: string }[] }) => (
    <div>{series.map(({ name }) => name).join()}</div>
  ),
}));

const sizeError = "Telemetry response exceeds Meshery's 16 MiB limit";
const renderExplorer = (onAdd = vi.fn()) =>
  render(
    <SistentThemeProvider initialMode="light">
      <MetricExplorer
        connectionID="prometheus-connection"
        timeWindow={{ start: 1, end: 2, step: 15 }}
        onAdd={onAdd}
      />
    </SistentThemeProvider>,
  );

afterEach(cleanup);
afterAll(() => vi.unstubAllEnvs());
beforeEach(() => metricsHook.mockReturnValue({ data: [] }));

describe('MetricExplorer response errors', () => {
  it('shows the size limit and remedies without developer detail', () => {
    previewHook.mockReturnValue([
      vi.fn(),
      {
        isFetching: false,
        error: {
          status: 502,
          data: {
            error: sizeError,
            suggestedRemediation: ['Shorten the time range.', 'Use selective label matchers.'],
            longDescription: ['internal query path'],
          },
        },
      },
    ]);
    renderExplorer();
    expect(screen.getByRole('alert')).toHaveTextContent(sizeError);
    expect(screen.getAllByRole('listitem')).toHaveLength(2);
    expect(screen.queryByText('internal query path')).not.toBeInTheDocument();
  });

  it('does not mistake a rejected preview for an empty result', async () => {
    const trigger = vi.fn(() => ({ unwrap: () => Promise.reject(new Error('too large')) }));
    previewHook.mockReturnValue([
      trigger,
      { isFetching: false, error: { status: 502, data: { error: sizeError } } },
    ]);
    renderExplorer();
    fireEvent.change(screen.getByPlaceholderText('PromQL expression'), { target: { value: 'up' } });
    await act(async () => fireEvent.click(screen.getByRole('button', { name: 'Preview' })));
    expect(trigger).toHaveBeenCalled();
    expect(screen.getByRole('alert')).toHaveTextContent(sizeError);
    expect(screen.queryByText('No data for this query/range')).not.toBeInTheDocument();
  });

  it('shows a metric discovery error instead of an empty list', () => {
    metricsHook.mockReturnValue({ error: { status: 502, data: { error: sizeError } } });
    previewHook.mockReturnValue([vi.fn(), { isFetching: false }]);
    renderExplorer();
    expect(screen.getByRole('alert')).toHaveTextContent(sizeError);
    expect(screen.queryByText('Type to search metric names')).not.toBeInTheDocument();
  });
});

it.each([
  ['queue-depth', '{__name__="queue-depth"}'],
  [' queue-depth ', '{__name__=" queue-depth "}'],
  ['offset', '{__name__="offset"}'],
  ['温度."room"\\$__interval', '{__name__="温度.\\"room\\"\\\\\\u0024__interval"}'],
])('previews and saves the exact metric selected from discovery: %s', async (name, selector) => {
  const trigger = vi.fn(() => ({ unwrap: async () => ({ data: { result: [] } }) }));
  previewHook.mockReturnValue([trigger, { isFetching: false }]);
  metricsHook.mockReturnValue({ data: [name, 'another_metric'] });
  const onAdd = vi.fn();
  renderExplorer(onAdd);
  fireEvent.click(screen.getByRole('button', { name: name.trim() }));
  expect(metadataHook).toHaveBeenLastCalledWith(
    { connectionID: 'prometheus-connection', metric: name },
    { skip: false },
  );
  expect(screen.getByLabelText('Panel title')).toHaveValue(name);
  await act(async () => fireEvent.click(screen.getByRole('button', { name: 'Preview' })));
  expect(trigger).toHaveBeenCalledWith(expect.objectContaining({ query: selector }));
  fireEvent.click(screen.getByRole('button', { name: 'Add panel' }));
  expect(onAdd).toHaveBeenCalledWith(expect.objectContaining({ title: name, expr: selector }));

  fireEvent.change(screen.getByPlaceholderText('PromQL expression'), {
    target: { value: 'sum(up)' },
  });
  fireEvent.click(screen.getByRole('button', { name: 'another_metric' }));
  expect(screen.getByPlaceholderText('PromQL expression')).toHaveValue('sum(up)');
  expect(screen.getByLabelText('Panel title')).toHaveValue(name);
});

it('trims a manually edited panel title even when it matches the discovered name', () => {
  previewHook.mockReturnValue([vi.fn(), { isFetching: false }]);
  metricsHook.mockReturnValue({ data: [' CPU usage '] });
  const onAdd = vi.fn();
  renderExplorer(onAdd);
  fireEvent.click(screen.getByRole('button', { name: 'CPU usage' }));
  const title = screen.getByLabelText('Panel title');
  fireEvent.change(title, { target: { value: ' ' } });
  const add = screen.getByRole('button', { name: 'Add panel' });
  expect(add).toBeDisabled();
  fireEvent.change(title, { target: { value: ' CPU usage ' } });
  fireEvent.click(add);
  expect(onAdd).toHaveBeenCalledWith(expect.objectContaining({ title: 'CPU usage' }));
});

it('keeps PromQL captures and expands time macros in preview and saved panel requests', async () => {
  const expr =
    'label_replace(rate(http_requests_total[$__rate_interval]), "service", "$name$__interval_ms毫秒-${__range}-\\x24__interval", "job", "(?P<name>[^:]+):(?P<__range>.+)")';
  const expected =
    'label_replace(rate(http_requests_total[60s]), "service", "${name}15000毫秒-${__range}-\\x24__interval", "job", "(?P<name>[^:]+):(?P<__range>.+)")';
  const trigger = vi.fn(() => ({ unwrap: async () => ({ data: { result: [] } }) }));
  previewHook.mockReturnValue([trigger, { isFetching: false }]);
  renderExplorer();
  fireEvent.change(screen.getByPlaceholderText('PromQL expression'), { target: { value: expr } });
  await act(async () => fireEvent.click(screen.getByRole('button', { name: 'Preview' })));

  render(
    <SistentThemeProvider initialMode="light">
      <MetricsGrid
        connectionID="prometheus-connection"
        panels={[
          {
            id: 'api',
            title: 'Requests',
            expr,
            type: 'stat',
            gridPos: { x: 0, y: 0, w: 12, h: 8 },
          },
        ]}
        timeWindow={{ start: 1, end: 2, step: 15 }}
        onRemove={vi.fn()}
      />
    </SistentThemeProvider>,
  );
  expect(batchHook).toHaveBeenCalledWith(
    expect.objectContaining({ queries: [{ id: 'api', query: expected }] }),
    { skip: false },
  );
  expect(trigger).toHaveBeenCalledWith(expect.objectContaining({ query: expected }));
});

describe('MetricExplorer preview ownership', () => {
  const matrix = (...names: string[]) => ({
    data: {
      resultType: 'matrix',
      result: names.map((__name__) => ({ metric: { __name__ }, values: [[1, '1']] })),
    },
  });
  const outcomes = [
    ['chart', matrix('up_series'), 200, 'up_series'],
    ['empty result', matrix(), 200, 'No data for this query/range'],
    ['error', { error: 'parse error' }, 400, 'parse error'],
  ] as const;
  const type = (value: string) =>
    fireEvent.change(screen.getByPlaceholderText('PromQL expression'), { target: { value } });

  // Runs the real lazy query so its pending, result and error states are RTK Query's own.
  async function openExplorer() {
    const { default: api, useLazyQueryPrometheusRangeQuery } = await vi.importActual<
      typeof import('@/rtk-query/telemetryPrometheus')
    >('@/rtk-query/telemetryPrometheus');
    previewHook.mockImplementation(useLazyQueryPrometheusRangeQuery);
    const fetchMock = vi.fn<(request: Request) => Promise<Response>>();
    vi.stubGlobal('fetch', fetchMock);
    const store = configureStore({
      reducer: { [api.reducerPath]: api.reducer },
      middleware: (defaults) => defaults().concat(api.middleware),
      // The default animation-frame batching can fire after jsdom is torn down.
      enhancers: (defaults) => defaults({ autoBatch: { type: 'timer', timeout: 10 } }),
    });
    const explorer = (end: number) => (
      <Provider store={store}>
        <SistentThemeProvider initialMode="light">
          <MetricExplorer
            connectionID="prometheus-connection"
            timeWindow={{ start: 1, end, step: 15 }}
            onAdd={vi.fn()}
          />
        </SistentThemeProvider>
      </Provider>
    );
    const { rerender } = render(explorer(2));
    const preview = async (expr: string) => {
      const response = Promise.withResolvers<Response>();
      fetchMock.mockReturnValueOnce(response.promise);
      type(expr);
      fireEvent.click(screen.getByRole('button', { name: 'Preview' }));
      await screen.findByRole('button', { name: 'Previewing…' });
      return async (body: unknown, status = 200) => {
        response.resolve(Response.json(body, { status }));
        await screen.findByRole('button', { name: 'Preview' });
      };
    };
    return { preview, moveWindow: (end: number) => rerender(explorer(end)) };
  }

  afterEach(() => {
    previewHook.mockReset();
    vi.unstubAllGlobals();
  });

  it.each(outcomes)(
    'shows a settled %s only with the expression that produced it',
    async (_, body, status, text) => {
      const { preview } = await openExplorer();
      const replyUp = await preview('up');
      await replyUp(body, status);
      expect(await screen.findByText(text)).toBeInTheDocument();

      type('sum(up)');
      expect(screen.queryByText(text)).not.toBeInTheDocument();
      type('up');
      expect(screen.getByText(text)).toBeInTheDocument();

      const replySum = await preview('sum(up)');
      expect(screen.queryByText(text)).not.toBeInTheDocument();
      await replySum(matrix('sum_series'));
      expect(await screen.findByText('sum_series')).toBeInTheDocument();
      expect(screen.queryByText(text)).not.toBeInTheDocument();
    },
  );

  it.each(outcomes)(
    'does not show a late %s under an edited expression',
    async (_, body, status, text) => {
      const { preview } = await openExplorer();
      const reply = await preview('up');
      type('sum(up)');
      await reply(body, status);
      // Restoring the expression proves that the response was received.
      type('up');
      expect(await screen.findByText(text)).toBeInTheDocument();
      type('sum(up)');
      expect(screen.queryByText(text)).not.toBeInTheDocument();
    },
  );

  it('keeps the preview when the time window moves and while the same expression reloads', async () => {
    const { preview, moveWindow } = await openExplorer();
    const reply = await preview('up');
    await reply(matrix('up_series'));
    expect(await screen.findByText('up_series')).toBeInTheDocument();

    moveWindow(3);
    expect(screen.getByText('up_series')).toBeInTheDocument();
    const replyAgain = await preview('up');
    expect(screen.getByText('up_series')).toBeInTheDocument();
    await replyAgain(matrix('newer_series'));
    expect(await screen.findByText('newer_series')).toBeInTheDocument();
  });
});
