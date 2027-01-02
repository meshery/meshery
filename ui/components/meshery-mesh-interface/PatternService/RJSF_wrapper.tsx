import React from 'react';
import HandleError from '../../ErrorHandling';
import { buildUiSchema } from '../helpers';
import { getRefinedJsonSchema } from './helper';
// import MesheryArrayFieldTemplate from "./RJSFCustomComponents/ArrayFieldTemlate";
// import MesheryCustomObjFieldTemplate from "./RJSFCustomComponents/ObjectFieldTemplate";
import _ from 'lodash';
import RJSFForm from './RJSF';

function RJSFWrapper(props) {
  const {
    formData,
    jsonSchema,
    onChange,
    debounceChanges = true,
    hideTitle,
    uiSchema = {},
    formRef = null,
    liveValidate = true,
    RJSFWrapperComponent = React.Fragment,
    ...restProps
    //.. temporarily ignoring till handler is attached successfully
  } = props;
  const errorHandler = HandleError();

  const [data, setData] = React.useState(() => ({ ...(formData ?? {}) }));
  const [schema, setSchema] = React.useState({ rjsfSchema: {}, uiSchema: {} });
  const [isLoading, setIsLoading] = React.useState(true);
  const prevFormDataRef = React.useRef(formData);
  const onChangeRef = React.useRef(onChange);

  React.useEffect(() => {
    onChangeRef.current = onChange;
  }, [onChange]);

  React.useEffect(() => {
    if (!_.isEqual(prevFormDataRef.current, formData)) {
      prevFormDataRef.current = formData;
      setData({ ...(formData ?? {}) });
    }
  }, [formData]);

  React.useEffect(() => {
    if (!debounceChanges) return;
    // Apply debouncing mechanism for the state propagation
    const timer = setTimeout(() => {
      // callback fired, that triggers save operations, and other related side-effects
      onChangeRef.current?.(data);
    }, 400);

    return () => clearTimeout(timer);
  }, [data, debounceChanges]);

  React.useEffect(() => {
    const rjsfSchema = getRefinedJsonSchema(jsonSchema, hideTitle, errorHandler);
    // UI schema builds responsible for customizations in the RJSF fields shown to user
    const uiSchema = buildUiSchema(rjsfSchema);
    setSchema({ rjsfSchema, uiSchema });
  }, [jsonSchema]); // to reduce heavy lifting on every react render

  React.useEffect(() => {
    if (!_.isEqual(schema, { rjsfSchema: {}, uiSchema: {} })) {
      const timer = setTimeout(() => {
        setIsLoading(false);
      }, 300); // for showing circular progress

      return () => clearTimeout(timer);
    }
    return undefined;
  }, [schema]);

  // A DOM wrapper would call `onChange` with the raw event bubbling up from the inputs.
  return (
    <RJSFWrapperComponent {...props} onChange={undefined}>
      <RJSFForm
        isLoading={isLoading}
        schema={schema}
        formRef={formRef}
        uiSchema={uiSchema}
        data={data}
        liveValidate={liveValidate}
        onChange={(e) => {
          setData(e.formData);
          if (!debounceChanges) onChange?.(e.formData);
        }}
        jsonSchema={jsonSchema}
        {...restProps}
      />
    </RJSFWrapperComponent>
  );
}

export default RJSFWrapper;
