import React, { useState, useEffect, useContext, useCallback, useRef } from 'react';
import { ValidateDesign } from './ValidateDesign';
import { DryRunDesign, getTotalCountOfDeploymentErrors } from './DryRun';
import {
  ModalBody,
  ModalFooter,
  useStepper,
  CustomizedStepper,
  ModalButtonPrimary,
  ModalButtonSecondary,
  Box,
  Button,
  Typography,
  BasicMarkdown,
} from '@sistent/sistent';
import { CheckBoxField, DEPLOYMENT_TYPE, Loading } from './common';
import DryRunIcon from '@/assets/icons/DryRunIcon';
import { DeploymentSelectorIcon } from '@/assets/icons/DeploymentSelectorIcon';
import CheckIcon from '@/assets/icons/CheckIcon';
import { DeploymentTargetContext, SelectTargetEnvironments } from './SelectDeploymentTarget';
import { FinalizeDeployment } from './finalizeDeployment';
import { selectAllSelectedK8sConnections } from '@/store/slices/globalEnvironmentContext';
import {
  useDryRunValidationResults,
  useIsValidatingDryRun,
} from 'machines/validator/designValidator';
import { useSelector, useDispatch } from 'react-redux';
import { styled } from '@sistent/sistent';
import { useTheme } from '@sistent/sistent';
import { EnvironmentIcon } from '@sistent/sistent';
import { NotificationCenterContext } from '../../layout/NotificationCenter';
import { openNotificationCenter } from '@/store/slices/events';
import { getLoginRedirectUrl } from '../../../lib/data-fetch';
import { OPERATION_CENTER_EVENTS } from 'machines/operationsCenter';
import { capitalize } from 'lodash';
import FinishFlagIcon from '@/assets/icons/FinishFlagIcon';
import { DeploymentSummaryFormatter } from './DeploymentSummary';
import { SEVERITY } from '../../layout/NotificationCenter/constants';
import { getDesignEventIdentity } from '../../layout/NotificationCenter/formatters/design_event_metadata';
import EnvironmentModal from '../../environments/EnvironmentFormModal';
import { openViewScopedToDesignInOperator } from '@/utils/utils';
import { formatApiError, hasMeshkitError } from '@/utils/helpers/meshkitError';
import { useRouter } from 'next/router';
import ProviderStoreWrapper from '@/store/ProviderStoreWrapper';

export const DEPLOYMENT_EVENT_TIMEOUT_MS = 90000;

// An event's createdAt is stamped by the server's clock while an attempt's
// start time comes from the browser's, so an event is treated as stale only
// when it predates the attempt by more than this allowance for clock skew.
export const EVENT_CLOCK_SKEW_TOLERANCE_MS = 2000;

// isStaleDeploymentEvent reports whether a server event was created before the
// deployment attempt that started at attemptStartedAt, such as the late event
// of an earlier attempt that arrives after Retry. An event without a parseable
// createdAt is never treated as stale.
export const isStaleDeploymentEvent = (event: any, attemptStartedAt: number) => {
  const createdAt = Date.parse(event?.createdAt);
  return Number.isFinite(createdAt) && createdAt < attemptStartedAt - EVENT_CLOCK_SKEW_TOLERANCE_MS;
};

export const ValidateContent = {
  btnText: 'Next',
  cancel: true,
};

export const StepWrapper = styled(Box)({
  padding: 0,
  overflowY: 'auto',
});

export const StepContent = styled('div', {
  // shouldForwardProp: (prop) => prop !== 'backgroundColor',
})(({ theme, backgroundColor }) => ({
  paddingInline: theme.spacing(4),
  paddingBlock: theme.spacing(2),
  backgroundColor: backgroundColor || theme.palette.background.default,
}));

