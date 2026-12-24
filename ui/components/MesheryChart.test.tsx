import React from 'react';
import { render, screen, fireEvent } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

const generateMock = vi.fn(() => ({ destroy: vi.fn() }));

vi.mock('billboard.js', () => ({
  default: {
    generate: (...args: any[]) => generateMock(...args),
    areaStep: () => 'area-step',
    line: () => 'line',
  },
  bb: undefined,
  // also export named so import { areaStep, line } works
  areaStep: () => 'area-step',
  line: () => 'line',
}));

vi.mock('@sistent/sistent', () => {
  const styled = (Component: any) => () => (props: any) => <Component {...props} />;
  return {
    Grid2: ({ children }: any) => <div>{children}</div>,
    Typography: ({ children }: any) => <span>{children}</span>,
    IconButton: ({ children, onClick, 'aria-label': aria }: any) => (
      <button onClick={onClick} aria-label={aria}>
        {children}
      </button>
    ),
    Paper: ({ children }: any) => <div>{children}</div>,
    ClickAwayListener: ({ children }: any) => (
      <div>{typeof children === 'function' ? null : children}</div>
    ),
    Fade: ({ children }: any) => <div>{children}</div>,
    Popper: ({ children, open }: any) =>
      open ? (
        <div data-testid="popper">{typeof children === 'function' ? children({}) : children}</div>
      ) : null,
    NoSsr: ({ children }: any) => <>{children}</>,
    ReplyIcon: () => <svg data-testid="reply-icon" />,
    styled,
  };
});

vi.mock('../lib/chartjs-formatter', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../lib/chartjs-formatter')>();
  return {
    fortioResultToJsChartData: (rawdata: any, data: any) => ({ rawdata, data }),
    makeChart: (data: any) => ({
      data: { datasets: [{ label: 'd1', data: [{ x: 1, y: 2 }], cubicInterpolationMode: false }] },
      options: {
        scales: { xAxes: [], yAxes: [] },
        title: { text: ['title-line'] },
        metadata: {
          qps: {
            display: {
              value: data?.data?.ActualQPS === null ? 'Achieved N/A (Requested N/A)' : 'rps 100',
            },
          },
        },
      },
      percentiles: data?.data?.percentiles ?? [
        { Percentile: 50, Value: 0.1 },
        { Percentile: 75, Value: 0.2 },
        { Percentile: 90, Value: 0.3 },
        { Percentile: 99, Value: 0.4 },
        { Percentile: 99.9, Value: 0.5 },
      ],
      raw: data,
    }),
    makeOverlayChart: () => ({
      data: { datasets: [] },
      options: { scales: {}, title: { text: [] } },
    }),
    makeMultiChart: actual.makeMultiChart,
  };
});

vi.mock('react-share', () => ({
  TwitterShareButton: ({ children, title }: any) => (
    <div data-testid="twitter-share" data-share-title={title}>
      {children}
    </div>
  ),
  LinkedinShareButton: ({ children }: any) => <div>{children}</div>,
  FacebookShareButton: ({ children }: any) => <div>{children}</div>,
  TwitterIcon: () => <svg data-testid="twitter-icon" />,
  LinkedinIcon: () => <svg data-testid="linkedin-icon" />,
  FacebookIcon: () => <svg data-testid="facebook-icon" />,
}));

import MesheryChart from './MesheryChart';

