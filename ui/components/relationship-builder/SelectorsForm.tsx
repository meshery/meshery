import React from 'react';
import {
  Accordion,
  AccordionDetails,
  AccordionSummary,
  Box,
  ExpandMoreIcon,
  FormControl,
  Grid2,
  MenuItem,
  ModalButtonPrimary,
  ModalButtonSecondary,
  Tab,
  Tabs,
  TextField,
  Typography,
} from '@sistent/sistent';
import RJSFWrapper from '../meshery-mesh-interface/PatternService/RJSF_wrapper';
import cloneDeep from 'lodash/cloneDeep';
import { modelOptionLabel, relationshipModelReference } from './relationshipModel';
import omit from 'lodash/omit';
import pick from 'lodash/pick';
import mapValues from 'lodash/mapValues';
import uniqueId from 'lodash/uniqueId';
import { produce } from 'immer';

const directions = (side) => ({ from: side?.from ?? [], to: side?.to ?? [] });
const newEditor = () => ({ key: uniqueId('selector-'), expanded: false, category: '' });
const groupEditors = (group) =>
  mapValues(group, (side) => mapValues(side, (rows) => rows.map(newEditor)));

const SelectorsForm = ({ selectorsSchema, formData, onChange, catalog }) => {
  const [tabValue, setTabValue] = React.useState(0);
  const group = formData.selectors?.[0];
  const selectorsData = { allow: directions(group?.allow), deny: directions(group?.deny) };
  const [editorState, setEditorState] = React.useState(() => ({
    group,
    rows: groupEditors(selectorsData),
  }));
  let editors = editorState.rows;
  if (editorState.group !== group) {
    editors = groupEditors(selectorsData);
    setEditorState({ group, rows: editors });
  }
  const editGroup = (edit, rows = editors) => {
    const next = cloneDeep(selectorsData);
    edit(next);
    setEditorState({ group: next, rows });
    onChange((document) => ({ ...document, selectors: [next] }));
  };
  const matchSchema = React.useMemo(
    () => ({
      type: 'object',
      properties: omit(selectorsSchema.items.properties.allow.properties.from.items.properties, [
        'kind',
        'model',
      ]),
    }),
    [selectorsSchema],
  );

  const { models, categories, getModelFromCategory } = catalog;
  const editRows = (type, direction, edit) =>
    produce(editors, (draft) => {
      edit(draft[type][direction]);
    });

  const handleCategoryChange = (type, direction, index, event) => {
    const category = event.target.value;
    const editors = editRows(type, direction, (rows) => {
      rows[index].category = category;
    });
    editGroup((group) => {
      delete group[type][direction][index].model;
    }, editors);
    getModelFromCategory(category);
  };

  const handleModelChange = (type, direction, index, category, event) => {
    const record = models[category]?.find((model) => model.id === event.target.value);
    if (record)
      updateSelector(type, direction, index, { model: relationshipModelReference(record) });
  };

  const addSelector = (type, direction) => {
    const editor = newEditor();
    const editors = editRows(type, direction, (rows) => rows.push(editor));
    editGroup((group) => group[type][direction].push({ kind: '' }), editors);
  };

  const updateSelector = (type, direction, index, values) => {
    editGroup((group) => {
      const selector = group[type][direction][index];
      if (selector) Object.assign(selector, values);
    });
  };

  const removeSelector = (type, direction, index) => {
    const editors = editRows(type, direction, (rows) => rows.splice(index, 1));
    editGroup((group) => group[type][direction].splice(index, 1), editors);
  };

  const renderSelectorForm = (type, direction) => {
    const selectors = selectorsData[type][direction];

    return (
      <Box sx={{ mt: 2 }}>
        <Box sx={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', mb: 1 }}>
          <Typography variant="subtitle1">{direction} selectors</Typography>
          <ModalButtonPrimary
            size="small"
            sx={{ minWidth: '6rem' }}
            onClick={() => addSelector(type, direction)}
          >
            Add {direction}
          </ModalButtonPrimary>
        </Box>

        {selectors.length === 0 ? (
          <Typography color="textSecondary" variant="body2">
            No {direction} selectors added yet. Click the button above to add one.
          </Typography>
        ) : (
          selectors.map((selector, index) => {
            const editor = editors[type][direction][index];
            const currentCategory =
              editor.category ||
              Object.keys(models).find((category) =>
                models[category].some((model) => model.id === selector.model?.id),
              );

            return (
              <Accordion
                key={editor.key}
                expanded={editor.expanded}
                onChange={(_, expanded) =>
                  setEditorState({
                    group,
                    rows: editRows(type, direction, (rows) => {
                      rows[index].expanded = expanded;
                    }),
                  })
                }
              >
                <AccordionSummary expandIcon={<ExpandMoreIcon />}>
                  <Box
                    sx={{
                      width: '100%',
                      display: 'flex',
                      justifyContent: 'space-between',
                      alignItems: 'center',
                    }}
                  >
                    <Typography variant="subtitle2">
                      Selector {index + 1}: {selector.kind || 'New Selector'}
                    </Typography>
                    <ModalButtonSecondary
                      size="small"
                      color="error"
                      onClick={(e) => {
                        e.stopPropagation();
                        removeSelector(type, direction, index);
                      }}
                    >
                      Remove
                    </ModalButtonSecondary>
                  </Box>
                </AccordionSummary>
                <AccordionDetails>
                  <Grid2 container spacing={2}>
                    <Grid2 size={{ xs: 12 }}>
                      <FormControl fullWidth>
                        <TextField
                          label="Kind"
                          value={selector.kind || ''}
                          onChange={(e) => {
                            updateSelector(type, direction, index, { kind: e.target.value });
                          }}
                          fullWidth
                          variant="outlined"
                          helperText="kind of resource (e.g., ClusterRole, Role)"
                        />
                      </FormControl>
                    </Grid2>

                    <Grid2 size={{ xs: 12, sm: 6 }}>
                      <FormControl fullWidth>
                        <TextField
                          select={true}
                          label="Model Category"
                          value={currentCategory || ''}
                          onChange={(e) => handleCategoryChange(type, direction, index, e)}
                          fullWidth
                          variant="outlined"
                          helperText="Select the model category"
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
                          disabled={!currentCategory}
                          label="Model Name"
                          value={selector.model?.id || ''}
                          onChange={(e) =>
                            handleModelChange(type, direction, index, currentCategory, e)
                          }
                          fullWidth
                          variant="outlined"
                          helperText="Select the model name"
                        >
                          <MenuItem value="" disabled>
                            <em>Select Model</em>
                          </MenuItem>
                          {models?.[currentCategory]?.map((model) => (
                            <MenuItem key={model.id} value={model.id}>
                              {modelOptionLabel(model)}
                            </MenuItem>
                          ))}
                        </TextField>
                      </FormControl>
                    </Grid2>

                    {/* -> here we are implmenting the rjsf for match prope */}
                    <Grid2 size={{ xs: 12 }}>
                      <Accordion>
                        <AccordionSummary expandIcon={<ExpandMoreIcon />}>
                          <Typography>Match Settings</Typography>
                        </AccordionSummary>
                        <AccordionDetails>
                          <RJSFWrapper
                            idPrefix={editor.key}
                            jsonSchema={matchSchema}
                            formData={omit(selector, ['kind', 'model'])}
                            onChange={(updatedData) => {
                              editGroup((group) => {
                                const rows = group[type][direction];
                                rows[index] = {
                                  ...pick(rows[index], ['kind', 'model']),
                                  ...omit(updatedData, ['kind', 'model']),
                                };
                              });
                            }}
                            debounceChanges={false}
                            experimental_defaultFormStateBehavior={{
                              emptyObjectFields: 'skipEmptyDefaults',
                            }}
                            className="relationship-selectors-form"
                            liveValidate={false}
                            focusOnFirstError={false}
                          />
                        </AccordionDetails>
                      </Accordion>
                    </Grid2>
                  </Grid2>
                </AccordionDetails>
              </Accordion>
            );
          })
        )}
      </Box>
    );
  };

  return (
    <div>
      <Box sx={{ display: 'flex', alignItems: 'center', mb: 2 }}>
        <Typography>Define allowed and denied relationships using selectors.</Typography>
      </Box>

      <Tabs
        value={tabValue}
        onChange={(_, value) => setTabValue(value)}
        indicatorColor="primary"
        textColor="primary"
        variant="fullWidth"
      >
        <Tab label="Allow" />
        <Tab label="Deny" />
      </Tabs>

      {tabValue === 0 && (
        <Box sx={{ mt: 2 }}>
          {renderSelectorForm('allow', 'from')}
          {renderSelectorForm('allow', 'to')}
        </Box>
      )}

      {tabValue === 1 && (
        <Box sx={{ mt: 2 }}>
          {renderSelectorForm('deny', 'from')}
          {renderSelectorForm('deny', 'to')}
        </Box>
      )}
    </div>
  );
};

export default SelectorsForm;
