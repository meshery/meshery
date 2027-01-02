import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { SistentThemeProvider } from '@sistent/sistent';

const dryRun = vi.hoisted(() => ({ errorCount: 0 }));

// The wizard's steps are tested separately; these tests cover the state the wizard keeps between
// them, with the real Sistent stepper and checkbox.
vi.mock('./ValidateDesign', () => ({ ValidateDesign: () => null }));
vi.mock('./DryRun', () => ({
  DryRunDesign: () => null,
  getTotalCountOfDeploymentErrors: () => dryRun.errorCount,
}));
vi.mock('./SelectDeploymentTarget', () => ({
  DeploymentTargetContext: React.createContext({}),
  SelectTargetEnvironments: () => null,
}));
vi.mock('./finalizeDeployment', () => ({ FinalizeDeployment: () => null }));
vi.mock('./DeploymentSummary', () => ({ DeploymentSummaryFormatter: () => null }));
vi.mock('../../environments/EnvironmentFormModal', () => ({ default: () => null }));
vi.mock('../../layout/NotificationCenter', () => ({
  NotificationCenterContext: React.createContext({}),
}));
vi.mock('@/store/ProviderStoreWrapper', () => ({ default: ({ children }: any) => children }));
vi.mock('@/store/slices/globalEnvironmentContext', () => ({
  selectAllSelectedK8sConnections: () => [{ id: 'connection-1', metadata: { id: 'context-1' } }],
}));
vi.mock('machines/validator/designValidator', () => ({
  useDryRunValidationResults: () => ({}),
  useIsValidatingDryRun: () => false,
}));
vi.mock('machines/operationsCenter', () => ({ OPERATION_CENTER_EVENTS: {} }));
vi.mock('react-redux', () => ({
  useSelector: (selector: any) => selector({ ui: {} }),
}));
vi.mock('@/utils/utils', () => ({
  openViewScopedToDesignInOperator: vi.fn(),
  processDesign: vi.fn(),
}));

import { UpdateDeploymentStepper } from './DeployStepper';

const next = () => screen.getByTestId('deploy-stepper-next-btn');
const back = () => screen.getByTestId('deploy-stepper-back-btn');

const openDryRunStep = () => {
  render(
    <SistentThemeProvider>
      <UpdateDeploymentStepper
        handleClose={vi.fn()}
        deployment_type="deploy"
        handlePerformDeployment={vi.fn()}
        design={{}}
        validationMachine={{}}
      />
    </SistentThemeProvider>,
  );
  fireEvent.click(next());
  fireEvent.click(next());
};

describe('UpdateDeploymentStepper', () => {
  beforeEach(() => {
    dryRun.errorCount = 0;
  });

  it('keeps Include Dependencies checked after returning to the Dry Run step', () => {
    const includeDependencies = () => screen.getByTestId('include-dependencies-checkbox');
    openDryRunStep();
    expect(includeDependencies()).not.toBeChecked();

    fireEvent.click(includeDependencies());
    expect(includeDependencies()).toBeChecked();

    fireEvent.click(back());
    expect(screen.queryByTestId('include-dependencies-checkbox')).not.toBeInTheDocument();
    fireEvent.click(next());
    expect(includeDependencies()).toBeChecked();

    fireEvent.click(includeDependencies());
    expect(includeDependencies()).not.toBeChecked();
  });

  it('allows Next with dry run errors only while the bypass is checked', () => {
    const bypass = () => screen.getByTestId('bypass-dry-run-checkbox');
    dryRun.errorCount = 1;
    openDryRunStep();
    expect(next()).toBeDisabled();

    fireEvent.click(bypass());
    expect(bypass()).toBeChecked();
    expect(next()).toBeEnabled();

    fireEvent.click(bypass());
    expect(bypass()).not.toBeChecked();
    expect(next()).toBeDisabled();
  });
});
