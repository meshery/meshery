import {
  Avatar,
  AvatarGroup,
  CircularProgress,
  FormControl,
  Grid2,
  IconButton,
  MenuItem,
  TextField,
  Toolbar,
  CustomTooltip,
  styled,
} from '@sistent/sistent';
import React, { useEffect, useRef, useState } from 'react';
import AppBarComponent from './styledComponents/AppBar';
import {
  Delete as DeleteIcon,
  Save as SaveIcon,
  ArrowBack,
  SaveAs as SaveAsIcon,
} from '@/assets/icons';
import { NoSsr } from '@sistent/sistent';
import { iconMedium } from '../../../../css/icons.styles';
import { useMeshModelComponents } from '../../../../utils/hooks/useMeshModelComponents';
import { getWebAdress } from '../../../../utils/webApis';
import CodeEditor from '../CodeEditor';
import LazyComponentForm from './LazyComponentForm';
import useDesignLifecycle from './hooks/useDesignLifecycle';
import { useRouter } from 'next/router';
import { useTheme } from '@sistent/sistent';
import { Keys } from '@meshery/schemas/permissions';
import useUnsavedChanges from '@/components/dashboard/useUnsavedChanges';
import UnsavedChangesModal from '@/components/shared/Modal/UnsavedChangesModal';

const ScrollContainer = styled('div')({
  overflowY: 'auto',
  width: '100%',
  height: '58.5vh',
});

