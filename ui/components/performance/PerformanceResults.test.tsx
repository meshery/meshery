import React from 'react';
import { SistentThemeProvider } from '@sistent/sistent';
import { act, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const { useGetPerformanceProfileResultsQuery, tableProps } = vi.hoisted(() => ({
  useGetPerformanceProfileResultsQuery: vi.fn(
    (_args: Record<string, unknown>, _opts?: unknown) => ({
      data: undefined,
      isFetching: false,
      isError: false,
      error: undefined,
    }),
  ),
  tableProps: { current: null as any, shareRow: undefined as number | undefined },
}));

vi.mock('@meshery/schemas/mesheryApi', () => ({ useGetPerformanceProfileResultsQuery }));
vi.mock('@sistent/mui-datatables', () => ({
  default: (props: any) => {
    tableProps.current = props;
    const rowIndex = tableProps.shareRow;
    if (rowIndex !== undefined && props.data[rowIndex]) {
      const row = props.data[rowIndex];
      const column = props.columns.find((col) => col.name === 'Share Results');
      return column.options.customBodyRender(null, {
        rowIndex,
        rowData: props.columns.map((col) => row[col.name]),
      });
    }
    return <div data-testid="results-table" />;
  },
}));
vi.mock('react-redux', () => ({
  useDispatch: () => vi.fn(),
  useSelector: (selector: any) =>
    selector({ ui: { providerCapabilities: {} }, prefTest: { results_selection: {} } }),
}));
vi.mock('../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: vi.fn() }),
}));
vi.mock('@/store/slices/mesheryUi', () => ({ updateProgressAction: vi.fn() }));
vi.mock('@/store/slices/prefTest', () => ({ updateResultsSelection: vi.fn() }));
vi.mock('../shared/Modal/GenericModal', () => ({
  default: ({ open, Content }: { open?: boolean; Content?: React.ReactElement }) =>
    open ? (
      <div data-testid={`generic-modal-${(Content?.type as { name?: string })?.name ?? 'open'}`}>
        {Content}
      </div>
    ) : null,
}));
vi.mock('react-share', () => ({
  TwitterShareButton: ({ title }) => <output>{title}</output>,
  FacebookShareButton: () => null,
  LinkedinShareButton: () => null,
}));
vi.mock('../MesheryChart', () => ({
  default: () => <div data-testid="mock-meshery-chart" />,
}));
vi.mock('../CustomToolbarSelect', () => ({ default: () => null }));
vi.mock('./NodeDetails', () => ({
  default: () => <div data-testid="mock-node-details" />,
}));

import MesheryResults from './PerformanceResults';

const lastQueryArgs = () => useGetPerformanceProfileResultsQuery.mock.calls.at(-1)![0];

describe('PerformanceResults', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    useGetPerformanceProfileResultsQuery.mockClear();
    tableProps.current = null;
    tableProps.shareRow = undefined;
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it.each([
    [0.25, '250'],
    [0.0004, '0.4'],
    [0, '0'],
  ])('shares the selected row’s raw P99.9 of %s seconds as %s ms', async (seconds, expected) => {
    vi.useRealTimers();
    tableProps.shareRow = 1;
    useGetPerformanceProfileResultsQuery.mockReturnValue({
      data: {
        totalCount: 2,
        pageSize: 10,
        results: [1, seconds].map((value) => ({
          runnerResults: {
            ActualQPS: 100,
            DurationHistogram: {
              Percentiles: [
                { Percentile: 99.9, Value: value },
                { Percentile: 50, Value: 0.1 },
              ],
            },
          },
        })),
      },
      isFetching: false,
      isError: false,
      error: undefined,
    });
    render(
      <SistentThemeProvider initialMode="light">
        <MesheryResults endpoint="/api/user/performance/profiles/profile-1/results" />
      </SistentThemeProvider>,
    );
    fireEvent.click(await screen.findByRole('button', { name: 'Share' }));
    expect(await screen.findByRole('status')).toHaveTextContent(
      `100.0 RPS running my service at a P99.9 of ${expected} ms`,
    );
  });

  it('goes back to the first page when searching from a later page', () => {
    render(<MesheryResults endpoint="/api/user/performance/profiles/profile-1/results" />);
    expect(lastQueryArgs()).toMatchObject({ performanceProfileId: 'profile-1', page: '0' });

    act(() => tableProps.current.options.onTableChange('changePage', { page: 2 }));
    expect(lastQueryArgs()).toMatchObject({ page: '2', search: '' });

    act(() => {
      tableProps.current.options.onTableChange('search', { searchText: 'istio' });
      vi.advanceTimersByTime(500);
    });
    expect(lastQueryArgs()).toMatchObject({ page: '0', search: 'istio' });
  });

  it('uses descriptive aria-labels for View Results and Node Details buttons and opens their modals on click', () => {
    useGetPerformanceProfileResultsQuery.mockReturnValue({
      data: {
        results: [
          {
            meshery_id: 'res-1',
            name: 'test-run',
            mesh: 'istio',
            test_start_time: '2026-01-01T00:00:00Z',
            runner_results: { ActualDuration: 1000 },
            server_board_config: {},
            server_metrics: {},
          },
        ],
        total_count: 1,
      },
      isFetching: false,
      isError: false,
      error: undefined,
    });

    render(<MesheryResults endpoint="/api/user/performance/profiles/profile-1/results" />);

    const chartCol = tableProps.current.columns.find((col: any) => col.name === 'Chart');
    const nodeDetailsCol = tableProps.current.columns.find(
      (col: any) => col.name === 'Node Details',
    );

    render(
      <>
        {chartCol.options.customBodyRender(null, { rowIndex: 0 })}
        {nodeDetailsCol.options.customBodyRender(null, { rowIndex: 0 })}
      </>,
    );

    const chartButton = screen.getByRole('button', { name: 'View results chart' });
    const nodeDetailsButton = screen.getByRole('button', { name: 'View node details' });

    fireEvent.click(chartButton);
    expect(screen.getByTestId('generic-modal-ResultChart')).toBeInTheDocument();

    fireEvent.click(nodeDetailsButton);
    expect(screen.getByTestId('generic-modal-ResultNodeDetails')).toBeInTheDocument();
  });
});
