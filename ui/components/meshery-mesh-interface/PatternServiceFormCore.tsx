// import React from 'react';
// @ts-check
import useStateCB from '../../utils/hooks/useStateCB';
import PatternService from './PatternService';
import {
  getPatternAttributeName,
  createPatternFromConfig,
  sanitizeNumericArrayItems,
} from './helpers';
import React, { useEffect, useState } from 'react';
import { scrollToTop } from '../../utils/utils';
import { generateUUID } from '../performance/helper';
import { useNotification } from '../../utils/hooks/useNotification';
import { EVENT_TYPES } from '../../lib/event-types';

function getPayloadSchema(workloadSchema) {
  return {
    type: 'object',
    properties: {
      [getPatternAttributeName(workloadSchema)]: {
        type: 'object',
        properties: { settings: workloadSchema },
      },
    },
  };
}

/**
 * usePatternServiceForm seperates the form logic from its UI representation
 * @param {{
 *  schemaSet: { workload: any, type: string };
 *  onSubmit: Function;
 *  onDelete: Function;
 *  namespace: string;
 *  onChange?: Function
 *  onSettingsChange?: Function;
 *  formData?: Record<String, unknown>
 *  reference?: Record<any, any>;
 * 	children?: Function;
 *  scroll?: Boolean; // If the window should be scrolled to zero after re-rendering
 * }} param0 props for the component
 */
function PatternServiceFormCore_({
  formData,
  schemaSet,
  onSubmit,
  onDelete,
  reference,
  namespace,
  onSettingsChange,
  children,
  scroll = false,
}) {
  const [settings, setSettings, getSettingsRefValue] = useStateCB(
    formData && !!formData.settings ? formData.settings : {},
    onSettingsChange,
  );
  const [update, forceUpdate] = useState(0);
  const [rjsfReferenceKey] = useState(generateUUID());
  const { notify } = useNotification();

  useEffect(() => {
    if (schemaSet.type !== 'addon') {
      child.current = children(...propagatedChildren());
      forceUpdate(update + 1); // updating the state for simulating re-rendering of changed children
      scroll && scrollToTop();
    }
  }, [schemaSet]);

  const child = React.useRef(null);

  // Preserve empty arrays (e.g. a numeric array the user cleared) in both handlers.
  const submitHandler = (val) => {
    try {
      onSubmit?.(
        createPatternFromConfig(
          { [getPatternAttributeName(schemaSet.workload)]: val },
          namespace,
          true,
          getPayloadSchema(schemaSet.workload),
        ),
      );
    } catch (e) {
      console.error('error while submitting form-data', e);
      notify({ message: 'Failed to submit the form', event_type: EVENT_TYPES.ERROR });
    }
  };

  const deleteHandler = (val) => {
    onDelete?.(
      createPatternFromConfig(
        { [getPatternAttributeName(schemaSet.workload)]: val },
        namespace,
        true,
        getPayloadSchema(schemaSet.workload),
      ),
      true,
    );
  };

  const handleSettingsChange = (nextSettings) => {
    // Only arrays whose value changed since the stored settings are sanitized;
    // pre-existing items in untouched arrays are preserved.
    setSettings(sanitizeNumericArrayItems(nextSettings, schemaSet.workload, getSettingsRefValue()));
  };

  const propagatedChildren = () => [
    function (props = {}) {
      return (
        <PatternService
          type="workload"
          formData={settings}
          jsonSchema={schemaSet.workload}
          onChange={handleSettingsChange}
          onSubmit={() => submitHandler({ settings: getSettingsRefValue() })}
          onDelete={() => deleteHandler({ settings: getSettingsRefValue() })}
          {...props}
        />
      );
    },
  ];

  if (reference) {
    if (!reference.current) reference.current = {};

    reference.current.submit = (cb) => submitHandler(cb?.(getSettingsRefValue()));
    reference.current.delete = (cb) => deleteHandler(cb?.(getSettingsRefValue()));
    reference.current.getSettings = () => getSettingsRefValue();
    reference.current.referKey = rjsfReferenceKey;
  }

  // Return cached child -- Prevents rerenders
  if (child.current) return child.current;

  if (schemaSet.type === 'addon') {
    return (child.current = children(
      function (props = {}) {
        return (
          <PatternService
            formData={settings}
            type="workload"
            jsonSchema={schemaSet.workload}
            onChange={handleSettingsChange}
            onSubmit={() => submitHandler({ settings: getSettingsRefValue() })}
            onDelete={() => deleteHandler({ settings: getSettingsRefValue() })}
            {...props}
          />
        );
      },
      () => null,
    ));
  }

  return child.current;
}

const PatternServiceFormCore = (props) => {
  return <PatternServiceFormCore_ {...props} />;
};

export default PatternServiceFormCore;
