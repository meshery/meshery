import React from 'react';
import { render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const useGetGrafanaBoardQuery = vi.fn();
const useGetGrafanaDatasourcesQuery = vi.fn();
const useQueryGrafanaRangeBatchQuery = vi.fn();

vi.mock('@/rtk-query/telemetryGrafana', () => ({
  useGetGrafanaBoardQuery: (...args: unknown[]) => useGetGrafanaBoardQuery(...args),
  useGetGrafanaDatasourcesQuery: (...args: unknown[]) => useGetGrafanaDatasourcesQuery(...args),
  useQueryGrafanaRangeBatchQuery: (...args: unknown[]) => useQueryGrafanaRangeBatchQuery(...args),
}));

vi.mock('../common/Panel', () => ({
  default: ({ panel, series, error }: any) => (
    <div data-testid={`panel-${panel.id}`}>
      <span>{panel.title}</span>
      <span data-testid={`panel-${panel.id}-series-count`}>{series.length}</span>
      {error && <span data-testid={`panel-${panel.id}-error`}>{error}</span>}
    </div>
  ),
}));

vi.mock('../common/TelemetryError', () => ({
  default: ({ fallback }: { fallback: string }) => (
    <div data-testid="telemetry-error">{fallback}</div>
  ),
}));

vi.mock('@sistent/sistent', () => ({
  Box: ({ children, ...props }: any) => <div {...props}>{children}</div>,
  Chip: ({ label }: any) => <span>{label}</span>,
  CircularProgress: () => <div data-testid="spinner" />,
  Collapse: ({ children, in: open }: any) => (open ? <div>{children}</div> : null),
  DeleteIcon: () => <span />,
  ExpandMoreIcon: () => <span />,
  IconButton: ({ children, onClick, ...props }: any) => (
    <button onClick={onClick} {...props}>
      {children}
    </button>
  ),
  Tooltip: ({ children }: any) => <>{children}</>,
  Typography: ({ children }: any) => <p>{children}</p>,
  WarningIcon: () => <span />,
  styled: (Component: any) => () =>
    function StyledMock({ children, ...props }: any) {
      return <Component {...props}>{children}</Component>;
    },
  useTheme: () => ({
    shape: { borderRadius: 4 },
    spacing: (...args: number[]) => args.map((n) => `${n * 8}px`).join(' '),
    transitions: { create: () => 'none' },
    palette: {
      border: { default: '#333' },
      background: { default: '#111', surfaces: '#222' },
      warning: { main: '#fa0' },
    },
  }),
}));

import BoardView from './BoardView';

const timeWindow = { start: 1000, end: 4600, step: 15 };
const board = { uid: 'board-1', title: 'Cluster Overview' };

describe('BoardView', () => {
  beforeEach(() => {
    useGetGrafanaBoardQuery.mockReset();
    useGetGrafanaDatasourcesQuery.mockReset();
    useQueryGrafanaRangeBatchQuery.mockReset();
    useQueryGrafanaRangeBatchQuery.mockReturnValue({
      data: undefined,
      isFetching: false,
      isError: false,
    });
  });

  it('handles boards with missing/null panels without crashing and skips batch query', () => {
    useGetGrafanaBoardQuery.mockReturnValue({
      data: { uid: 'board-1', title: 'Empty Board', panels: null },
      isFetching: false,
      isError: false,
    });
    useGetGrafanaDatasourcesQuery.mockReturnValue({
      data: [],
      isLoading: false,
      error: undefined,
    });

    render(
      <BoardView connectionID="conn-1" board={board} timeWindow={timeWindow} onRemove={vi.fn()} />,
    );

    expect(screen.getByText('This dashboard has no renderable panels.')).toBeInTheDocument();
    expect(useQueryGrafanaRangeBatchQuery).toHaveBeenCalledWith(expect.anything(), { skip: true });
  });

  it('skips batch queries and shows error when datasources fail to load', () => {
    useGetGrafanaBoardQuery.mockReturnValue({
      data: {
        uid: 'board-1',
        title: 'Cluster Overview',
        panels: [
          {
            id: 1,
            title: 'CPU Usage',
            type: 'timeseries',
            gridPos: { x: 0, y: 0, w: 12, h: 8 },
            targets: [{ refId: 'A', datasourceUid: '$datasource', expr: 'up' }],
          },
        ],
      },
      isFetching: false,
      isError: false,
    });
    useGetGrafanaDatasourcesQuery.mockReturnValue({
      data: undefined,
      isLoading: false,
      error: { status: 500 },
    });

    render(
      <BoardView connectionID="conn-1" board={board} timeWindow={timeWindow} onRemove={vi.fn()} />,
    );

    expect(screen.getByTestId('telemetry-error')).toHaveTextContent(
      'Could not load Grafana datasources',
    );
    expect(screen.queryByTestId('panel-1')).not.toBeInTheDocument();
    expect(useQueryGrafanaRangeBatchQuery).toHaveBeenCalledWith(expect.anything(), { skip: true });
  });

  it('resolves datasources and distributes batch query series to panels', () => {
    useGetGrafanaBoardQuery.mockReturnValue({
      data: {
        uid: 'board-1',
        title: 'Cluster Overview',
        templateVars: [{ name: 'datasource', type: 'datasource', current: ['Prometheus'] }],
        panels: [
          {
            id: 1,
            title: 'CPU Usage',
            type: 'timeseries',
            gridPos: { x: 0, y: 0, w: 12, h: 8 },
            targets: [{ refId: 'A', datasourceUid: '$datasource', expr: 'up' }],
          },
        ],
      },
      isFetching: false,
      isError: false,
    });
    useGetGrafanaDatasourcesQuery.mockReturnValue({
      data: [{ uid: 'prom-uid', name: 'Prometheus', type: 'prometheus', isDefault: true }],
      isLoading: false,
      error: undefined,
    });
    useQueryGrafanaRangeBatchQuery.mockReturnValue({
      data: {
        results: [
          {
            id: '1:A',
            response: {
              data: {
                resultType: 'matrix',
                result: [{ metric: { __name__: 'up' }, values: [[1000, '1']] }],
              },
            },
          },
        ],
      },
      isFetching: false,
      isError: false,
    });

    render(
      <BoardView connectionID="conn-1" board={board} timeWindow={timeWindow} onRemove={vi.fn()} />,
    );

    expect(useQueryGrafanaRangeBatchQuery).toHaveBeenCalledWith(
      expect.objectContaining({
        connectionID: 'conn-1',
        queries: [{ id: '1:A', ds: 'prom-uid', query: 'up' }],
      }),
      { skip: false },
    );
    expect(screen.getByTestId('panel-1')).toHaveTextContent('CPU Usage');
    expect(screen.getByTestId('panel-1-series-count')).toHaveTextContent('1');
  });
});
