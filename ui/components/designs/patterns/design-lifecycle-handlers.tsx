import React from 'react';
import { DATA_VALIDATOR_EVENTS, ModalBody, PROMPT_VARIANTS } from '@sistent/sistent';
import { createActor, fromTransition } from 'xstate';
import { DoneAll as DoneAllIcon } from '@/assets/icons';
import UndeployIcon from '../../../public/static/img/UndeployIcon';
import DryRunIcon from '@/assets/icons/DryRunIcon';
import CheckIcon from '@/assets/icons/CheckIcon';
import { UnDeployStepper, DeployStepper } from '../lifecycle/DeployStepper';
import { DryRunDesign } from '../lifecycle/DryRun';
import { ValidateDesign } from '../lifecycle/ValidateDesign';
import { DEPLOYMENT_TYPE } from '../lifecycle/common';
import { parseDesignFile } from '../../../utils/utils';
import { designValidatorCommands } from '../../../machines/validator/designValidator';
import { EVENT_TYPES } from '../../../lib/event-types';

const getErrorMessage = (error) => {
  if (!error) return '';
  if (typeof error === 'string') return error;
  if (typeof error?.data === 'string') return error.data;
  return error?.data?.message || error?.error || error?.message || '';
};

const countSchemaValidationErrors = (validationResults) =>
  Object.values(validationResults || {}).reduce((acc, serviceResult) => {
    if (serviceResult?.component?.metadata?.isAnnotation) return acc;
    return acc + (serviceResult?.errors?.length || 0);
  }, 0);

const countDryRunValidationErrors = (validationResults) => {
  if (!Array.isArray(validationResults)) return 0;
  return validationResults
    .filter((entry) => Array.isArray(entry?.errors))
    .reduce((count, entry) => count + entry.errors.length, 0);
};

const createValidationReplyActor = ({ name, actionLabel, countErrors, notify }) => {
  const replyActor = createActor(fromTransition((_, event) => event, null)).start();
  const subscription = replyActor.subscribe((snapshot) => {
    const event = snapshot.context;
    if (!event) return;
    subscription.unsubscribe();
    replyActor.stop();

    if (event.type === DATA_VALIDATOR_EVENTS.DESIGN_VALIDATION_FAILED) {
      const detail = getErrorMessage(event.data?.systemErrors);
      notify?.({
        message: detail
          ? `${actionLabel} failed for "${name}": ${detail}`
          : `${actionLabel} failed for "${name}"`,
        event_type: EVENT_TYPES.ERROR,
      });
      return;
    }

    if (event.type === DATA_VALIDATOR_EVENTS.DESIGN_VALIDATION_DONE) {
      const results = event.data?.validationResults;
      if (typeof results === 'string') {
        notify?.({
          message: `${actionLabel} failed for "${name}": ${results}`,
          event_type: EVENT_TYPES.ERROR,
        });
        return;
      }

      const errorCount = countErrors(results);
      if (errorCount > 0) {
        notify?.({
          message: `${actionLabel} found ${errorCount} error${errorCount === 1 ? '' : 's'} in "${name}"`,
          event_type: EVENT_TYPES.ERROR,
        });
      } else {
        notify?.({
          message: `${actionLabel} passed for "${name}"`,
          event_type: EVENT_TYPES.SUCCESS,
        });
      }
    }
  });
  return replyActor;
};

/**
 * Builds the design-lifecycle modal openers (deploy / undeploy /
 * dryrun / validate) and direct (single-click) action executors.
 *
 * Each returned modal opener preserves the exact behavior of the original
 * inline definitions in MesheryPatterns.tsx — same modal title strings,
 * same icons, same stepper / modal-body wrapping, same arg shapes.
 *
 * Every modal passes canNavigateToErrors={false}: the designs page has no
 * designer listening for TAP_ON_ERROR, so validation and dry-run errors must
 * not look like links. Kanvas Designer renders the same components with the
 * default (true), where each error opens the failing component and property.
 */
