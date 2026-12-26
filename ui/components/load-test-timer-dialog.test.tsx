import React from 'react';
import { render, screen, act, fireEvent } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

vi.mock('@sistent/sistent', () => ({
  Box: ({ children }: any) => <div>{children}</div>,
  Button: ({ children, onClick }: any) => <button onClick={onClick}>{children}</button>,
  CircularProgress: ({ value }: any) => <div data-testid="progress" data-value={value} />,
  NoSsr: ({ children }: any) => <>{children}</>,
  Typography: ({ children }: any) => <span data-testid="time-typography">{children}</span>,
}));

import LoadTestTimerDialog from './load-test-timer-dialog';

describe('LoadTestTimerDialog', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('returns null when not open', () => {
    const { container } = render(<LoadTestTimerDialog open={false} t="30s" />);
    expect(container.firstChild).toBeNull();
  });

  it('renders the formatted duration in seconds when open', () => {
    render(<LoadTestTimerDialog open={true} t="30s" />);
    expect(screen.getByTestId('time-typography')).toHaveTextContent('30');
  });

  it('handles minutes via the m suffix', () => {
    render(<LoadTestTimerDialog open={true} t="2m" />);
    expect(screen.getByTestId('time-typography')).toHaveTextContent('02:00');
  });

  it('handles hours via the h suffix', () => {
    render(<LoadTestTimerDialog open={true} t="1h" />);
    expect(screen.getByTestId('time-typography')).toHaveTextContent('01:00:00');
  });

  it('decrements the displayed time every second', () => {
    render(<LoadTestTimerDialog open={true} t="5s" />);
    expect(screen.getByTestId('time-typography')).toHaveTextContent('5');
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(screen.getByTestId('time-typography')).toHaveTextContent('4');
  });

  it('stays open at zero, because the run can outlast its duration', () => {
    render(<LoadTestTimerDialog open={true} t="2s" />);
    act(() => {
      vi.advanceTimersByTime(5000);
    });
    expect(screen.getByTestId('time-typography')).toHaveTextContent(/^0$/);
  });

  it('calls onClose when the user hides the timer', () => {
    const onClose = vi.fn();
    render(<LoadTestTimerDialog open={true} t="30s" onClose={onClose} />);

    fireEvent.click(screen.getByRole('button', { name: 'Hide timer' }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('has no Hide timer button when the caller gives no onClose', () => {
    render(<LoadTestTimerDialog open={true} t="30s" />);
    expect(screen.queryByRole('button')).toBeNull();
  });

  it('treats unparseable duration values as zero', () => {
    render(<LoadTestTimerDialog open={true} t="abcs" />);
    expect(screen.getByTestId('time-typography')).toHaveTextContent('0');
  });

  it('handles missing t prop', () => {
    render(<LoadTestTimerDialog open={true} t={undefined as any} />);
    expect(screen.getByTestId('time-typography')).toHaveTextContent('0');
  });

  it('resets timer when the open prop transitions to false', () => {
    const { rerender } = render(<LoadTestTimerDialog open={true} t="10s" />);
    rerender(<LoadTestTimerDialog open={false} t="10s" />);
    expect(screen.queryByTestId('time-typography')).not.toBeInTheDocument();
  });
});
