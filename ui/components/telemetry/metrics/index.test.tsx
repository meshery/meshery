import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

import { SistentThemeProvider } from '@sistent/sistent';
import type { MetricPanel } from './types';

const useGetConnectionsQuery = vi.fn();
const getPanels = vi.fn();
const updatePanels = vi.fn();
const draft = { title: 'New panel', expr: 'up', type: 'timeseries' };

vi.mock('@/rtk-query/connection', () => ({
  useGetConnectionsQuery: (...args: unknown[]) => useGetConnectionsQuery(...args),
}));

vi.mock('@/rtk-query/telemetryPrometheus', () => ({
  useGetPrometheusPanelsQuery: (args: { connectionID: string }) => getPanels(args.connectionID),
  useLazyQueryPrometheusRangeQuery: () => [vi.fn(), {}],
  useListPrometheusMetricsQuery: () => ({}),
  usePrometheusMetricMetadataQuery: () => ({}),
  usePingPrometheusConnectionQuery: () => ({ data: { reachable: true } }),
  useUpdatePrometheusPanelsMutation: () => [updatePanels],
}));

vi.mock('@/utils/context/ConnectionWizardContextProvider', () => ({
  useConnectionWizardModal: () => ({ openCreateConnection: vi.fn() }),
}));

vi.mock('../../general/error-404/index', () => ({
  default: () => <div data-testid="default-error" />,
}));

vi.mock('../common/ConnectionPicker', () => ({
  default: ({ onChange }: { onChange: (id: string) => void }) => (
    <button onClick={() => onChange('prod')}>Select production</button>
  ),
}));
vi.mock('../common/PingStatus', () => ({ default: () => <div /> }));
vi.mock('../common/TimeRangePicker', () => ({ default: () => <div /> }));
vi.mock('../common/RefreshControl', () => ({ default: () => <div /> }));
vi.mock('./MetricsGrid', () => ({
  default: ({ panels, onRemove }: { panels: MetricPanel[]; onRemove: (p: MetricPanel) => void }) =>
    panels.map((p) => (
      <button key={p.id} onClick={() => onRemove(p)}>
        Remove {p.title}
      </button>
    )),
}));
vi.mock('../common/TimeSeriesChart', () => ({ default: () => null }));

vi.mock('@sistent/sistent', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@sistent/sistent')>()),
  useHasPermission: () => true,
}));

import TelemetryMetrics from './index';

const renderMetrics = () =>
  render(<TelemetryMetrics />, {
    wrapper: ({ children }) => (
      <SistentThemeProvider initialMode="light">{children}</SistentThemeProvider>
    ),
  });

const enterDraft = () => {
  fireEvent.change(screen.getByLabelText('Panel title'), { target: { value: draft.title } });
  fireEvent.change(screen.getByPlaceholderText('PromQL expression'), {
    target: { value: draft.expr },
  });
};

