import React from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { resetOperatorReenablePending } from './operatorReenablePending';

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
    resetOperatorReenablePending();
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
    // Settle the background watcher so it does not leak into later tests.
    triggerOperatorStatus.mockReturnValue(statusTrigger('DEPLOYED'));
    await waitFor(() => expect(screen.queryByTestId('operator-reenable-button')).toBeNull(), {
      timeout: 10000,
    });
  }, 15000);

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
    // Settle the background watcher so it does not leak into later tests.
    triggerOperatorStatus.mockReturnValue(statusTrigger('DEPLOYED'));
    await waitFor(() => expect(screen.queryByTestId('operator-reenable-button')).toBeNull(), {
      timeout: 10000,
    });
    expect(changeOperatorState).toHaveBeenCalledTimes(1);
  }, 15000);

  it('keeps the confirmation open when re-enabling fails, so the user can retry', async () => {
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
    // The failure propagates to the banner, which must not dismiss its
    // confirmation on a failed install.
    expect(screen.getByTestId('operator-reenable-confirm')).toBeInTheDocument();
    expect(screen.getByTestId('operator-reenable-button')).toBeInTheDocument();
    expect(changeOperatorState).toHaveBeenCalledTimes(1);
  });

  it('does not let a slow status read for connection A overwrite connection B', async () => {
    const resolvers = new Map<string, (value: { status: string }) => void>();
    triggerOperatorStatus.mockImplementation(
      (connectionId: string) =>
        ({
          unwrap: () =>
            new Promise<{ status: string }>((resolve) => {
              resolvers.set(connectionId, resolve);
            }),
        }) as never,
    );

    const { rerender } = render(
      <ConnectionControllersConfigModal
        isOpen
        onClose={vi.fn()}
        connectionId="conn-a"
        connectionName="a"
        contextId="ctx-a"
      />,
    );

    rerender(
      <ConnectionControllersConfigModal
        isOpen
        onClose={vi.fn()}
        connectionId="conn-b"
        connectionName="b"
        contextId="ctx-b"
      />,
    );

    // B resolves first, showing the operator deployed. A's late UNDEPLOYED
    // response must not resurrect the banner for B.
    await act(async () => {
      resolvers.get('conn-b')?.({ status: 'DEPLOYED' });
    });
    await screen.findByTestId('controllers-config-form');
    expect(screen.queryByTestId('operator-reenable-button')).toBeNull();

    await act(async () => {
      resolvers.get('conn-a')?.({ status: 'UNDEPLOYED' });
    });
    expect(screen.queryByTestId('operator-reenable-button')).toBeNull();
  });

  it('keeps polling through DEPLOYING and only then reports success', async () => {
    triggerOperatorStatus
      .mockReturnValueOnce(statusTrigger('UNDEPLOYED'))
      .mockReturnValueOnce(statusTrigger('DEPLOYING'))
      .mockReturnValue(statusTrigger('DEPLOYED'));

    renderModal();

    await userEvent.click(await screen.findByTestId('operator-reenable-button'));
    await userEvent.click(screen.getByRole('button', { name: 'Re-enable operator' }));

    // The banner hides as soon as the status leaves not-deployed
    // (DEPLOYING), but success may only be notified on the terminal read.
    await waitFor(
      () =>
        expect(notify).toHaveBeenCalledWith(
          expect.objectContaining({
            message: expect.stringContaining('installed again'),
            event_type: 'success',
          }),
        ),
      { timeout: 10000 },
    );
    expect(screen.queryByTestId('operator-reenable-button')).toBeNull();
    expect(triggerOperatorStatus.mock.calls.length).toBeGreaterThanOrEqual(3);
  }, 15000);

  it('keeps the action pending after the first poll window and reports unconfirmed at the cap', async () => {
    vi.useFakeTimers();
    try {
      renderModal();
      await act(async () => {});
      expect(screen.getByTestId('operator-reenable-button')).toBeInTheDocument();

      fireEvent.click(screen.getByTestId('operator-reenable-button'));
      fireEvent.click(screen.getByRole('button', { name: 'Re-enable operator' }));
      expect(changeOperatorState).toHaveBeenCalledTimes(1);

      // Six reads in (the old 9-second window): the install may still be
      // running server-side, so the action must stay disabled.
      await vi.advanceTimersByTimeAsync(1500 * 6);
      expect(screen.getByTestId('operator-reenable-button')).toBeDisabled();
      expect(changeOperatorState).toHaveBeenCalledTimes(1);

      // Exhausting the watcher's cap without a settled state is
      // unconfirmed — never claimed as "still installing".
      await vi.advanceTimersByTimeAsync(1500 * 30);
      expect(notify).toHaveBeenCalledWith(
        expect.objectContaining({
          message: expect.stringContaining('not confirmed yet'),
          event_type: 'info',
        }),
      );
      expect(notify).not.toHaveBeenCalledWith(
        expect.objectContaining({ message: expect.stringContaining('still installing') }),
      );
      // Settle the recovery watcher so it does not leak into later tests.
      await vi.advanceTimersByTimeAsync(10000 * 12);
    } finally {
      vi.useRealTimers();
    }
  });

  it('holds the pending guard after the primary window ends unconfirmed, then recovers on a later read', async () => {
    vi.useFakeTimers();
    try {
      renderModal();
      await act(async () => {});

      fireEvent.click(screen.getByTestId('operator-reenable-button'));
      fireEvent.click(screen.getByRole('button', { name: 'Re-enable operator' }));
      expect(changeOperatorState).toHaveBeenCalledTimes(1);

      // Primary window exhausts without a settled state: the unconfirmed
      // notice fires, but the guard stays held — no duplicate install.
      await vi.advanceTimersByTimeAsync(1500 * 30);
      expect(notify).toHaveBeenCalledWith(
        expect.objectContaining({ message: expect.stringContaining('not confirmed yet') }),
      );
      expect(screen.getByTestId('operator-reenable-button')).toBeDisabled();
      expect(changeOperatorState).toHaveBeenCalledTimes(1);

      // A later recovery read shows the operator deployed: success is
      // reported only now, on a terminal status.
      triggerOperatorStatus.mockReturnValue(statusTrigger('DEPLOYED'));
      await vi.advanceTimersByTimeAsync(10000);
      expect(notify).toHaveBeenCalledWith(
        expect.objectContaining({
          message: expect.stringContaining('installed again'),
          event_type: 'success',
        }),
      );
      expect(screen.queryByTestId('operator-reenable-button')).toBeNull();
      expect(changeOperatorState).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
    }
  });

  it('releases the guard after the bounded recovery budget expires instead of locking forever', async () => {
    vi.useFakeTimers();
    try {
      renderModal();
      await act(async () => {});

      fireEvent.click(screen.getByTestId('operator-reenable-button'));
      fireEvent.click(screen.getByRole('button', { name: 'Re-enable operator' }));

      await vi.advanceTimersByTimeAsync(1500 * 30);
      expect(screen.getByTestId('operator-reenable-button')).toBeDisabled();

      // The recovery budget (12 × 10s) also exhausts without a settled
      // state: the guard releases so the user is not locked out, but no
      // second install was started meanwhile.
      await vi.advanceTimersByTimeAsync(10000 * 12);
      // Flush the release's state update before asserting on the button.
      await act(async () => {});
      expect(screen.getByTestId('operator-reenable-button')).not.toBeDisabled();
      expect(changeOperatorState).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
    }
  });

  it('does not offer re-enabling when the status read fails', async () => {
    triggerOperatorStatus.mockReturnValueOnce({
      unwrap: () => Promise.reject(new Error('status endpoint unavailable')),
    });
    renderModal();

    await screen.findByTestId('controllers-config-form');
    // A failed read proves nothing about the operator: no banner, no
    // false "not deployed" assertion.
    expect(screen.queryByTestId('operator-reenable-button')).toBeNull();
  });

  it('does not allow a duplicate install from a second connection to the same cluster', async () => {
    vi.useFakeTimers();
    try {
      let resolveMutation: (value: unknown) => void = () => {};
      changeOperatorState.mockReturnValue(
        new Promise((resolve) => {
          resolveMutation = resolve;
        }),
      );
      const { unmount } = renderModal({ contextId: 'ctx-a', pendingKey: 'server-1' });
      await act(async () => {});
      fireEvent.click(screen.getByTestId('operator-reenable-button'));
      fireEvent.click(screen.getByRole('button', { name: 'Re-enable operator' }));
      expect(changeOperatorState).toHaveBeenCalledTimes(1);

      unmount();
      // A different connection/context to the same physical cluster shares
      // the pending key: its banner must be disabled and no second
      // mutation may be submitted.
      const reopened = renderModal({
        connectionId: 'conn-b',
        connectionName: 'other',
        contextId: 'ctx-b',
        pendingKey: 'server-1',
      });
      await act(async () => {});
      expect(screen.getByTestId('operator-reenable-button')).toBeDisabled();
      expect(changeOperatorState).toHaveBeenCalledTimes(1);

      triggerOperatorStatus.mockReturnValue(statusTrigger('DEPLOYED'));
      resolveMutation({ operatorStatus: 'PROCESSING' });
      await vi.advanceTimersByTimeAsync(1500);
      expect(notify).toHaveBeenCalledWith(
        expect.objectContaining({ message: expect.stringContaining('installed again') }),
      );
      expect(changeOperatorState).toHaveBeenCalledTimes(1);
      reopened.unmount();
    } finally {
      vi.useRealTimers();
    }
  });

  it('does not let a read started before close overwrite state after reopen', async () => {
    const resolvers: Array<(value: { status: string }) => void> = [];
    triggerOperatorStatus.mockImplementation(
      () =>
        ({
          unwrap: () =>
            new Promise<{ status: string }>((resolve) => {
              resolvers.push(resolve);
            }),
        }) as never,
    );

    const { rerender } = render(
      <ConnectionControllersConfigModal
        isOpen
        onClose={vi.fn()}
        connectionId="conn-1"
        connectionName="prod"
        contextId="ctx-1"
      />,
    );
    rerender(
      <ConnectionControllersConfigModal
        isOpen={false}
        onClose={vi.fn()}
        connectionId="conn-1"
        connectionName="prod"
        contextId="ctx-1"
      />,
    );
    rerender(
      <ConnectionControllersConfigModal
        isOpen
        onClose={vi.fn()}
        connectionId="conn-1"
        connectionName="prod"
        contextId="ctx-1"
      />,
    );

    // The pre-close read resolves late with UNDEPLOYED; the reopen bumped
    // the generation, so it must not resurrect the banner.
    await act(async () => {
      resolvers[0]?.({ status: 'UNDEPLOYED' });
    });
    expect(screen.queryByTestId('operator-reenable-button')).toBeNull();

    await act(async () => {
      resolvers[1]?.({ status: 'DEPLOYED' });
    });
    expect(screen.queryByTestId('operator-reenable-button')).toBeNull();
  });

  it('does not allow a duplicate install when the dialog is closed and reopened mid-flight', async () => {
    vi.useFakeTimers();
    try {
      let resolveMutation: (value: unknown) => void = () => {};
      changeOperatorState.mockReturnValue(
        new Promise((resolve) => {
          resolveMutation = resolve;
        }),
      );
      const { unmount } = renderModal();
      await act(async () => {});
      fireEvent.click(screen.getByTestId('operator-reenable-button'));
      fireEvent.click(screen.getByRole('button', { name: 'Re-enable operator' }));
      expect(changeOperatorState).toHaveBeenCalledTimes(1);

      unmount();
      const reopened = renderModal();
      await act(async () => {});
      // The pending guard survived the unmount: the banner is disabled
      // and no second mutation can be submitted.
      expect(screen.getByTestId('operator-reenable-button')).toBeDisabled();
      expect(changeOperatorState).toHaveBeenCalledTimes(1);

      triggerOperatorStatus.mockReturnValue(statusTrigger('DEPLOYED'));
      resolveMutation({ operatorStatus: 'PROCESSING' });
      await vi.advanceTimersByTimeAsync(1500);
      expect(notify).toHaveBeenCalledWith(
        expect.objectContaining({ message: expect.stringContaining('installed again') }),
      );
      expect(changeOperatorState).toHaveBeenCalledTimes(1);
      reopened.unmount();
    } finally {
      vi.useRealTimers();
    }
  });
});
