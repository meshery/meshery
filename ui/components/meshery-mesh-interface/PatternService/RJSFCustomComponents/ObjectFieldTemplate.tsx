import React from 'react';
import { canExpand, getUiOptions } from '@rjsf/utils';
import AddIcon from '../../../../assets/icons/AddIcon';
import { Grid2, Box, IconButton, Typography, useTheme, CssBaseline } from '@sistent/sistent';
import { CustomTextTooltip } from '../CustomTextTooltip';
import HelpOutlineIcon from '../../../../assets/icons/HelpOutlineIcon';
import { ExpandMoreIcon } from '@sistent/sistent';
import ExpandLessIcon from '../../../../assets/icons/ExpandLessIcon';
import ErrorOutlineIcon from '../../../../assets/icons/ErrorOutlineIcon';
import { iconMedium, iconSmall } from '../../../../css/icons.styles';
import { calculateGrid, safeStringTitle } from '../helper';

/**
 * Get the raw errors from the error schema.
 * @param {Object} errorSchema error schema.
 * @returns {Array} raw errors.
 */

const getRawErrors = (errorSchema) => {
  if (!errorSchema) return [];
  const errors = [];
  Object.keys(errorSchema).forEach((key) => {
    if (errorSchema?.[key]?.__errors) {
      errors.push(...errorSchema[key].__errors);
    }
  });
  return errors;
};

/**
 * Resolve whether this object's errors must be hidden.
 * RJSF's ObjectField passes errorSchema to this template even when the object
 * hides its errors, and it does not forward hideError to the template at all
 * (@rjsf/core 6.6.2, ObjectField.js: hideError reaches only the child property
 * components, never templateProps), so the template cannot rely on props.hideError
 * at all. The effective value comes from the uiSchema, resolved the same way
 * SchemaField resolves it: getUiOptions merges ui:options.hideError and the bare
 * ui:hideError on top of the registry's global UI options.
 * @param {Object} props the object field template props.
 * @returns {boolean} true when the error indicator must not be rendered.
 */
const isErrorHidden = ({ uiSchema, registry }) => {
  const uiOptions = getUiOptions(uiSchema, registry?.globalUiOptions);
  return Boolean(uiOptions.hideError);
};

