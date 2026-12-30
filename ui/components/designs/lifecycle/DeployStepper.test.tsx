import React from 'react';
import { act, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

const { mockListeners } = vi.hoisted(() => ({
  mockListeners: new Set<(event: unknown) => void>(),
}));

vi.mock('@sistent/sistent', () => ({
  ModalBody: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  ModalFooter: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  ModalButtonPrimary: ({ children, ...props }: any) => <button {...props}>{children}</button>,
  ModalButtonSecondary: ({ children, ...props }: any) => <button {...props}>{children}</button>,
  Box: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  Typography: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  BasicMarkdown: ({ content }: { content: string }) => <div data-testid="markdown">{content}</div>,
  CustomizedStepper: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  EnvironmentIcon: () => null,
  styled: () => () => ({ children }: { children?: React.ReactNode }) => <div>{children}</div>,
  useTheme: () => ({ palette: { background: { blur: { light: '#fff' }, default: '#fff' } } }),
  useStepper: ({ steps }: { steps: any[] }) => ({
    steps,
    activeStep: 0,
    activeStepComponent: steps[0]?.component,
    handleNext: vi.fn(),
    goBack: vi.fn(),
    canGoBack: false,
  }),
}));

vi.mock('./ValidateDesign', () => ({ ValidateDesign: () => null }));
vi.mock('./DryRun', () => ({
  DryRunDesign: () => null,
  getTotalCountOfDeploymentErrors: () => 0,
}));
vi.mock('./common', () => ({
  CheckBoxField: () => null,
  DEPLOYMENT_TYPE: { DEPLOY: 'deploy', UNDEPLOY: 'undeploy' },
  Loading: ({ message }: { message: string }) => <div data-testid="loading">{message}</div>,
}));
vi.mock('./SelectDeploymentTarget', () => ({
  DeploymentTargetContext: React.createContext({}),
  SelectTargetEnvironments: () => null,
}));
vi.mock('./finalizeDeployment', () => ({ FinalizeDeployment: () => null }));
vi.mock('./DeploymentSummary', () => ({
  DeploymentSummaryFormatter: ({ event }: any) => (
    <div data-testid="summary">{event?.description}</div>
  ),
}));
vi.mock('../../environments/EnvironmentFormModal', () => ({ default: () => null }));
vi.mock('../../layout/NotificationCenter', () => ({
  NotificationCenterContext: React.createContext({
    operationsCenterActorRef: {
      on: (_event: string, cb: (event: unknown) => void) => {
        mockListeners.add(cb);
        return { unsubscribe: () => mockListeners.delete(cb) };
      },
    },
  }),
}));
vi.mock('../../layout/NotificationCenter/constants', () => ({
  SEVERITY: { SUCCESS: 'success' },
}));
vi.mock('../../layout/NotificationCenter/formatters/design_event_metadata', () => ({
  getDesignEventIdentity: () => ({}),
}));
vi.mock('machines/operationsCenter', () => ({
  OPERATION_CENTER_EVENTS: { EVENT_RECEIVED_FROM_SERVER: 'EVENT_RECEIVED_FROM_SERVER' },
}));
vi.mock('machines/validator/designValidator', () => ({
  useDryRunValidationResults: () => [],
  useIsValidatingDryRun: () => false,
}));
vi.mock('@/store/slices/globalEnvironmentContext', () => ({
  selectAllSelectedK8sConnections: () => [],
}));
vi.mock('@/store/ProviderStoreWrapper', () => ({
  default: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}));
vi.mock('@/utils/utils', () => ({ openViewScopedToDesignInOperator: vi.fn() }));
vi.mock('@/assets/icons/DryRunIcon', () => ({ default: () => null }));
vi.mock('@/assets/icons/DeploymentSelectorIcon', () => ({ DeploymentSelectorIcon: () => null }));
vi.mock('@/assets/icons/CheckIcon', () => ({ default: () => null }));
vi.mock('@/assets/icons/FinishFlagIcon', () => ({ default: () => null }));
vi.mock('next/router', () => ({ useRouter: () => ({ push: vi.fn() }) }));
vi.mock('react-redux', () => ({ useSelector: (sel: any) => sel({ ui: {} }) }));

import { FinishDeploymentStep } from './DeployStepper';

// DeployStepper builds a sistent useStepper-driven multi-step modal that
// wires Redux selectors (selectAllSelectedK8sConnections), xstate actor
// hooks (useDryRunValidationResults / useIsValidatingDryRun), several
// child containers (SelectDeploymentTarget, DryRunDesign,
// FinalizeDeployment, FinishDeploymentStep, ValidateDesign), the
// NotificationCenter context, and a router. End-to-end deploy/undeploy
// behavior is covered by playwright. The DEPLOYMENT_TYPE constants and
// individual sub-steps (DryRun summary, ValidateDesign, common helpers)
// are unit-tested separately.
describe.skip('DeployStepper / UpdateDeploymentStepper', () => {
  it('skipped - multi-step stepper bound to xstate + redux + router', () => {});
});

describe('FinishDeploymentStep', () => {
  it('clears loading and renders formatted API error when perform_deployment rejects', async () => {
    const apiError = {
      status: 500,
      meshkit: {
        message: 'Failed to parse design',
        code: 'meshery-server-1002',
      },
    };
    const performDeployment = vi.fn().mockRejectedValue(apiError);

    render(
      <FinishDeploymentStep
        perform_deployment={performDeployment}
        deployment_type="deploy"
        autoOpenView={false}
      />,
    );

    await waitFor(() => expect(screen.queryByTestId('loading')).toBeNull());
    expect(screen.getByText('Error deploying design')).toBeTruthy();
    expect(screen.getByTestId('markdown').textContent).toBe(
      '**Failed to parse design**\n\n`meshery-server-1002`',
    );
  });

  it('clears loading and renders undeploy error when perform_deployment rejects', async () => {
    const performDeployment = vi.fn().mockRejectedValue({
      status: 'FETCH_ERROR',
      error: 'TypeError: Failed to fetch',
    });

    render(
      <FinishDeploymentStep
        perform_deployment={performDeployment}
        deployment_type="undeploy"
        autoOpenView={false}
      />,
    );

    await waitFor(() => expect(screen.queryByTestId('loading')).toBeNull());
    expect(screen.getByText('Error undeploying design')).toBeTruthy();
    expect(screen.getByTestId('markdown').textContent).toBe('TypeError: Failed to fetch');
  });

  it('stays loading until matching server event arrives when perform_deployment resolves', async () => {
    const performDeployment = vi.fn().mockResolvedValue(undefined);

    render(
      <FinishDeploymentStep
        perform_deployment={performDeployment}
        deployment_type="deploy"
        autoOpenView={false}
      />,
    );

    expect(screen.getByTestId('loading')).toBeTruthy();

    act(() => {
      mockListeners.forEach((cb) =>
        cb({
          data: {
            event: {
              action: 'deploy',
              severity: 'informational',
              description: 'Deployment completed',
            },
          },
        }),
      );
    });

    await waitFor(() => expect(screen.queryByTestId('loading')).toBeNull());
    expect(screen.getByTestId('summary').textContent).toBe('Deployment completed');
  });
});
