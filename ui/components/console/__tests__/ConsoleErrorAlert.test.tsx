import React from 'react';
import { describe, expect, it } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import ConsoleErrorAlert from '../ConsoleErrorAlert';
import { describeConsoleClosed, describeConsoleError } from 'lib/console/errors';

describe('ConsoleErrorAlert', () => {
  const rbac = describeConsoleError({
    status: 403,
    meshkit: {
      message: 'Not authorized to open this console',
      code: 'meshery-server-1516',
      probableCause: ['RBAC denies pods/exec.'],
      suggestedRemediation: ['Grant the missing permission.'],
    },
  });

  it('shows every MeshKit section and links the code to the error reference', () => {
    render(<ConsoleErrorAlert error={rbac} />);

    expect(screen.getByText('Not authorized to open this console')).toBeTruthy();
    expect(screen.getByText('Probable cause')).toBeTruthy();
    expect(screen.getByText('Suggested remediation')).toBeTruthy();
    expect(screen.getByText('Grant the missing permission.')).toBeTruthy();
    const link = screen.getByRole('link', { name: 'meshery-server-1516' });
    expect(link.getAttribute('href')).toMatch(/\/reference\/error-codes#meshery-server-1516$/);
  });

  it('folds the detail away when collapsible', () => {
    render(<ConsoleErrorAlert error={rbac} collapsible />);

    expect(screen.queryByText('Suggested remediation')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Show details' }));
    expect(screen.getByText('Suggested remediation')).toBeTruthy();
  });

  it('renders a socket error that carries only a code and message', () => {
    const error = describeConsoleClosed({
      graceful: false,
      opened: false,
      code: 'meshery-server-1512',
      message: 'Too many concurrent consoles',
    })!;
    render(<ConsoleErrorAlert error={error} />);

    expect(screen.getByText('Too many concurrent consoles')).toBeTruthy();
    expect(screen.queryByText('Probable cause')).toBeNull();
    expect(screen.getByRole('link', { name: 'meshery-server-1512' })).toBeTruthy();
  });
});