export const FinishDeploymentStep = ({
  design,
  perform_deployment,
  deployment_type,
  autoOpenView,
}) => {
  const { operationsCenterActorRef } = useContext(NotificationCenterContext);
  const dispatch = useDispatch();
  const router = useRouter();

  const [isDeploying, setIsDeploying] = useState(true);
  const [deployEvent, setDeployEvent] = useState<any>(null);
  const [deployError, setDeployError] = useState<any>(null);
  const [isTimedOut, setIsTimedOut] = useState(false);

  const isMountedRef = useRef(true);
  const sentRef = useRef(false);
  // pendingRef is true while the request has succeeded and the step waits for
  // the server event. Only that wait is timed: a request may legitimately take
  // longer than DEPLOYMENT_EVENT_TIMEOUT_MS, and its outcome is still reported.
  const pendingRef = useRef(false);
  const eventReceivedRef = useRef(false);
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const performRef = useRef(perform_deployment);
  // When the current attempt started; events created before it belong to an
  // earlier attempt and are ignored. It stays 0 on the first attempt, which has
  // no earlier attempt to confuse, so a server clock running behind the
  // browser's cannot make the step drop its own event.
  const attemptStartedAtRef = useRef(0);
  const hasAttemptedRef = useRef(false);
  // Once the current attempt's request has failed, only an Error event may
  // replace the request error; any other event would hide Retry.
  const hasDeployErrorRef = useRef(false);

  const startTimer = useCallback(() => {
    if (timerRef.current) clearTimeout(timerRef.current);
    timerRef.current = setTimeout(() => {
      pendingRef.current = false;
      if (isMountedRef.current) {
        setIsTimedOut(true);
        setIsDeploying(false);
      }
    }, DEPLOYMENT_EVENT_TIMEOUT_MS);
  }, []);

  const sendDeploymentRequest = useCallback(async () => {
    attemptStartedAtRef.current = hasAttemptedRef.current ? Date.now() : 0;
    hasAttemptedRef.current = true;
    setIsDeploying(true);
    setDeployError(null);
    setDeployEvent(null);
    setIsTimedOut(false);
    hasDeployErrorRef.current = false;
    pendingRef.current = false;
    eventReceivedRef.current = false;
    if (timerRef.current) clearTimeout(timerRef.current);

    try {
      await performRef.current();
    } catch (err: any) {
      if (!isMountedRef.current) return;
      hasDeployErrorRef.current = true;
      setIsDeploying(false);
      setIsTimedOut(false);
      const d = err?.data;
      const msg =
        typeof err === 'string'
          ? err
          : typeof err?.status === 'string'
            ? ''
            : typeof d?.message === 'string'
              ? d.message
              : typeof d?.error === 'string'
                ? d.error
                : typeof d === 'string'
                  ? d
                  : typeof err?.message === 'string'
                    ? err.message
                    : '';
      const s = err?.originalStatus ?? err?.status;
      const status = typeof s === 'number' ? s : undefined;
      // Only a 401 means the session expired. A 403 is a signed-in user who
      // lacks permission, so it is reported like any other HTTP error.
      setDeployError({
        status,
        isAuthError: status === 401,
        message: msg,
        // A MeshKit error carries its own title, remediation and code.
        meshkitError: hasMeshkitError(err) ? err : undefined,
      });
      return;
    }

    // The event can arrive before the response; then there is nothing to wait for.
    if (eventReceivedRef.current) return;
    pendingRef.current = true;
    if (isMountedRef.current) startTimer();
  }, [startTimer]);

  useEffect(() => {
    performRef.current = perform_deployment;
  }, [perform_deployment]);

  useEffect(() => {
    isMountedRef.current = true;
    if (!sentRef.current) {
      sentRef.current = true;
      sendDeploymentRequest();
    } else if (pendingRef.current) {
      startTimer();
    }

    return () => {
      isMountedRef.current = false;
      if (timerRef.current) clearTimeout(timerRef.current);
    };
  }, [sendDeploymentRequest, startTimer]);

  useEffect(() => {
    if (!operationsCenterActorRef?.on) return;

    const subscription = operationsCenterActorRef.on(
      OPERATION_CENTER_EVENTS.EVENT_RECEIVED_FROM_SERVER,
      (event: any) => {
        if (!isMountedRef.current) return;
        const serverEvent = event?.data?.event;
        if (!serverEvent) return;

        const { designId: eventDesignId, designName } = getDesignEventIdentity(
          serverEvent.metadata,
        );
        // Without a design id no event can be attributed to this deployment.
        const matchesDesign =
          Boolean(design?.id) &&
          (serverEvent.actedUpon === design.id || eventDesignId === design.id);
        const matchesSeverity =
          !hasDeployErrorRef.current || serverEvent.severity === SEVERITY.ERROR;

        if (
          matchesDesign &&
          matchesSeverity &&
          serverEvent.action === deployment_type &&
          !isStaleDeploymentEvent(serverEvent, attemptStartedAtRef.current)
        ) {
          eventReceivedRef.current = true;
          pendingRef.current = false;
          if (timerRef.current) clearTimeout(timerRef.current);
          setIsDeploying(false);
          setIsTimedOut(false);
          setDeployEvent(serverEvent);

          // A fully successful deploy is reported as Informational.
          if (
            autoOpenView &&
            deployment_type === DEPLOYMENT_TYPE.DEPLOY &&
            (serverEvent.severity === SEVERITY.INFO || serverEvent.severity === SEVERITY.SUCCESS)
          ) {
            openViewScopedToDesignInOperator(
              designName ?? design.name,
              eventDesignId ?? design.id,
              router,
            );
          }
        }
      },
    );

    return () => subscription?.unsubscribe?.();
  }, [operationsCenterActorRef, design?.id, deployment_type, autoOpenView, router]);

  const progressMessage = `${capitalize(deployment_type)}ing  design`;

  if (deployEvent && (!deployError || deployEvent.severity === SEVERITY.ERROR)) {
    // A failed request's Error event explains the failure; Retry stays available.
    if (deployError && !deployError.isAuthError) {
      return (
        <Box display="flex" flexDirection="column" gap={2} alignItems="flex-start">
          <DeploymentSummaryFormatter event={deployEvent} />
          <Button variant="contained" color="primary" onClick={sendDeploymentRequest}>
            Retry
          </Button>
        </Box>
      );
    }
    return <DeploymentSummaryFormatter event={deployEvent} />;
  }

  if (isDeploying) {
    return <Loading message={progressMessage} />;
  }

  if (deployError || isTimedOut) {
    let errorText = isTimedOut
      ? 'Deployment status unknown. Check the notification center or cluster for details.'
      : deployError?.isAuthError
        ? 'Your session has expired. Please log in again.'
        : typeof deployError?.status === 'number'
          ? `Error ${deployError.status}: ${deployError.message || 'An unexpected error occurred.'}`
          : deployError?.message ||
            'A network error occurred. Please check your connection and try again.';
    if (!isTimedOut && !deployError?.isAuthError && deployError?.meshkitError) {
      const fallback = `Failed to ${deployment_type} design`;
      try {
        ({ message: errorText } = formatApiError(deployError.meshkitError, fallback));
      } catch {
        errorText = fallback;
      }
    }

    const handleAction = isTimedOut
      ? () => dispatch(openNotificationCenter({}))
      : deployError?.isAuthError
        ? () => {
            window.location.href = getLoginRedirectUrl();
          }
        : sendDeploymentRequest;

    return (
      <Box display="flex" flexDirection="column" gap={2} alignItems="flex-start">
        {isTimedOut ? (
          <Typography variant="h6">{errorText}</Typography>
        ) : (
          <Box color="error.main">
            <Typography variant="h6" color="error">
              Error {deployment_type}ing design
            </Typography>
            <BasicMarkdown content={errorText} />
          </Box>
        )}
        <Button variant="contained" color="primary" onClick={handleAction}>
          {isTimedOut ? 'Open Notification Center' : deployError?.isAuthError ? 'Log In' : 'Retry'}
        </Button>
      </Box>
    );
  }

  return null;
};

