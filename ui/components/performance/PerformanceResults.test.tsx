import React from 'react';
import { SistentThemeProvider } from '@sistent/sistent';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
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
  tableProps: { current: null as any, renderShare: false, renderTable: false },
}));

vi.mock('@meshery/schemas/mesheryApi', () => ({ useGetPerformanceProfileResultsQuery }));
vi.mock('@sistent/mui-datatables', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@sistent/mui-datatables')>();
  const Table = actual.default;
  return {
    ...actual,
    default: (props: any) => {
      tableProps.current = props;
      if (tableProps.renderTable) return <Table {...props} />;
      if (tableProps.renderShare) {
        const column = props.columns.find((col) => col.name === 'Share Results');
        return props.data.map((row, dataIndex) => (
          <div key={dataIndex}>
            {column.options.customBodyRenderLite
              ? column.options.customBodyRenderLite(dataIndex, dataIndex)
              : column.options.customBodyRender(null, {
                  rowIndex: dataIndex,
                  rowData: props.columns.map((col) => row[col.name]),
                })}
          </div>
        ));
      }
      return <div data-testid="results-table" />;
    },
  };
});
vi.mock('react-redux', () => ({
  useDispatch: () => dispatch,
  useSelector: (selector: any) => selector({ ui: { providerCapabilities: {} } }),
}));
const dispatch = vi.fn();
vi.mock('../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: vi.fn() }),
}));
vi.mock('@/store/slices/mesheryUi', () => ({
  updateProgressAction: () => ({ type: 'test/progress' }),
}));
vi.mock('../shared/Modal/GenericModal', () => ({
  default: ({ open, Content }: { open?: boolean; Content?: React.ReactElement }) =>
    open ? (
      <div data-testid={`generic-modal-${(Content?.type as { name?: string })?.name ?? 'open'}`}>
        {Content}
      </div>
    ) : null,
}));
vi.mock('../MesheryChart', () => ({
  default: ({ data }) => <div data-testid="mock-meshery-chart">{JSON.stringify(data)}</div>,
}));
vi.mock('../general/MesheryChartDialog', () => ({
  default: ({ open, content }) => (open ? content : null),
}));
vi.mock('../CustomToolbarSelect', async (importOriginal) => {
  const { PerformanceSelectionToolbar } =
    await importOriginal<typeof import('../CustomToolbarSelect')>();
  return {
    PerformanceSelectionToolbar: ({
      selectedResults,
      onDeselectAll,
    }: {
      selectedResults: { mesheryId: string }[];
      onDeselectAll: () => void;
    }) => (
      <>
        <output aria-label="Comparison run IDs">
          {selectedResults
            .map(({ mesheryId }) => mesheryId)
            .sort()
            .join(',')}
        </output>
        <PerformanceSelectionToolbar
          selectedResults={selectedResults}
          onDeselectAll={onDeselectAll}
        />
      </>
    ),
  };
});
vi.mock('./NodeDetails', () => ({
  default: () => <div data-testid="mock-node-details" />,
}));

import MesheryResults from './PerformanceResults';

const lastQueryArgs = () => useGetPerformanceProfileResultsQuery.mock.calls.at(-1)![0];

const resultsEndpoint = '/api/user/performance/profiles/profile-1/results';

function mockResults(page: number, ...metrics: [number | undefined, number | undefined][]) {
  useGetPerformanceProfileResultsQuery.mockReturnValue({
    data: {
      page,
      totalCount: 12,
      pageSize: 10,
      results: metrics.map(([qps, seconds]) => ({
        runnerResults: {
          ActualQPS: qps,
          DurationHistogram: {
            Percentiles: [
              { Percentile: 50, Value: 0.1 },
              ...(seconds === undefined ? [] : [{ Percentile: 99.9, Value: seconds }]),
            ],
          },
        },
      })),
    },
    isFetching: false,
    isError: false,
    error: undefined,
  });
}

function ShareResults({ endpoint = resultsEndpoint } = {}) {
  return (
    <SistentThemeProvider initialMode="light">
      <div onClick={(event) => event.stopPropagation()}>
        <MesheryResults endpoint={endpoint} />
      </div>
    </SistentThemeProvider>
  );
}

function openShareUrl(name: string) {
  const open = vi.spyOn(window, 'open').mockReturnValue(null);
  try {
    fireEvent.click(screen.getByRole('button', { name }));
    expect(open).toHaveBeenCalledTimes(1);
    return new URL(open.mock.calls[0]![0] as string);
  } finally {
    open.mockRestore();
  }
}

