import React from 'react';
import { cleanup, render, screen, waitFor } from '@testing-library/react';
import { SistentThemeProvider } from '@sistent/sistent';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import Panel from './Panel';
import type { ChartSeries } from './types';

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

const renderPanel = (type: string, data = series) =>
  render(
    <SistentThemeProvider initialMode="light">
      <Panel panel={{ title: 'Requests', type }} series={data} loading={false} error={null} />
    </SistentThemeProvider>,
  );

const bars = (container: HTMLElement) =>
  container.querySelectorAll('.recharts-bar-rectangle path.recharts-rectangle');

beforeEach(() => {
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
      ? new DOMRect(0, 0, 640, 320)
      : measure.call(this);
  });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe('Panel visualization', () => {
  it('renders bars for each series and timestamp when the saved type is bar', async () => {
    const { container } = renderPanel('bar');
    await waitFor(() => expect(bars(container)).toHaveLength(4));
    expect(container.querySelector('.recharts-line-curve')).toBeNull();
  });

  it('renders a bar for a single timestamp', async () => {
    const { container } = renderPanel('bar', [{ name: 'A', points: [[60, 2]] }]);
    await waitFor(() => expect(bars(container)).toHaveLength(1));
  });

  it('preserves uneven timestamps and missing samples in a bar panel', async () => {
    const { container } = renderPanel('bar', [
      {
        name: 'A',
        points: [
          [60, 2],
          [61, -3],
          [300, 4],
        ],
      },
      {
        name: 'B',
        points: [
          [60, 5],
          [300, 6],
        ],
      },
    ]);
    await waitFor(() => expect(bars(container)).toHaveLength(5));
    const plot = container.querySelector('clipPath rect');
    expect(plot).not.toBeNull();
    const left = Number(plot?.getAttribute('x'));
    const right = left + Number(plot?.getAttribute('width'));
    for (const rectangle of Array.from(bars(container))) {
      const x = Number(rectangle.getAttribute('x'));
      const width = Number(rectangle.getAttribute('width'));
      expect(width).toBeGreaterThan(0);
      expect(x).toBeGreaterThanOrEqual(left - 0.01);
      expect(x + width).toBeLessThanOrEqual(right + 0.01);
    }
  });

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