export const SelectTargetStep = () => {
  const { organization } = useSelector((state) => state.ui);
  const { connectionMetadataState } = useSelector((state) => state.ui);
  const { controllerState: meshsyncControllerState } = useSelector((state) => state.ui);

  const [isEnvrionmentModalOpen, setIsEnvrionmentModalOpen] = useState(false);
  return (
    <DeploymentTargetContext.Provider
      value={{ connectionMetadataState, meshsyncControllerState, organization }}
    >
      <SelectTargetEnvironments setIsEnvrionmentModalOpen={setIsEnvrionmentModalOpen} />
      <EnvironmentModal
        isOpenModal={isEnvrionmentModalOpen}
        setIsOpenModal={setIsEnvrionmentModalOpen}
      />
    </DeploymentTargetContext.Provider>
  );
};

export const DryRunStep = ({
  handleClose,
  bypassDryRun,
  setBypassDryRun,
  dryRunErrors,
  deployment_type,
  selectedK8sContexts,
  design,
  validationMachine,
  canNavigateToErrors,
  includeDependencies,
  setIncludeDependencies,
}) => {
  const bypassValidation = bypassDryRun || false;
  const toggleBypassValidation = () => setBypassDryRun(!bypassDryRun);
  const toggleIncludeDependencies = () => setIncludeDependencies(!includeDependencies);

  return (
    <Box>
      <DryRunDesign
        handleClose={handleClose}
        selectedK8sContexts={selectedK8sContexts}
        includeDependencies={includeDependencies}
        design={design}
        validationMachine={validationMachine}
        canNavigateToErrors={canNavigateToErrors}
        deployment_type={deployment_type}
      />

      {setBypassDryRun && getTotalCountOfDeploymentErrors(dryRunErrors) > 0 && (
        <CheckBoxField
          label="Bypass errors and initiate deployment"
          checked={bypassValidation}
          onChange={toggleBypassValidation}
          data-testid="bypass-dry-run"
        />
      )}

      {setIncludeDependencies && (
        <CheckBoxField
          label="Include Dependencies"
          checked={includeDependencies}
          helpText="Deploys Custom Resource Definitions (CRDs) and operators based on the source from which a particular component was registered, [learn more](https://docs.meshery.io/guides/infrastructure-management/overview#auto-deployment-of-crds-and-operators) about auto deployment of dependencies"
          onChange={toggleIncludeDependencies}
          data-testid="include-dependencies"
        />
      )}
    </Box>
  );
};

