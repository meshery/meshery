import { createMachine, fromPromise, sendTo, assign, emit } from 'xstate';
import { getComponentDefinition } from '@/rtk-query/meshModel';
import {
  DATA_VALIDATOR_COMMANDS,
  dataValidatorCommands,
  dataValidatorMachine,
  selectIsValidating,
  selectValidationResults,
} from '@sistent/sistent';
import { useSelector } from '@xstate/react';
import { encodeDesignFile, processDesign } from '@/utils/utils';
import { designsApi } from '@/rtk-query/design';
import { initiateQuery } from '@/rtk-query/utils';

import { componentKey, schemaValidatorMachine } from './schemaValidator';

const DESIGN_VALIDATOR_COMMANDS = {
  VALIDATE_DESIGN_SCHEMA: 'VALIDATE_DESIGN_SCHEMA',
  VALIDATE_DESING_COMPONENT: 'VALIDATE_DESING_COMPONENT',
  DRY_RUN_DESIGN: 'DRY_RUN_DESIGN',
};

export const DESIGN_VALIDATOR_EVENTS = {
  DESIGN_SCHEMA_VALIDATION_DONE: 'DESIGN_SCHEMA_VALIDATION_DONE',
  DESIGN_SCHEMA_VALIDATION_FAILED: 'DESIGN_SCHEMA_VALIDATION_FAILED',
  DESIGN_DRY_RUN_DONE: 'DESIGN_DRY_RUN_DONE',
  DESIGN_DRY_RUN_FAILED: 'DESIGN_DRY_RUN_FAILED',
  TAP_ON_ERROR: 'TAP_ON_ERROR',
};

export const designValidatorCommands = {
  validateDesignSchema: ({ design, returnAddress }) => ({
    type: DESIGN_VALIDATOR_COMMANDS.VALIDATE_DESIGN_SCHEMA,
    returnAddress,
    data: {
      design,
      validationPayloadType: 'design',
    },
  }),
  validateDesignComponent: ({ component, returnAddress }) => ({
    type: DESIGN_VALIDATOR_COMMANDS.VALIDATE_DESING_COMPONENT,
    returnAddress,
    data: {
      component,
      validationPayloadType: 'component',
    },
  }),
  dryRunDesignDeployment: ({ design, k8sContexts, includeDependencies, returnAddress }) => ({
    type: DESIGN_VALIDATOR_COMMANDS.DRY_RUN_DESIGN,
    returnAddress,
    data: { design, k8sContexts, dryRunType: DRY_RUN_TYPE.DEPLOY, includeDependencies },
  }),
  dryRunDesignUnDeployment: ({ design, k8sContexts, includeDependencies, returnAddress }) => ({
    type: DESIGN_VALIDATOR_COMMANDS.DRY_RUN_DESIGN,
    returnAddress,
    data: { design, k8sContexts, dryRunType: DRY_RUN_TYPE.UNDEPLOY, includeDependencies },
  }),
};

export const designValidatorEvents = {
  designSchemaValidated: ({ design, validationResults }) => ({
    type: DESIGN_VALIDATOR_EVENTS.DESIGN_SCHEMA_VALIDATION_DONE,
    data: { design, validationResults },
  }),
  tapOnError: ({ error, type, component }) => ({
    type: DESIGN_VALIDATOR_EVENTS.TAP_ON_ERROR,
    data: { error, type, component },
  }),
};

const DRY_RUN_TYPE = {
  DEPLOY: 'Deploy',
  UNDEPLOY: 'Undeploy',
};

export const formatDryRunResponse = (dryRunResponse) => {
  function getErrors(error) {
    if (error?.Causes) {
      return error.Causes;
    }
    // if causes aren't present use the status
    // status are strings, and causes are objects
    // so they're handled seprately in UI
    if (error?.Status) {
      return [error.Status];
    }
    return [];
  }

  let errorList = [];
  if (dryRunResponse) {
    Object.keys(dryRunResponse).forEach((compName) => {
      const contextsErrors = dryRunResponse?.[compName];

      if (!contextsErrors) {
        return;
      }

      Object.keys(contextsErrors).forEach((contextKey) => {
        const errorAndMeta = contextsErrors[contextKey];

        if (!errorAndMeta.success) {
          errorList.push({
            type: 'ComponentError',
            compName,
            component: errorAndMeta.component,
            contextId: contextKey,
            errors: getErrors(errorAndMeta.error),
          });
        }
      });
    });
  }

  return errorList;
};

