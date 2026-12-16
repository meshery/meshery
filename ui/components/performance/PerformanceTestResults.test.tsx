import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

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
  Typography: ({ children }: { children?: React.ReactNode }) => <h6>{children}</h6>,
}));

vi.mock('@/assets/icons', () => ({
  ArrowBack: () => <svg data-testid="arrow-back-icon" />,
  GetApp: () => <svg data-testid="get-app-icon" />,
}));

vi.mock('../MesheryChart', () => ({
  default: () => <div data-testid="meshery-chart" />,
}));

vi.mock('../../css/icons.styles', () => ({
  iconMedium: { width: 20, height: 20 },
}));

import PerformanceTestResults from './PerformanceTestResults';

describe('PerformanceTestResults', () => {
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
});
