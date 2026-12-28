import React from 'react';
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
  tableProps: { current: null as any },
}));

vi.mock('@meshery/schemas/mesheryApi', () => ({ useGetPerformanceProfileResultsQuery }));
vi.mock('@sistent/mui-datatables', () => ({
  default: (props: any) => {
    tableProps.current = props;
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
  });

  afterEach(() => {
    vi.useRealTimers();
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