const DryRunDesignActor = fromPromise(async ({ input: { validationPayload } }) => {
  const { design, k8sContexts, dryRunType, includeDependencies } = validationPayload;
  // const { pattern_file, pattern_id } = design;
  const dryRunEndpoint =
    dryRunType === DRY_RUN_TYPE.DEPLOY
      ? designsApi.endpoints.deployPattern
      : designsApi.endpoints.undeployPattern;

  const dryRunResults = await initiateQuery(dryRunEndpoint, {
    patternFile: encodeDesignFile(design),
    patternId: design.id,
    skipCRD: !includeDependencies,
    selectedK8sContexts: k8sContexts,
    dryRun: true,
    verify: false,
  });

  const requestErrors = dryRunResults?.error
    ? [
        {
          type: 'RequestError',
          errors: [dryRunResults.error],
        },
      ]
    : [];
  const validationResults = formatDryRunResponse(dryRunResults.data?.dryRunResponse);
  const matrixEntry = dryRunResults.data?.dryRunResponse
    ? [
        {
          type: 'CompatibilityMatrix',
          rawDryRunResponse: dryRunResults.data?.dryRunResponse,
        },
      ]
    : [];
  const resourceCapacityEntry = dryRunResults.data?.resourceCapacity
    ? [
        {
          type: 'ResourceCapacity',
          resourceCapacity: dryRunResults.data?.resourceCapacity,
        },
      ]
    : [];
  return {
    validationResults: [
      ...validationResults,
      ...matrixEntry,
      ...resourceCapacityEntry,
      ...requestErrors,
    ],
  };
});

// dataValidatorMachine ignores a new request while one is in flight, which would
// leave the results for a previous cluster selection on screen. Restarting the
// request instead stops the older actor, so its response is discarded.
const restartableDataValidatorMachine = createMachine(
  {
    ...dataValidatorMachine.config,
    on: {
      [DATA_VALIDATOR_COMMANDS.VALIDATE_DATA]: {
        target: '.validatingData',
        reenter: true,
        actions: ['setValidationPayload', 'setReturnAddress'],
      },
    },
  },
  dataValidatorMachine.implementations,
);

const dryRunValidatorMachine = restartableDataValidatorMachine.provide({
  actors: {
    ValidateActor: DryRunDesignActor,
  },
});

const getAllComponentsDefsInDesign = async (design) => {
  const { components } = processDesign(design);
  const componentDefs = (
    await Promise.allSettled(
      components.map(async (component) =>
        getComponentDefinition(component.component.kind, component.modelReference.name, {
          apiVersion: component.component.version,
          annotations: 'include',
        }),
      ),
    )
  )
    .filter((result) => result.status === 'fulfilled' && result.value)
    .map((result) => result.value);

  const componentStore = componentDefs.reduce((acc, componentDef) => {
    const key = componentKey(componentDef);
    acc[key] = componentDef;
    return acc;
  }, {});

  return componentStore;
};

export const designValidationMachine = createMachine({
  id: 'designValidationMachine',
  initial: 'init',
  context: {},

  // A tap on a listed error is re-emitted for the designer (Kanvas listens with
  // actor.on) in every state, not only idle. ValidateDesign keeps listing the
  // previous results while this machine resolves component definitions for a new
  // request, and Kanvas validates a component on every configuration change, so a
  // tap handled only in idle was silently dropped for the whole fetch.
  on: {
    [DESIGN_VALIDATOR_EVENTS.TAP_ON_ERROR]: {
      actions: [emit(({ event }) => event)],
    },
    // Handled in every state for the same reason: the dry run step can be reached
    // while ValidateDesign's request is still resolving component definitions.
    [DESIGN_VALIDATOR_COMMANDS.DRY_RUN_DESIGN]: {
      actions: sendTo('dryRunValidator', ({ event }) =>
        dataValidatorCommands.validateData({
          validationPayload: event.data,
          returnAddress: event.returnAddress,
        }),
      ),
    },
  },

  states: {
    init: {
      entry: [
        assign({
          schemaValidator: ({ spawn }) =>
            spawn(schemaValidatorMachine, {
              name: 'schemaValidator',
              id: 'schemaValidator',
              syncSnapshot: true,
            }),

          dryRunValidator: ({ spawn }) =>
            spawn(dryRunValidatorMachine, {
              name: 'dryRunValidator',
              id: 'dryRunValidator',
              syncSnapshot: true,
            }),
        }),
      ],
      always: 'idle',
    },

    idle: {
      on: {
        [DESIGN_VALIDATOR_COMMANDS.VALIDATE_DESIGN_SCHEMA]: {
          target: 'validateDesignSchema',
        },
        [DESIGN_VALIDATOR_COMMANDS.VALIDATE_DESING_COMPONENT]: {
          target: 'validateComponentSchema',
        },
      },
    },

    validateComponentSchema: {
      // Validating the whole design covers this component too, and would
      // otherwise be dropped until this lookup finished.
      on: {
        [DESIGN_VALIDATOR_COMMANDS.VALIDATE_DESIGN_SCHEMA]: {
          target: 'validateDesignSchema',
        },
      },
      invoke: {
        input: ({ context, event }) => ({ context, event }),
        src: fromPromise(async ({ input }) => {
          const { component } = input.event.data;

          const def = await getComponentDefinition(
            component.component.kind,
            component.modelReference.name,
            {
              apiVersion: component.component.version,
              annotations: 'include',
            },
          );

          return {
            validationPayload: {
              ...input.event.data,
              componentDef: def,
              validationType: 'schema',
              component: component,
            },
            returnAddress: input.event.returnAddress,
          };
        }),
        onDone: {
          actions: [
            sendTo('schemaValidator', ({ event }) =>
              dataValidatorCommands.validateData(event.output),
            ),
          ],
          target: 'idle',
        },
        onError: {
          target: 'idle',
          actions: ({ event }) =>
            console.error('error while relaying validateComponentSchema', event),
        },
      },
    },

    validateDesignSchema: {
      // A newer request replaces the pending one, which may be for another design.
      on: {
        [DESIGN_VALIDATOR_COMMANDS.VALIDATE_DESIGN_SCHEMA]: {
          target: 'validateDesignSchema',
          reenter: true,
        },
      },
      invoke: {
        input: ({ context, event }) => ({ context, event }),
        src: fromPromise(async ({ input }) => {
          const { event } = input;
          const def = await getAllComponentsDefsInDesign(event.data.design);
          return {
            validationPayload: {
              ...event.data,
              validationType: 'schema',
              componentDefs: def,
            },
            returnAddress: event.returnAddress,
          };
        }),

        onDone: {
          actions: [
            sendTo('schemaValidator', ({ event }) =>
              dataValidatorCommands.validateData(event.output),
            ),
          ],
          target: 'idle',
        },
        onError: {
          target: 'idle',
          actions: ({ event }) => console.error('error while relaying validateDesignSchema', event),
        },
      },
    },
  },
});

