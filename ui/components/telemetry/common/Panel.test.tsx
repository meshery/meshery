import React from 'react';
import { cleanup, render, screen, waitFor } from '@testing-library/react';
import { SistentThemeProvider } from '@sistent/sistent';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import Panel from './Panel';
import TimeSeriesChart from './TimeSeriesChart';
import { parsePromMatrix } from './time';
import type { ChartSeries, PanelMeta } from './types';

const series: ChartSeries[] = [
  {
    name: 'A',
    points: [
      [60, 2],
      [120, 3],
    ],
  },
  {
    name: 'B',
    points: [
      [60, 4],
      [120, 5],
    ],
  },
];

let responsiveWidth = 640;

const renderPanel = (
  type: string,
  data = series,
  width = 640,
  statCalculation?: PanelMeta['statCalculation'],
) => {
  responsiveWidth = width;
  return render(
    <SistentThemeProvider initialMode="light">
      <Panel
        panel={{ title: 'Requests', type, statCalculation }}
        series={data}
        loading={false}
        error={null}
      />
    </SistentThemeProvider>,
  );
};

const bars = (container: HTMLElement) =>
  container.querySelectorAll('.recharts-bar-rectangle path.recharts-rectangle');

const unevenBarCases = [
  { timestamps: [60, 61, 300], width: 640 },
  { timestamps: [60, 61, 300], width: 320 },
  { timestamps: [60, 299, 300], width: 640 },
  { timestamps: [60, 299, 300], width: 320 },
] as const;

