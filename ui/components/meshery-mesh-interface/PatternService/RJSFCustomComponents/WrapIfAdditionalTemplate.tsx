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
      spacing={1}
      className={classNames}
      size={12}
      sx={{ width: '100%', minWidth: 0, flexWrap: 'wrap', alignItems: 'center' }}
    >
      <Grid2 data-testid="key-field" sx={{ flex: '1 1 160px', minWidth: 0 }}>
        <FormControl fullWidth={true} required={required}>
          <InputLabel shrink={true}>{keyLabel}</InputLabel>
          <Input
            autoFocus={true}
            defaultValue={value}
            disabled={disabled || readonly}
            id={`${id}-key`}
            name={`${id}-key`}
            placeholder="key"
            onBlur={!readonly ? onKeyRenameBlur : undefined}
            type="text"
          />
        </FormControl>
      </Grid2>
      <Grid2 sx={{ flex: '0 0 auto', alignSelf: 'flex-end' }}>
        <span style={{ fontSize: '1.25rem' }}>&nbsp;:&nbsp;</span>
      </Grid2>
      <Grid2 data-testid="value-field" sx={{ flex: '1 1 160px', minWidth: 0 }}>
        {children}
      </Grid2>
      <Grid2 sx={{ flex: '0 0 auto' }}>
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
