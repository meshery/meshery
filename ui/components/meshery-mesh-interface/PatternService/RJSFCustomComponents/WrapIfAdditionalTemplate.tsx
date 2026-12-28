import React from 'react';
import { ADDITIONAL_PROPERTY_FLAG } from '@rjsf/utils';
import {
  DeleteIcon,
  FormControl,
  Grid2,
  IconButton,
  Input,
  InputLabel,
  useTheme,
} from '@sistent/sistent';
import { iconMedium } from '../../../../css/icons.styles';

const WrapIfAdditionalTemplate = ({
  children,
  classNames,
  disabled,
  id,
  label,
  onRemoveProperty,
  onKeyRenameBlur,
  readonly,
  required,
  schema,
}) => {
  const theme = useTheme();
  const value = label.startsWith('newKey') ? '' : label; // removing the default value i.e newKey.
  const keyLabel = `Key`;
  const additional = ADDITIONAL_PROPERTY_FLAG in schema;

  if (!additional) {
    return <div className={classNames}>{children}</div>;
  }

  return (
    <Grid2
      container
      key={`${id}-key`}
      alignItems="center"
      spacing={2}
      className={classNames}
      size={12}
      sx={{ width: '100%', minWidth: 0 }}
    >
      <Grid2 size={{ xs: 12 }}>
        <FormControl fullWidth={true} required={required}>
          <InputLabel>{keyLabel}</InputLabel>
          <Input
            autoFocus={true}
            defaultValue={value}
            disabled={disabled || readonly}
            id={`${id}-key`}
            name={`${id}-key`}
            onBlur={!readonly ? onKeyRenameBlur : undefined}
            type="text"
          />
        </FormControl>
      </Grid2>
      <Grid2 style={{ alignSelf: 'flex-end' }}>
        <span style={{ fontSize: '1.25rem' }}>&nbsp;:&nbsp;</span>
      </Grid2>
      <Grid2 size={{ xs: 12 }} sx={{ minWidth: 0 }}>
        {children}
      </Grid2>
      <Grid2>
        <IconButton
          component="span"
          aria-label="Remove property"
          disabled={disabled || readonly}
          onClick={onRemoveProperty}
        >
          <DeleteIcon style={iconMedium} fill={theme?.palette?.icon?.default} />
        </IconButton>
      </Grid2>
    </Grid2>
  );
};

export default WrapIfAdditionalTemplate;
