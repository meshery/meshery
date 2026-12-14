import React from 'react';
import {
  ModalFooter,
  useStepper,
  CustomizedStepper,
  ModalBody,
  Box,
  TextField,
  ModalButtonSecondary,
  ModalButtonPrimary,
  Typography,
  FormControl,
  Grid2,
  MenuItem,
} from '@sistent/sistent';
import { GlobalStyles } from '@/theme';
import { styled, DescriptionIcon, CodeIcon } from '@sistent/sistent';
import { RelationshipDefinitionV1Beta2OpenApiSchema } from '@meshery/schemas';
import {
  Link as LinkIcon,
  FilterAlt as FilterAltIcon,
  SaveAlt as SaveAltIcon,
} from '@/assets/icons';
import { downloadFileFromContent } from '@/utils/fileDownloader';
import RJSFWrapper from '../meshery-mesh-interface/PatternService/RJSF_wrapper';
import cloneDeep from 'lodash/cloneDeep';
import omit from 'lodash/omit';
import { useMeshModelComponents } from '@/utils/hooks/useMeshModelComponents';
import pick from 'lodash/pick';
import validator from '@/utils/rjsfValidator';
import SelectorsForm from './SelectorsForm';
import { modelOptionLabel, relationshipModelReference } from './relationshipModel';

const StyledSummaryBox = styled(Box)(({ theme }) => ({
  backgroundColor: theme.palette.background.blur?.heavy,
  padding: '1rem',
  borderRadius: '8px',
  marginBottom: '1rem',
}));
const StyledDocsRedirectLink = styled('a')(({ theme }) => ({
  color: theme.palette.background.brand.default,
  textDecoration: 'underline',
}));

const relationshipSchema =
  RelationshipDefinitionV1Beta2OpenApiSchema.components.schemas.RelationshipDefinition;
const editorSchema = cloneDeep(relationshipSchema);
const editableProperties = omit(editorSchema.properties, [
  'capabilities',
  'schemaVersion',
  'selectors',
  'model',
  'model_id',
]);
const propertiesSchema = {
  ...editorSchema,
  properties: editableProperties,
  required: editorSchema.required.filter((field) => field in editableProperties),
};
const propertyNames = Object.keys(editableProperties);

