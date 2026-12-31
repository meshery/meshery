import React from 'react';
import {
  IconButton,
  InputAdornment,
  TextField,
  useTheme,
  InputLabel,
  styled,
} from '@sistent/sistent';
import HelpOutlineIcon from '../../../../assets/icons/HelpOutlineIcon';
import { CustomTextTooltip } from '../CustomTextTooltip';
import ErrorOutlineIcon from '../../../../assets/icons/ErrorOutlineIcon';
import { iconSmall } from '../../../../css/icons.styles';
import { safeDisplayValue } from '../helper';
import { safeDecodeURIComponent } from '@/utils/safeDecodeURIComponent';

const CustomTextField = styled(TextField, {
  shouldForwardProp: (prop) => prop !== 'overrideFlag',
})<{ overrideFlag?: boolean }>(({ theme, overrideFlag }) => {
  return {
    width: '100%',
    minWidth: 0,
    flex: '1 1 auto',
    '& .MuiInputBase-input': {
      minWidth: 0,
      width: '100%',
    },
    '& div': {
      backgroundColor: overrideFlag ? (theme.palette.mode === 'dark' ? '#303030' : '#fff') : '',
    },
  };
});

const BaseInput = (props) => {
  const additional = props.schema?.__additional_property; // check if the field is additional
  const xRjsfGridArea = Boolean(props.schema?.['x-rjsf-grid-area']); // check if the field is used in different modal (e.g. publish)
  const xEncodeInURI = props.schema?.['x-encode-in-uri']; // check if data need to be encoded in uri format or not
  const name = additional ? 'Value' : props.label; // || props.id?.split('_')[-1].trim()
  const focused = props.options?.focused; // true for datetime-local
  const isRequired = props?.required;
  const prettifiedName = name || 'Enter a value';
  // `ui:placeholder` reaches widgets as `props.placeholder`; some templates
  // surface it under `options.placeholder`. Honor either so a schema can hint
  // the expected input (e.g. an example URL) inside the empty field.
  // For key-value pair (additional property) fields, default the value box
  // placeholder to "value".
  const placeholder =
    props.placeholder || props.options?.placeholder || (additional ? 'value' : undefined);
  const [, setIsFocused] = React.useState(false);
  const style: React.CSSProperties = {
    display: 'flex',
    alignItems: 'center',
    width: '100%',
    minWidth: 0,
  };
  const gridAreaStyle: React.CSSProperties = {
    width: '100%',
    minWidth: 0,
  };
  const theme = useTheme();

  const getInputLabelStyle = () => {
    if (prettifiedName === 'name' || prettifiedName === 'namespace') {
      return {
        color:
          (theme.palette.secondary as { text?: string })?.text ?? theme.palette.text?.secondary,
        backgroundColor: theme.palette.mode === 'dark' ? '#303030' : 'white',
        padding: '0.2rem',
        height: '1rem',
        borderRadius: '3px',
      };
    }
    return {};
  };

  const overrideFlag = props?.formContext?.overrideFlag;
  // RJSF passes hideError to widgets alongside rawErrors (see StringField),
  // so the error state and icon must honour it directly.
  const hideError = Boolean(props.hideError);
  const errorTitle = safeDisplayValue(
    Array.isArray(props.rawErrors) ? props.rawErrors.join('  ') : props.rawErrors,
  );
  const descriptionTitle = safeDisplayValue(props.schema?.description);
  const hasErrors = !hideError && props.rawErrors?.length > 0;
  const hasEndAdornment = hasErrors || Boolean(descriptionTitle);

  return (
    <>
      <div key={props.id} style={xRjsfGridArea ? gridAreaStyle : style}>
        {xRjsfGridArea && (
          <InputLabel htmlFor={props.id} required={isRequired}>
            {prettifiedName}
          </InputLabel>
        )}
        <CustomTextField
          variant={additional ? 'standard' : 'outlined'}
          size="small"
          fullWidth
          focused={focused}
          overrideFlag={overrideFlag}
          type={props.options?.inputType || props.type}
          key={props.id}
          disabled={props?.disabled || props?.readonly}
          value={
            props.options?.inputType === 'file'
              ? null
              : additional && props?.value === 'New Value'
                ? ''
                : props?.value && xEncodeInURI
                  ? safeDecodeURIComponent(props.value)
                  : props?.value
          } // remove the default value i.e. New Value for additionalFields
          id={props.id}
          margin="dense"
          placeholder={placeholder}
          label={xRjsfGridArea ? '' : `${prettifiedName}`}
          rows={props.options?.rows}
          multiline={props?.multiline}
          error={hasErrors}
          onChange={(e) =>
            props.options?.inputType === 'file'
              ? props?.onChange(e)
              : props?.onChange(
                  e.target.value === ''
                    ? props.options.emptyValue
                    : xEncodeInURI
                      ? encodeURIComponent(e.target.value)
                      : e.target.value,
                )
          }
          onFocus={() => setIsFocused(true)}
          onBlur={() => setIsFocused(false)}
          slotProps={{
            inputLabel: {
              style: getInputLabelStyle(),
              ...(additional ? { shrink: true } : {}),
            },
            input: {
              style: {
                padding: props.multiline
                  ? '10.5px 0px 10.5px 14px'
                  : hasEndAdornment
                    ? '0px 4px 0px 0px'
                    : '0px',
              },
              endAdornment: hasEndAdornment ? (
                <InputAdornment position="end">
                  {hasErrors && (
                    <CustomTextTooltip
                      bgColor={theme.palette.error.main}
                      flag={overrideFlag}
                      title={errorTitle}
                      interactive={true}
                    >
                      <IconButton component="span" size="small" tabIndex={-1}>
                        <ErrorOutlineIcon
                          width="14px"
                          height="14px"
                          fill="#B32700"
                          style={{ verticalAlign: 'middle', ...iconSmall }}
                        />
                      </IconButton>
                    </CustomTextTooltip>
                  )}
                  {descriptionTitle && (
                    <CustomTextTooltip
                      flag={overrideFlag}
                      title={descriptionTitle}
                      interactive={true}
                    >
                      <IconButton component="span" size="small" tabIndex={-1}>
                        <HelpOutlineIcon
                          width="14px"
                          height="14px"
                          fill={theme.palette.mode === 'dark' ? 'white' : 'gray'}
                          style={{ verticalAlign: 'middle', ...iconSmall }}
                        />
                      </IconButton>
                    </CustomTextTooltip>
                  )}
                </InputAdornment>
              ) : undefined,
            },
          }}
        />
      </div>
    </>
  );
};

export default BaseInput;
