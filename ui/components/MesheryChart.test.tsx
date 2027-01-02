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

vi.mock('../lib/chartjs-formatter', async (importOriginal) => ({
  myRound: (await importOriginal<typeof import('../lib/chartjs-formatter')>()).myRound,
  fortioResultToJsChartData: (rawdata: any, data: any) => ({ rawdata, data }),
  makeChart: (data: any) => ({
    data: { datasets: [{ label: 'd1', data: [{ x: 1, y: 2 }], cubicInterpolationMode: false }] },
    options: {
      scales: { xAxes: [], yAxes: [] },
      title: { text: ['title-line'] },
      metadata: {
        qps: { display: { value: 'rps 100' } },
        numberOfConnections: { display: { key: 'Number Of Connections', value: 8 } },
      },
    },
    percentiles: [
      { Percentile: 50, Value: 0.1 },
      { Percentile: 75, Value: 0.2 },
      { Percentile: 90, Value: 0.3 },
      { Percentile: 99, Value: 0.4 },
      { Percentile: 99.9, Value: 0.5 },
    ],
    raw: data,
  }),
  // Mirrors the real overlay shape: metadata is an array and there are no
  // top-level percentiles.
  makeOverlayChart: () => ({
    data: { datasets: [] },
    options: {
      scales: {},
      title: { text: [] },
      metadata: [
        { qps: { display: { value: 'rps 100' } } },
        { qps: { display: { value: 'rps 200' } } },
      ],
    },
  }),
  makeMultiChart: (_rawdata: any, results: any[]) => ({
    data: { datasets: [], labels: [] },
    options: {
      scales: { yAxes: [] },
      title: { text: 'multi' },
      metadata: results.map((_, i) => ({ qps: { display: { value: `rps ${i + 1}00` } } })),
    },
  }),
}));

vi.mock('react-share', () => ({
  TwitterShareButton: ({ children, title }: any) => (
    <div data-testid="twitter-share" data-title={title}>
      {children}
    </div>
  ),
  LinkedinShareButton: ({ children }: any) => <div>{children}</div>,
  FacebookShareButton: ({ children, quote }: any) => (
    <div data-testid="facebook-share" data-quote={quote}>
      {children}
    </div>
  ),
  TwitterIcon: () => <svg data-testid="twitter-icon" />,
  LinkedinIcon: () => <svg data-testid="linkedin-icon" />,
  FacebookIcon: () => <svg data-testid="facebook-icon" />,
}));

import MesheryChart from './MesheryChart';

const GENERIC_SHARE_MESSAGE =
  'I ran a performance test on my service using @mesheryio with @smp_spec! Find out how fast your service is with';
const SINGLE_RESULT_SHARE_MESSAGE =
  'I achieved 100 RPS running my service at a P99.9 of 500 ms using @mesheryio with @smp_spec! Find out how fast your service is with';

const expectShareMessage = (message: string) => {
  expect(screen.getByTestId('twitter-share')).toHaveAttribute('data-title', message);
  expect(screen.getByTestId('facebook-share')).toHaveAttribute('data-quote', message);
};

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

  it('opens the share popper when the share button is clicked', () => {
    render(<MesheryChart rawdata={{}} hideTitle data={[{ StartTime: 1 }]} />);
    fireEvent.click(screen.getByLabelText('Share'));
    expect(screen.getByTestId('popper')).toBeInTheDocument();
    expectShareMessage(SINGLE_RESULT_SHARE_MESSAGE);
  });

  it('opens the share popper for overlay (2-result) charts without throwing', () => {
    render(<MesheryChart rawdata={{}} hideTitle data={[{ StartTime: 1 }, { StartTime: 2 }]} />);
    expect(() => fireEvent.click(screen.getByLabelText('Share'))).not.toThrow();
    expect(screen.getByTestId('popper')).toBeInTheDocument();
    expectShareMessage(GENERIC_SHARE_MESSAGE);
  });

  it('opens the share popper for multi (3+ result) charts without throwing', () => {
    render(
      <MesheryChart
        rawdata={{}}
        hideTitle
        data={[{ StartTime: 1 }, { StartTime: 2 }, { StartTime: 3 }]}
      />,
    );
    expect(generateMock).toHaveBeenCalledWith(expect.objectContaining({ type: 'line' }));
    expect(() => fireEvent.click(screen.getByLabelText('Share'))).not.toThrow();
    expect(screen.getByTestId('popper')).toBeInTheDocument();
    expectShareMessage(GENERIC_SHARE_MESSAGE);
  });

  it('does not regenerate the chart when rerendered with the same charted results', () => {
    const rawResult = { mesheryId: 'res-1' };
    const runnerResult = { StartTime: 1, DurationHistogram: {} };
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
        data={[{ StartTime: 2, DurationHistogram: {} }]}
      />,
    );
    expect(generateMock.mock.calls.length).toBeGreaterThan(generateCountAfterMount);
  });

  it('does not regenerate the chart when the share popper is toggled', () => {
    render(<MesheryChart rawdata={{}} hideTitle data={[{ StartTime: 1 }]} />);
    const generateCountAfterMount = generateMock.mock.calls.length;
    expect(generateCountAfterMount).toBeGreaterThan(0);

    fireEvent.click(screen.getByLabelText('Share'));

    expect(generateMock.mock.calls.length).toBe(generateCountAfterMount);
  });

  it('shows the metadata of both results in an overlay chart', () => {
    const { container } = render(
      <MesheryChart rawdata={{}} hideTitle data={[{ StartTime: 1 }, { StartTime: 2 }]} />,
    );
    const text = container.textContent ?? '';
    const order = ['Result A', 'rps 100', 'Result B', 'rps 200'].map((part) => text.indexOf(part));
    expect(order).not.toContain(-1);
    expect(order).toEqual([...order].sort((a, b) => a - b));
  });

  it('shows the metadata of every result in a multi chart', () => {
    const { container } = render(
      <MesheryChart
        rawdata={{}}
        hideTitle
        data={[{ StartTime: 1 }, { StartTime: 2 }, { StartTime: 3 }]}
      />,
    );
    const text = container.textContent ?? '';
    const order = ['Result 1', 'rps 100', 'Result 2', 'rps 200', 'Result 3', 'rps 300'].map(
      (part) => text.indexOf(part),
    );
    expect(order).not.toContain(-1);
    expect(order).toEqual([...order].sort((a, b) => a - b));
  });

  it('does not label the metadata of a single result', () => {
    render(<MesheryChart rawdata={{}} hideTitle data={[{ StartTime: 1 }]} />);
    expect(screen.getByText(/rps 100/)).toBeInTheDocument();
    expect(screen.queryByText('Result A')).not.toBeInTheDocument();
  });

  it('shows the number of connections', () => {
    const { container } = render(<MesheryChart rawdata={{}} hideTitle data={[{ StartTime: 1 }]} />);
    expect(container.textContent).toContain('Number Of Connections: 8');
  });

  it('renders without crashing when data is undefined', () => {
    expect(() => render(<MesheryChart rawdata={{}} data={[]} />)).not.toThrow();
  });
});