describe('MesheryChart', () => {
  beforeEach(() => {
    generateMock.mockClear();
  });

  it('renders a share icon and percentile summary for a single result', () => {
    render(
      <MesheryChart
        rawdata={{}}
        hideTitle
        data={[
          {
            StartTime: 1,
            DurationHistogram: {},
          },
        ]}
      />,
    );
    expect(screen.getByLabelText('Share')).toBeInTheDocument();
    expect(screen.getByText('Percentile Summary')).toBeInTheDocument();
  });

  it('does not render the percentile summary for overlay (2-dataset) charts', () => {
    render(<MesheryChart rawdata={{}} hideTitle data={[{ StartTime: 1 }, { StartTime: 2 }]} />);
    expect(screen.queryByText('Percentile Summary')).not.toBeInTheDocument();
  });

  it('opens the share popper when the share button is clicked and formats P99.9 in ms', () => {
    render(<MesheryChart rawdata={{}} hideTitle data={[{ StartTime: 1 }]} />);
    fireEvent.click(screen.getByLabelText('Share'));
    expect(screen.getByTestId('popper')).toBeInTheDocument();
    expect(screen.getByTestId('twitter-share')).toHaveAttribute(
      'data-share-title',
      'I achieved 100 RPS running my service at a P99.9 of 500 ms using @mesheryio with @smp_spec! Find out how fast your service is with',
    );
  });

  it('ignores non-numeric metadata RPS in social share fallback and falls back cleanly', () => {
    render(
      <MesheryChart
        rawdata={{}}
        hideTitle
        data={[
          {
            StartTime: 1,
            ActualQPS: null,
            DurationHistogram: {
              Count: 1,
              Data: [{ Start: 0.001, End: 0.002, Count: 1 }],
              Percentiles: [{ Percentile: 99.9, Value: 0.01 }],
            },
          },
        ]}
      />,
    );
    fireEvent.click(screen.getByLabelText('Share'));
    expect(screen.getByTestId('popper')).toBeInTheDocument();
    expect(screen.getByTestId('twitter-share')).toHaveAttribute(
      'data-share-title',
      'Check out my Meshery performance test results with @mesheryio and @smp_spec!',
    );
  });

  it('does not regenerate the chart when rerendered with the same charted results', () => {
    const rawResult = { mesheryId: 'res-1' };
    const runnerResult = {
      StartTime: 1,
      DurationHistogram: { Data: [{ Start: 0.001, End: 0.002, Count: 1 }] },
    };
    const { rerender } = render(
      <MesheryChart rawdata={[rawResult]} hideTitle data={[runnerResult]} />,
    );
    const generateCountAfterMount = generateMock.mock.calls.length;
    expect(generateCountAfterMount).toBeGreaterThan(0);

    rerender(<MesheryChart rawdata={[rawResult]} hideTitle data={[runnerResult]} />);
    expect(generateMock.mock.calls.length).toBe(generateCountAfterMount);

    rerender(
      <MesheryChart
        rawdata={[rawResult]}
        hideTitle
        data={[
          {
            StartTime: 2,
            DurationHistogram: { Data: [{ Start: 0.002, End: 0.003, Count: 2 }] },
          },
        ]}
      />,
    );
    expect(generateMock.mock.calls.length).toBeGreaterThan(generateCountAfterMount);
  });

  it('does not regenerate the chart when the share popper is toggled', () => {
    render(
      <MesheryChart
        rawdata={{}}
        hideTitle
        data={[
          {
            StartTime: 1,
            DurationHistogram: { Data: [{ Start: 0.001, End: 0.002, Count: 1 }] },
          },
        ]}
      />,
    );
    const generateCountAfterMount = generateMock.mock.calls.length;
    expect(generateCountAfterMount).toBeGreaterThan(0);

    fireEvent.click(screen.getByLabelText('Share'));

    expect(generateMock.mock.calls.length).toBe(generateCountAfterMount);
  });

  it('renders without crashing when data is empty, undefined, or null', () => {
    expect(() => render(<MesheryChart rawdata={{}} data={[]} />)).not.toThrow();
    expect(() => render(<MesheryChart rawdata={{}} data={undefined} />)).not.toThrow();
    expect(() => render(<MesheryChart rawdata={{}} data={null} />)).not.toThrow();
  });

  it('handles null entries in single and 2-run comparison charts without throwing', () => {
    const { rerender } = render(<MesheryChart rawdata={{}} hideTitle data={[null]} />);
    expect(screen.getByText('No latency samples')).toBeInTheDocument();

    rerender(
      <MesheryChart
        rawdata={{}}
        hideTitle
        data={[
          null,
          {
            StartTime: 2,
            DurationHistogram: { Count: 10, Data: [{ Start: 0.001, End: 0.002, Count: 10 }] },
          },
        ]}
      />,
    );
    expect(screen.getByText('A: No latency samples')).toBeInTheDocument();
    expect(generateMock).toHaveBeenCalled();
  });

  it('displays "No latency samples" when a single Fortio result has an empty histogram', () => {
    const { rerender } = render(
      <MesheryChart
        rawdata={{}}
        hideTitle
        data={[
          {
            StartTime: 1,
            DurationHistogram: { Count: 0, Data: [] },
          },
        ]}
      />,
    );
    expect(screen.getByText('No latency samples')).toBeInTheDocument();

    rerender(
      <MesheryChart
        rawdata={{}}
        hideTitle
        data={[
          {
            StartTime: 1,
            DurationHistogram: { Count: 0, Data: null },
          },
        ]}
      />,
    );
    expect(screen.getByText('No latency samples')).toBeInTheDocument();

    rerender(<MesheryChart rawdata={{}} hideTitle data={[{ StartTime: 1 }]} />);
    expect(screen.getByText('No latency samples')).toBeInTheDocument();
  });

  it('displays "A: No latency samples" and still calls generateMock when comparing an empty result with a non-empty result', () => {
    render(
      <MesheryChart
        rawdata={{}}
        hideTitle
        data={[
          {
            StartTime: 1,
            DurationHistogram: { Count: 0, Data: [] },
          },
          {
            StartTime: 2,
            DurationHistogram: { Count: 10, Data: [{ Start: 0.001, End: 0.002, Count: 10 }] },
          },
        ]}
      />,
    );
    const notice = screen.getByText('A: No latency samples');
    expect(notice).toBeInTheDocument();
    expect(generateMock).toHaveBeenCalled();
    const chartWrapper = generateMock.mock.calls[0][0].bindto.parentElement;
    expect(chartWrapper?.contains(notice)).toBe(false);
    expect(notice.nextElementSibling).toBe(chartWrapper);
  });

  it('handles three runs via real makeMultiChart when the middle run is missing DurationHistogram', () => {
    const makeValidRun = (label: string, qps: number) => ({
      Labels: label,
      StartTime: '2024-01-15T10:30:00Z',
      ActualQPS: qps,
      DurationHistogram: {
        Count: 10,
        Min: 0.01,
        Avg: 0.02,
        Max: 0.03,
        Percentiles: [
          { Percentile: 50, Value: 0.015 },
          { Percentile: 75, Value: 0.02 },
          { Percentile: 90, Value: 0.025 },
          { Percentile: 99, Value: 0.029 },
          { Percentile: 99.9, Value: 0.03 },
        ],
        Data: [{ Start: 0.01, End: 0.03, Count: 10 }],
      },
    });

    render(
      <MesheryChart
        rawdata={{}}
        hideTitle
        data={[
          makeValidRun('Run A', 100),
          {
            Labels: 'Run B',
            StartTime: '2024-01-15T10:31:00Z',
            ActualQPS: 50,
          },
          makeValidRun('Run C', 200),
        ]}
      />,
    );

    expect(screen.getByText(/Run B: No latency samples/)).toBeInTheDocument();
    expect(generateMock).toHaveBeenCalledTimes(1);
    const chartConfig = generateMock.mock.calls[0][0];
    expect(chartConfig.data.type).toBe('line');
    expect(chartConfig.point.r).toBeGreaterThan(0);
    expect(chartConfig.axis.x.categories).toHaveLength(3);
    expect(chartConfig.axis.x.categories[1]).toContain('Run B');
    const minCol = chartConfig.data.columns.find((c: any[]) => c[0] === 'Min');
    const qpsCol = chartConfig.data.columns.find((c: any[]) => c[0] === 'QPS');
    expect(minCol).toEqual(['Min', 10, null, 10]);
    expect(qpsCol).toEqual(['QPS', 100, 50, 200]);
  });

  it('falls back to "Result 2" in partialEmptyNotice when a multi-chart run has no StartTime or Labels', () => {
    const makeValidRun = (label: string, qps: number) => ({
      Labels: label,
      StartTime: '2024-01-15T10:30:00Z',
      ActualQPS: qps,
      DurationHistogram: {
        Count: 10,
        Min: 0.01,
        Avg: 0.02,
        Max: 0.03,
        Data: [{ Start: 0.01, End: 0.03, Count: 10 }],
      },
    });

    render(
      <MesheryChart
        rawdata={{}}
        hideTitle
        data={[makeValidRun('Run A', 100), {}, makeValidRun('Run C', 200)]}
      />,
    );

    expect(screen.getByText('Result 2: No latency samples')).toBeInTheDocument();
  });

  it('skips non-finite or null percentile entries when building Billboard x-grid lines', () => {
    render(
      <MesheryChart
        rawdata={{}}
        hideTitle
        data={[
          {
            StartTime: 1,
            DurationHistogram: {
              Count: 1,
              Data: [{ Start: 0.001, End: 0.002, Count: 1 }],
            },
            percentiles: [
              { Percentile: 50, Value: undefined },
              { Percentile: 75, Value: null },
              { Percentile: 90, Value: Number.NaN },
              null,
              { Percentile: 99, Value: 0.02 },
            ],
          },
        ]}
      />,
    );
    expect(generateMock).toHaveBeenCalledTimes(1);
    expect(generateMock.mock.calls[0][0].grid.x.lines).toEqual([{ value: '20.00', text: 'p99' }]);
  });
});
