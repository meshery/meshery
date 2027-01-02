import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { SistentThemeProvider } from '@sistent/sistent';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const state = vi.hoisted(() => ({
  connections: [] as { metadata: { id: string } }[],
  isDryRunning: false,
  dryRunProps: null as any,
  // The cluster selection each time the dry run step mounts, which is when it runs.
  dryRuns: [] as string[][],
}));

vi.mock('react-redux', () => ({
  useSelector: (selector: any) => selector({ ui: {} }),
}));

vi.mock('@/store/slices/globalEnvironmentContext', () => ({
  selectAllSelectedK8sConnections: () => state.connections,
}));

vi.mock('@/store/slices/events', () => ({ openNotificationCenter: vi.fn() }));

vi.mock('@/store/ProviderStoreWrapper', () => ({
  default: ({ children }: any) => <>{children}</>,
}));

vi.mock('machines/validator/designValidator', () => ({
  useDryRunValidationResults: () => [{ type: 'ComponentError', errors: ['missing namespace'] }],
  useIsValidatingDryRun: () => state.isDryRunning,
}));

vi.mock('./ValidateDesign', () => ({
  ValidateDesign: () => <div data-testid="validate-step" />,
}));

vi.mock('./SelectDeploymentTarget', () => ({
  DeploymentTargetContext: React.createContext({}),
  SelectTargetEnvironments: () => <div data-testid="target-step" />,
}));

vi.mock('./DryRun', () => ({
  getTotalCountOfDeploymentErrors: () => 1,
  DryRunDesign: (props: any) => {
    state.dryRunProps = props;
    React.useEffect(() => {
      state.dryRuns.push(props.selectedK8sContexts);
    }, []);
    return <div data-testid="dry-run-step" />;
  },
}));

vi.mock('./finalizeDeployment', () => ({ FinalizeDeployment: () => null }));
vi.mock('./DeploymentSummary', () => ({ DeploymentSummaryFormatter: () => null }));
vi.mock('../../environments/EnvironmentFormModal', () => ({ default: () => null }));
vi.mock('../../layout/NotificationCenter', () => ({
  NotificationCenterContext: React.createContext({}),
}));
vi.mock('../../layout/NotificationCenter/constants', () => ({ SEVERITY: {} }));
vi.mock('../../layout/NotificationCenter/formatters/design_event_metadata', () => ({
  getDesignEventIdentity: () => ({}),
}));
vi.mock('machines/operationsCenter', () => ({ OPERATION_CENTER_EVENTS: {} }));
vi.mock('@/utils/utils', () => ({ openViewScopedToDesignInOperator: vi.fn() }));
vi.mock('next/router', () => ({ useRouter: () => ({}) }));

import { DryRunStepper } from './DryRunStepper';

const design = { id: 'design-1' };
const next = () => screen.getByTestId('dry-run-stepper-next-btn');

const renderStepper = () => {
  const handleClose = vi.fn();
  const view = render(
    <SistentThemeProvider>
      <DryRunStepper handleClose={handleClose} design={design} validationMachine={{}} />
    </SistentThemeProvider>,
  );
  return { handleClose, ...view };
};

describe('DryRunStepper', () => {
  beforeEach(() => {
    state.connections = [{ metadata: { id: 'cluster-a' } }];
    state.isDryRunning = false;
    state.dryRunProps = null;
    state.dryRuns = [];
  });

  it('does not run a dry run before the user reaches that step', () => {
    renderStepper();
    expect(screen.getByTestId('validate-step')).toBeInTheDocument();
    fireEvent.click(next());
    expect(screen.getByTestId('target-step')).toBeInTheDocument();
    expect(state.dryRunProps).toBeNull();
  });

  it('requires a cluster before moving on to the dry run', () => {
    state.connections = [];
    renderStepper();
    fireEvent.click(next());
    expect(next()).toBeDisabled();
  });

  it('dry runs the design against the selected clusters, then closes', () => {
    state.connections = [{ metadata: { id: 'cluster-a' } }, { metadata: { id: 'cluster-b' } }];
    const { handleClose } = renderStepper();
    fireEvent.click(next());
    fireEvent.click(next());

    expect(state.dryRunProps).toMatchObject({
      design,
      deployment_type: 'deploy',
      includeDependencies: false,
      selectedK8sContexts: ['cluster-a', 'cluster-b'],
    });
    expect(next()).toHaveTextContent('Finish');

    fireEvent.click(next());
    expect(handleClose).toHaveBeenCalled();
  });

  it('offers no deployment options', () => {
    renderStepper();
    fireEvent.click(next());
    fireEvent.click(next());
    expect(screen.queryByText('Include Dependencies')).not.toBeInTheDocument();
    expect(screen.queryByText('Bypass errors and initiate deployment')).not.toBeInTheDocument();
  });

  it('holds Finish while the dry run is in progress', () => {
    state.isDryRunning = true;
    renderStepper();
    fireEvent.click(next());
    fireEvent.click(next());
    expect(next()).toBeDisabled();
  });

  it('re-runs against the new selection after going back and changing clusters', () => {
    renderStepper();
    fireEvent.click(next());
    fireEvent.click(next());
    fireEvent.click(screen.getByTestId('dry-run-stepper-back-btn'));
    expect(screen.getByTestId('target-step')).toBeInTheDocument();

    state.connections = [{ metadata: { id: 'cluster-b' } }];
    fireEvent.click(next());

    expect(state.dryRunProps.selectedK8sContexts).toEqual(['cluster-b']);
    expect(state.dryRuns).toEqual([['cluster-a'], ['cluster-b']]);
  });
});
