import React from 'react';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { SistentThemeProvider } from '@sistent/sistent';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import MetricExplorer from './MetricExplorer';
import MetricsGrid from './MetricsGrid';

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
vi.mock('../common/TimeSeriesChart', () => ({ default: () => null }));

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
