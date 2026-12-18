import React from 'react';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { SistentThemeProvider } from '@sistent/sistent';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import MetricExplorer from './MetricExplorer';
import MetricsGrid from './MetricsGrid';

const { previewHook, metricsHook, batchHook } = vi.hoisted(() => ({
  previewHook: vi.fn(),
  metricsHook: vi.fn(),
  batchHook: vi.fn(() => ({})),
}));
vi.mock('@/rtk-query/telemetryPrometheus', () => ({
  useLazyQueryPrometheusRangeQuery: previewHook,
  useQueryPrometheusRangeBatchQuery: batchHook,
  useListPrometheusMetricsQuery: metricsHook,
  usePrometheusMetricMetadataQuery: () => ({}),
}));
vi.mock('../common/TimeSeriesChart', () => ({ default: () => null }));

const sizeError = "Telemetry response exceeds Meshery's 16 MiB limit";
const renderExplorer = () =>
  render(
    <SistentThemeProvider initialMode="light">
      <MetricExplorer
        connectionID="prometheus-connection"
        timeWindow={{ start: 1, end: 2, step: 15 }}
        onAdd={vi.fn()}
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
