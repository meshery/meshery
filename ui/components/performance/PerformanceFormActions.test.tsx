import React from 'react';
import { render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

vi.mock('@sistent/sistent', () => ({
  Button: ({ children, disabled, onClick, startIcon: _startIcon, ...rest }: any) => (
    <button disabled={disabled} onClick={onClick} data-testid={rest['data-testid']}>
      {children}
    </button>
  ),
  CircularProgress: () => <span data-testid="spinner" />,
}));
vi.mock('@/assets/icons', () => ({ SaveOutlined: () => null }));
vi.mock('@meshery/schemas/permissions', () => ({
  Keys: new Proxy({}, { get: () => ({ id: 'id', function: 'fn' }) }),
}));

import PerformanceFormActions from './PerformanceFormActions';

const renderActions = (overrides: Partial<React.ComponentProps<typeof PerformanceFormActions>>) =>
  render(
    <PerformanceFormActions
      disableTest={false}
      blockRunTest={false}
      hasTestResult
      onAbort={vi.fn()}
      onShowResults={vi.fn()}
      onSaveProfile={vi.fn()}
      onRunTest={vi.fn()}
      {...overrides}
    />,
  );

describe('PerformanceFormActions', () => {
  it('disables Results while a run is still in progress', () => {
    renderActions({ blockRunTest: true });
    expect(screen.getByText('Results').closest('button')).toBeDisabled();
  });

  it('enables Results once the run has finished', () => {
    renderActions({ blockRunTest: false });
    expect(screen.getByText('Results').closest('button')).toBeEnabled();
  });
});
