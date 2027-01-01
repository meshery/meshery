import React, { useRef, useEffect } from 'react';
import { List, ListItemText, ListItemIcon, Typography, Collapse } from '@sistent/sistent';
import { ExpandLess, ExpandMore } from '@/assets/icons';
import { useState } from 'react';
import { ComponentIcon, DEPLOYMENT_TYPE, Loading, processDesign } from './common';
import {
  designValidatorCommands,
  designValidatorEvents,
  useDryRunRawResponse,
  useDryRunResourceCapacity,
  useDryRunValidationResults,
  useIsValidatingDryRun,
} from '../../../machines/validator/designValidator';
import { ErrorIcon, Box, Button, ButtonGroup } from '@sistent/sistent';
import { useTheme } from '@/theme';
import { useSelector } from 'react-redux';
import { selectAllSelectedK8sConnections } from '@/store/slices/globalEnvironmentContext';
import ProviderStoreWrapper from '@/store/ProviderStoreWrapper';
import { CrossClusterCompatibilityAnalysis } from './CrossClusterCompatibilityAnalysis';
import { ResourceCapacity } from './ResourceCapacity';
import { FormatStructuredData } from '../../data-formatter';
import {
  DryRunComponentLabel,
  DryRunComponentStyled,
  DryRunErrorContainer,
  DryRunSignleError,
  DryRunRootListStyled,
  ValidationSubHeader,
} from './styles';

function breakCapitalizedWords(input) {
  // Use regular expression to split capitalized words
  // into separate words with space in between
  return input.replace(/([a-z])([A-Z])/g, '$1 $2');
}

/**
 *
 * @param {Array} errors
 * @returns
 */
export function getTotalCountOfDeploymentErrors(errors) {
  if (!errors || !Array.isArray(errors)) {
    return 0;
  }

  return errors
    .filter((entry) => Array.isArray(entry?.errors))
    .reduce((preCount, currEle) => preCount + currEle.errors.length, 0);
}

// fieldPath is "<componentName>.settings.<path>", or "<componentName>.<field>" for metadata
// such as name and labels.
function getFieldPathString(fieldPath, componentName) {
  const componentPrefix = `${componentName}.`;
  if (!fieldPath?.startsWith(componentPrefix)) {
    return '';
  }

  return fieldPath
    .slice(componentPrefix.length)
    .replace(/^settings\./, '')
    .split('.')
    .join(' > ');
}

// errors - [{type, fieldPath, message}]
// 'component' refers to MeshModel Component
// 'componentName' is assumed to be unique
// Like ValidateDesign, each error deep-links into the designer through
// TAP_ON_ERROR when canNavigateToErrors is set; otherwise it is plain text.
const ExpandableComponentErrors = ({
  errors,
  component,
  componentName,
  validationMachine,
  canNavigateToErrors,
  // the component the dry run was opened for, from its error badge: Kanvas passes
  // currentComponentId, older callers currentComponentName
  currentComponentId,
  currentComponentName,
}) => {
  const componentIcon = component ? `/${component?.styles?.svgWhite}` : null;

  const isCurrentComponent =
    (Boolean(currentComponentId) && component?.id === currentComponentId) ||
    (Boolean(currentComponentName) && componentName === currentComponentName);
  const [isComponentAccordionOpen, setIsComponentAccordionOpen] = useState(isCurrentComponent);
  const currentComponentErrorRef = useRef(null);
  const isNavigable = Boolean(canNavigateToErrors && validationMachine);

  const navigateToError = (error) => {
    validationMachine.send(
      designValidatorEvents.tapOnError({
        error,
        type: 'dryRun',
        component: component,
      }),
    );
  };

  useEffect(() => {
    // 👇 Will scroll smoothly to the top of component
    if (currentComponentErrorRef.current) {
      currentComponentErrorRef.current.scrollIntoView({ behavior: 'smooth' });
    }
  }, [currentComponentErrorRef]);
  const theme = useTheme();

  if (!componentName) return null;

  if (!errors.length) return null;

  const navigationProps = (error) =>
    isNavigable
      ? {
          role: 'button',
          tabIndex: 0,
          onClick: () => navigateToError(error),
          onKeyDown: (event) => {
            if (event.key === 'Enter' || event.key === ' ') {
              event.preventDefault();
              navigateToError(error);
            }
          },
        }
      : {};

  return (
    <DryRunComponentStyled
      aria-labelledby="nested-list-subheader"
      ref={isCurrentComponent ? currentComponentErrorRef : null}
    >
      <DryRunComponentLabel button onClick={() => setIsComponentAccordionOpen((p) => !p)}>
        {componentIcon && <ComponentIcon iconSrc={componentIcon} />}
        <ListItemText primary={componentName} />({errors.length})
        {isComponentAccordionOpen ? <ExpandLess /> : <ExpandMore />}
      </DryRunComponentLabel>

      <Collapse
        in={isComponentAccordionOpen}
        timeout="auto"
        unmountOnExit
        style={{ height: '100%', border: `solid 2px ${theme.palette.background.error.default}` }}
      >
        <List style={{ height: '100%' }}>
          {errors?.length > 0 &&
            errors?.map((err, index) => (
              <DryRunErrorContainer
                disablePadding
                key={index}
                clickable={isNavigable}
                data-testid="dry-run-error"
                {...navigationProps(err)}
              >
                <ListItemIcon>
                  {' '}
                  <ErrorIcon
                    height="24px"
                    width="24px"
                    bangFill="#fff"
                    fill={theme.palette.error.dark}
                  />{' '}
                </ListItemIcon>

                {typeof err === 'string' ? (
                  <DryRunSignleError
                    disableTypography
                    primary={
                      <Typography variant="subtitle2" disablePadding>
                        {err}
                      </Typography>
                    }
                    disablePadding
                  ></DryRunSignleError>
                ) : (
                  <div
                    style={{
                      display: 'flex',
                      padding: '0.5rem',
                      flexDirection: 'column',
                    }}
                  >
                    <Typography
                      variant="subtitle2"
                      disablePadding
                      style={{ fontWeight: 'bold', marginBottom: '0.25rem' }}
                    >
                      {breakCapitalizedWords(err.Type || '')}:{' '}
                      {getFieldPathString(err.FieldPath, componentName)}
                    </Typography>

                    <Typography variant="subtitle2" disablePadding>
                      {err.Message}
                    </Typography>
                  </div>
                )}
              </DryRunErrorContainer>
            ))}
        </List>
      </Collapse>
    </DryRunComponentStyled>
  );
};