const ObjectFieldTemplate = ({
  description,
  title,
  properties,
  disabled,
  readonly,
  uiSchema,
  idSchema,
  schema,
  formData,
  onAddProperty,
  registry,
  errorSchema,
}) => {
  const safeId = idSchema?.$id ?? 'object-field';
  const additional = schema?.__additional_property; // check if the object is additional
  const theme = useTheme();
  const rawErrors = getRawErrors(errorSchema);
  const hideError = isErrorHidden({ uiSchema, registry });

  // If the parent type is an `array`, then expand the current object.
  const [show, setShow] = React.useState(uiSchema['ui:options']?.expand || false);
  properties.forEach((property, index) => {
    const propertySchema = schema?.properties?.[property.name];
    if (propertySchema?.type) {
      properties[index].type = propertySchema.type;
      properties[index].__additional_property = propertySchema?.__additional_property || false;
    }
  });
  const safeTitleStr = safeStringTitle(additional ? 'Value' : (uiSchema['ui:title'] ?? title));
  const safeDescriptionStr =
    description != null && typeof description === 'string' ? description : '';

  const CustomTitleField = ({ title: titleProp, id, description: descProp, properties }) => {
    const titleStr = safeStringTitle(titleProp ?? safeTitleStr);
    const fieldName = titleStr || 'field';
    const descriptionText = safeStringTitle(descProp ?? safeDescriptionStr);
    const errorText = safeStringTitle(Array.isArray(rawErrors) ? rawErrors.join('  ') : rawErrors);
    return (
      <Box sx={{ mb: 1, mt: 1 }} id={id}>
        <CssBaseline />
        <Grid2
          container
          sx={{
            width: '100%',
            minWidth: 0,
            justifyContent: 'flex-start',
            alignItems: 'center',
          }}
        >
          {canExpand(schema, uiSchema, formData) ? (
            <Grid2
              onClick={() => {
                if (!show) setShow(true);
              }}
            >
              <IconButton
                className="object-property-expand"
                aria-label="Add property"
                onClick={typeof onAddProperty === 'function' ? onAddProperty : undefined}
                disabled={disabled || readonly}
              >
                <AddIcon
                  style={{
                    backgroundColor: `${theme.palette.mode === 'dark' ? '#00b39F' : '#647881'}`,
                    width: '16px',
                    height: '16px',
                    color: '#ffffff',
                    borderRadius: '.2rem',
                  }}
                />
              </IconButton>
            </Grid2>
          ) : (
            Object.keys(properties).length > 0 && (
              <Grid2>
                <IconButton
                  className="object-property-expand"
                  aria-label={show ? 'Collapse section' : 'Expand section'}
                  aria-expanded={show}
                  onClick={() => setShow(!show)}
                >
                  {show ? (
                    <ExpandLessIcon style={iconMedium} fill="gray" />
                  ) : (
                    <ExpandMoreIcon style={iconMedium} fill="gray" />
                  )}
                </IconButton>
              </Grid2>
            )
          )}

          <Grid2
            sx={{
              marginBottom: '0.5rem',
              marginTop: '0.5rem',
              minWidth: 0,
            }}
          >
            <Typography
              variant="body1"
              style={{ fontWeight: 'bold', display: 'inline', fontFamily: 'inherit', fontSize: 13 }}
            >
              {titleStr ? titleStr.charAt(0).toUpperCase() + titleStr.slice(1) : ''}{' '}
            </Typography>
            {descriptionText && (
              <CustomTextTooltip title={descriptionText}>
                <IconButton
                  disableTouchRipple="true"
                  disableRipple="true"
                  component="span"
                  size="small"
                  aria-label={`Help for ${fieldName}: ${descriptionText}`}
                >
                  <HelpOutlineIcon
                    width="16px"
                    height="16px"
                    fill={theme.palette.mode === 'dark' ? 'white' : 'black'}
                    style={{ marginLeft: '4px', verticalAlign: 'middle', ...iconSmall }}
                  />
                </IconButton>
              </CustomTextTooltip>
            )}
            {!hideError && rawErrors.length !== 0 && (
              <CustomTextTooltip bgColor={theme.palette.error.main} title={errorText}>
                <IconButton
                  disableTouchRipple="true"
                  disableRipple="true"
                  component="span"
                  size="small"
                  aria-label={`Validation errors for ${fieldName}: ${errorText}`}
                >
                  <ErrorOutlineIcon
                    width="16px"
                    height="16px"
                    fill="#B32700"
                    style={{ marginLeft: '4px', verticalAlign: 'middle', ...iconSmall }}
                  />
                </IconButton>
              </CustomTextTooltip>
            )}
          </Grid2>
        </Grid2>
      </Box>
    );
  };

  const Properties = (
    <Grid2
      container={true}
      spacing={2}
      sx={{
        padding: { xs: '0.5rem 0.25rem', sm: '0.5rem' },
        width: '100%',
        minWidth: 0,
        margin: '0px',
        boxSizing: 'border-box',
        ...(Object.keys(properties).length === 0 || schema['$schema']
          ? { border: 'none', ...(uiSchema['styles'] || {}) }
          : uiSchema['styles']),
      }}
    >
      {properties.map((element, index) => {
        return element.hidden ? (
          element.content
        ) : (
          // Use index so renaming an additional property (which mutates element.name)
          // does not remount the row and drop input focus or local state.
          <Grid2 size={calculateGrid(element)} key={index} sx={{ minWidth: 0 }}>
            {element.content}
          </Grid2>
        );
      })}
    </Grid2>
  );

  const fieldTitle = uiSchema['ui:title'] || title;

  return (
    <>
      {fieldTitle ? (
        <>
          <CustomTitleField
            id={`${safeId}-title`}
            title={safeTitleStr}
            description={safeDescriptionStr}
            properties={properties}
          />
          {Object.keys(properties).length > 0 && show && Properties}
        </>
      ) : (
        Properties
      )}
    </>
  );
};

export default ObjectFieldTemplate;
