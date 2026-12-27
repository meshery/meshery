import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('@sistent/sistent', () => ({
  Box: ({ children }: { children?: React.ReactNode }) => <div>{children}</div>,
  IconButton: ({ children, href, ...props }: React.ComponentProps<'button'> & { href?: string }) =>
    href ? (
      <a href={href} aria-label={props['aria-label']}>
        {children}
      </a>
    ) : (
      <button type="button" {...props}>
        {children}
      </button>
    ),
  Menu: ({ children, open }: { children?: React.ReactNode; open?: boolean }) =>
    open ? <div role="menu">{children}</div> : null,
  MenuItem: ({
    children,
    href,
    ...props
  }: React.ComponentProps<'a'> & { component?: React.ElementType }) => (
    <a role="menuitem" href={href} {...props}>
      {children}
    </a>
  ),
  Typography: ({ children }: { children?: React.ReactNode }) => <h6>{children}</h6>,
}));

const { chartPropsHistory } = vi.hoisted(() => ({
  chartPropsHistory: [] as Array<{ rawdata: any[]; data: unknown[] }>,
}));

vi.mock('../MesheryChart', () => ({
  default: ({ rawdata, data }: { rawdata: any[]; data: unknown[] }) => {
    chartPropsHistory.push({ rawdata, data });
    return (
      <div
        data-testid="meshery-chart"
        data-count={String(rawdata.length)}
        data-series={String(data.length)}
        data-primary-id={rawdata[0]?.mesheryId ?? rawdata[0]?.meshery_id ?? ''}
      />
    );
  },
}));

vi.mock('@/assets/icons', () => ({
  ArrowBack: () => <svg data-testid="arrow-back-icon" />,
  GetApp: () => <svg data-testid="get-app-icon" />,
}));

vi.mock('../../css/icons.styles', () => ({
  iconMedium: { width: 20, height: 20 },
}));

import PerformanceTestResults from './PerformanceTestResults';

const makeResult = (id: string | undefined, overrides: Record<string, unknown> = {}) => ({
  ...(id !== undefined ? { mesheryId: id } : {}),
  runnerResults: { URL: 'https://example.com', StartTime: '2026-01-01T00:00:00Z' },
  ...overrides,
});