beforeEach(() => {
  responsiveWidth = 640;
  // jsdom has no layout; give the responsive chart a real-sized plot.
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
  const measure = HTMLElement.prototype.getBoundingClientRect;
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (
    this: HTMLElement,
  ) {
    return this.classList.contains('recharts-responsive-container')
      ? new DOMRect(0, 0, responsiveWidth, 320)
      : measure.call(this);
  });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe('Panel visualization', () => {
  const histogram = { count: '2', sum: '3', buckets: [[0, '0', '2', '2']] };
  const sample = [120, histogram];

  it.each([
    { kind: 'histogram-only', result: [{ histograms: [sample] }] },
    { kind: 'mixed', result: [{ values: [[60, '7']], histograms: [sample] }] },
  ])('distinguishes $kind histogram data from an empty range result', ({ result }) => {
    const { container } = renderPanel(
      'timeseries',
      parsePromMatrix({ data: { resultType: 'matrix', result } }),
    );
    expect(screen.getByRole('status')).toHaveTextContent('native histogram');
    expect(screen.queryByText('No data')).toBeNull();
    expect(container.querySelector('.recharts-responsive-container')).toBeNull();
  });

  it.each([
    { chart: 'filled preview', curve: '.recharts-area-curve' },
    { chart: 'line panel', curve: '.recharts-line-curve' },
  ])('preserves interior gaps and the float time range in the $chart', async ({ chart, curve }) => {
    const result = [
      {
        metric: { __name__: 'mixed' },
        values: [[360, '7']],
        histograms: [sample, [180, histogram]],
      },
      {
        metric: { __name__: 'float_only' },
        values: [
          [60, '8'],
          [120, '9'],
          [240, '10'],
          [300, '11'],
          [420, '12'],
          [480, '13'],
        ],
      },
    ];
    const view = (data: ChartSeries[]) => (
      <SistentThemeProvider initialMode="light">
        {chart === 'line panel' ? (
          <Panel
            panel={{ title: 'Requests', type: 'line' }}
            series={data}
            loading={false}
            error={null}
          />
        ) : (
          <TimeSeriesChart series={data} filled />
        )}
      </SistentThemeProvider>
    );
    const { container, rerender } = render(
      view(parsePromMatrix({ data: { resultType: 'matrix', result } })),
    );
    expect(screen.getByRole('status')).toHaveTextContent('native histogram');
    expect(await screen.findByText('float_only')).toBeInTheDocument();
    expect(screen.queryByText('mixed')).toBeNull();
    const curvePath = () => container.querySelector(curve)?.getAttribute('d');
    await waitFor(() => expect(curvePath()?.match(/M/g)).toHaveLength(3));
    const interiorPath = curvePath();

    const withOutliers = [...result, { histograms: [[0, histogram], [600, histogram]] }];
    rerender(view(parsePromMatrix({ data: { resultType: 'matrix', result: withOutliers } })));
    await waitFor(() => expect(curvePath()).toBe(interiorPath));
  });

  it.each([
    { values: [[60, '2']] },
    { values: [[60, '2'], [120, '3']] },
  ])(
    'keeps bar geometry when a range contains excluded samples $values',
    async ({ values }) => {
      const float = { metric: { __name__: 'A' }, values };
      const parse = (result: unknown[]) =>
        parsePromMatrix({ data: { resultType: 'matrix', result } });
      const captureGeometry = async (data: ChartSeries[]) => {
        const { container, unmount } = renderPanel('bar', data);
        await waitFor(() => expect(bars(container)).toHaveLength(values.length));
        const geometry = Array.from(bars(container), (bar) => [
          bar.getAttribute('x'),
          bar.getAttribute('width'),
        ]);
        unmount();
        return geometry;
      };

      const floatGeometry = await captureGeometry(parse([float]));
      const mixed = { values: [[90, '7']], histograms: [[0, histogram], [180, histogram]] };
      expect(await captureGeometry(parse([float, mixed]))).toEqual(floatGeometry);
    },
  );

  it.each([
    { mode: 'default display', statCalculation: undefined },
    { mode: 'saved Calculate mode', statCalculation: 'last' as const },
  ])('excludes mixed series from the Last stat in $mode', ({ statCalculation }) => {
    const result = [
      { metric: { __name__: 'mixed' }, values: [[60, '7']], histograms: [sample] },
      { metric: { __name__: 'float_only' }, values: [[120, '9']] },
    ];
    const data = parsePromMatrix({ data: { resultType: 'matrix', result } });
    renderPanel('stat', data, 640, statCalculation);
    expect(screen.getByRole('status')).toHaveTextContent('native histogram');
    expect(screen.queryByText('mixed')).toBeNull();
    expect(screen.queryByText('7.00')).toBeNull();
    expect(screen.getByText('9.00')).toBeInTheDocument();
  });

  it('renders bars for each series and timestamp when the saved type is bar', async () => {
    const { container } = renderPanel('bar');
    await waitFor(() => expect(bars(container)).toHaveLength(4));
    expect(container.querySelector('.recharts-line-curve')).toBeNull();
  });

  it('renders a bar for a single timestamp', async () => {
    const { container } = renderPanel('bar', [{ name: 'A', points: [[60, 2]] }]);
    await waitFor(() => expect(bars(container)).toHaveLength(1));
  });

  it.each(unevenBarCases)(
    'keeps grouped bars distinct and in bounds for timestamps $timestamps at width $width',
    async ({ timestamps, width }) => {
      const { container } = renderPanel(
        'bar',
        [
          {
            name: 'A',
            points: [
              [timestamps[0], 2],
              [timestamps[1], -3],
              [timestamps[2], 4],
            ],
          },
          {
            name: 'B',
            points: [
              [timestamps[0], 5],
              [timestamps[2], 6],
            ],
          },
        ],
        width,
      );
      await waitFor(() => expect(bars(container)).toHaveLength(5));
      const plot = container.querySelector('clipPath rect');
      expect(plot).not.toBeNull();
      const left = Number(plot?.getAttribute('x'));
      const right = left + Number(plot?.getAttribute('width'));
      const rectangles = Array.from(bars(container)).sort(
        (a, b) => Number(a.getAttribute('x')) - Number(b.getAttribute('x')),
      );
      const barWidth = Number(rectangles[0].getAttribute('width'));
      for (const rectangle of rectangles) {
        const x = Number(rectangle.getAttribute('x'));
        const width = Number(rectangle.getAttribute('width'));
        expect(width).toBeGreaterThan(0);
        expect(width).toBeCloseTo(barWidth, 2);
        expect(x).toBeGreaterThanOrEqual(left - 0.01);
        expect(x + width).toBeLessThanOrEqual(right + 0.01);
      }
      for (let i = 1; i < rectangles.length; i++) {
        const previous = rectangles[i - 1];
        const previousRight =
          Number(previous.getAttribute('x')) + Number(previous.getAttribute('width'));
        expect(previousRight).toBeLessThanOrEqual(Number(rectangles[i].getAttribute('x')) + 0.01);
      }
    },
  );

  it.each(['timeseries', 'graph'])('preserves filled area charts for %s', async (type) => {
    const { container } = renderPanel(type);
    await waitFor(() => expect(container.querySelectorAll('.recharts-area-area')).toHaveLength(2));
    expect(bars(container)).toHaveLength(0);
  });

  it('preserves the line-chart fallback', async () => {
    const { container } = renderPanel('line');
    await waitFor(() => expect(container.querySelectorAll('.recharts-line-curve')).toHaveLength(2));
    expect(bars(container)).toHaveLength(0);
  });

  it('shows no data instead of a chart when the bar panel has no samples', () => {
    const { container } = renderPanel('bar', []);
    expect(screen.getByText('No data')).toBeInTheDocument();
    expect(bars(container)).toHaveLength(0);
  });
});
