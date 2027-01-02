import React from 'react';
import { act, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const { mockListeners, mockStepperState, mockDispatch } = vi.hoisted(() => ({
  mockListeners: new Set<(event: unknown) => void>(),
  mockStepperState: { activeStep: 0 },
  mockDispatch: vi.fn(),
}));

vi.mock('@sistent/sistent', () => ({
  ModalBody: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  ModalFooter: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  ModalButtonPrimary: ({ children, ...props }: any) => <button {...props}>{children}</button>,
  ModalButtonSecondary: ({ children, ...props }: any) => <button {...props}>{children}</button>,
  Box: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  Button: ({ children, onClick }: { children: React.ReactNode; onClick?: () => void }) => (
    <button onClick={onClick}>{children}</button>
  ),
  Typography: ({ children, variant }: { children: React.ReactNode; variant?: string }) => (
    <div data-variant={variant}>{children}</div>
  ),
  BasicMarkdown: ({ content }: { content: string }) => <div data-testid="markdown">{content}</div>,
  CustomizedStepper: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  EnvironmentIcon: () => null,
  styled:
    () =>
    () =>
    ({ children }: { children?: React.ReactNode }) => <div>{children}</div>,
  useTheme: () => ({ palette: { background: { blur: { light: '#fff' }, default: '#fff' } } }),
  useStepper: ({ steps }: { steps: any[] }) => ({
    steps,
    activeStep: mockStepperState.activeStep,
    activeStepComponent: steps[mockStepperState.activeStep]?.component,
    handleNext: vi.fn(),
    goBack: vi.fn(),
    canGoBack: mockStepperState.activeStep > 0,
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
  SEVERITY: { INFO: 'informational', SUCCESS: 'success', ERROR: 'error' },
}));
vi.mock('../../layout/NotificationCenter/formatters/design_event_metadata', () => ({
  getDesignEventIdentity: (metadata?: Record<string, unknown>) => ({
    designId: metadata?.designId ?? metadata?.design_id,
    designName: metadata?.designName ?? metadata?.design_name,
  }),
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
vi.mock('react-redux', () => ({
  useSelector: (sel: any) => sel({ ui: {} }),
  useDispatch: () => mockDispatch,
}));
vi.mock('@/store/slices/events', () => ({
  openNotificationCenter: (payload: unknown) => ({
    type: 'events/openNotificationCenter',
    payload,
  }),
}));
vi.mock('../../../lib/data-fetch', () => ({ getLoginRedirectUrl: () => '/user/login' }));

import { openViewScopedToDesignInOperator } from '@/utils/utils';
import { DeployStepper, FinishDeploymentStep, UnDeployStepper } from './DeployStepper';

beforeEach(() => {
  mockListeners.clear();
  mockStepperState.activeStep = 0;
  vi.mocked(openViewScopedToDesignInOperator).mockClear();
  mockDispatch.mockClear();
});

describe('DeployStepper / UnDeployStepper', () => {
  it('forwards handleDeploy rejection through UpdateDeploymentStepper and renders error UI', async () => {
    mockStepperState.activeStep = 4;
    const design = { id: 'design-1', name: 'Test Design' };
    const handleDeploy = vi.fn().mockRejectedValue({
      status: 500,
      meshkit: {
        message: 'Failed to parse design',
        code: 'meshery-server-1002',
      },
    });

    render(
      <DeployStepper
        handleClose={vi.fn()}
        design={design}
        validationMachine={{}}
        handleDeploy={handleDeploy}
      />,
    );

    await waitFor(() => expect(screen.queryByTestId('loading')).toBeNull());
    expect(handleDeploy).toHaveBeenCalledWith({ design, selectedK8sContexts: [] });
    expect(screen.getByText('Error deploying design')).toBeTruthy();
    expect(screen.getByTestId('markdown').textContent).toBe(
      '**Failed to parse design**\n\n`meshery-server-1002`',
    );
  });

  it('forwards handleUndeploy rejection through UpdateDeploymentStepper and renders error UI', async () => {
    mockStepperState.activeStep = 4;
    const design = { id: 'design-2', name: 'Test Design 2' };
    const handleUndeploy = vi.fn().mockRejectedValue({
      status: 'FETCH_ERROR',
      error: 'TypeError: Failed to fetch',
    });

    render(
      <UnDeployStepper
        handleClose={vi.fn()}
        design={design}
        validationMachine={{}}
        handleUndeploy={handleUndeploy}
      />,
    );

    await waitFor(() => expect(screen.queryByTestId('loading')).toBeNull());
    expect(handleUndeploy).toHaveBeenCalledWith({ design, selectedK8sContexts: [] });
    expect(screen.getByText('Error undeploying design')).toBeTruthy();
    // A string RTK status (FETCH_ERROR) never surfaces the raw TypeError text.
    expect(screen.getByTestId('markdown').textContent).toBe(
      'A network error occurred. Please check your connection and try again.',
    );
    expect(screen.getByRole('button', { name: 'Retry' })).toBeTruthy();
  });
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
        design={{ id: 'design-1' }}
        perform_deployment={performDeployment}
        deployment_type="deploy"
        autoOpenView={false}
      />,
    );

    await waitFor(() => expect(screen.queryByTestId('loading')).toBeNull());
    expect(screen.getByText('Error deploying design').getAttribute('data-variant')).toBe('h6');
    expect(screen.getByTestId('markdown').textContent).toBe(
      '**Failed to parse design**\n\n`meshery-server-1002`',
    );
    expect(screen.getByRole('button', { name: 'Retry' })).toBeTruthy();
  });

  it('clears loading and renders undeploy error when perform_deployment rejects', async () => {
    const performDeployment = vi.fn().mockRejectedValue({
      status: 'FETCH_ERROR',
      error: 'TypeError: Failed to fetch',
    });

    render(
      <FinishDeploymentStep
        design={{ id: 'design-1' }}
        perform_deployment={performDeployment}
        deployment_type="undeploy"
        autoOpenView={false}
      />,
    );

    await waitFor(() => expect(screen.queryByTestId('loading')).toBeNull());
    expect(screen.getByText('Error undeploying design')).toBeTruthy();
    // A string RTK status (FETCH_ERROR) never surfaces the raw TypeError text.
    expect(screen.getByTestId('markdown').textContent).toBe(
      'A network error occurred. Please check your connection and try again.',
    );
    expect(screen.getByRole('button', { name: 'Retry' })).toBeTruthy();
  });

  it('preserves DeploymentSummaryFormatter when matching error event arrives before rejection', async () => {
    let rejectDeployment!: (reason: unknown) => void;
    const performDeployment = vi.fn(
      () =>
        new Promise((_resolve, reject) => {
          rejectDeployment = reject;
        }),
    );

    render(
      <FinishDeploymentStep
        design={{ id: 'design-1' }}
        perform_deployment={performDeployment}
        deployment_type="deploy"
        autoOpenView={false}
      />,
    );

    act(() => {
      mockListeners.forEach((cb) =>
        cb({
          data: {
            event: {
              action: 'deploy',
              severity: 'error',
              description: 'Detailed deployment error summary',
              metadata: { designId: 'design-1' },
            },
          },
        }),
      );
    });

    await waitFor(() => expect(screen.getByTestId('summary')).toBeTruthy());

    await act(async () => {
      rejectDeployment({
        status: 500,
        meshkit: {
          message: 'Generic HTTP 500',
          code: 'meshery-server-1002',
        },
      });
    });

    expect(screen.getByTestId('summary').textContent).toBe('Detailed deployment error summary');
    expect(screen.queryByTestId('markdown')).toBeNull();
  });

  it('upgrades from fallback error UI to DeploymentSummaryFormatter when matching error event arrives after rejection', async () => {
    const performDeployment = vi.fn().mockRejectedValue({
      status: 500,
      meshkit: {
        message: 'Generic HTTP 500',
        code: 'meshery-server-1002',
      },
    });

    render(
      <FinishDeploymentStep
        design={{ id: 'design-1' }}
        perform_deployment={performDeployment}
        deployment_type="deploy"
        autoOpenView={false}
      />,
    );

    await waitFor(() => expect(screen.getByTestId('markdown')).toBeTruthy());

    act(() => {
      mockListeners.forEach((cb) =>
        cb({
          data: {
            event: {
              action: 'deploy',
              severity: 'error',
              description: 'Detailed deployment error summary',
              metadata: { designId: 'design-1' },
            },
          },
        }),
      );
    });

    await waitFor(() => expect(screen.getByTestId('summary')).toBeTruthy());
    expect(screen.getByTestId('summary').textContent).toBe('Detailed deployment error summary');
    expect(screen.queryByTestId('markdown')).toBeNull();
  });

  it('ignores error events for a different design and non-error events after rejection', async () => {
    const performDeployment = vi.fn().mockRejectedValue({
      status: 400,
      meshkit: {
        message: 'Invalid design payload',
        code: 'meshery-server-1001',
      },
    });

    render(
      <FinishDeploymentStep
        design={{ id: 'design-1' }}
        perform_deployment={performDeployment}
        deployment_type="deploy"
        autoOpenView={true}
      />,
    );

    await waitFor(() => expect(screen.getByTestId('markdown')).toBeTruthy());

    act(() => {
      mockListeners.forEach((cb) => {
        cb({
          data: {
            event: {
              action: 'deploy',
              severity: 'error',
              description: 'Other design error',
              metadata: { designId: 'design-other' },
            },
          },
        });
        cb({
          data: {
            event: {
              action: 'deploy',
              severity: 'error',
              description: 'Unattributed error',
            },
          },
        });
        cb({
          data: {
            event: {
              action: 'deploy',
              severity: 'success',
              description: 'Stale success event',
              metadata: { designId: 'design-1', designName: 'Design 1' },
            },
          },
        });
      });
    });

    expect(screen.queryByTestId('summary')).toBeNull();
    expect(openViewScopedToDesignInOperator).not.toHaveBeenCalled();
    expect(screen.getByTestId('markdown').textContent).toBe(
      '**Invalid design payload**\n\n`meshery-server-1001`',
    );
  });

  it('ignores stale success events after an error event and rejection', async () => {
    let rejectDeployment!: (reason: unknown) => void;
    const performDeployment = vi.fn(
      () =>
        new Promise((_resolve, reject) => {
          rejectDeployment = reject;
        }),
    );

    render(
      <FinishDeploymentStep
        design={{ id: 'design-1' }}
        perform_deployment={performDeployment}
        deployment_type="deploy"
        autoOpenView={true}
      />,
    );

    act(() => {
      mockListeners.forEach((cb) =>
        cb({
          data: {
            event: {
              action: 'deploy',
              severity: 'error',
              description: 'Detailed deployment error summary',
              metadata: { designId: 'design-1' },
            },
          },
        }),
      );
    });

    await waitFor(() => expect(screen.getByTestId('summary')).toBeTruthy());

    await act(async () => {
      rejectDeployment({
        status: 500,
        meshkit: {
          message: 'Generic HTTP 500',
          code: 'meshery-server-1002',
        },
      });
    });

    act(() => {
      mockListeners.forEach((cb) =>
        cb({
          data: {
            event: {
              action: 'deploy',
              severity: 'success',
              description: 'Stale success event',
              metadata: { designId: 'design-1', designName: 'Design 1' },
            },
          },
        }),
      );
    });

    expect(screen.getByTestId('summary').textContent).toBe('Detailed deployment error summary');
    expect(screen.queryByTestId('markdown')).toBeNull();
    expect(openViewScopedToDesignInOperator).not.toHaveBeenCalled();
  });

  it('stays loading until matching server event arrives when perform_deployment resolves', async () => {
    const performDeployment = vi.fn().mockResolvedValue(undefined);

    render(
      <FinishDeploymentStep
        design={{ id: 'design-1' }}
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
              metadata: { designId: 'design-1' },
            },
          },
        }),
      );
    });

    await waitFor(() => expect(screen.queryByTestId('loading')).toBeNull());
    expect(screen.getByTestId('summary').textContent).toBe('Deployment completed');
  });
  it('auto-opens the view when a matching informational deploy event arrives', async () => {
    const performDeployment = vi.fn().mockResolvedValue(undefined);

    render(
      <FinishDeploymentStep
        design={{ id: 'design-1' }}
        perform_deployment={performDeployment}
        deployment_type="deploy"
        autoOpenView={true}
      />,
    );

    await waitFor(() => expect(performDeployment).toHaveBeenCalledTimes(1));

    act(() => {
      mockListeners.forEach((cb) =>
        cb({
          data: {
            event: {
              action: 'deploy',
              severity: 'informational',
              description: 'Deployment completed',
              metadata: { designId: 'design-1', designName: 'Design 1' },
            },
          },
        }),
      );
    });

    await waitFor(() => expect(screen.getByTestId('summary')).toBeTruthy());
    expect(openViewScopedToDesignInOperator).toHaveBeenCalledWith(
      'Design 1',
      'design-1',
      expect.anything(),
    );
  });

  it('matches a server event by actedUpon when metadata carries no design id', async () => {
    const performDeployment = vi.fn().mockResolvedValue(undefined);

    render(
      <FinishDeploymentStep
        design={{ id: 'design-1' }}
        perform_deployment={performDeployment}
        deployment_type="undeploy"
        autoOpenView={false}
      />,
    );

    act(() => {
      mockListeners.forEach((cb) => {
        cb({
          data: {
            event: {
              action: 'undeploy',
              severity: 'success',
              description: 'Other design undeployed',
              actedUpon: 'design-other',
            },
          },
        });
        cb({
          data: {
            event: {
              action: 'undeploy',
              severity: 'success',
              description: 'Undeployment completed',
              actedUpon: 'design-1',
            },
          },
        });
      });
    });

    await waitFor(() => expect(screen.queryByTestId('loading')).toBeNull());
    expect(screen.getByTestId('summary').textContent).toBe('Undeployment completed');
  });
});