describe('TelemetryMetrics', () => {
  beforeEach(() => {
    getPanels.mockReset().mockReturnValue({});
    updatePanels.mockReset().mockReturnValue({ unwrap: () => Promise.resolve() });
    useGetConnectionsQuery.mockReset();
    useGetConnectionsQuery.mockReturnValue({ data: { connections: [] }, isLoading: false });
  });

  it('shows the empty state and lists prometheus connections with a plain kind filter', () => {
    renderMetrics();

    expect(screen.getByTestId('telemetry-prometheus-empty')).toBeInTheDocument();
    expect(screen.getByText('No Prometheus connections yet')).toBeInTheDocument();
    // #20617: plain ?kind=prometheus, not JSON.stringify(['prometheus'])
    expect(useGetConnectionsQuery).toHaveBeenCalledWith(
      { kind: 'prometheus', pageSize: 100 },
      { skip: false },
    );
  });

  function setConnections(...ids: string[]) {
    useGetConnectionsQuery.mockReturnValue({
      data: { connections: ids.map((id) => ({ id, name: id, kind: 'prometheus' })) },
    });
  }

  it('blocks edits until the selected connection loads, then removes only its own panel', () => {
    setConnections('staging', 'prod');
    const staging = [{ id: 'a', title: 'Staging CPU' }];
    const prod = [
      { id: 'b', title: 'Prod CPU' },
      { id: 'c', title: 'Prod memory' },
    ];
    getPanels.mockImplementation((id) =>
      id === 'staging'
        ? { data: staging, currentData: staging }
        : { data: staging, isFetching: true },
    );
    const { rerender } = renderMetrics();
    expect(screen.getByRole('button', { name: 'Remove Staging CPU' })).toBeEnabled();
    fireEvent.click(screen.getByRole('button', { name: 'Select production' }));
    expect(screen.queryByRole('button', { name: 'Remove Staging CPU' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Add metric' })).toBeDisabled();
    expect(screen.queryByText('No panels yet')).toBeNull();
    expect(updatePanels).not.toHaveBeenCalled();

    getPanels.mockReturnValue({ data: prod, currentData: prod });
    rerender(<TelemetryMetrics />);
    fireEvent.click(screen.getByRole('button', { name: 'Remove Prod CPU' }));
    expect(updatePanels).toHaveBeenCalledExactlyOnceWith({
      connectionID: 'prod',
      panels: [prod[1]],
    });
  });

  it('allows the first panel only after a successful empty read', () => {
    setConnections('prod');
    const refetch = vi.fn();
    getPanels.mockReturnValue({ isFetching: true, refetch });
    const { rerender } = renderMetrics();
    expect(screen.getByRole('button', { name: 'Add metric' })).toBeDisabled();
    expect(screen.queryByText('No panels yet')).toBeNull();

    getPanels.mockReturnValue({ isError: true, error: { status: 503 }, refetch });
    rerender(<TelemetryMetrics />);
    expect(screen.getByRole('alert')).toHaveTextContent(/panels/i);
    expect(screen.getByRole('button', { name: 'Add metric' })).toBeDisabled();
    expect(screen.queryByText('No panels yet')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(refetch).toHaveBeenCalledOnce();
    expect(updatePanels).not.toHaveBeenCalled();

    getPanels.mockReturnValue({ data: [], currentData: [], refetch });
    rerender(<TelemetryMetrics />);
    fireEvent.click(screen.getByRole('button', { name: 'Explore metrics' }));
    enterDraft();
    fireEvent.click(screen.getByRole('button', { name: 'Add panel' }));
    expect(updatePanels).toHaveBeenCalledExactlyOnceWith({
      connectionID: 'prod',
      panels: [expect.objectContaining(draft)],
    });
  });

  it('keeps the draft and blocks replacements until Retry loads fresh panels', () => {
    setConnections('prod');
    const cached = [{ id: 'a', title: 'Cached CPU' }];
    const fresh = [{ id: 'b', title: 'Fresh memory' }];
    const refetch = vi.fn();
    getPanels.mockReturnValue({ currentData: cached, refetch });
    const { rerender } = renderMetrics();
    fireEvent.click(screen.getByRole('button', { name: 'Add metric' }));
    enterDraft();

    for (const state of [{ isFetching: true }, { error: { status: 503 } }]) {
      getPanels.mockReturnValue({ currentData: cached, refetch, ...state });
      rerender(<TelemetryMetrics />);
      expect(screen.getByLabelText('Panel title')).toHaveValue(draft.title);
      expect(screen.getByPlaceholderText('PromQL expression')).toHaveValue(draft.expr);
      expect(screen.getByText('Add metric').closest('button')).toBeDisabled();
      expect(screen.queryByText('Remove Cached CPU')).not.toBeInTheDocument();
      const save = screen.getByRole('button', { name: 'Add panel' });
      expect(save).toBeDisabled();
      fireEvent.click(save);
      expect(updatePanels).not.toHaveBeenCalled();
    }

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(refetch).toHaveBeenCalledOnce();
    getPanels.mockReturnValue({ currentData: fresh, refetch });
    rerender(<TelemetryMetrics />);
    fireEvent.click(screen.getByRole('button', { name: 'Add panel' }));
    expect(updatePanels).toHaveBeenCalledExactlyOnceWith({
      connectionID: 'prod',
      panels: [...fresh, expect.objectContaining(draft)],
    });
  });

  it('discards an open draft when the selected connection disappears', async () => {
    setConnections('staging', 'prod');
    getPanels.mockReturnValue({ currentData: [] });
    const { rerender } = renderMetrics();
    fireEvent.click(screen.getByRole('button', { name: 'Add metric' }));
    enterDraft();

    setConnections('prod');
    rerender(<TelemetryMetrics />);
    fireEvent.click(await screen.findByRole('button', { name: 'Add metric' }));
    expect(screen.getByLabelText('Panel title')).toHaveValue('');
    expect(screen.getByPlaceholderText('PromQL expression')).toHaveValue('');
    expect(screen.getByRole('button', { name: 'Add panel' })).toBeDisabled();
    expect(updatePanels).not.toHaveBeenCalled();
  });
});
