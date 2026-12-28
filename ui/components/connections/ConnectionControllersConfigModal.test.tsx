import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { EVENT_TYPES } from 'lib/event-types';

const { notify, updateOverride, persisted } = vi.hoisted(() => ({
  notify: vi.fn(),
  updateOverride: vi.fn(),
  persisted: { override: {}, default: {}, effective: {} },
}));

vi.mock('@/utils/hooks/useNotification', () => ({ useNotification: () => ({ notify }) }));

vi.mock('@meshery/schemas/mesheryApi', () => ({
  useGetConnectionControllersConfigQuery: () => ({ data: persisted, isLoading: false }),
  useUpdateConnectionControllersConfigMutation: () => [updateOverride, { isLoading: false }],
}));

vi.mock('@/components/shared/Modal', () => ({
  Modal: ({ children, actions }: any) => (
    <div>
      {children}
      {actions}
    </div>
  ),
}));

vi.mock('@/components/configuration/ControllersConfigForm', () => ({
  BUILT_IN_CONTROLLERS_CONFIG: {},
  default: ({ onChange }: any) => (
    <button onClick={() => onChange({ operator: { deploymentMode: 'embedded' } })}>edit</button>
  ),
}));

vi.mock('@sistent/sistent', () => ({
  Typography: ({ children }: any) => <p>{children}</p>,
  ModalButtonPrimary: ({ children, ...props }: any) => <button {...props}>{children}</button>,
  ModalButtonSecondary: ({ children, ...props }: any) => <button {...props}>{children}</button>,
}));

import ConnectionControllersConfigModal from './ConnectionControllersConfigModal';

describe('ConnectionControllersConfigModal', () => {
  beforeEach(() => vi.clearAllMocks());

  // A 2xx only means that the settings were saved. The cluster may get them on
  // the next connect, so the editor must not say that they were applied.
  it('reports a successful request as saved, not as applied', async () => {
    updateOverride.mockReturnValue({ unwrap: () => Promise.resolve({}) });
    const onClose = vi.fn();
    render(
      <ConnectionControllersConfigModal
        isOpen
        onClose={onClose}
        connectionId="c1"
        connectionName="kind"
      />,
    );

    fireEvent.click(screen.getByText('edit'));
    fireEvent.click(screen.getByTestId('connection-controllers-config-save'));

    await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1));
    expect(notify).toHaveBeenCalledTimes(1);
    expect(notify).toHaveBeenCalledWith({
      message: 'Controllers configuration saved for kind.',
      event_type: EVENT_TYPES.SUCCESS,
    });
  });
});
