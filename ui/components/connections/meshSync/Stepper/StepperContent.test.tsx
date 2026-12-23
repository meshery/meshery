import React from 'react';
import { render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const { connectionDetailContentMock } = vi.hoisted(() => ({
  connectionDetailContentMock: { title: 'Initial' },
}));

vi.mock('@sistent/sistent', () => ({
  Checkbox: () => <input type="checkbox" />,
  MenuItem: ({ children }: any) => <div>{children}</div>,
  ListItemText: () => <span />,
  Select: ({ children }: any) => <div>{children}</div>,
  Typography: ({ children }: any) => <div>{children}</div>,
  FormControl: ({ children }: any) => <div>{children}</div>,
  InputLabel: ({ children }: any) => <label>{children}</label>,
  OutlinedInput: () => <input />,
  Box: ({ children }: any) => <div>{children}</div>,
}));

vi.mock('./constants', () => ({
  ConnectionDetailContent: connectionDetailContentMock,
  FinishContent: {},
  CredentialDetailContent: {},
  SelectConnectionTypeContent: {},
}));

vi.mock('./StepperContentWrapper', () => ({
  default: ({ title, children }: any) => (
    <div data-testid="stepper-wrapper" data-title={title}>
      {children}
    </div>
  ),
}));

vi.mock('../../../meshery-mesh-interface/PatternService/RJSF_wrapper', () => ({
  default: () => <div data-testid="rjsf-wrapper" />,
}));

vi.mock('@/components/shared/FormFields/rjsf-utils/common', () => ({
  selectCompSchema: () => ({}),
}));

vi.mock('../../../../utils/utils', () => ({
  JsonParse: (v: string) => JSON.parse(v),
  randomPatternNameGenerator: () => 'random-name',
}));

vi.mock('./Notification', () => ({
  default: () => null,
}));

vi.mock('@/rtk-query/connection', () => ({
  useProcessConnectionRegistrationMutation: () => [vi.fn()],
}));

vi.mock('@/utils/hooks/useAllUserCredentials', () => ({
  useAllUserCredentials: () => ({ data: [] }),
}));

vi.mock('@/utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: vi.fn() }),
}));

vi.mock('@/utils/credentialSecret', () => ({
  resolveCredentialAuthSecret: () => ({}),
}));

import { ConnectionDetails } from './StepperContent';

describe('StepperContent ConnectionDetails', () => {
  beforeEach(() => {
    connectionDetailContentMock.title = 'Initial';
  });

  it('updates ConnectionDetailContent.title when sharedData.kind changes', () => {
    const sharedData = {
      kind: 'prometheus',
      capabilities: {},
      metadata: {},
      onClose: vi.fn(),
    };

    const { rerender } = render(
      <ConnectionDetails sharedData={sharedData} setSharedData={vi.fn()} handleNext={vi.fn()} />,
    );

    expect(connectionDetailContentMock.title).toBe('Connecting to prometheus');
    expect(screen.getByTestId('stepper-wrapper')).toBeInTheDocument();

    rerender(
      <ConnectionDetails
        sharedData={{ ...sharedData, kind: 'grafana' }}
        setSharedData={vi.fn()}
        handleNext={vi.fn()}
      />,
    );

    expect(connectionDetailContentMock.title).toBe('Connecting to grafana');
  });
});
