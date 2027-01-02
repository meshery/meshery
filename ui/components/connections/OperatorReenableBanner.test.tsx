import React from 'react';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('@sistent/sistent', () => ({
  Alert: ({ children, ...props }: any) => (
    <div data-testid={props['data-testid'] ?? 'alert'} data-severity={props.severity}>
      {children}
    </div>
  ),
  Box: ({ children }: any) => <div>{children}</div>,
  Button: ({ children, onClick, disabled, ...props }: any) => (
    <button onClick={onClick} disabled={disabled} type="button" {...props}>
      {children}
    </button>
  ),
  Typography: ({ children }: any) => <span>{children}</span>,
}));

vi.mock('@/components/shared/Modal', () => ({
  ConfirmModal: ({
    isOpen,
    onClose,
    onConfirm,
    title,
    message,
    confirmText,
    isConfirmDisabled,
  }: any) =>
    isOpen ? (
      <div data-testid="operator-reenable-confirm" role="dialog" aria-label={title}>
        <h2>{title}</h2>
        {message}
        <button onClick={onClose} type="button">
          Cancel
        </button>
        <button onClick={onConfirm} disabled={isConfirmDisabled} type="button">
          {confirmText}
        </button>
      </div>
    ) : null,
}));

import OperatorReenableBanner from './OperatorReenableBanner';

const baseProps = {
  connectionName: 'prod',
  operatorStatus: 'UNDEPLOYED',
  isOperatorMode: true,
  canManage: true,
  isReenabling: false,
  onReenable: vi.fn(),
};

describe('OperatorReenableBanner', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('shows the re-enable action when the operator was explicitly removed', () => {
    render(<OperatorReenableBanner {...baseProps} />);

    expect(screen.getByTestId('operator-reenable-banner')).toBeInTheDocument();
    expect(screen.getByTestId('operator-reenable-button')).toHaveTextContent(
      'Re-enable Meshery Operator',
    );
  });

  it('also shows when the operator was never deployed', () => {
    render(<OperatorReenableBanner {...baseProps} operatorStatus="NOTDEPLOYED" />);

    expect(screen.getByTestId('operator-reenable-button')).toBeInTheDocument();
  });

  it.each(['DEPLOYED', 'DEPLOYING', 'RUNNING', 'CONNECTED', 'UNKNOWN', 'UNKOWN', undefined])(
    'hides the action when the operator status is %s',
    (operatorStatus) => {
      const { container } = render(
        <OperatorReenableBanner {...baseProps} operatorStatus={operatorStatus} />,
      );

      expect(container.firstChild).toBeNull();
    },
  );

  it('hides the action in embedded mode, where there is no operator to install', () => {
    const { container } = render(<OperatorReenableBanner {...baseProps} isOperatorMode={false} />);

    expect(container.firstChild).toBeNull();
  });

  it('hides the action from users without the controllers permission', () => {
    const { container } = render(<OperatorReenableBanner {...baseProps} canManage={false} />);

    expect(container.firstChild).toBeNull();
  });

  it('asks for confirmation that states the install is cluster-wide before calling onReenable', async () => {
    const onReenable = vi.fn().mockResolvedValue(undefined);
    render(<OperatorReenableBanner {...baseProps} onReenable={onReenable} />);

    await userEvent.click(screen.getByTestId('operator-reenable-button'));

    expect(onReenable).not.toHaveBeenCalled();
    const dialog = screen.getByTestId('operator-reenable-confirm');
    expect(dialog).toHaveTextContent('Re-enable Meshery Operator');
    expect(dialog).toHaveTextContent('installed once per cluster');
    expect(dialog).toHaveTextContent('for all connections to that cluster');
    expect(dialog).toHaveTextContent('meshery-operator');
    // The operator install is a prerequisite, not proof of dependent
    // service recovery: the confirmation must not claim MeshSync or the
    // Broker recover as a result.
    expect(dialog).toHaveTextContent('prerequisite for MeshSync and the Meshery Broker');
    expect(dialog).not.toHaveTextContent('MeshSync and the Meshery Broker will be available again');

    await userEvent.click(screen.getByRole('button', { name: 'Re-enable operator' }));

    expect(onReenable).toHaveBeenCalledTimes(1);
    expect(screen.queryByTestId('operator-reenable-confirm')).toBeNull();
  });

  it('does nothing when the confirmation is cancelled', async () => {
    const onReenable = vi.fn();
    render(<OperatorReenableBanner {...baseProps} onReenable={onReenable} />);

    await userEvent.click(screen.getByTestId('operator-reenable-button'));
    await userEvent.click(screen.getByRole('button', { name: 'Cancel' }));

    expect(onReenable).not.toHaveBeenCalled();
    expect(screen.queryByTestId('operator-reenable-confirm')).toBeNull();
  });

  it('keeps the confirmation open when re-enabling fails so the user can retry', async () => {
    const onReenable = vi.fn().mockRejectedValue(new Error('install failed'));
    render(<OperatorReenableBanner {...baseProps} onReenable={onReenable} />);

    await userEvent.click(screen.getByTestId('operator-reenable-button'));
    await userEvent.click(screen.getByRole('button', { name: 'Re-enable operator' }));

    expect(onReenable).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId('operator-reenable-confirm')).toBeInTheDocument();
  });

  it('disables the action while an install is in flight', () => {
    render(<OperatorReenableBanner {...baseProps} isReenabling />);

    const button = screen.getByTestId('operator-reenable-button');
    expect(button).toBeDisabled();
    expect(button).toHaveTextContent('Installing…');
  });
});