function expectShareMessage(claim: string) {
  const twitter = openShareUrl('Share on X');
  expect(twitter.hostname).toBe('twitter.com');
  expect(twitter.searchParams.get('text')).toContain(`${claim} using @mesheryio`);

  const linkedin = openShareUrl('Share on LinkedIn');
  expect(linkedin.hostname).toBe('linkedin.com');
  expect(linkedin.searchParams.get('summary')).toContain(`${claim} using @mesheryio`);
}

function respond(names: string[], totalCount = names.length) {
  useGetPerformanceProfileResultsQuery.mockReturnValue({
    data: {
      results: names.map((name) => ({
        mesheryId: name.toLowerCase(),
        name,
        runnerResults: { Labels: name },
      })),
      pageSize: 10,
      totalCount,
    },
    isFetching: false,
    isError: false,
    error: undefined,
  });
}

function rowCheckbox(name: string) {
  return within(screen.getByText(name).closest('tr')!).getByRole('checkbox');
}

describe('PerformanceResults', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    useGetPerformanceProfileResultsQuery.mockReset();
    tableProps.current = null;
    tableProps.renderShare = false;
    tableProps.renderTable = false;
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('shares only the selected result and closes the menu when that result leaves the table', async () => {
    vi.useRealTimers();
    tableProps.renderShare = true;
    mockResults(0, [100, 0.25], [200, 0.0004]);

    render(<ShareResults />);
    const [firstShare, secondShare] = await screen.findAllByRole('button', { name: 'Share' });

    fireEvent.click(firstShare);
    expectShareMessage('I achieved 100.0 RPS running my service at a P99.9 of 250 ms');

    fireEvent.click(secondShare);
    expectShareMessage('I achieved 200.0 RPS running my service at a P99.9 of 0.4 ms');

    mockResults(1, [300, 0.5], [400, 0.75]);
    act(() => tableProps.current.options.onTableChange('changePage', { page: 1 }));
    expect(screen.queryByRole('button', { name: 'Share on X' })).not.toBeInTheDocument();

    fireEvent.click(screen.getAllByRole('button', { name: 'Share' })[1]);
    expectShareMessage('I achieved 400.0 RPS running my service at a P99.9 of 750 ms');
  });

  it('keeps the menu closed after the Share column is hidden and restored', async () => {
    vi.useRealTimers();
    tableProps.renderShare = true;
    mockResults(0, [100, 0.25]);

    const { rerender } = render(<ShareResults />);
    fireEvent.click(await screen.findByRole('button', { name: 'Share' }));
    const facebook = openShareUrl('Share on Facebook');
    expect(facebook.hostname).toBe('www.facebook.com');
    expect(facebook.searchParams.get('u')).toBe('https://meshery.io');
    expect(facebook.searchParams.get('hashtag')).toBe('#opensource');

    tableProps.renderShare = false;
    rerender(<ShareResults />);
    expect(screen.queryByRole('button', { name: 'Share' })).not.toBeInTheDocument();

    tableProps.renderShare = true;
    rerender(<ShareResults />);
    expect(screen.queryByRole('button', { name: 'Share on X' })).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Share' }));
    expectShareMessage('I achieved 100.0 RPS running my service at a P99.9 of 250 ms');
  });

  it.each([
    [100, 0, 'I achieved 100.0 RPS running my service at a P99.9 of 0 ms'],
    [100, undefined, 'I achieved 100.0 RPS running my service'],
    [undefined, 0.25, 'I ran my service at a P99.9 of 250 ms'],
  ])('shares available metrics for %s RPS and %s seconds', async (qps, seconds, claim) => {
    vi.useRealTimers();
    tableProps.renderShare = true;
    mockResults(0, [qps, seconds]);
    render(<ShareResults />);

    fireEvent.click(await screen.findByRole('button', { name: 'Share' }));
    expectShareMessage(claim);
  });

  it('resets the range anchor when a sorted response reorders the runs', () => {
    vi.useRealTimers();
    tableProps.renderTable = true;
    respond(['Alpha', 'Beta', 'Gamma', 'Delta']);
    const { rerender } = render(<ShareResults />);
    fireEvent.click(rowCheckbox('Alpha'));
    fireEvent.click(screen.getByText('Name'));
    fireEvent.click(screen.getByText('Name'));
    expect(lastQueryArgs().order).toBe('name desc');
    respond(['Delta', 'Gamma', 'Beta', 'Alpha']);
    rerender(<ShareResults />);

    expect(rowCheckbox('Alpha')).toBeChecked();
    expect(rowCheckbox('Delta')).not.toBeChecked();
    fireEvent.click(rowCheckbox('Gamma'), { shiftKey: true });
    expect(screen.getByLabelText('Comparison run IDs')).toHaveTextContent('alpha,gamma');

    fireEvent.click(rowCheckbox('Alpha'), { shiftKey: true });
    expect(rowCheckbox('Beta')).not.toBeChecked();
    expect(screen.queryByLabelText('Comparison run IDs')).not.toBeInTheDocument();

    fireEvent.click(rowCheckbox('Delta'));
    fireEvent.click(rowCheckbox('Beta'), { shiftKey: true });
    expect(screen.getByLabelText('Comparison run IDs')).toHaveTextContent('beta,delta,gamma');
  });

  it('starts a new range after Deselect All and passes the selected run to Download and Compare', () => {
    vi.useRealTimers();
    tableProps.renderTable = true;
    respond(['Alpha', 'Beta', 'Gamma']);
    render(<ShareResults />);
    fireEvent.click(rowCheckbox('Alpha'));
    fireEvent.click(screen.getByRole('button', { name: 'deselect all' }));
    fireEvent.click(rowCheckbox('Gamma'), { shiftKey: true });
    expect(rowCheckbox('Alpha')).not.toBeChecked();
    expect(rowCheckbox('Beta')).not.toBeChecked();
    expect(rowCheckbox('Gamma')).toBeChecked();
    expect(screen.getByRole('link', { name: 'download' })).toHaveAttribute(
      'href',
      '/api/perf/profile/result/gamma',
    );
    fireEvent.click(screen.getByRole('button', { name: 'compare selected' }));
    expect(screen.getByTestId('mock-meshery-chart')).toHaveTextContent('[{"Labels":"Gamma"}]');
  });

  it('toggles a full page while keeping an off-page run available for comparison', () => {
    vi.useRealTimers();
    tableProps.renderTable = true;
    const nextPage = Array.from({ length: 10 }, (_, index) => `Run ${index}`);
    respond(['Alpha', ...nextPage.slice(0, 9)], 20);
    const { rerender } = render(<ShareResults />);
    fireEvent.click(rowCheckbox('Alpha'));
    fireEvent.click(screen.getByTestId('pagination-next'));
    expect(lastQueryArgs().page).toBe('1');
    respond(nextPage, 20);
    rerender(<ShareResults />);

    const headerCheckbox = () => within(screen.getAllByRole('row')[0]).getByRole('checkbox');
    expect(headerCheckbox()).not.toBeChecked();
    expect(headerCheckbox()).not.toBePartiallyChecked();
    fireEvent.click(headerCheckbox());
    expect(headerCheckbox()).toBeChecked();
    for (const name of nextPage) expect(rowCheckbox(name)).toBeChecked();
    expect(screen.getByLabelText('Comparison run IDs')).toHaveTextContent(
      'alpha,run 0,run 1,run 2,run 3,run 4,run 5,run 6,run 7,run 8,run 9',
    );

    fireEvent.click(headerCheckbox());
    for (const name of nextPage) expect(rowCheckbox(name)).not.toBeChecked();
    expect(screen.getByLabelText('Comparison run IDs')).toHaveTextContent(/^alpha$/);
    fireEvent.click(screen.getByRole('button', { name: 'deselect all' }));
    expect(screen.queryByLabelText('Comparison run IDs')).not.toBeInTheDocument();
  });

  it('keeps comparison and deselection within each profile', () => {
    vi.useRealTimers();
    tableProps.renderTable = true;
    respond(['Alpha']);
    const { rerender } = render(<ShareResults />);
    fireEvent.click(rowCheckbox('Alpha'));
    expect(screen.getByLabelText('Comparison run IDs')).toHaveTextContent(/^alpha$/);

    respond(['Beta']);
    rerender(<ShareResults endpoint="/api/user/performance/profiles/profile-2/results" />);
    expect(screen.queryByLabelText('Comparison run IDs')).not.toBeInTheDocument();
    fireEvent.click(rowCheckbox('Beta'));
    expect(screen.getByLabelText('Comparison run IDs')).toHaveTextContent(/^beta$/);
    fireEvent.click(screen.getByRole('button', { name: 'deselect all' }));
    expect(rowCheckbox('Beta')).not.toBeChecked();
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