export const FormatDryRunResponse = ({
  dryRunErrors,
  configurableComponentsCount,
  annotationComponentsCount,
  validationMachine,
  canNavigateToErrors = false,
  currentComponentId = undefined,
  currentComponentName = undefined,
}) => {
  const actualErrors = Array.isArray(dryRunErrors)
    ? dryRunErrors.filter((error) => error?.type !== 'CompatibilityMatrix')
    : [];
  const totalDryRunErrors = getTotalCountOfDeploymentErrors(actualErrors);
  const theme = useTheme();
  const canShowComponentCount =
    annotationComponentsCount !== undefined && annotationComponentsCount !== undefined;

  const dryRunRequestErrors = actualErrors
    .filter((error) => error.type === 'RequestError')
    .flatMap((error) => error?.errors || []);
  const componentErrors = actualErrors.filter((error) => error.type === 'ComponentError');

  return (
    <DryRunRootListStyled
      aria-labelledby="nested-list-subheader"
      subheader={
        <ValidationSubHeader disableSticky="true" component="div" id="nested-list-subheader">
          {canShowComponentCount && (
            <Typography variant="h6" disablePadding style={{ color: theme.palette.text.default }}>
              {configurableComponentsCount} component{configurableComponentsCount > 1 ? 's' : ''}{' '}
              and {annotationComponentsCount} annotations
            </Typography>
          )}
          <Typography
            data-testid="dry-run-summary-errors"
            variant="h6"
            disablePadding
            style={{
              color: `${
                totalDryRunErrors > 0 ? theme.palette.error.dark : theme.palette.success.main
              }`,
            }}
          >
            {`${totalDryRunErrors} error(s)`}
          </Typography>
        </ValidationSubHeader>
      }
    >
      <div style={{ padding: '1rem' }}> </div>
      {dryRunRequestErrors?.map((error, index) => (
        <FormatStructuredData key={index} data={error?.data || error?.error} />
      ))}

      {totalDryRunErrors > 0 ? (
        componentErrors?.map((err) => (
          <ExpandableComponentErrors
            key={`${err.compName}`}
            component={err.component}
            componentName={err.compName}
            validationMachine={validationMachine}
            canNavigateToErrors={canNavigateToErrors}
            currentComponentId={currentComponentId}
            currentComponentName={currentComponentName}
            errors={err.errors}
          />
        ))
      ) : (
        <Typography
          data-testid="dry-run-summary-success"
          variant="h6"
          align="center"
          disablePadding
        >
          No deployment errors.
        </Typography>
      )}
    </DryRunRootListStyled>
  );
};