export function buildDesignLifecycleHandlers({
  designLifecycleModal,
  designValidationActorRef,
  selectedK8sContexts,
  handleDeploy,
  handleUndeploy,
  notify,
  modalRef,
}) {
  const openDeployModal = (e, pattern_file, name) => {
    const design = parseDesignFile(pattern_file);
    e.stopPropagation();
    designLifecycleModal.openModal({
      title: `Deploy design "${name}"`,
      headerIcon: <DoneAllIcon fill="#fff" height={'2rem'} width={'2rem'} />,
      reactNode: (
        <DeployStepper
          handleClose={designLifecycleModal.closeModal}
          validationMachine={designValidationActorRef}
          canNavigateToErrors={false}
          design={design}
          handleDeploy={handleDeploy}
          deployment_type={DEPLOYMENT_TYPE.DEPLOY}
          selectedK8sContexts={selectedK8sContexts}
        />
      ),
    });
  };

  const openUndeployModal = (e, pattern_file, name) => {
    e.stopPropagation();
    const design = parseDesignFile(pattern_file);
    designLifecycleModal.openModal({
      title: `Undeploy design "${name}"`,
      headerIcon: <UndeployIcon fill="#fff" height={'2rem'} width={'2rem'} />,
      reactNode: (
        <UnDeployStepper
          handleClose={designLifecycleModal.closeModal}
          validationMachine={designValidationActorRef}
          canNavigateToErrors={false}
          design={design}
          handleUndeploy={handleUndeploy}
          deployment_type={DEPLOYMENT_TYPE.UNDEPLOY}
          selectedK8sContexts={selectedK8sContexts}
        />
      ),
    });
  };

  const openDryRunModal = (e, pattern_file, name) => {
    e.stopPropagation();

    const design = parseDesignFile(pattern_file);
    designLifecycleModal.openModal({
      title: `Dryrun design "${name}"`,
      headerIcon: <DryRunIcon fill="#fff" height={'2rem'} width={'2rem'} />,
      reactNode: (
        <ModalBody style={{ minWidth: '30rem', width: 'auto' }}>
          <DryRunDesign
            handleClose={designLifecycleModal.closeModal}
            validationMachine={designValidationActorRef}
            canNavigateToErrors={false}
            design={design}
            deployment_type={DEPLOYMENT_TYPE.DEPLOY}
            selectedK8sContexts={selectedK8sContexts}
          />
        </ModalBody>
      ),
    });
  };

  const openValidateModal = (e, pattern_file, name) => {
    e.stopPropagation();

    const design = parseDesignFile(pattern_file);
    designLifecycleModal.openModal({
      title: `Validate design "${name}"`,
      headerIcon: <CheckIcon fill="#fff" height={'2rem'} width={'2rem'} />,
      reactNode: (
        <ModalBody style={{ minWidth: '30rem', width: 'auto' }}>
          <ValidateDesign
            handleClose={designLifecycleModal.closeModal}
            validationMachine={designValidationActorRef}
            canNavigateToErrors={false}
            design={design}
            deployment_type={DEPLOYMENT_TYPE.DEPLOY}
            selectedK8sContexts={selectedK8sContexts}
          />
        </ModalBody>
      ),
    });
  };

  const executeDirectDeployment = async ({
    e,
    pattern_file,
    name,
    id,
    handler,
    verb,
    progressVerb,
    primaryOption,
    isUndeploy = false,
  }) => {
    e?.stopPropagation?.();
    const design = parseDesignFile(pattern_file);
    if (!design) {
      notify?.({
        message: `Failed to parse design "${name}"`,
        event_type: EVENT_TYPES.ERROR,
      });
      return;
    }
    if (!selectedK8sContexts?.length) {
      notify?.({
        message: `No Kubernetes context selected. Please select at least one context to ${verb} "${name}".`,
        event_type: EVENT_TYPES.ERROR,
      });
      return;
    }
    if (modalRef?.current?.show) {
      const response = await modalRef.current.show({
        title: `${isUndeploy ? 'Undeploy' : 'Deploy'} "${name}"?`,
        subtitle: `Are you sure you want to ${verb} "${name}" ${
          isUndeploy ? 'from' : 'to'
        } the selected Kubernetes context(s)?`,
        variant: isUndeploy ? PROMPT_VARIANTS.DANGER : PROMPT_VARIANTS.INFO,
        primaryOption,
      });
      if (response !== primaryOption) {
        return;
      }
    }
    if (id) {
      design.id = id;
    }

    notify?.({
      message: `${progressVerb} design "${name}"`,
      event_type: EVENT_TYPES.INFO,
    });

    try {
      const result = await handler?.({ design, selectedK8sContexts });
      if (result?.error) {
        const detail = getErrorMessage(result.error);
        notify?.({
          message: detail
            ? `Failed to ${verb} design "${name}": ${detail}`
            : `Failed to ${verb} design "${name}"`,
          event_type: EVENT_TYPES.ERROR,
        });
      }
    } catch (error) {
      const detail = getErrorMessage(error);
      notify?.({
        message: detail
          ? `Failed to ${verb} design "${name}": ${detail}`
          : `Failed to ${verb} design "${name}"`,
        event_type: EVENT_TYPES.ERROR,
      });
    }
  };

  const executeDirectValidation = ({
    e,
    pattern_file,
    name,
    actionLabel,
    infoMessage,
    buildCommand,
    countErrors,
  }) => {
    e?.stopPropagation?.();
    const design = parseDesignFile(pattern_file);
    if (!design) {
      notify?.({
        message: `Failed to parse design "${name}"`,
        event_type: EVENT_TYPES.ERROR,
      });
      return;
    }
    if (!designValidationActorRef?.send) {
      notify?.({
        message: `Validation service is unavailable for "${name}"`,
        event_type: EVENT_TYPES.ERROR,
      });
      return;
    }

    const replyActor = createValidationReplyActor({
      name,
      actionLabel,
      countErrors,
      notify,
    });
    designValidationActorRef.send(buildCommand(design, replyActor));
    notify?.({
      message: infoMessage,
      event_type: EVENT_TYPES.INFO,
    });
  };

  /**
   * Directly deploys a design after checking context selection and light confirmation.
   */
  const directDeploy = (e, pattern_file, name, id) =>
    executeDirectDeployment({
      e,
      pattern_file,
      name,
      id,
      handler: handleDeploy,
      verb: 'deploy',
      progressVerb: 'Deploying',
      primaryOption: 'DEPLOY',
      isUndeploy: false,
    });

  /**
   * Directly undeploys a design after checking context selection and light confirmation.
   */
  const directUndeploy = (e, pattern_file, name, id) =>
    executeDirectDeployment({
      e,
      pattern_file,
      name,
      id,
      handler: handleUndeploy,
      verb: 'undeploy',
      progressVerb: 'Undeploying',
      primaryOption: 'UNDEPLOY',
      isUndeploy: true,
    });

  /**
   * Directly runs a dry-run deployment for a design and notifies the validation result.
   */
  const directDryRun = (e, pattern_file, name) =>
    executeDirectValidation({
      e,
      pattern_file,
      name,
      actionLabel: 'Dry run',
      infoMessage: `Running dry run for design "${name}"`,
      buildCommand: (design, returnAddress) =>
        designValidatorCommands.dryRunDesignDeployment({
          design,
          k8sContexts: selectedK8sContexts,
          returnAddress,
        }),
      countErrors: countDryRunValidationErrors,
    });

  /**
   * Directly runs schema validation for a design and notifies the validation result.
   */
  const directValidate = (e, pattern_file, name) =>
    executeDirectValidation({
      e,
      pattern_file,
      name,
      actionLabel: 'Validation',
      infoMessage: `Validating design "${name}"`,
      buildCommand: (design, returnAddress) =>
        designValidatorCommands.validateDesignSchema({ design, returnAddress }),
      countErrors: countSchemaValidationErrors,
    });

  return {
    openDeployModal,
    openUndeployModal,
    openDryRunModal,
    openValidateModal,
    directDeploy,
    directUndeploy,
    directDryRun,
    directValidate,
  };
}
