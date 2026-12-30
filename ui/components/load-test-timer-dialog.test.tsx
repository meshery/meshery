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
    vi.restoreAllMocks();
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

  // Stands in for performance.now(), so a test can let time pass without ticks.
  const fakeClock = () => {
    const clock = { now: 0 };
    vi.spyOn(performance, 'now').mockImplementation(() => clock.now);
    return clock;
  };

  it('keeps the right time when a background tab slows the ticks down', () => {
    const clock = fakeClock();
    render(<LoadTestTimerDialog open={true} t="30s" />);
    // A background tab can run one tick where ten seconds have passed.
    act(() => {
      clock.now += 10000;
      vi.advanceTimersByTime(1000);
    });
    expect(screen.getByTestId('time-typography')).toHaveTextContent(/^20$/);
  });

  it('catches up when the tab becomes visible again', () => {
    const clock = fakeClock();
    render(<LoadTestTimerDialog open={true} t="30s" />);
    act(() => {
      clock.now += 12000;
      document.dispatchEvent(new Event('visibilitychange'));
    });
    expect(screen.getByTestId('time-typography')).toHaveTextContent(/^18$/);
  });

  it('does not count back up when the system clock is set back', () => {
    render(<LoadTestTimerDialog open={true} t="30s" />);
    act(() => {
      vi.advanceTimersByTime(30000);
    });
    act(() => {
      vi.setSystemTime(Date.now() - 60000);
      document.dispatchEvent(new Event('visibilitychange'));
    });
    expect(screen.getByTestId('time-typography')).toHaveTextContent(/^0$/);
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
