import React from 'react';
import { render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

// The real credential helpers run here; only presentation is mocked.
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

vi.mock('../ConnectionWizardStepContent', () => ({
  ConnectionKindSelectionStep: () => <div />,
  ConnectionReviewStep: ({ credentialName }: any) => (
    <div data-testid="review-credential">{credentialName}</div>
  ),
  CredentialAssociationStep: () => <div />,
  GenericConnectionDetailsStep: () => <div />,
}));

vi.mock('./useKindPermission', () => ({
  useKindPermission: () => true,
}));

import { genericRegisterStep } from './genericSteps';

const RegisterStepBody = genericRegisterStep.Component;

const existingCredential = {
  id: '11111111-1111-1111-1111-111111111111',
  name: 'graf-old',
  type: 'grafana',
  secret: { grafanaAPIKey: 'old-key' },
};

const makeCtx = (overrides: Record<string, any> = {}) => {
  const registerConnection = vi.fn().mockResolvedValue(undefined);
  const connectConnection = vi.fn().mockResolvedValue(undefined);
  const ctx: any = {
    data: {
      kindConfig: { kind: 'grafana', label: 'Grafana', credentialSchema: {} },
      connectionFormData: { name: 'graf-1', url: 'http://grafana:3000' },
      registrationId: 'reg-1',
      registrationError: null,
      credentialMode: 'existing',
      selectedCredentialId: existingCredential.id,
      credentialName: 'graf-new',
      credentialFormData: { grafanaAPIKey: 'new-key' },
      skipCredentialVerification: false,
      ...overrides,
    },
    services: {
      credentials: [existingCredential],
      registerConnection,
      connectConnection,
      notify: vi.fn(),
    },
    formRefs: { credential: { current: null } },
    patch: vi.fn(),
  };
  return { ctx, registerConnection };
};

describe('genericRegisterStep credential', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('sends the new credential after switching from an existing one', async () => {
    // The user picked graf-old, then switched to "new": the id is still set.
    const { ctx, registerConnection } = makeCtx({ credentialMode: 'new' });

    await expect(genericRegisterStep.onNext!(ctx)).resolves.toBe(true);

    const { credentialSecret } = registerConnection.mock.calls[0][0];
    expect(credentialSecret).toEqual({ grafanaAPIKey: 'new-key', name: 'graf-new' });
  });

  it('sends the selected credential in existing mode', async () => {
    const { ctx, registerConnection } = makeCtx();

    await expect(genericRegisterStep.onNext!(ctx)).resolves.toBe(true);

    const { credentialSecret } = registerConnection.mock.calls[0][0];
    expect(credentialSecret).toEqual({
      id: existingCredential.id,
      name: 'graf-old',
      secret: 'old-key',
    });
  });

  it('reviews the new credential name after switching from an existing one', () => {
    const { ctx } = makeCtx({ credentialMode: 'new' });

    render(<RegisterStepBody ctx={ctx} />);

    expect(screen.getByTestId('review-credential').textContent).toBe('graf-new');
  });

  it('reviews the selected credential name in existing mode', () => {
    const { ctx } = makeCtx();

    render(<RegisterStepBody ctx={ctx} />);

    expect(screen.getByTestId('review-credential').textContent).toBe('graf-old');
  });
});