// Component to handle the deployment process ie. deploy, undeploy and update ( as all have similar steps)
// canNavigateToErrors: see ValidateDesign. True by default for Kanvas Designer;
// Meshery UI pages, which have no designer to navigate into, pass false.
export const UpdateDeploymentStepper = ({
  handleClose,
  deployment_type,
  handlePerformDeployment,
  design,
  validationMachine,
  canNavigateToErrors = true,
}) => {
  const [includeDependencies, setIncludeDependencies] = useState(false);
  const [bypassDryRunAcknowledgement, setBypassDryRunAcknowledgement] = useState<{
    targetKey: string;
    acknowledged: boolean;
  } | null>(null);
  const [openInOperator, setOpenInOperator] = useState(false);

  const dryRunErrors = useDryRunValidationResults(validationMachine);
  const totalDryRunErrors = getTotalCountOfDeploymentErrors(dryRunErrors);
  const isDryRunning = useIsValidatingDryRun(validationMachine);
  const theme = useTheme();

  const selectedK8sConnections = useSelector(selectAllSelectedK8sConnections);

  const selectedDeployableK8scontextIds = selectedK8sConnections.map(
    (k8sConnection) => k8sConnection.metadata.id,
  );

  // The selector returns a new array on every render. Only a change in the
  // set of target clusters invalidates the user's acknowledgement.
  const targetKey = JSON.stringify([...new Set(selectedDeployableK8scontextIds)].sort());
  if (bypassDryRunAcknowledgement?.targetKey !== targetKey) {
    setBypassDryRunAcknowledgement({ targetKey, acknowledged: false });
  }
  const bypassDryRun =
    bypassDryRunAcknowledgement?.targetKey === targetKey &&
    bypassDryRunAcknowledgement.acknowledged;
  const setBypassDryRun = (acknowledged: boolean) =>
    setBypassDryRunAcknowledgement({ targetKey, acknowledged });

  const FinalizeBackgroundColor = theme.palette?.background?.blur.light;
  const actionFunction = () =>
    handlePerformDeployment({
      design,
      selectedK8sContexts: selectedDeployableK8scontextIds,
    });
  const deployStepper = useStepper({
    steps: [
      {
        component: (
          <StepContent>
            <ValidateDesign
              data-testid="validate-design-step"
              handleClose={handleClose}
              validationMachine={validationMachine}
              canNavigateToErrors={canNavigateToErrors}
              design={design}
            />
          </StepContent>
        ),
        icon: CheckIcon,
        helpText: `Validate the design before deploying, [learn more](https://docs.meshery.io/guides/infrastructure-management/overview) about the validation process`,
        label: 'Validate Design',
      },
      {
        component: (
          <StepContent>
            {' '}
            <SelectTargetStep handleClose={handleClose} />{' '}
          </StepContent>
        ),
        helpText:
          'Select the environment  and cluster to deploy the design, [learn more](https://docs.meshery.io/guides/infrastructure-management/overview)  about the environment selection',
        icon: EnvironmentIcon,
        label: 'Identify Environments',
      },
      {
        component: (
          <StepContent>
            <DryRunStep
              key={targetKey}
              selectedK8sContexts={selectedDeployableK8scontextIds}
              design={design}
              validationMachine={validationMachine}
              canNavigateToErrors={canNavigateToErrors}
              handleClose={handleClose}
              deployment_type={deployment_type}
              includeDependencies={includeDependencies}
              setIncludeDependencies={setIncludeDependencies}
              bypassDryRun={bypassDryRun}
              setBypassDryRun={setBypassDryRun}
              dryRunErrors={dryRunErrors}
            />
          </StepContent>
        ),
        helpText:
          'Dry Run is a simulation of the deployment process, it helps to identify potential errors before the actual deployment ,\
          [learn more](https://docs.meshery.io/guides/infrastructure-management/overview ) about Dry Run.',
        label: 'Dry Run',
        icon: DryRunIcon,
      },
      {
        component: (
          <StepContent backgroundColor={FinalizeBackgroundColor}>
            <FinalizeDeployment
              design={design}
              deployment_type={deployment_type}
              openInVisualizer={openInOperator}
              setOpenInVisualizer={setOpenInOperator}
            />
          </StepContent>
        ),
        helpText:
          'Finalize the deployment process and overview the configuration for your deployment.\
          [Learn more](https://docs.meshery.io/guides/infrastructure-management/overview) about the deployment process.',
        label: 'Finalize Deployment',
        icon: DeploymentSelectorIcon,
      },
      {
        component: (
          <StepContent>
            <FinishDeploymentStep
              design={design}
              deployment_type={deployment_type}
              perform_deployment={actionFunction}
              autoOpenView={openInOperator}
            />{' '}
          </StepContent>
        ),
        helpText:
          'Receipt of your deployment,includes the deployment status of components within the design and error logs. [Learn more](https://docs.meshery.io/guides/infrastructure-management/overview) about the deployment process.',
        label: 'Finsh',
        icon: FinishFlagIcon,
      },
    ],
  });

  const transitionConfig = {
    0: {
      canGoNext: () => true,
      nextButtonText: 'Next',
      nextAction: () => deployStepper.handleNext(),
    },
    1: {
      canGoNext: () => selectedK8sConnections.length > 0,
      nextButtonText: 'Next',
      nextAction: () => deployStepper.handleNext(),
    },
    2: {
      canGoNext: () => !isDryRunning && (totalDryRunErrors === 0 || bypassDryRun),
      nextButtonText: 'Next',
      nextAction: () => deployStepper.handleNext(),
    },
    3: {
      canGoNext: () => true,
      nextButtonText: capitalize(deployment_type),
      nextAction: () => {
        deployStepper.handleNext();
      },
    },
    4: {
      canGoNext: () => true,
      nextButtonText: 'Finish',
      nextAction: handleClose,
    },
  };

  const canGoNext = transitionConfig[deployStepper.activeStep].canGoNext();
  const nextButtonText = transitionConfig[deployStepper.activeStep].nextButtonText;

  return (
    <>
      <ModalBody style={{ padding: 0 }}>
        <Box>
          <CustomizedStepper {...deployStepper} ContentWrapper={StepWrapper}>
            {deployStepper.activeStepComponent}
          </CustomizedStepper>
        </Box>
      </ModalBody>
      <ModalFooter
        variant="filled"
        helpText={
          deployStepper.steps[deployStepper.activeStep]?.helpText ||
          `${deployment_type} the current design`
        }
      >
        <Box style={{ width: '100%', display: 'flex', gap: '1rem', justifyContent: 'end' }}>
          <ModalButtonSecondary
            data-testid="deploy-stepper-back-btn"
            onClick={deployStepper.goBack}
            disabled={!deployStepper.canGoBack}
          >
            Back
          </ModalButtonSecondary>
          <ModalButtonPrimary
            data-testid="deploy-stepper-next-btn"
            disabled={!canGoNext}
            onClick={transitionConfig[deployStepper.activeStep].nextAction}
          >
            {nextButtonText}
          </ModalButtonPrimary>
        </Box>
      </ModalFooter>
    </>
  );
};

export const DeployStepper = ({
  handleClose,
  design,
  validationMachine,
  handleDeploy,
  canNavigateToErrors = true,
}) => (
  <ProviderStoreWrapper>
    <UpdateDeploymentStepper
      handleClose={handleClose}
      design={design}
      handlePerformDeployment={handleDeploy}
      validationMachine={validationMachine}
      canNavigateToErrors={canNavigateToErrors}
      deployment_type={DEPLOYMENT_TYPE.DEPLOY}
    />
  </ProviderStoreWrapper>
);

export const UnDeployStepper = ({
  handleClose,
  design,
  handleUndeploy,
  validationMachine,
  canNavigateToErrors = true,
}) => (
  <ProviderStoreWrapper>
    <UpdateDeploymentStepper
      handleClose={handleClose}
      design={design}
      handlePerformDeployment={handleUndeploy}
      validationMachine={validationMachine}
      canNavigateToErrors={canNavigateToErrors}
      deployment_type={DEPLOYMENT_TYPE.UNDEPLOY}
    />
  </ProviderStoreWrapper>
);
