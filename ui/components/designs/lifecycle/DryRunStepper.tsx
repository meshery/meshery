import React from 'react';
import { ValidateDesign } from './ValidateDesign';
import {
  ModalBody,
  ModalFooter,
  useStepper,
  CustomizedStepper,
  ModalButtonPrimary,
  ModalButtonSecondary,
  Box,
} from '@sistent/sistent';
import { DEPLOYMENT_TYPE } from './common';
import DryRunIcon from '@/assets/icons/DryRunIcon';
import CheckIcon from '@/assets/icons/CheckIcon';
import { selectAllSelectedK8sConnections } from '@/store/slices/globalEnvironmentContext';
import { useIsValidatingDryRun } from 'machines/validator/designValidator';
import { useSelector } from 'react-redux';
import { EnvironmentIcon } from '@sistent/sistent';
import ProviderStoreWrapper from '@/store/ProviderStoreWrapper';
import { DryRunStep, SelectTargetStep, StepContent, StepWrapper } from './DeployStepper';

// The Dry Run action: the deploy flow's Validate, Identify Environments and Dry
// Run steps, ending there so that nothing can be deployed from it.
const DryRunStepperContent = ({
  handleClose,
  design,
  validationMachine,
  canNavigateToErrors = true,
}) => {
  const isDryRunning = useIsValidatingDryRun(validationMachine);
  const selectedK8sConnections = useSelector(selectAllSelectedK8sConnections);
  const selectedK8sContextIds = selectedK8sConnections.map(
    (k8sConnection) => k8sConnection.metadata.id,
  );

  const dryRunStepper = useStepper({
    steps: [
      {
        component: (
          <StepContent>
            <ValidateDesign
              handleClose={handleClose}
              validationMachine={validationMachine}
              canNavigateToErrors={canNavigateToErrors}
              design={design}
            />
          </StepContent>
        ),
        icon: CheckIcon,
        helpText:
          'Validate the design before the dry run, [learn more](https://docs.meshery.io/guides/infrastructure-management/overview) about the validation process',
        label: 'Validate Design',
      },
      {
        component: (
          <StepContent>
            <SelectTargetStep />
          </StepContent>
        ),
        icon: EnvironmentIcon,
        helpText:
          'Select the environment and cluster to dry run the design against, [learn more](https://docs.meshery.io/guides/infrastructure-management/overview) about the environment selection',
        label: 'Identify Environments',
      },
      {
        component: (
          <StepContent>
            <DryRunStep
              handleClose={handleClose}
              selectedK8sContexts={selectedK8sContextIds}
              design={design}
              validationMachine={validationMachine}
              canNavigateToErrors={canNavigateToErrors}
              deployment_type={DEPLOYMENT_TYPE.DEPLOY}
              includeDependencies={false}
            />
          </StepContent>
        ),
        icon: DryRunIcon,
        helpText:
          'Dry Run simulates the deployment on the selected clusters without changing them, [learn more](https://docs.meshery.io/guides/infrastructure-management/overview) about Dry Run.',
        label: 'Dry Run',
      },
    ],
  });

  const { activeStep } = dryRunStepper;
  const isLastStep = activeStep === dryRunStepper.steps.length - 1;
  // Validation errors do not block, as in the deploy flow; a dry run needs a cluster.
  const canGoNext =
    (activeStep !== 1 || selectedK8sContextIds.length > 0) && !(isLastStep && isDryRunning);

  return (
    <>
      <ModalBody style={{ padding: 0 }}>
        <Box>
          <CustomizedStepper {...dryRunStepper} ContentWrapper={StepWrapper}>
            {dryRunStepper.activeStepComponent}
          </CustomizedStepper>
        </Box>
      </ModalBody>
      <ModalFooter variant="filled" helpText={dryRunStepper.steps[activeStep]?.helpText}>
        <Box style={{ width: '100%', display: 'flex', gap: '1rem', justifyContent: 'end' }}>
          <ModalButtonSecondary
            data-testid="dry-run-stepper-back-btn"
            onClick={dryRunStepper.goBack}
            disabled={!dryRunStepper.canGoBack}
          >
            Back
          </ModalButtonSecondary>
          <ModalButtonPrimary
            data-testid="dry-run-stepper-next-btn"
            disabled={!canGoNext}
            onClick={isLastStep ? handleClose : () => dryRunStepper.handleNext()}
          >
            {isLastStep ? 'Finish' : 'Next'}
          </ModalButtonPrimary>
        </Box>
      </ModalFooter>
    </>
  );
};

// Wrapped for the same reason as DryRunDesign: an embedding host may render it
// under a Redux Provider of its own.
export const DryRunStepper = (props) => (
  <ProviderStoreWrapper>
    <DryRunStepperContent {...props} />
  </ProviderStoreWrapper>
);
