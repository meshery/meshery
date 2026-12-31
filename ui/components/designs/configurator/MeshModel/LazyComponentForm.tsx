import {
  Accordion,
  AccordionDetails,
  AccordionSummary,
  CircularProgress,
  ExpandMoreIcon,
  styled,
  Typography,
} from '@sistent/sistent';
import { isEmpty } from 'lodash';
import React from 'react';
import { versionScope } from '../../../../utils/hooks/useMeshModelComponents';
import ApiVersionInfo from './ApiVersionInfo';
import { getMeshModelComponent } from '../../../../api/meshmodel';
import { iconMedium } from '../../../../css/icons.styles';
import PatternServiceForm from '../../../meshery-mesh-interface/PatternServiceForm';
import { useNotification } from '../../../../utils/hooks/useNotification';
import { EVENT_TYPES } from '../../../../lib/event-types';

const noVersions: readonly string[] = [];

export const AccordionRoot = styled('div')({
  width: '100%',
  marginBottom: 8,
});

export const Heading = styled(Typography)(({ theme }) => ({
  fontSize: theme.typography.pxToRem(15),
  fontWeight: theme.typography.fontWeightRegular,
}));

/**
 *
 * @param {{
 * component: Types.ComponentDefinition
 * }} param0
 * @returns
 */
export default function LazyComponentForm({
  component,
  disabled = false,
  versions = noVersions,
  wildcard = false,
  ...otherprops
}) {
  const apiVersion = component.apiVersion || component.component?.version;
  const key = JSON.stringify([component.id, versionScope(component), apiVersion]);
  return (
    <ComponentForm
      key={key}
      component={component}
      apiVersion={apiVersion}
      disabled={disabled}
      versions={versions}
      wildcard={wildcard}
      otherprops={otherprops}
    />
  );
}

function ComponentForm({ component, apiVersion, disabled, versions, wildcard, otherprops }) {
  const [expanded, setExpanded] = React.useState(false);
  const [schemaSet, setSchemaSet] = React.useState({});
  // Each form has its own reference, so with several forms open, an edit or a delete
  // reaches the component this form added and not the one rendered last.
  const formReference = React.useRef(undefined);
  const { onSettingsChange, onDelete, ...formProps } = otherprops;
  const { notify } = useNotification();

  function handleDelete() {
    onDelete?.(formReference.current?.referKey);
    // Collapsing unmounts the form. Left open, its next edit would add the component back.
    setExpanded(false);
  }

  async function expand(state) {
    if (!state) {
      setExpanded(false);
      return;
    }

    setExpanded(true);
    const {
      component: { kind },
      model,
    } = component;
    const {
      name: modelName,
      model: { version },
    } = model;
    try {
      if (isEmpty(schemaSet)) {
        const res = await getMeshModelComponent(modelName, kind, version, apiVersion);
        if (res?.components?.[0]) {
          const rawSchema = res.components[0].component?.schema;
          let parsedSchema = {};
          if (typeof rawSchema === 'string') {
            parsedSchema = rawSchema.trim() ? JSON.parse(rawSchema) : {};
          } else if (rawSchema && typeof rawSchema === 'object' && !Array.isArray(rawSchema)) {
            parsedSchema = { ...rawSchema };
          }
          if (!parsedSchema || typeof parsedSchema !== 'object' || Array.isArray(parsedSchema)) {
            parsedSchema = {};
          }
          if (
            !parsedSchema.properties ||
            typeof parsedSchema.properties !== 'object' ||
            Array.isArray(parsedSchema.properties)
          ) {
            parsedSchema.properties = {};
          } else {
            parsedSchema.properties = { ...parsedSchema.properties };
          }
          if (!parsedSchema.type) {
            parsedSchema.type = 'object';
          }
          setSchemaSet({
            workload: parsedSchema,
          });
        } else {
          throw new Error('found null in component definition');
        }
      }
    } catch (error) {
      notify({
        message: `error getting schema: ${error?.message}`,
        event_type: EVENT_TYPES.ERROR,
        details: error.toString(),
      });
    }
  }
  return (
    <AccordionRoot>
      <Accordion elevation={0} expanded={expanded} onChange={() => !disabled && expand(!expanded)}>
        <AccordionSummary expandIcon={<ExpandMoreIcon style={iconMedium} />}>
          <Heading>
            {component.displayName}{' '}
            {disabled && <em style={{ opacity: 0.5 }}>(contains invalid schema)</em>}
          </Heading>
        </AccordionSummary>
        <LazyAccordionDetails expanded={expanded}>
          <ApiVersionInfo
            key={String(wildcard)}
            selected={apiVersion}
            versions={versions}
            wildcard={wildcard}
          />
          {isEmpty(schemaSet) ? (
            <CircularProgress />
          ) : (
            <PatternServiceForm
              formData={{}}
              color={component?.styles?.primaryColor}
              {...formProps}
              onSettingsChange={onSettingsChange?.(component, formReference)}
              onDelete={handleDelete}
              reference={formReference}
              schemaSet={schemaSet}
            />
          )}
        </LazyAccordionDetails>
      </Accordion>
    </AccordionRoot>
  );
}

function LazyAccordionDetails(props) {
  if (!props.expanded) return <AccordionDetails />;

  // @ts-ignore // LEE: This behavior is more like what we need - https://codesandbox.io/s/upbeat-tesla-uchsb?file=/src/MyAccordion.js
  return <AccordionDetails>{props.children}</AccordionDetails>;
}