const RelationshipFormStepper = React.memo(({ handleClose }) => {
  // -> added zIndex so dropdown appears above the modal (mui default zIndex:1300)
  const globalStyles = (
    <GlobalStyles
      styles={{
        '.react-select__menu': {
          zIndex: 1500,
        },
        '.MuiAutocomplete-popper': {
          zIndex: 1500,
        },
        '.MuiPopover-root': {
          zIndex: 1500,
        },
        '.MuiMenu-paper': {
          zIndex: 1500,
        },
      }}
    />
  );

  const [relationshipName, setRelationshipName] = React.useState('');
  const [formData, setFormData] = React.useState<Record<string, any>>({
    schemaVersion: 'relationships.meshery.io/v1beta2',
  });
  const [jsonOutput, setJsonOutput] = React.useState('');
  const [validationMessages, setValidationMessages] = React.useState<string[]>([]);

  const [selectedCategory, setSelectedCategory] = React.useState(null);
  const selectedModel = formData.model;
  const catalog = useMeshModelComponents({ groupVersions: false });
  const { models, getModelFromCategory, categories } = catalog;

  const updateDocument = (edit: React.SetStateAction<typeof formData>) => {
    setValidationMessages([]);
    setFormData(edit);
  };

  const handleFormChange = (data) => {
    updateDocument((previous) => ({
      ...omit(previous, propertyNames),
      ...pick(data, propertyNames),
    }));
  };

  const handleDownload = () => {
    downloadFileFromContent(jsonOutput, `${relationshipName}.json`, 'application/json');
  };

  const handleCategoryChange = (event) => {
    setSelectedCategory(event.target.value);
    getModelFromCategory(event.target.value);
    updateDocument((previous) => omit(previous, 'model'));
  };

  const handleModelChange = (event) => {
    const record = models[selectedCategory]?.find((model) => model.id === event.target.value);
    if (record) {
      const reference = relationshipModelReference(record);
      updateDocument((previous) => ({ ...previous, model: reference }));
    }
  };

  const relationshipStepper = useStepper({
    steps: [
      {
        component: (
          <div>
            <Box sx={{ display: 'flex', alignItems: 'center', mb: 2 }}>
              <Typography>
                Please enter a unique <strong>Relationship Name</strong> for your relationship
                definition.
              </Typography>
            </Box>
            <Grid2 container spacing={2} size="grow">
              <Grid2 size={{ xs: 12 }}>
                <FormControl fullWidth>
                  <TextField
                    required
                    id="relationship-name"
                    label="Relationship File Name"
                    placeholder="my-relationship"
                    helperText="A unique name for your relationship's file using lowercase letters and hyphens"
                    error={
                      relationshipName.length > 0 &&
                      !/^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/.test(relationshipName)
                    }
                    value={relationshipName}
                    onChange={(e) => setRelationshipName(e.target.value)}
                    variant="outlined"
                  />
                </FormControl>
              </Grid2>

              <Grid2 size={{ xs: 12 }}>
                <Typography variant="subtitle1" mt={2} mb={1}>
                  Select Model Category and Type
                </Typography>
              </Grid2>

              <Grid2 size={{ xs: 12, sm: 6 }}>
                <FormControl fullWidth>
                  <TextField
                    select={true}
                    SelectProps={{
                      MenuProps: {
                        anchorOrigin: {
                          vertical: 'bottom',
                          horizontal: 'left',
                        },
                        style: { zIndex: 1500 },
                        getContentAnchorEl: null,
                      },
                      renderValue: (selected) => {
                        if (!selected || selected.length === 0) {
                          return <em>Select Category</em>;
                        }
                        return selected;
                      },
                      displayEmpty: true,
                    }}
                    id="category-selector"
                    value={selectedCategory || ''}
                    onChange={handleCategoryChange}
                    fullWidth
                    variant="outlined"
                    helperText="Select a model category"
                  >
                    <MenuItem value="" disabled>
                      <em>Select Category</em>
                    </MenuItem>
                    {categories.map((cat) => (
                      <MenuItem key={cat.name} value={cat.name}>
                        {cat.name}
                      </MenuItem>
                    ))}
                  </TextField>
                </FormControl>
              </Grid2>

              <Grid2 size={{ xs: 12, sm: 6 }}>
                <FormControl fullWidth>
                  <TextField
                    select={true}
                    disabled={!selectedCategory}
                    SelectProps={{
                      MenuProps: {
                        anchorOrigin: {
                          vertical: 'bottom',
                          horizontal: 'left',
                        },
                        style: { zIndex: 1500 },
                        getContentAnchorEl: null,
                      },
                      renderValue: () =>
                        selectedModel ? modelOptionLabel(selectedModel) : <em>Select Model</em>,
                      displayEmpty: true,
                    }}
                    id="model-selector"
                    value={selectedModel?.id || ''}
                    onChange={handleModelChange}
                    fullWidth
                    variant="outlined"
                    helperText="Select a model type"
                  >
                    <MenuItem value="" disabled>
                      <em>Select Model</em>
                    </MenuItem>
                    {models?.[selectedCategory]?.map((model) => (
                      <MenuItem key={model.id} value={model.id}>
                        {modelOptionLabel(model)}
                      </MenuItem>
                    ))}
                  </TextField>
                </FormControl>
              </Grid2>
            </Grid2>
          </div>
        ),
        icon: DescriptionIcon,
        label: 'Basic Details',
        helpText: (
          <>
            <p>
              Learn more about{' '}
              <StyledDocsRedirectLink
                href="https://docs.meshery.io/concepts/logical/relationships"
                target="_blank"
                rel="noopener noreferrer"
              >
                Meshery Relationships
              </StyledDocsRedirectLink>
              .
            </p>
          </>
        ),
      },
      {
        component: (
          <div>
            <Box sx={{ display: 'flex', alignItems: 'center' }}>
              <Typography>Define your relationship properties using the form below.</Typography>
            </Box>

            {selectedModel && (
              <Box sx={{ mb: 3, mt: 2 }}>
                <Typography variant="subtitle1" mb={1}>
                  Selected Model: <strong>{modelOptionLabel(selectedModel)}</strong>
                </Typography>
              </Box>
            )}

            <Box>
              <RJSFWrapper
                jsonSchema={propertiesSchema}
                formData={pick(formData, propertyNames)}
                onChange={handleFormChange}
                debounceChanges={false}
                experimental_defaultFormStateBehavior={{ emptyObjectFields: 'skipEmptyDefaults' }}
                className="relationship-form-wrapper"
                liveValidate={false}
                focusOnFirstError={false}
              />
            </Box>
          </div>
        ),
        icon: LinkIcon,
        label: 'Relationship Properties',
        helpText: (
          <>
            <p>Fill out the required fields to properly define your relationship.</p>
          </>
        ),
      },
      {
        component: (
          <div>
            <SelectorsForm
              catalog={catalog}
              selectorsSchema={editorSchema.properties.selectors}
              formData={formData}
              onChange={updateDocument}
            />
            {validationMessages.length > 0 && (
              <div role="alert">
                <ul>
                  {validationMessages.map((message, index) => (
                    <li key={index}>{message}</li>
                  ))}
                </ul>
              </div>
            )}
          </div>
        ),
        icon: FilterAltIcon,
        label: 'Selectors',
        helpText: (
          <>
            <p>selectors help control which components can be connected.</p>
          </>
        ),
      },
      {
        component: (
          <div>
            <Box sx={{ display: 'flex', alignItems: 'center', mb: 2 }}>
              <Typography>Review the JSON output for your relationship definition.</Typography>
            </Box>
            <StyledSummaryBox>
              <pre
                style={{
                  whiteSpace: 'pre-wrap',
                  maxHeight: '400px',
                  overflowX: 'auto',
                  padding: '4px',
                  borderRadius: '4px',
                  scrollbarWidth: 'none',
                  '&::-webkit-scrollbar': {
                    display: 'none',
                  },
                }}
              >
                {jsonOutput}
              </pre>
            </StyledSummaryBox>
            <Box sx={{ mt: 2, display: 'flex', justifyContent: 'center' }}>
              <ModalButtonPrimary onClick={handleDownload} startIcon={<SaveAltIcon />}>
                Download JSON
              </ModalButtonPrimary>
            </Box>
          </div>
        ),
        icon: CodeIcon,
        label: 'JSON Preview',
        helpText: (
          <>
            <ul>
              <li>
                <strong>Preview JSON:</strong> Review the generated JSON for your relationship
                definition.
              </li>
              <li>
                <strong>Download:</strong> Click &quot;Download JSON&quot; to save the relationship
                file on your computer
              </li>
            </ul>
          </>
        ),
      },
    ],
  });

  const transitionConfig = {
    0: {
      canGoNext: () =>
        relationshipName &&
        /^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/.test(relationshipName) &&
        selectedCategory &&
        selectedModel,
      nextButtonText: 'Next',
      nextAction: () => relationshipStepper.handleNext(),
    },
    1: {
      canGoNext: () => true,
      nextButtonText: 'Next',
      nextAction: () => relationshipStepper.handleNext(),
    },
    2: {
      canGoNext: () => true,
      nextButtonText: 'Next',
      nextAction: () => {
        const { errors } = validator.validateFormData(formData, relationshipSchema);
        const messages = errors.map(({ property, message }) => `${property} ${message}`);
        const group = formData.selectors?.[0];
        for (const side of ['allow', 'deny']) {
          for (const direction of ['from', 'to']) {
            group?.[side]?.[direction]?.forEach((selector, index) => {
              if (!selector.kind?.trim()) {
                messages.push(
                  `${side} ${direction} row ${index + 1}: enter a kind (or * for any kind) or remove the row.`,
                );
              }
            });
          }
        }
        if (messages.length) {
          setValidationMessages(messages);
          return;
        }
        setJsonOutput(JSON.stringify(formData, null, 2));
        relationshipStepper.handleNext();
      },
    },
    3: {
      canGoNext: () => true,
      nextButtonText: 'Finish',
      nextAction: handleClose,
    },
  };

  const canGoNext = transitionConfig[relationshipStepper.activeStep].canGoNext();
  const nextButtonText = transitionConfig[relationshipStepper.activeStep].nextButtonText;

  return (
    <>
      {globalStyles}
      <ModalBody>
        <CustomizedStepper {...relationshipStepper}>
          {relationshipStepper.activeStepComponent}
        </CustomizedStepper>
      </ModalBody>
      <ModalFooter
        variant="filled"
        helpText={relationshipStepper.steps[relationshipStepper.activeStep]?.helpText || ``}
      >
        <Box style={{ width: '100%', display: 'flex', gap: '1rem', justifyContent: 'end' }}>
          <ModalButtonSecondary
            onClick={relationshipStepper.goBack}
            disabled={!relationshipStepper.canGoBack}
          >
            Back
          </ModalButtonSecondary>
          <ModalButtonPrimary
            disabled={!canGoNext}
            onClick={transitionConfig[relationshipStepper.activeStep].nextAction}
            data-testid={`RelationshipStepper-Button-${nextButtonText}`}
          >
            {nextButtonText}
          </ModalButtonPrimary>
        </Box>
      </ModalFooter>
    </>
  );
});

RelationshipFormStepper.displayName = 'RelationshipFormStepper';

export default RelationshipFormStepper;
