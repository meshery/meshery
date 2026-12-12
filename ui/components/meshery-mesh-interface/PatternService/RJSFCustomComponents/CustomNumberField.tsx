import React, { useCallback, useState } from 'react';
import { asNumber } from '@rjsf/utils';

// RJSF's stock NumberField runs the widget value through `asNumber`, which maps
// '' to undefined. An unset key is then re-seeded from the schema `default` by
// getDefaultFormState, so a cleared numeric field silently restores its old
// value in the saved settings while the input still looks empty.
//
// Keep '' in form state instead: the key stays present, so the default is not
// re-applied and the cleared value survives into the emitted settings. Non-empty
// input keeps RJSF's trailing-decimal handling unchanged.
const trailingCharMatcherWithPrefix = /[.]([0-9]*0)*$/;
const trailingCharMatcher = /[0.]0*$/;

function CustomNumberField(props) {
  const { registry, onChange, formData, value: initialValue } = props;
  const [lastValue, setLastValue] = useState(initialValue);
  const { StringField } = registry.fields;
  let value = formData;

  const handleChange = useCallback(
    (newValue, path, errorSchema, id) => {
      setLastValue(newValue);

      // Preserve an explicitly cleared field as '' rather than letting
      // asNumber collapse it to undefined.
      if (newValue === '') {
        onChange('', path, errorSchema, id);
        return;
      }

      const normalizedValue = `${newValue}`.startsWith('.') ? `0${newValue}` : newValue;
      const processed =
        typeof normalizedValue === 'string' && normalizedValue.match(trailingCharMatcherWithPrefix)
          ? asNumber(normalizedValue.replace(trailingCharMatcher, ''))
          : asNumber(normalizedValue);
      onChange(processed, path, errorSchema, id);
    },
    [onChange],
  );

  if (typeof lastValue === 'string' && typeof value === 'number') {
    // Keep the in-progress string visible while the user is typing.
    const escaped = String(value).replace('.', '[.]');
    const re = new RegExp(`^(${escaped})?[.]?0*$`);
    if (lastValue.match(re)) {
      value = lastValue;
    }
  }

  return <StringField {...props} formData={value} onChange={handleChange} />;
}

export default CustomNumberField;
