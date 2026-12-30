import React, { createRef, useState } from 'react';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { SistentThemeProvider } from '@sistent/sistent';
import { expect, it, vi } from 'vitest';
import type { WizardContext, WizardData } from './types';

// The credential form pulls in the navigator and ui.config, which Vitest can't load.
vi.mock('@/components/layout/Navigator/navigatorComponents', () => ({
  getNavigatorComponents: () => [],
}));
vi.mock('../../../ui.config', () => ({ default: { components: {} } }));

import { genericCredentialStep, genericRegisterStep } from './genericSteps';

const services = {
  notify: vi.fn(),
  registerConnection: vi.fn().mockResolvedValue({}),
  connectConnection: vi.fn().mockResolvedValue({}),
  credentials: [{ id: 'saved-id', name: 'saved-credential', type: 'github' }],
};
const formRefs = { connection: createRef(), credential: createRef() };
let ctx: WizardContext;

// Holds the wizard state and shows the credential step above the review step.
const Wizard = () => {
  const [data, setData] = useState({
    kindConfig: {
      kind: 'github',
      label: 'GitHub',
      credentialSchema: {
        type: 'object',
        properties: { token: { type: 'string', title: 'Token' } },
      },
    },
    connectionFormData: { name: 'my-repo' },
    credentialMode: 'existing',
    selectedCredentialId: '',
    credentialName: '',
    credentialFormData: {},
  } as unknown as WizardData);
  const patch = (partial: Partial<WizardData>) => setData((prev) => ({ ...prev, ...partial }));
  ctx = { data, patch, services, formRefs } as unknown as WizardContext;
  return (
    <SistentThemeProvider>
      <genericCredentialStep.Component ctx={ctx} />
      <div data-testid="review">
        <genericRegisterStep.Component ctx={ctx} />
      </div>
    </SistentThemeProvider>
  );
};

it('uses the new credential after switching from an existing one to "Create new"', async () => {
  render(<Wizard />);
  fireEvent.mouseDown(screen.getByRole('combobox', { name: 'Existing credential' }));
  fireEvent.click(await screen.findByRole('option', { name: 'saved-credential' }));

  fireEvent.click(screen.getByRole('button', { name: 'Create new' }));
  fireEvent.change(screen.getByLabelText('Credential name'), {
    target: { value: 'new-credential' },
  });
  fireEvent.change(await screen.findByLabelText('Token'), { target: { value: 'new-token' } });
  await waitFor(() => expect(ctx.data.credentialFormData).toEqual({ token: 'new-token' }));

  const review = within(screen.getByTestId('review'));
  expect(review.getByText('new-credential')).toBeInTheDocument();
  await genericRegisterStep.onNext?.(ctx);
  expect(services.registerConnection).toHaveBeenCalledWith(
    expect.objectContaining({ credentialSecret: { name: 'new-credential', token: 'new-token' } }),
  );

  // Switching back uses the saved credential that was picked first.
  fireEvent.click(screen.getByRole('button', { name: 'Use existing' }));
  expect(review.getByText('saved-credential')).toBeInTheDocument();
  await genericRegisterStep.onNext?.(ctx);
  expect(services.registerConnection).toHaveBeenLastCalledWith(
    expect.objectContaining({
      credentialSecret: expect.objectContaining({ id: 'saved-id', name: 'saved-credential' }),
    }),
  );
});
