import React from 'react';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const { useHasPermission, notify, changeOperatorState, triggerOperatorStatus, configQuery } =
  vi.hoisted(() => ({
    useHasPermission: vi.fn(() => true),
    notify: vi.fn(),
    changeOperatorState: vi.fn(),
    triggerOperatorStatus: vi.fn(),
    configQuery: {
      data: undefined as unknown,
      isLoading: false,
      error: undefined as unknown,
    },
  }));

vi.mock('@sistent/sistent', () => ({
  Typography: ({ children }: any) => <span>{children}</span>,
  ModalButtonPrimary: ({ children, onClick, disabled, ...props }: any) => (
    <button onClick={onClick} disabled={disabled} type="button" {...props}>
      {children}
    </button>
  ),
  ModalButtonSecondary: ({ children, onClick, disabled, ...props }: any) => (
    <button onClick={onClick} disabled={disabled} type="button" {...props}>
      {children}
    </button>
  ),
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
  useHasPermission,
}));

vi.mock('@/components/shared/Modal', () => ({
  Modal: ({ isOpen, children, actions }: any) =>
    isOpen ? (
      <div data-testid="controllers-config-modal">
        {children}
        <div>{actions}</div>
      </div>
    ) : null,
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

vi.mock('@meshery/schemas/mesheryApi', () => ({
  useGetConnectionControllersConfigQuery: () => configQuery,
  useUpdateConnectionControllersConfigMutation: () => [vi.fn(), { isLoading: false }],
}));

vi.mock('@meshery/schemas/permissions', () => ({
  Keys: {
    LifecycleManagementEditConnection: {
      id: 'LifecycleManagementEditConnection',
      function: 'edit connection',
    },
  },
}));

vi.mock('@/components/configuration/ControllersConfigForm', () => ({
  default: () => <div data-testid="controllers-config-form" />,
  BUILT_IN_CONTROLLERS_CONFIG: {},
}));

vi.mock('@/components/configuration/useControllersConfigDraft', () => ({
  useControllersConfigDraft: () => ({
    draft: {},
    dirty: false,
    onChange: vi.fn(),
    discard: vi.fn(),
    save: vi.fn(),
  }),
}));

vi.mock('@/rtk-query/connection', () => ({
  useLazyGetOperatorStatusQuery: () => [triggerOperatorStatus],
}));

vi.mock('@/utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify }),
}));

vi.mock('@/graphql/mutations/OperatorStatusMutation', () => ({
  default: changeOperatorState,
}));

vi.mock('lib/event-types', () => ({
  EVENT_TYPES: { SUCCESS: 'success', ERROR: 'error', INFO: 'info', WARNING: 'warning' },
}));

import ConnectionControllersConfigModal from './ConnectionControllersConfigModal';

const operatorConfigData = (mode: string) => ({
  override: {},
  default: { operator: { deploymentMode: mode } },
  effective: { operator: { deploymentMode: mode } },
});

// triggerOperatorStatus returns a promise-shaped object with .unwrap(), as
// the RTK lazy query does.
const statusTrigger = (status: string) => ({
  unwrap: () => Promise.resolve({ status }),
});

const renderModal = (props: Record<string, unknown> = {}) =>
  render(
    <ConnectionControllersConfigModal
      isOpen
      onClose={vi.fn()}
      connectionId="conn-1"
      connectionName="prod"
      contextId="ctx-1"
      {...props}
    />,
  );

describe('ConnectionControllersConfigModal operator re-enable', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    useHasPermission.mockReturnValue(true);
    configQuery.data = operatorConfigData('operator');
    configQuery.isLoading = false;
    configQuery.error = undefined;
    triggerOperatorStatus.mockReturnValue(statusTrigger('UNDEPLOYED'));
    changeOperatorState.mockResolvedValue({ operatorStatus: 'PROCESSING' });
  });

  it('offers re-enabling when the operator is not deployed in operator mode', async () => {
    renderModal();

    expect(await screen.findByTestId('operator-reenable-button')).toBeInTheDocument();
    expect(triggerOperatorStatus).toHaveBeenCalledWith('conn-1');
  });

  it('does not offer re-enabling when the operator is deployed', async () => {
    triggerOperatorStatus.mockReturnValue(statusTrigger('DEPLOYED'));
    renderModal();

    await screen.findByTestId('controllers-config-form');
    expect(screen.queryByTestId('operator-reenable-button')).toBeNull();
  });

  it('does not offer re-enabling in embedded mode', async () => {
    configQuery.data = operatorConfigData('embedded');
    renderModal();

    await screen.findByTestId('controllers-config-form');
    expect(screen.queryByTestId('operator-reenable-button')).toBeNull();
  });

  it('does not offer re-enabling without the controllers permission', async () => {
    useHasPermission.mockReturnValue(false);
    renderModal();

    await screen.findByTestId('controllers-config-form');
    expect(screen.queryByTestId('operator-reenable-button')).toBeNull();
  });

  it('calls changeOperatorStatus with ENABLED and the context id, then refreshes the status', async () => {
    // First read: not deployed. Every read after the install request:
    // deployed, so the banner disappears once the poll observes it.
    triggerOperatorStatus
      .mockReturnValueOnce(statusTrigger('UNDEPLOYED'))
      .mockReturnValue(statusTrigger('DEPLOYED'));

    renderModal();

    await userEvent.click(await screen.findByTestId('operator-reenable-button'));
    await userEvent.click(screen.getByRole('button', { name: 'Re-enable operator' }));

    expect(changeOperatorState).toHaveBeenCalledTimes(1);
    expect(changeOperatorState).toHaveBeenCalledWith({ status: 'ENABLED', contextID: 'ctx-1' });

    await waitFor(() => expect(screen.queryByTestId('operator-reenable-button')).toBeNull(), {
      timeout: 10000,
    });
    expect(notify).toHaveBeenCalledWith(
      expect.objectContaining({
        message: expect.stringContaining('installed again'),
        event_type: 'success',
      }),
    );
  }, 15000);

  it('falls back to the connection id when no context id is supplied', async () => {
    renderModal({ contextId: undefined });

    await userEvent.click(await screen.findByTestId('operator-reenable-button'));
    await userEvent.click(screen.getByRole('button', { name: 'Re-enable operator' }));

    expect(changeOperatorState).toHaveBeenCalledWith({ status: 'ENABLED', contextID: 'conn-1' });
  });

  it('notifies and keeps the banner when re-enabling fails', async () => {
    changeOperatorState.mockRejectedValue(new Error('operator deployment is explicitly disabled'));

    renderModal();

    await userEvent.click(await screen.findByTestId('operator-reenable-button'));
    await userEvent.click(screen.getByRole('button', { name: 'Re-enable operator' }));

    await waitFor(() =>
      expect(notify).toHaveBeenCalledWith(
        expect.objectContaining({
          message: 'Failed to re-enable the Meshery Operator.',
          event_type: 'error',
        }),
      ),
    );
    expect(screen.getByTestId('operator-reenable-button')).toBeInTheDocument();
    expect(changeOperatorState).toHaveBeenCalledTimes(1);
  });

  it('does not start a second install while one is in flight', async () => {
    let resolveMutation: (value: unknown) => void = () => {};
    changeOperatorState.mockReturnValue(
      new Promise((resolve) => {
        resolveMutation = resolve;
      }),
    );

    renderModal();

    await userEvent.click(await screen.findByTestId('operator-reenable-button'));
    const confirmButton = screen.getByRole('button', { name: 'Re-enable operator' });
    await userEvent.click(confirmButton);

    expect(changeOperatorState).toHaveBeenCalledTimes(1);
    expect(confirmButton).toBeDisabled();

    resolveMutation({ operatorStatus: 'PROCESSING' });
    await waitFor(() => expect(changeOperatorState).toHaveBeenCalledTimes(1));
  });
});
