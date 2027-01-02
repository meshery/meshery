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
  default: ({ open, content, handleClose }) =>
    open ? (
      <div role="dialog">
        {content}
        <button onClick={handleClose}>Close comparison</button>
      </div>
    ) : null,
}));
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

function respond(names: string[], totalCount = names.length, runWithoutResults?: string) {
  useGetPerformanceProfileResultsQuery.mockReturnValue({
    data: {
      results: names.map((name) => ({
        mesheryId: name.toLowerCase(),
        name,
        ...(name !== runWithoutResults && { runnerResults: { Labels: name } }),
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

function expectComparison(...names: string[]) {
  fireEvent.click(screen.getByRole('button', { name: 'compare selected' }));
  const chart = screen.getByTestId('mock-meshery-chart');
  expect(JSON.parse(chart.textContent!)).toEqual(names.map((name) => ({ Labels: name })));
  fireEvent.click(screen.getByRole('button', { name: 'Close comparison' }));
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
    const [firstShare, secondShare] = await screen.findAllByRole('button', {
      name: 'Share performance results',
    });

    fireEvent.click(firstShare);
    expectShareMessage('I achieved 100.0 RPS running my service at a P99.9 of 250 ms');

    fireEvent.click(secondShare);
    expectShareMessage('I achieved 200.0 RPS running my service at a P99.9 of 0.4 ms');

    mockResults(1, [300, 0.5], [400, 0.75]);
    act(() => tableProps.current.options.onTableChange('changePage', { page: 1 }));
    expect(screen.queryByRole('button', { name: 'Share on X' })).not.toBeInTheDocument();

    fireEvent.click(screen.getAllByRole('button', { name: 'Share performance results' })[1]);
    expectShareMessage('I achieved 400.0 RPS running my service at a P99.9 of 750 ms');
  });

  it('keeps the menu closed after the Share column is hidden and restored', async () => {
    vi.useRealTimers();
    tableProps.renderShare = true;
    mockResults(0, [100, 0.25]);

    const { rerender } = render(<ShareResults />);
    fireEvent.click(await screen.findByRole('button', { name: 'Share performance results' }));
    const facebook = openShareUrl('Share on Facebook');
    expect(facebook.hostname).toBe('www.facebook.com');
    expect(facebook.searchParams.get('u')).toBe('https://meshery.io');
    expect(facebook.searchParams.get('hashtag')).toBe('#opensource');

    tableProps.renderShare = false;
    rerender(<ShareResults />);
    expect(
      screen.queryByRole('button', { name: 'Share performance results' }),
    ).not.toBeInTheDocument();

    tableProps.renderShare = true;
    rerender(<ShareResults />);
    expect(screen.queryByRole('button', { name: 'Share on X' })).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Share performance results' }));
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

    fireEvent.click(await screen.findByRole('button', { name: 'Share performance results' }));
    expectShareMessage(claim);
  });

  it('uses the trimmed result name in the share button accessible name when present', async () => {
    vi.useRealTimers();
    tableProps.renderShare = true;
    useGetPerformanceProfileResultsQuery.mockReturnValue({
      data: {
        page: 0,
        totalCount: 3,
        pageSize: 10,
        results: [
          {
            name: '  Load test A  ',
            runnerResults: {
              ActualQPS: 100,
              DurationHistogram: {
                Percentiles: [
                  { Percentile: 50, Value: 0.1 },
                  { Percentile: 99.9, Value: 0.25 },
                ],
              },
            },
          },
          {
            name: '   ',
            runnerResults: {
              ActualQPS: 200,
              DurationHistogram: {
                Percentiles: [
                  { Percentile: 50, Value: 0.1 },
                  { Percentile: 99.9, Value: 0.5 },
                ],
              },
            },
          },
          {
            runnerResults: {
              ActualQPS: 300,
              DurationHistogram: {
                Percentiles: [
                  { Percentile: 50, Value: 0.1 },
                  { Percentile: 99.9, Value: 0.75 },
                ],
              },
            },
          },
        ],
      },
      isFetching: false,
      isError: false,
      error: undefined,
    });

    render(<ShareResults />);

    expect(
      await screen.findByRole('button', { name: 'Share Load test A results' }),
    ).toBeInTheDocument();
    expect(screen.getAllByRole('button', { name: 'Share performance results' })).toHaveLength(2);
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
    expect(rowCheckbox('Alpha')).toBeChecked();
    expect(rowCheckbox('Gamma')).toBeChecked();
    expect(rowCheckbox('Delta')).not.toBeChecked();
    expect(rowCheckbox('Beta')).not.toBeChecked();

    fireEvent.click(rowCheckbox('Alpha'), { shiftKey: true });
    expect(rowCheckbox('Beta')).not.toBeChecked();
    expect(screen.queryByRole('button', { name: 'compare selected' })).not.toBeInTheDocument();

    fireEvent.click(rowCheckbox('Delta'));
    fireEvent.click(rowCheckbox('Beta'), { shiftKey: true });
    expect(rowCheckbox('Delta')).toBeChecked();
    expect(rowCheckbox('Gamma')).toBeChecked();
    expect(rowCheckbox('Beta')).toBeChecked();
    expect(rowCheckbox('Alpha')).not.toBeChecked();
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
    expectComparison('Gamma');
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
    expect(screen.getByText('1 run selected')).toBeInTheDocument();
    fireEvent.click(rowCheckbox('Run 0'));
    expect(screen.getByText('2 runs selected')).toBeInTheDocument();
    expect(screen.queryByText('1 row(s) selected')).not.toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'download' })).not.toBeInTheDocument();
    expectComparison('Alpha', 'Run 0');
    fireEvent.click(rowCheckbox('Run 0'));

    fireEvent.click(headerCheckbox());
    expect(headerCheckbox()).toBeChecked();
    for (const name of nextPage) expect(rowCheckbox(name)).toBeChecked();
    expect(screen.getByText('11 runs selected')).toBeInTheDocument();
    expectComparison('Alpha', ...nextPage);

    fireEvent.click(headerCheckbox());
    for (const name of nextPage) expect(rowCheckbox(name)).not.toBeChecked();
    expect(screen.getByText('1 run selected')).toBeInTheDocument();
    expectComparison('Alpha');
    fireEvent.click(screen.getByRole('button', { name: 'deselect all' }));
    expect(screen.queryByRole('button', { name: 'compare selected' })).not.toBeInTheDocument();
  });

  it('keeps comparison and deselection within each profile', () => {
    vi.useRealTimers();
    tableProps.renderTable = true;
    respond(['Alpha']);
    const { rerender } = render(<ShareResults />);
    fireEvent.click(rowCheckbox('Alpha'));
    expectComparison('Alpha');

    respond(['Beta']);
    rerender(<ShareResults endpoint="/api/user/performance/profiles/profile-2/results" />);
    expect(screen.queryByRole('button', { name: 'compare selected' })).not.toBeInTheDocument();
    fireEvent.click(rowCheckbox('Beta'));
    expectComparison('Beta');
    fireEvent.click(screen.getByRole('button', { name: 'deselect all' }));
    expect(rowCheckbox('Beta')).not.toBeChecked();
  });

  it('explains when a selected API run has no load-generator results', () => {
    vi.useRealTimers();
    tableProps.renderTable = true;
    respond(['Alpha', 'Beta'], 2, 'Beta');
    render(<ShareResults />);
    fireEvent.click(rowCheckbox('Beta'));
    expect(screen.getByRole('link', { name: 'download' })).toHaveAttribute(
      'href',
      '/api/perf/profile/result/beta',
    );
    fireEvent.click(rowCheckbox('Alpha'));
    fireEvent.click(screen.getByRole('button', { name: 'compare selected' }));
    expect(screen.getByRole('dialog')).toHaveTextContent(
      'Select runs with load-generator results to compare.',
    );
    expect(screen.queryByTestId('mock-meshery-chart')).not.toBeInTheDocument();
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