export default function DesignConfigurator() {
  const [selectedCategory, setSelectedCategory] = useState('');
  const [selectedModel, setSelectedModel] = useState('');
  const { models, meshmodelComponents, getModelFromCategory, getComponentsFromModel, categories } =
    useMeshModelComponents();

  const theme = useTheme();

  const {
    onSettingsChange,
    designSave,
    designUpdate,
    designYaml,
    designJson,
    designId,
    savedDesignJson,
    hasUnsavedYamlChanges,
    designDelete,
    updateDesignName,
    loadDesign,
    updateDesignData,
  } = useDesignLifecycle();
  const formReference = useRef();
  const {
    showModal: showUnsavedModal,
    confirmNavigation,
    cancelNavigation,
  } = useUnsavedChanges({
    isEditMode: true,
    dashboardLayout: { design: designJson, hasUnsavedYamlChanges },
    savedLayout: { design: savedDesignJson, hasUnsavedYamlChanges: false },
  });

  const saveAndContinue = async () => {
    const saved = designId ? await designUpdate() : await designSave();
    if (saved) {
      confirmNavigation();
    }
  };

  const router = useRouter();
  const { design_id } = router.query;

  useEffect(
    function loadDesignOnMount() {
      if (design_id) {
        loadDesign(design_id);
      }
    },
    [design_id],
  );

  function handleCategoryChange(event: React.ChangeEvent<HTMLInputElement | HTMLTextAreaElement>) {
    const nextCategory = event.target.value;
    if (nextCategory === selectedCategory) {
      return;
    }
    setSelectedCategory(nextCategory);
    setSelectedModel('');
    if (nextCategory) {
      getModelFromCategory(nextCategory);
    }
  }

  function handleModelChange(event) {
    if (event.target.value) {
      getComponentsFromModel(event.target.value);
      setSelectedModel(event.target.value);
    }
  }

  return (
    <NoSsr>
      <CustomTooltip title="Back" placement="right">
        <IconButton onClick={() => router.back()}>
          <ArrowBack />
        </IconButton>
      </CustomTooltip>
      <AppBarComponent position="static" elevation={0} data-testid="design-configurator-app-bar">
        <Toolbar>
          <div style={{ flexGrow: 1 }}>
            {/* Category Selector */}
            <FormControl sx={{ mr: 2 }}>
              <TextField
                select={true}
                SelectProps={{
                  renderValue: (selected) => removeHyphenAndCapitalise(selected),
                  MenuProps: {
                    anchorOrigin: {
                      vertical: 'bottom',
                      horizontal: 'left',
                    },
                    getContentAnchorEl: null,
                  },
                }}
                InputProps={{ disableUnderline: true }}
                id="category-selector"
                data-testid="category-selector"
                label="Select Category"
                value={selectedCategory}
                onChange={handleCategoryChange}
                fullWidth
                variant="standard"
                sx={{ minWidth: 160 }}
              >
                {categories.map((cat) => (
                  <MenuItem data-testid={cat.name} key={cat.name} value={cat.name}>
                    {cat.name}
                  </MenuItem>
                ))}
              </TextField>
            </FormControl>

            {/* Model Selector */}
            {selectedCategory && (
              <FormControl>
                <TextField
                  select={true}
                  SelectProps={{
                    MenuProps: {
                      anchorOrigin: {
                        vertical: 'bottom',
                        horizontal: 'left',
                      },
                      getContentAnchorEl: null,
                    },
                    renderValue: (selected) => removeHyphenAndCapitalise(selected),
                  }}
                  InputProps={{ disableUnderline: true }}
                  id="model-selector"
                  data-testid="model-selector"
                  label="Select Model"
                  value={selectedModel}
                  onChange={handleModelChange}
                  fullWidth
                  variant="standard"
                  sx={{ minWidth: 160 }}
                >
                  {models?.[selectedCategory] ? (
                    models[selectedCategory].map(function renderModels(model, idx) {
                      return (
                        <MenuItem
                          data-testid={`${model.name}`}
                          key={`${model.name}-${idx}`}
                          value={model.name}
                        >
                          {model.displayName}
                        </MenuItem>
                      );
                    })
                  ) : (
                    <RenderModelNull selectedCategory={selectedCategory} models={models} />
                  )}
                </TextField>
              </FormControl>
            )}
          </div>

          {/* Action Toolbar */}
          <TextField
            label="Design Name"
            value={designJson.name}
            onChange={(e) => updateDesignName(e.target.value)}
            variant="standard"
          />

          <CustomTooltip title="Save Design as New File">
            <div>
              <IconButton
                aria-label="Save"
                data-testid="design-configurator-save-design-btn"
                onClick={designSave}
                permissionKey={Keys.CatalogManagementCreateNewDesign}
              >
                <SaveAsIcon style={{ ...iconMedium, fill: theme.palette.icon.default }} />
              </IconButton>
            </div>
          </CustomTooltip>
          {designId && (
            <>
              <CustomTooltip title="Update Design">
                <div>
                  <IconButton
                    aria-label="Update"
                    data-testid="design-configurator-update-design-btn"
                    onClick={designUpdate}
                    permissionKey={Keys.CatalogManagementEditDesign}
                  >
                    <SaveIcon style={iconMedium} />
                  </IconButton>
                </div>
              </CustomTooltip>
              <CustomTooltip title="Delete Design">
                <div>
                  <IconButton
                    aria-label="Delete"
                    data-testid="design-configurator-delete-design-btn"
                    onClick={designDelete}
                    permissionKey={Keys.CatalogManagementDeleteADesign}
                  >
                    <DeleteIcon style={iconMedium} />
                  </IconButton>
                </div>
              </CustomTooltip>
            </>
          )}
        </Toolbar>
      </AppBarComponent>
      <Grid2 container spacing={3} size="grow">
        {meshmodelComponents?.[selectedModel] && (
          <Grid2
            size={{ xs: 12, md: 6 }}
            data-testid="model-component-list"
            sx={{
              height: '100%',
              display: 'flex',
            }}
          >
            <ScrollContainer>
              {meshmodelComponents[selectedModel]?.[0]?.components?.map(
                function ShowRjsfComponentsLazily(trimmedComponent, idx) {
                  const hasInvalidSchema = !!trimmedComponent.metadata?.hasInvalidSchema;
                  return (
                    <LazyComponentForm
                      key={`${trimmedComponent.component.kind}-${idx}`}
                      component={trimmedComponent}
                      onSettingsChange={onSettingsChange(trimmedComponent, formReference)}
                      reference={formReference}
                      disabled={hasInvalidSchema}
                    />
                  );
                },
              )}
            </ScrollContainer>
          </Grid2>
        )}
        <Grid2
          data-testid="design-configurator-code-editor"
          size={{ xs: 12, md: selectedCategory && selectedModel ? 6 : 12 }}
        >
          <CodeEditor
            yaml={designYaml}
            onChange={(_val, _view, update) => {
              updateDesignData({ yamlData: update });
            }}
            saveCodeEditorChanges={(args) => {
              console.log('onSave', args);
            }}
            fullWidth={!(selectedCategory && selectedModel)}
          />
          {designJson?.services && Object.keys(designJson.services).length > 0 && (
            <AvatarGroup
              max={10}
              style={{
                position: 'fixed',
                bottom: 60,
                right: 40,
              }}
            >
              {Object.values(designJson.services).map(
                function renderAvatarFromServices(service, idx) {
                  const metadata = service?.traits?.['meshmodel-metadata'];
                  if (metadata) {
                    const { primaryColor, svgWhite } = metadata;
                    return (
                      <Avatar
                        key={idx}
                        src={`${getWebAdress()}/${svgWhite}`}
                        style={{ background: primaryColor, padding: 6, height: 20, width: 20 }}
                        alt={service.name}
                        title={service.name}
                        data-testid={'service-avatar-' + idx}
                      />
                    );
                  }
                },
              )}
            </AvatarGroup>
          )}
        </Grid2>
      </Grid2>
      <UnsavedChangesModal
        open={showUnsavedModal}
        onClose={cancelNavigation}
        onDiscard={confirmNavigation}
        onSave={saveAndContinue}
        title="Unsaved design changes"
        description="You have unsaved changes to your design. If you leave now, your edits will be lost."
      />
    </NoSsr>
  );
}

function RenderModelNull({ selectedCategory, models }) {
  if (!selectedCategory) {
    return <MenuItem value={undefined}>Select a Category First</MenuItem>;
  }

  if (!models?.[selectedCategory]) {
    return <CircularProgress />;
  }
}

function removeHyphenAndCapitalise(str) {
  if (!str) {
    return '';
  }

  return str
    .split('-')
    .filter((word) => word)
    .map((word) => word[0].toUpperCase() + word.substring(1))
    .join(' ');
}