const DryRunComponent = (props) => {
  const {
    design,
    validationMachine,
    canNavigateToErrors,
    currentComponentId,
    currentComponentName,
    selectedK8sContexts,
    deployment_type,
    includeDependencies,
    onContinueDeployment,
  } = props;

  const dryRunErrors = useDryRunValidationResults(validationMachine);
  const rawDryRunResponse = useDryRunRawResponse(validationMachine);
  const rawResourceCapacity = useDryRunResourceCapacity(validationMachine);
  const isLoading = useIsValidatingDryRun(validationMachine);
  const { configurableComponents, annotationComponents } = processDesign(design);
  const selectedK8sConnections = useSelector(selectAllSelectedK8sConnections);

  const [viewMode, setViewMode] = useState<'matrix' | 'list' | 'capacity'>('matrix');
  const [selectedClusterId, setSelectedClusterId] = useState<string>('');

  const effectiveViewMode: 'matrix' | 'list' | 'capacity' = (() => {
    if (viewMode === 'list') {
      return 'list';
    }
    if (viewMode === 'capacity') {
      if (rawResourceCapacity) return 'capacity';
      if (rawDryRunResponse) return 'matrix';
      return 'list';
    }
    if (rawDryRunResponse) return 'matrix';
    if (rawResourceCapacity) return 'capacity';
    return 'list';
  })();

  const handleReRun = () => {
    const dryRunCommand =
      deployment_type == DEPLOYMENT_TYPE.DEPLOY
        ? designValidatorCommands.dryRunDesignDeployment
        : designValidatorCommands.dryRunDesignUnDeployment;
    validationMachine.send(
      dryRunCommand({
        design,
        k8sContexts: selectedK8sContexts,
        includeDependencies,
      }),
    );
  };

  useEffect(() => {
    handleReRun();
  }, [includeDependencies]);

  if (isLoading) {
    return <Loading message="Performing a dry run" />;
  }

  if (!dryRunErrors) {
    return null;
  }

  if (typeof dryRunErrors === 'string') {
    return (
      <div>
        <Typography variant="caption" style={{ display: 'block', margin: 8 }}>
          {dryRunErrors}
        </Typography>
      </div>
    );
  }

  return (
    <Box sx={{ width: '100%', display: 'flex', flexDirection: 'column', gap: 1 }}>
      {(rawDryRunResponse || rawResourceCapacity) && (
        <Box sx={{ display: 'flex', justifyContent: 'flex-end', mb: 1 }}>
          <ButtonGroup size="small" variant="outlined">
            {rawResourceCapacity && (
              <Button
                variant={effectiveViewMode === 'capacity' ? 'contained' : 'outlined'}
                onClick={() => setViewMode('capacity')}
                data-testid="toggle-view-capacity"
              >
                Resource Capacity
              </Button>
            )}
            {rawDryRunResponse && (
              <Button
                variant={effectiveViewMode === 'matrix' ? 'contained' : 'outlined'}
                onClick={() => setViewMode('matrix')}
                data-testid="toggle-view-matrix"
              >
                Compatibility Matrix
              </Button>
            )}
            <Button
              variant={effectiveViewMode === 'list' ? 'contained' : 'outlined'}
              onClick={() => setViewMode('list')}
              data-testid="toggle-view-list"
            >
              List View
            </Button>
          </ButtonGroup>
        </Box>
      )}

      {effectiveViewMode === 'capacity' && rawResourceCapacity ? (
        <ResourceCapacity
          resourceCapacity={rawResourceCapacity}
          selectedClusterId={selectedClusterId}
          onSelectCluster={setSelectedClusterId}
          onRefresh={handleReRun}
          onContinueDeployment={onContinueDeployment}
          isLoading={isLoading}
        />
      ) : effectiveViewMode === 'matrix' && rawDryRunResponse ? (
        <CrossClusterCompatibilityAnalysis
          dryRunResponse={rawDryRunResponse}
          design={design}
          selectedK8sConnections={selectedK8sConnections}
          selectedK8sContexts={selectedK8sContexts}
          onReRunAnalysis={handleReRun}
          isReRunning={isLoading}
        />
      ) : (
        <FormatDryRunResponse
          dryRunErrors={dryRunErrors}
          annotationComponentsCount={annotationComponents.length}
          configurableComponentsCount={configurableComponents.length}
          validationMachine={validationMachine}
          canNavigateToErrors={canNavigateToErrors}
          currentComponentId={currentComponentId}
          currentComponentName={currentComponentName}
        />
      )}
    </Box>
  );
};

// canNavigateToErrors: see ValidateDesign. True by default for Kanvas Designer;
// Meshery UI pages, which have no designer to navigate into, pass false.
export const DryRunDesign = ({
  handleClose,
  currentComponentId = undefined,
  currentComponentName = undefined,
  design,
  validationMachine,
  canNavigateToErrors = true,
  selectedK8sContexts,
  deployment_type,
  includeDependencies,
  onContinueDeployment = undefined,
}) => {
  if (!design) {
    return null;
  }

  // Wrapped so the component always reads Meshery's store, even when an embedding
  // host (e.g. the Kanvas designer extension) renders it under a different Redux
  // Provider whose store has no globalEnvironmentContext slice.
  return (
    <ProviderStoreWrapper>
      <DryRunComponent
        design={design}
        includeDependencies={includeDependencies}
        validationMachine={validationMachine}
        canNavigateToErrors={canNavigateToErrors}
        deployment_type={deployment_type}
        handleClose={handleClose}
        selectedK8sContexts={selectedK8sContexts}
        currentComponentId={currentComponentId}
        currentComponentName={currentComponentName}
        onContinueDeployment={onContinueDeployment}
      />
    </ProviderStoreWrapper>
  );
};