export const selectValidator = (state, validator) => {
  try {
    return state.context?.[validator] || null;
  } catch (error) {
    console.warn('Error accessing validator from state context:', error);
    return null;
  }
};

const useSelectValidator = (validationMachine, validatorName, selector) => {
  const validator = useSelector(validationMachine, (s) => selectValidator(s, validatorName));
  const data = useSelector(validator, (state) => {
    // If validator is null/undefined, return null instead of crashing
    if (!validator || !state) return null;
    try {
      return selector(state);
    } catch (error) {
      console.warn('Error calling selector on validator state:', error);
      return null;
    }
  });

  // Return data only if validator exists
  return validator ? data : null;
};

export const useDesignSchemaValidationResults = (validationMachine) =>
  useSelectValidator(validationMachine, 'schemaValidator', selectValidationResults);

export const useDryRunValidationResults = (validationMachine) =>
  useSelectValidator(validationMachine, 'dryRunValidator', selectValidationResults);

export const selectComponentValidationResults = (state, componentId) => {
  const schemaValidatorActor = selectValidator(state, 'schemaValidator');
  if (!schemaValidatorActor) {
    return null;
  }

  try {
    const designValidationResults = selectValidationResults(schemaValidatorActor.getSnapshot());
    if (!designValidationResults) return null;
    const componentResults = Object.values(designValidationResults).find(
      (result) => result?.component?.traits?.meshmap?.id === componentId,
    );
    return componentResults;
  } catch (error) {
    console.warn('Error getting component validation results:', error);
    return null;
  }
};

export const selectComponentDryRunResults = (state, componentName) => {
  const dryRunValidatorActor = selectValidator(state, 'dryRunValidator');
  if (!dryRunValidatorActor) {
    return null;
  }

  try {
    const designValidationResults = selectValidationResults(dryRunValidatorActor.getSnapshot());
    return designValidationResults?.find((result) => result.compName === componentName);
  } catch (error) {
    console.warn('Error getting component dry run results:', error);
    return null;
  }
};

export const useIsValidatingDesign = (validationMachine, validatorName) => {
  const validator = useSelector(validationMachine, (s) => selectValidator(s, validatorName));
  const isValidating = useSelector(validator, (state) => {
    // If validator is null/undefined, return false instead of crashing
    if (!validator || !state) return false;
    try {
      return selectIsValidating(state);
    } catch (error) {
      console.warn('Error checking validation state:', error);
      return false;
    }
  });

  // Return isValidating only if validator exists, otherwise false
  return validator ? isValidating : false;
};

export const useIsValidatingDesignSchema = (validationMachine) =>
  useIsValidatingDesign(validationMachine, 'schemaValidator');
export const useIsValidatingDryRun = (validationMachine) =>
  useIsValidatingDesign(validationMachine, 'dryRunValidator');

export const useDryRunRawResponse = (validationMachine) => {
  const results = useDryRunValidationResults(validationMachine);
  if (!Array.isArray(results)) return null;
  const matrixEntry = results.find((r) => r?.type === 'CompatibilityMatrix');
  return matrixEntry?.rawDryRunResponse || null;
};

export const useDryRunResourceCapacity = (validationMachine) => {
  const results = useDryRunValidationResults(validationMachine);
  if (!Array.isArray(results)) return null;
  const capacityEntry = results.find((r) => r?.type === 'ResourceCapacity');
  return capacityEntry?.resourceCapacity || null;
};
