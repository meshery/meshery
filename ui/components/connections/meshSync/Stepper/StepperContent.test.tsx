import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({
  useAllUserCredentials: vi.fn(),
  processConnectionRegistration: vi.fn(),
}));

vi.mock('@/utils/hooks/useAllUserCredentials', () => ({
  useAllUserCredentials: mocks.useAllUserCredentials,
}));

vi.mock('@/rtk-query/connection', () => ({
  useProcessConnectionRegistrationMutation: () => [
    mocks.processConnectionRegistration,
  ],
}));
vi.mock('../../../../utils/utils', () => ({
  JsonParse: (value: string) =>
    typeof value === 'string' ? JSON.parse(value || '{}') : value,
  randomPatternNameGenerator: () => 'test-connection',
}));

vi.mock('@/utils/credentialSecret', () => ({
  resolveCredentialAuthSecret: (secret: any) => secret,
}));

vi.mock('../../../meshery-mesh-interface/PatternService/RJSF_wrapper', () => ({
  default: ({ onChange }: any) => (
    <div>
      <button
        type="button"
        onClick={() => onChange({ secret: 'test-secret' })}
      >
        Fill non-empty secret
      </button>
      <button
        type="button"
        onClick={() => onChange({ secret: '   ' })}
      >
        Fill whitespace secret
      </button>
    </div>
  ),
}));

vi.mock('./StepperContentWrapper', () => ({
  default: ({ children, disabled, btnText, handleCallback }: any) => (
    <div>
      {children}
      <button
        type="button"
        disabled={disabled}
        onClick={handleCallback}
      >
        {btnText}
      </button>
    </div>
  ),
}));

vi.mock('./Notification', () => ({
  default: () => null,
}));

vi.mock('./constants', () => ({
  ConnectionDetailContent: {},
  FinishContent: {},
  CredentialDetailContent: { title: 'Credential details' },
  SelectConnectionTypeContent: {},
}));

vi.mock('@sistent/sistent', () => ({
  Checkbox: ({ id, checked, onChange }: any) => (
    <input
      id={id}
      type="checkbox"
      checked={checked ?? false}
      onChange={onChange ?? (() => {})}
    />
  ),
  MenuItem: ({ children }: any) => <div>{children}</div>,
  ListItemText: ({ primary }: any) => <span>{primary}</span>,
  Select: ({ children, onChange }: any) => (
    <div>
      <button
        type="button"
        onClick={() => onChange({ target: { value: 'credential-1' } })}
      >
        Choose existing credential
      </button>
      {children}
    </div>
  ),
  Typography: ({ children }: any) => <div>{children}</div>,
  FormControl: ({ children }: any) => <div>{children}</div>,
  InputLabel: ({ children, id }: any) => <label id={id}>{children}</label>,
  OutlinedInput: () => null,
  Box: ({ children }: any) => <div>{children}</div>,
}));

import { CredentialDetails } from './StepperContent';

const existingCredential = {
  id: 'credential-1',
  name: 'Test credential',
  secret: 'test-secret',
};

const renderCredentialDetails = () =>
  render(
    <CredentialDetails
      sharedData={{
        kind: 'prometheus',
        onClose: vi.fn(),
        componentForm: { name: 'test-connection' },
        connection: {
          id: 'connection-1',
          type: 'prometheus',
          subType: 'prometheus',
        },
        schemas: { credential: {} },
      }}
      handleNext={vi.fn()}
      handleRegistrationComplete={vi.fn()}
    />,
  );

const getVerifyButton = () =>
  screen.getByRole('button', {
    name: 'Verify Connection',
  }) as HTMLButtonElement;

describe('CredentialDetails Verify Connection button', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mocks.useAllUserCredentials.mockReturnValue({ credentials: [] });
  });

  it('disables verification when no credential or secret is provided', () => {
    renderCredentialDetails();

    expect(getVerifyButton().disabled).toBe(true);
  });

  it('enables verification when an existing credential is selected', () => {
    mocks.useAllUserCredentials.mockReturnValue({
      credentials: [existingCredential],
    });

    renderCredentialDetails();

    fireEvent.click(
      screen.getByRole('button', { name: 'Choose existing credential' }),
    );

    expect(getVerifyButton().disabled).toBe(false);
  });

  it('enables verification when a non-empty secret is entered', () => {
    renderCredentialDetails();

    fireEvent.click(
      screen.getByRole('button', { name: 'Fill non-empty secret' }),
    );

    expect(getVerifyButton().disabled).toBe(false);
  });

  it('keeps verification disabled when the secret contains only whitespace', () => {
    renderCredentialDetails();

    fireEvent.click(
      screen.getByRole('button', { name: 'Fill whitespace secret' }),
    );

    expect(getVerifyButton().disabled).toBe(true);
  });

  it('enables verification when bypass verification is checked', () => {
    renderCredentialDetails();

    fireEvent.click(
      screen.getByLabelText('Bypass connection verification'),
    );

    expect(getVerifyButton().disabled).toBe(false);
  });
});
