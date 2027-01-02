import React, { createRef, useState } from 'react';
import { act, fireEvent, render, screen } from '@testing-library/react';
import { SistentThemeProvider } from '@sistent/sistent';
import { expect, it, vi } from 'vitest';
import type { WizardContext, WizardData } from './types';

// The form pulls in the navigator and ui.config, which Vitest can't load.
vi.mock('@/components/layout/Navigator/navigatorComponents', () => ({
  getNavigatorComponents: () => [],
}));
vi.mock('../../../ui.config', () => ({ default: { components: {} } }));

import { genericCredentialStep, genericDetailsStep, genericRegisterStep } from './genericSteps';

const steps = [genericDetailsStep, genericCredentialStep, genericRegisterStep];
const services = {
  notify: vi.fn(),
  registerConnection: vi.fn().mockResolvedValue({}),
  connectConnection: vi.fn().mockResolvedValue({}),
  credentials: [],
};
const formRefs = { connection: createRef(), credential: createRef() };
const schema = (field: string) => ({
  type: 'object',
  properties: { [field]: { type: 'string', title: field } },
});

// Shows one step at a time, like the wizard.
const Wizard = () => {
  const [index, setIndex] = useState(0);
  const [data, setData] = useState({
    kindConfig: {
      kind: 'github',
      label: 'GitHub',
      connectionSchema: schema('name'),
      credentialSchema: schema('token'),
    },
    connectionFormData: {},
    credentialMode: 'existing',
    selectedCredentialId: '',
    credentialName: '',
    credentialFormData: {},
  } as unknown as WizardData);
  const patch = (partial: Partial<WizardData>) => setData((prev) => ({ ...prev, ...partial }));
  const ctx = { data, patch, services, formRefs } as unknown as WizardContext;
  const step = steps[index];
  return (
    <SistentThemeProvider>
      <step.Component ctx={ctx} />
      <button
        onClick={async () => {
          if (await step.onNext?.(ctx)) setIndex((i) => Math.min(i + 1, steps.length - 1));
        }}
      >
        Next
      </button>
    </SistentThemeProvider>
  );
};

it.each([
  ['right after typing', 0],
  ['after a pause', 600],
])('keeps the form values when Next is clicked %s', async (_, pause) => {
  services.registerConnection.mockClear();
  render(<Wizard />);
  for (const [field, value] of [
    ['name', 'my-repo'],
    ['token', 'my-token'],
  ]) {
    fireEvent.change(await screen.findByLabelText(field), { target: { value } });
    if (pause) await act(() => new Promise((resolve) => setTimeout(resolve, pause)));
    await act(async () => fireEvent.click(screen.getByRole('button', { name: 'Next' })));
  }
  await act(async () => fireEvent.click(screen.getByRole('button', { name: 'Next' })));

  expect(services.registerConnection).toHaveBeenCalledWith(
    expect.objectContaining({
      name: 'my-repo',
      metadata: { name: 'my-repo' },
      credentialSecret: { name: 'my-repo', token: 'my-token' },
    }),
  );
});
