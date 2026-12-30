import React from 'react';
import { configureStore } from '@reduxjs/toolkit';
import prefTest from '@/store/slices/prefTest';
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
  tableProps: { current: null as any, renderShare: false },
}));

vi.mock('@meshery/schemas/mesheryApi', () => ({ useGetPerformanceProfileResultsQuery }));
vi.mock('@sistent/mui-datatables', () => ({
  default: (props: any) => {
    tableProps.current = props;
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
}));
const makeStore = () => configureStore({ reducer: { prefTest } });
let store: ReturnType<typeof makeStore>;
vi.mock('react-redux', () => ({
  useDispatch: () => store.dispatch,
  useSelector: (selector: any) =>
    selector({ ui: { providerCapabilities: {} }, ...store.getState() }),
}));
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
  default: () => <div data-testid="mock-meshery-chart" />,
}));
vi.mock('../CustomToolbarSelect', () => ({ default: () => null }));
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

function ShareResults() {
  return (
    <SistentThemeProvider initialMode="light">
      <div onClick={(event) => event.stopPropagation()}>
        <MesheryResults endpoint={resultsEndpoint} />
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

describe('PerformanceResults', () => {
  beforeEach(() => {
    store = makeStore();
    vi.useFakeTimers();
    useGetPerformanceProfileResultsQuery.mockReset();
    tableProps.current = null;
    tableProps.renderShare = false;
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

  it('keeps selected run IDs through a sort, another selection, and a page change', () => {
    const alpha = { mesheryId: 'a', name: 'Alpha' };
    const beta = { mesheryId: 'b', name: 'Beta' };
    const gamma = { mesheryId: 'c', name: 'Gamma' };
    const respond = (...results) =>
      useGetPerformanceProfileResultsQuery.mockReturnValue({
        data: { results, pageSize: 10, totalCount: 12 },
        isFetching: false,
        isError: false,
        error: undefined,
      });
    respond(alpha, beta, gamma);
    const { rerender } = render(<ShareResults />);
    const options = () => tableProps.current.options;
    const select = (...indices: number[]) => {
      act(() =>
        options().onRowSelectionChange(
          [],
          indices.map((dataIndex) => ({ dataIndex })),
        ),
      );
      rerender(<ShareResults />);
    };
    const selectedNames = () =>
      Object.values(store.getState().prefTest.results_selection['profile-results']).map(
        (result: { name: string }) => result.name,
      );
    select(0);
    act(() =>
      options().onTableChange('sort', { activeColumn: 0, announceText: 'Name : descending' }),
    );
    respond(gamma, beta, alpha);
    rerender(<ShareResults />);
    expect(lastQueryArgs().order).toBe('name desc');
    expect(options().rowsSelected).toEqual([2]);
    select(2, 1);
    expect(selectedNames()).toEqual(['Alpha', 'Beta']);
    act(() => options().onTableChange('changePage', { page: 1 }));
    respond(gamma);
    rerender(<ShareResults />);
    expect(options().rowsSelected).not.toContain(0);
    select(0);
    expect(selectedNames()).toEqual(['Alpha', 'Beta', 'Gamma']);
    select();
    expect(selectedNames()).toEqual(['Alpha', 'Beta']);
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
