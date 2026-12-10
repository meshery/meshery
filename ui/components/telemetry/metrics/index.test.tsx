import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

import type { MetricPanel } from './types';

const useGetConnectionsQuery = vi.fn();
const getPanels = vi.fn();
const updatePanels = vi.fn();
const draft = { title: 'New panel', expr: 'up', type: 'stat' };

vi.mock('@/rtk-query/connection', () => ({
  useGetConnectionsQuery: (...args: unknown[]) => useGetConnectionsQuery(...args),
}));

vi.mock('@/rtk-query/telemetryPrometheus', () => ({
  useGetPrometheusPanelsQuery: (args: { connectionID: string }) => getPanels(args.connectionID),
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
vi.mock('./MetricExplorer', () => ({
  default: ({ onAdd }: { onAdd: (panel: typeof draft) => void }) => (
    <button onClick={() => onAdd(draft)}>Save panel</button>
  ),
}));

vi.mock('@sistent/sistent', () => ({
  AddIcon: () => <span />,
  Box: ({ children, ...props }: { children?: React.ReactNode }) => <div {...props}>{children}</div>,
  Button: ({ children, onClick, disabled }: React.ButtonHTMLAttributes<HTMLButtonElement>) => (
    <button onClick={onClick} disabled={disabled}>
      {children}
    </button>
  ),
  CircularProgress: () => <div />,
  Drawer: ({ children, open }: { children?: React.ReactNode; open: boolean }) =>
    open ? <div>{children}</div> : null,
  InsertChartIcon: () => <span />,
  Typography: ({ children }: { children?: React.ReactNode }) => <p>{children}</p>,
  styled: (Component: unknown) => () => Component,
  useHasPermission: () => true,
  useTheme: () => ({
    palette: {
      background: { default: '#000' },
      border: { default: '#333' },
      icon: { secondary: '#888' },
    },
  }),
}));

import TelemetryMetrics from './index';

describe('TelemetryMetrics', () => {
  beforeEach(() => {
    getPanels.mockReset().mockReturnValue({});
    updatePanels.mockReset().mockReturnValue({ unwrap: () => Promise.resolve() });
    useGetConnectionsQuery.mockReset();
    useGetConnectionsQuery.mockReturnValue({ data: { connections: [] }, isLoading: false });
  });

  it('shows the empty state and lists prometheus connections with a plain kind filter', () => {
    render(<TelemetryMetrics />);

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
    const { rerender } = render(<TelemetryMetrics />);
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
    const { rerender } = render(<TelemetryMetrics />);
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
    fireEvent.click(screen.getByRole('button', { name: 'Save panel' }));
    expect(updatePanels).toHaveBeenCalledExactlyOnceWith({
      connectionID: 'prod',
      panels: [expect.objectContaining(draft)],
    });
  });
});
