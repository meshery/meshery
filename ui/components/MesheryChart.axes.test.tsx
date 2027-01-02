import React from 'react';
import { render } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const { generateMock } = vi.hoisted(() => ({
  generateMock: vi.fn((..._args: any[]) => ({ destroy: vi.fn() })),
}));

// Only the drawing library is mocked: the chart data comes from the real
// formatter, so these tests cover the axes Billboard is actually asked to draw.
vi.mock('billboard.js', () => ({
  default: { generate: generateMock },
  areaStep: () => 'area-step',
  line: () => 'line',
}));

import MesheryChart from './MesheryChart';

const makeResult = (name: string) => ({
  Labels: `${name} -_- https://example.com`,
  URL: 'https://example.com',
  StartTime: '2026-01-01T00:00:00Z',
  RequestedQPS: '100',
  ActualQPS: 100,
  NumThreads: 1,
  RequestedDuration: '10s',
  ActualDuration: 1e10,
  RetCodes: { 200: 1000 },
  DurationHistogram: {
    Count: 1000,
    Min: 0.001,
    Max: 0.003,
    Avg: 0.002,
    Data: [
      { Start: 0.001, End: 0.002, Percent: 60, Count: 600 },
      { Start: 0.002, End: 0.003, Percent: 100, Count: 400 },
    ],
    Percentiles: [{ Percentile: 50, Value: 0.002 }],
  },
});

const renderChartConfig = (count: number) => {
  const results = ['first', 'second', 'third'].slice(0, count).map(makeResult);
  render(<MesheryChart hideTitle data={results} />);
  return generateMock.mock.calls.at(-1)[0];
};

describe('MesheryChart axes', () => {
  beforeEach(() => {
    generateMock.mockClear();
  });

  it('draws both results of a comparison against the same axes', () => {
    const { data, axis } = renderChartConfig(2);

    expect(data.axes).toEqual({
      'A: Cumulative %': 'y',
      'B: Cumulative %': 'y',
      'A: Histogram: Count': 'y2',
      'B: Histogram: Count': 'y2',
    });
    expect(axis.y.label.text).toBe('%');
    expect(axis.y2.label.text).toBe('Count');
  });

  it('keeps the percentage and count axes of a single result', () => {
    const { data, axis } = renderChartConfig(1);

    expect(data.axes).toEqual({ 'Cumulative %': 'y', 'Histogram: Count': 'y2' });
    expect(axis.y.label.text).toBe('%');
    expect(axis.y2.label.text).toBe('Count');
  });

  // Billboard supports only x, y and y2, and draws a series on any other axis
  // against y without reporting it.
  it.each([1, 2, 3])('uses only axes Billboard supports for %i result(s)', (count) => {
    const { data, axis } = renderChartConfig(count);

    for (const id of Object.values(data.axes)) {
      expect(['y', 'y2']).toContain(id);
    }
    for (const id of Object.keys(axis)) {
      expect(['x', 'y', 'y2']).toContain(id);
    }
  });
});