describe('PerformanceTestResults', () => {
  beforeEach(() => {
    chartPropsHistory.length = 0;
  });

  it('renders an accessible Back button that invokes onBack', () => {
    const onBack = vi.fn();
    render(
      <PerformanceTestResults
        testResult={{ mesheryId: 'res-1', runnerResults: { DurationHistogram: { Data: [] } } }}
        chartStyle={{}}
        onBack={onBack}
      />,
    );

    const backBtn = screen.getByRole('button', { name: 'Back' });
    fireEvent.click(backBtn);
    expect(onBack).toHaveBeenCalledTimes(1);
    expect(screen.getByRole('link', { name: 'download' })).toHaveAttribute(
      'href',
      '/api/perf/profile/result/res-1',
    );
  });

  it('returns null when no runnerResults exist', () => {
    const { container } = render(
      <PerformanceTestResults testResult={{}} chartStyle={{}} onBack={vi.fn()} />,
    );
    expect(container.firstChild).toBeNull();
  });

  it('renders a single download link for a single result', () => {
    render(
      <PerformanceTestResults testResult={makeResult('res-1')} chartStyle={{}} onBack={vi.fn()} />,
    );

    const downloadLink = screen.getByRole('link', { name: 'download' });
    expect(downloadLink.getAttribute('href')).toBe('/api/perf/profile/result/res-1');
    expect(screen.getByTestId('meshery-chart').getAttribute('data-count')).toBe('1');
  });

  it('renders a download menu with one link per result for 2 results', () => {
    const results = [
      makeResult('res-1', {
        name: 'checkout-a',
        testStartTime: '2026-01-01T00:00:00Z',
        runnerResults: { URL: 'https://a.example' },
      }),
      makeResult('res-2', {
        mesheryId: undefined,
        meshery_id: 'res-2',
        name: 'checkout-b',
        testStartTime: '2026-01-02T00:00:00Z',
        runnerResults: { URL: 'https://b.example' },
      }),
    ];

    render(<PerformanceTestResults testResult={results} chartStyle={{}} onBack={vi.fn()} />);

    const trigger = screen.getByRole('button', { name: 'download' });
    fireEvent.click(trigger);

    const links = screen.getAllByRole('menuitem');
    expect(links).toHaveLength(2);
    expect(links[0].getAttribute('href')).toBe('/api/perf/profile/result/res-1');
    expect(links[0].textContent).toContain('https://a.example');
    expect(links[0].textContent).toContain('checkout-a');
    expect(links[0].textContent).toContain('2026-01-01T00:00:00Z');
    expect(links[1].getAttribute('href')).toBe('/api/perf/profile/result/res-2');
    expect(links[1].textContent).toContain('https://b.example');
    expect(links[1].textContent).toContain('checkout-b');
    expect(links[1].textContent).toContain('2026-01-02T00:00:00Z');
    const chart = screen.getByTestId('meshery-chart');
    expect(chart.getAttribute('data-count')).toBe('1');
    expect(chart.getAttribute('data-series')).toBe('1');
    expect(chart.getAttribute('data-primary-id')).toBe('res-1');
  });

  it('renders all 3+ download links when testResult is an array of 3 results', () => {
    const results = [
      makeResult('res-1', { name: 'load-test-1' }),
      makeResult('res-2', { name: 'load-test-2' }),
      makeResult('res-3', { name: 'load-test-3' }),
    ];

    render(<PerformanceTestResults testResult={results} chartStyle={{}} onBack={vi.fn()} />);

    fireEvent.click(screen.getByRole('button', { name: 'download' }));
    const links = screen.getAllByRole('menuitem');
    expect(links.map((el) => el.getAttribute('href'))).toEqual([
      '/api/perf/profile/result/res-1',
      '/api/perf/profile/result/res-2',
      '/api/perf/profile/result/res-3',
    ]);
  });

  it('returns null when runnerResults is null or empty', () => {
    const { container, rerender } = render(
      <PerformanceTestResults
        testResult={{ mesheryId: 'res-1', runnerResults: null }}
        chartStyle={{}}
        onBack={vi.fn()}
      />,
    );
    expect(container.firstChild).toBeNull();

    rerender(
      <PerformanceTestResults
        testResult={{ mesheryId: 'res-1', runnerResults: '' }}
        chartStyle={{}}
        onBack={vi.fn()}
      />,
    );
    expect(container.firstChild).toBeNull();
  });

  it('falls back past empty ID and runnerResults aliases to later non-empty values', () => {
    const results = [
      {
        mesheryId: '  ',
        meshery_id: 'res-2',
        name: 'checkout-b',
        runnerResults: null,
        runner_results: { URL: 'https://b.example' },
      },
      {
        mesheryId: 'res-3',
        name: 'checkout-c',
        runnerResults: '',
        runner_results: { URL: 'https://c.example' },
      },
    ];

    render(<PerformanceTestResults testResult={results} chartStyle={{}} onBack={vi.fn()} />);

    fireEvent.click(screen.getByRole('button', { name: 'download' }));
    const links = screen.getAllByRole('menuitem');
    expect(links.map((el) => el.getAttribute('href'))).toEqual([
      '/api/perf/profile/result/res-2',
      '/api/perf/profile/result/res-3',
    ]);
    expect(links[0].textContent).toContain('https://b.example');
    expect(links[1].textContent).toContain('https://c.example');
  });

  it('skips results missing IDs and disables download when no IDs exist', () => {
    const { rerender } = render(
      <PerformanceTestResults
        testResult={[makeResult(undefined), makeResult('res-only')]}
        chartStyle={{}}
        onBack={vi.fn()}
      />,
    );

    const singleLink = screen.getByRole('link', { name: 'download' });
    expect(singleLink.getAttribute('href')).toBe('/api/perf/profile/result/res-only');

    rerender(
      <PerformanceTestResults
        testResult={[makeResult(undefined), makeResult('')]}
        chartStyle={{}}
        onBack={vi.fn()}
      />,
    );

    const disabledBtn = screen.getByRole('button', { name: 'download' });
    expect(disabledBtn.hasAttribute('disabled')).toBe(true);
    expect(disabledBtn.getAttribute('href')).toBeNull();
  });

  it('deduplicates repeated result IDs and appends distinguishable hyphen-separated labels', () => {
    const results = [
      makeResult('res-1', { name: 'shared-name', testStartTime: '2026-01-01T00:00:00Z' }),
      makeResult('res-1', { name: 'shared-name', testStartTime: '2026-01-01T00:00:00Z' }),
      makeResult('res-2', { name: 'shared-name', testStartTime: '2026-01-01T00:00:00Z' }),
    ];

    render(<PerformanceTestResults testResult={results} chartStyle={{}} onBack={vi.fn()} />);

    fireEvent.click(screen.getByRole('button', { name: 'download' }));
    const links = screen.getAllByRole('menuitem');
    expect(links).toHaveLength(2);
    expect(links.map((el) => el.getAttribute('href'))).toEqual([
      '/api/perf/profile/result/res-1',
      '/api/perf/profile/result/res-2',
    ]);
    expect(links[0].textContent).toBe(
      'https://example.com - shared-name - 2026-01-01T00:00:00Z (#1)',
    );
    expect(links[1].textContent).toBe(
      'https://example.com - shared-name - 2026-01-01T00:00:00Z (#2)',
    );
  });

  it('keeps chart props stable when later results are appended', () => {
    const first = makeResult('res-1');
    const second = makeResult('res-2');
    const { rerender } = render(
      <PerformanceTestResults testResult={[first]} chartStyle={{}} onBack={vi.fn()} />,
    );
    const initialChartProps = chartPropsHistory[chartPropsHistory.length - 1];

    rerender(
      <PerformanceTestResults testResult={[first, second]} chartStyle={{}} onBack={vi.fn()} />,
    );
    const appendedChartProps = chartPropsHistory[chartPropsHistory.length - 1];

    expect(appendedChartProps.rawdata).toBe(initialChartProps.rawdata);
    expect(appendedChartProps.data).toBe(initialChartProps.data);
    expect(appendedChartProps.rawdata[0]).toBe(first);

    rerender(
      <PerformanceTestResults testResult={[second, first]} chartStyle={{}} onBack={vi.fn()} />,
    );
    const newPrimaryChartProps = chartPropsHistory[chartPropsHistory.length - 1];

    expect(newPrimaryChartProps.rawdata).not.toBe(initialChartProps.rawdata);
    expect(newPrimaryChartProps.data).not.toBe(initialChartProps.data);
    expect(newPrimaryChartProps.rawdata[0]).toBe(second);
  });
});
