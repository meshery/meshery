import React from 'react';
import { render } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('@sistent/sistent', () => ({
  Alert: ({ children }: any) => <div>{children}</div>,
  Box: ({ children }: any) => <div>{children}</div>,
  CheckCircleIcon: () => <span />,
  Typography: ({ children }: any) => <div>{children}</div>,
  SettingsIcon: () => <span />,
  LockIcon: () => <span />,
  AssignmentTurnedInIcon: () => <span />,
}));

vi.mock('@/theme', () => ({
  alpha: () => 'rgba(0,0,0,0.1)',
  styled: (Comp: any) => () => Comp,
}));

vi.mock('lib/event-types', () => ({
  EVENT_TYPES: { SUCCESS: 'success', ERROR: 'error' },
}));

vi.mock('../ConnectionWizard.helpers', () => ({
  buildCredentialSecret: vi.fn(),
  CONNECTIONS_PATH: '/management/connections',
  connectionCreatedNotify: vi.fn(),
  DEFAULT_CONNECTION_DOCS_URL: 'https://docs.meshery.io',
  filterCredentialsForKind: () => [],
  resolveConnectionName: (_kind: string, formData: any) => formData?.name || 'default-conn',
}));

vi.mock('./errors', () => ({
  formatWizardError: (e: unknown) => String(e),
}));

vi.mock('../ConnectionWizardStepContent', () => ({
  ConnectionKindSelectionStep: () => <div />,
  ConnectionReviewStep: () => <div />,
  CredentialAssociationStep: ({ credentialName }: any) => (
    <div data-testid="cred-step">{credentialName}</div>
  ),
  GenericConnectionDetailsStep: () => <div />,
}));

vi.mock('./useKindPermission', () => ({
  useKindPermission: () => true,
}));

import { genericCredentialStep } from './genericSteps';

const CredentialStepBody = genericCredentialStep.Component;

const makeCtx = (overrides: Record<string, any> = {}, patch = vi.fn()): any => ({
  data: {
    kindConfig: { kind: 'prometheus', label: 'Prometheus', credentialSchema: {} },
    connectionFormData: { name: 'prom-1' },
    credentialMode: 'new',
    selectedCredentialId: '',
    credentialName: '',
    credentialFormData: {},
    skipCredentialVerification: false,
    ...overrides,
  },
  services: { credentials: [] },
  formRefs: { credential: { current: null } },
  patch,
});

describe('genericCredentialStep CredentialStepBody', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('seeds credentialName from connectionName on initial mount when empty', () => {
    const patch = vi.fn();
    const ctx = makeCtx({ credentialName: '' }, patch);

    render(<CredentialStepBody ctx={ctx} />);

    expect(patch).toHaveBeenCalledTimes(1);
    expect(patch).toHaveBeenCalledWith({ credentialName: 'prom-1' });
  });

  it('does not overwrite a user-edited credentialName when ctx or connectionName changes on rerender', () => {
    const patch = vi.fn();
    const initialCtx = makeCtx({ credentialName: '' }, patch);

    const { rerender } = render(<CredentialStepBody ctx={initialCtx} />);
    expect(patch).toHaveBeenCalledTimes(1);
    patch.mockClear();

    // User types a custom credential name, then connectionName and ctx identity change.
    const nextCtx = makeCtx(
      {
        credentialName: 'my-custom-cred',
        connectionFormData: { name: 'prom-renamed' },
      },
      patch,
    );
    rerender(<CredentialStepBody ctx={nextCtx} />);
    expect(patch).not.toHaveBeenCalled();

    // Even if credentialName is later cleared to empty, mount-only seeding does not re-run.
    const clearedCtx = makeCtx(
      {
        credentialName: '',
        connectionFormData: { name: 'prom-renamed-again' },
      },
      patch,
    );
    rerender(<CredentialStepBody ctx={clearedCtx} />);
    expect(patch).not.toHaveBeenCalled();
  });
});
