import React from 'react';
import { render } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

// Capture all enqueueSnackbar / closeSnackbar calls so we can assert on them.
let enqueueSnackbar = vi.fn(() => 'snack-key-1' as string | number);
let closeSnackbar = vi.fn();
let mockShowProgress = false;

vi.mock('notistack', () => ({
  useSnackbar: () => ({ enqueueSnackbar, closeSnackbar }),
}));

vi.mock('react-redux', () => ({
  useSelector: (selector: any) => selector({ ui: { showProgress: mockShowProgress } }),
}));

vi.mock('@sistent/sistent', () => ({
  LinearProgress: () => <div data-testid="linear-progress" />,
}));

// Import after mocks are set up.
import MesheryProgressBar from './MesheryProgressBar';

describe('MesheryProgressBar', () => {
  beforeEach(() => {
    enqueueSnackbar = vi.fn(() => 'snack-key-1');
    closeSnackbar = vi.fn();
    mockShowProgress = false;
  });

  it('renders null', () => {
    const { container } = render(<MesheryProgressBar />);
    expect(container.firstChild).toBeNull();
  });

  it('enqueues a snackbar when showProgress is true', () => {
    mockShowProgress = true;
    render(<MesheryProgressBar />);
    expect(enqueueSnackbar).toHaveBeenCalledTimes(1);
    const [, options] = enqueueSnackbar.mock.calls[0];
    expect(options).toEqual({ variant: 'default', persist: true });
  });

  it('does not enqueue when showProgress is false', () => {
    mockShowProgress = false;
    render(<MesheryProgressBar />);
    expect(enqueueSnackbar).not.toHaveBeenCalled();
    expect(closeSnackbar).not.toHaveBeenCalled();
  });

  it('closes the snackbar when showProgress transitions to false', () => {
    mockShowProgress = true;
    const { rerender } = render(<MesheryProgressBar />);
    expect(enqueueSnackbar).toHaveBeenCalledTimes(1);

    mockShowProgress = false;
    rerender(<MesheryProgressBar />);
    expect(closeSnackbar).toHaveBeenCalledWith('snack-key-1');
  });

  it('closes a falsy numeric snackbar key (0) when showProgress transitions to false', () => {
    enqueueSnackbar = vi.fn(() => 0);
    mockShowProgress = true;
    const { rerender } = render(<MesheryProgressBar />);
    expect(enqueueSnackbar).toHaveBeenCalledTimes(1);

    mockShowProgress = false;
    rerender(<MesheryProgressBar />);
    expect(closeSnackbar).toHaveBeenCalledTimes(1);
    expect(closeSnackbar).toHaveBeenCalledWith(0);
  });

  it('does not enqueue a duplicate snackbar when snackbar callbacks change while showProgress stays true', () => {
    mockShowProgress = true;
    const { rerender } = render(<MesheryProgressBar />);
    expect(enqueueSnackbar).toHaveBeenCalledTimes(1);

    const nextEnqueue = vi.fn(() => 'snack-key-2');
    const nextClose = vi.fn();
    enqueueSnackbar = nextEnqueue;
    closeSnackbar = nextClose;
    rerender(<MesheryProgressBar />);

    expect(nextEnqueue).not.toHaveBeenCalled();
    expect(nextClose).not.toHaveBeenCalled();
  });

  it('closes an active snackbar on unmount', () => {
    mockShowProgress = true;
    const { unmount } = render(<MesheryProgressBar />);
    expect(enqueueSnackbar).toHaveBeenCalledTimes(1);

    unmount();
    expect(closeSnackbar).toHaveBeenCalledTimes(1);
    expect(closeSnackbar).toHaveBeenCalledWith('snack-key-1');
  });

  it('does not call closeSnackbar on unmount when no snackbar is active', () => {
    mockShowProgress = false;
    const { unmount } = render(<MesheryProgressBar />);
    unmount();
    expect(closeSnackbar).not.toHaveBeenCalled();
  });
});
