import React, { useEffect, useRef, useState } from 'react';
import {
  Checkbox,
  MenuItem,
  ListItemText,
  Select,
  Typography,
  FormControl,
  InputLabel,
  OutlinedInput,
  Box,
} from '@sistent/sistent';

import {
  ConnectionDetailContent,
  FinishContent,
  CredentialDetailContent,
  SelectConnectionTypeContent,
} from './constants';
import StepperContent from './StepperContentWrapper';
import RJSFWrapper from '../../../meshery-mesh-interface/PatternService/RJSF_wrapper';
import { selectCompSchema } from '@/components/shared/FormFields/rjsf-utils/common';
import { JsonParse, randomPatternNameGenerator } from '../../../../utils/utils';
import Notification from './Notification';
import { useProcessConnectionRegistrationMutation } from '@/rtk-query/connection';
import { useAllUserCredentials } from '@/utils/hooks/useAllUserCredentials';
import { resolveCredentialAuthSecret } from '@/utils/credentialSecret';
import { useNotification } from '@/utils/hooks/useNotification';
import { useIsMounted } from '@/utils/hooks/useIsMounted';
import { formatApiError } from '@/utils/helpers/meshkitError';
import { EVENT_TYPES } from 'lib/event-types';

const CONNECTION_TYPES = ['Prometheus Connection', 'Grafana Connection'];

const schema = selectCompSchema(
  CONNECTION_TYPES,
  'Select one of the available Connection type',
  'Select type of Connection to register',
  'selectedConnectionType',
);
export const SelectConnection = ({ setSharedData, handleNext }) => {
  const formRef = useRef();
  const { notify } = useNotification();
  const [processConnectionRegistration] = useProcessConnectionRegistrationMutation();
  // Kind whose registration failed to start. Re-picking the same kind fires no
  // change event, so Retry is the only way back without closing the wizard.
  const [failedKind, setFailedKind] = useState<string | null>(null);
  // While `initialize` is in flight the picker is disabled, so a second pick
  // cannot be dropped silently or race the first one.
  const [isPending, setIsPending] = useState(false);
  const pendingRef = useRef(false);
  const isMounted = useIsMounted();

  const handleRegisterConnection = async (componentName: string) => {
    if (pendingRef.current) return;
    pendingRef.current = true;
    setIsPending(true);
    setFailedKind(null);
    try {
      // `initialize` returns the registration bootstrap: the kind's connection
      // (and credential) registry component definitions plus the tracker id.
      const result = await processConnectionRegistration({
        body: {
          kind: componentName,
          status: 'initialize',
        },
      }).unwrap();
      if (!isMounted()) return;

      // Component definitions carry their RJSF form schema as a JSON-encoded
      // string under `schema`; the generated response types them as plain
      // objects.
      const connectionComponent = result?.connection as { schema?: string } | undefined;
      const credentialComponent = result?.credential as { schema?: string } | undefined;
      let schemaObj = {
        connection: JsonParse(connectionComponent?.schema),
        credential: JsonParse(credentialComponent?.schema),
      };

      setSharedData((prevState) => ({
        ...prevState,
        connection: result,
        schemas: schemaObj,
        kind: componentName.toLowerCase(),
      }));

      handleNext();
    } catch (error) {
      if (!isMounted()) return;
      setFailedKind(componentName);
      notify({
        message: formatApiError(error, `Unable to start ${componentName} connection registration`)
          .message,
        event_type: EVENT_TYPES.ERROR,
      });
    } finally {
      pendingRef.current = false;
      setIsPending(false);
    }
  };

  const handleCallback = () => {
    handleNext();
  };

  const handleChange = (data) => {
    if (data.selectedConnectionType) {
      const selectedConnectionType = data.selectedConnectionType;
      // The selectedConnectionType is the concatentaion of connectionType, ' ' and 'Connection' suffix.
      // Therefore, when initiating connection we are removing ' ' and suffix so that correct schema is retrieved.
      handleRegisterConnection(
        selectedConnectionType?.slice(0, selectedConnectionType.indexOf(' ')),
      );
    }
  };

  return (
    <StepperContent {...SelectConnectionTypeContent} handleCallback={handleCallback}>
      <RJSFWrapper
        key="select-connection-type-rjsf-form"
        jsonSchema={schema}
        liveValidate={false}
        formRef={formRef}
        disabled={isPending}
        onChange={handleChange}
      />
      {failedKind && (
        <Notification
          type="error"
          title="Registration Failed"
          message={`Unable to start ${failedKind} connection registration`}
          retry
          onRetry={() => handleRegisterConnection(failedKind)}
        />
      )}
    </StepperContent>
  );
};

export const ConnectionDetails = ({ sharedData, setSharedData, handleNext }) => {
  const formRef = React.createRef();
  const [selectedEndpoint, setSelectedEndpoint] = useState(null);
  // stores selected endpoint just before dropdown is closed
  const [prevSelectedEndpoint, setPrevSelectedEndpoint] = useState(null);

  useEffect(() => {
    ConnectionDetailContent.title = `Connecting to ${sharedData?.kind}`;
  }, [sharedData?.kind]);

  const handleCallback = () => {
    handleNext();
  };

  const cancelCallback = () => {
    sharedData.onClose();
  };

  const handleSelectEndpoint = (e) => {
    setSharedData((prevState) => ({
      ...prevState,
      componentForm: {
        name: randomPatternNameGenerator(),
        url: e.target.value,
      },
    }));

    setSelectedEndpoint(e.target.value);
    setPrevSelectedEndpoint(e.target.value);
  };

  const handleClose = () => {
    if (prevSelectedEndpoint === selectedEndpoint) {
      setSelectedEndpoint(null);
      setPrevSelectedEndpoint(null);
    }
  };

  const handleChange = (data) => {
    setSharedData((prevState) => ({
      ...prevState,
      componentForm: data,
    }));
  };
  const isDisabledNextButton =
    sharedData?.componentForm &&
    sharedData?.componentForm['name'] !== undefined &&
    sharedData?.componentForm &&
    sharedData?.componentForm['url'] !== undefined
      ? false
      : true;
  return (
    <StepperContent
      {...ConnectionDetailContent}
      handleCallback={handleCallback}
      disabled={isDisabledNextButton}
      cancelCallback={cancelCallback}
    >
      {sharedData?.capabilities && (
        <FormControl fullWidth size="small">
          <InputLabel fontSize="inherit" id="endpoint-checkbox-label">
            Select from the discovered endpoints
          </InputLabel>
          <Select
            labelId="endpoint-checkbox-label"
            id="endpoint-checkbox"
            onChange={handleSelectEndpoint}
            value={selectedEndpoint}
            onClose={handleClose}
            input={<OutlinedInput label="Select discovered endpoint" />}
            renderValue={() => <div>{selectedEndpoint !== null ? selectedEndpoint : ''}</div>}
            MenuProps={{
              anchorOrigin: {
                vertical: 'bottom',
                horizontal: 'left',
              },
              transformOrigin: {
                vertical: 'top',
                horizontal: 'left',
              },
              getContentAnchorEl: null,
              style: {
                maxHeight: 48 * 4.5 + 8,
                width: 250,
                zIndex: 10000,
              },
              PaperProps: {
                style: {
                  zIndex: 10000,
                },
              },
            }}
          >
            {sharedData.capabilities?.urls?.map((endpoint, index) => (
              <MenuItem key={index} value={endpoint} name={endpoint}>
                <Checkbox checked={endpoint === selectedEndpoint} />
                <ListItemText primary={endpoint} />
              </MenuItem>
            ))}
          </Select>
        </FormControl>
      )}
      <p style={{ display: 'flex', justifyContent: 'center' }}>-OR-</p>
      <p>Enter the {sharedData.kind} service URL</p>
      <RJSFWrapper
        key="register-connection-rjsf-form"
        jsonSchema={sharedData?.schemas?.connection}
        liveValidate={true}
        formRef={formRef}
        disabled={selectedEndpoint !== null ? true : false}
        onChange={handleChange}
      />
    </StepperContent>
  );
};

export const CredentialDetails = ({ sharedData, handleNext, handleRegistrationComplete }) => {
  const { credentials: existingCredentials } = useAllUserCredentials();
  const { notify } = useNotification();
  const [processConnectionRegistration] = useProcessConnectionRegistrationMutation();
  const [selectedCredential, setSelectedCredential] = useState(null);
  const [prevSelectedCredential, setPrevSelectedCredential] = useState(null);
  const [formState, setFormState] = useState(null);
  const [skipCredentialVerification, setSkipCredentialVerification] = useState(false);
  const [disableVerify, setDisableVerify] = useState(true);
  const [isSuccess, setIsSuccess] = React.useState(null);
  // Which request failed, so the inline message and Retry match it: a failed
  // connect comes after a successful verify and must not re-run verification.
  const [failedStep, setFailedStep] = useState<'verify' | 'connect' | null>(null);
  const [isPending, setIsPending] = useState(false);
  const pendingRef = useRef(false);
  // The event sent with `register`. A connect, including a Retry Connect, sends
  // the same details, so a late form change cannot reach the server unverified.
  const registeredEventRef = useRef(null);
  const isMounted = useIsMounted();
  // `register` saves the credential and `connect` checks it. Once `register`
  // succeeds the credential stays fixed, after a failed connect and after
  // success, and only connect is retried: registering again with a typed
  // credential would save a second credential and leave the first one unused.
  const connectFailed = failedStep === 'connect';
  const credentialLocked = connectFailed || isPending || isSuccess === true;
  const formRef = React.createRef();

  useEffect(() => {
    CredentialDetailContent.title = `Credential for ${sharedData?.kind}`;
  }, [sharedData.kind]);

  const buildCredentialSecret = () => {
    if (selectedCredential === null) {
      return formState;
    }
    return {
      id: selectedCredential?.id,
      name: selectedCredential?.name,
      // Which persisted shape holds the auth material is not this component's
      // business - see ui/utils/credentialSecret.ts for the shape catalogue.
      secret: resolveCredentialAuthSecret(selectedCredential?.secret),
    };
  };

  // Field names follow the schemas ConnectionRegistrationEvent wire contract
  // (camelCase). The snake_case keys this stepper used to send
  // (credential_secret, skip_credential_verification, sub_type) were silently
  // dropped by the server, so credentials never reached verification.
  const buildRegistrationEvent = (status: 'register' | 'connect') => ({
    skipCredentialVerification,
    kind: sharedData?.kind,
    name: sharedData?.componentForm?.name,
    type: sharedData?.connection?.type?.toLowerCase(),
    subType: sharedData?.connection?.subType?.toLowerCase(),
    metadata: sharedData?.componentForm,
    credentialSecret: buildCredentialSecret(),
    id: sharedData?.connection?.id,
    status,
  });

  const failStep = (step: 'verify' | 'connect', error: unknown) => {
    if (!isMounted()) return;
    setIsSuccess(false);
    setFailedStep(step);
    const fallback =
      step === 'verify'
        ? `Unable to verify ${sharedData?.kind} connection`
        : `Unable to connect to ${sharedData?.kind}`;
    notify({ message: formatApiError(error, fallback).message, event_type: EVENT_TYPES.ERROR });
  };

  // Sends `register` then `connect`, or only `connect` when resuming after a
  // failed connect. A second click while a request is in flight is ignored, so
  // two requests never race and a typed credential is not saved twice.
  // Success is shown only once `connect` succeeds, so Next cannot finish the
  // wizard while the connection is still being created.
  const runRegistration = async (from: 'verify' | 'connect') => {
    if (pendingRef.current) return;
    pendingRef.current = true;
    setIsPending(true);
    // Hide the previous outcome while the retry runs. `failedStep` is kept so
    // the button label does not change until the new outcome is known.
    setIsSuccess(null);
    try {
      if (from === 'verify') {
        try {
          // A 2xx (empty body) is the success signal for non-initialize events;
          // failures reject through unwrap().
          const registerEvent = buildRegistrationEvent('register');
          await processConnectionRegistration({ body: registerEvent }).unwrap();
          registeredEventRef.current = registerEvent;
        } catch (error) {
          failStep('verify', error);
          return;
        }
        if (!isMounted()) return;
      }
      try {
        await processConnectionRegistration({
          body: { ...registeredEventRef.current, status: 'connect' },
        }).unwrap();
        if (!isMounted()) return;
        setIsSuccess(true);
        setFailedStep(null);
      } catch (error) {
        failStep('connect', error);
      }
    } finally {
      pendingRef.current = false;
      setIsPending(false);
    }
  };

  const retryFailedStep = () => runRegistration(failedStep === 'connect' ? 'connect' : 'verify');

  const handleCallback = () => {
    if (isSuccess === null || isSuccess === false) {
      retryFailedStep();
    } else {
      handleNext();
      handleRegistrationComplete();
    }
  };

  const cancelCallback = () => {
    sharedData.onClose();
  };

  const handleSelectCredential = (e) => {
    const id = e.target.value;
    const credential = existingCredentials.find((credential) => credential.id === id);
    setSelectedCredential(credential);
    setPrevSelectedCredential(id);
  };

  const handleChange = (data) => {
    setFormState(data);
  };

  const handleClose = () => {
    if (prevSelectedCredential === selectedCredential?.id) {
      setSelectedCredential(null);
      setPrevSelectedCredential(null);
    }
  };

  useEffect(() => {
    if (selectedCredential !== null || (formState !== null && formState['secret']) !== undefined) {
      setDisableVerify(false);
    } else {
      setDisableVerify(true);
    }
  }, [selectedCredential, formState]);

  return (
    <StepperContent
      {...CredentialDetailContent}
      handleCallback={handleCallback}
      cancelCallback={cancelCallback}
      // While the credential is locked it can't be filled in again, so a late
      // form update (the form's onChange is debounced) must not disable Next
      // or Retry Connect.
      disabled={isPending || (!credentialLocked && disableVerify)}
      btnText={
        isSuccess ? 'Next' : failedStep === 'connect' ? 'Retry Connect' : 'Verify Connection'
      }
    >
      <Typography variant="body2" style={{ paddingLeft: '16px' }}>
        Select an existing credential to use for this connection
      </Typography>
      <FormControl sx={{ width: '100%' }} size="small">
        <InputLabel fontSize="20" id="credential-checkbox-label">
          Select existing credential
        </InputLabel>
        <Select
          labelId="credential-checkbox-label"
          disabled={credentialLocked}
          id="credential-checkbox"
          onChange={handleSelectCredential}
          value={selectedCredential?.name}
          onClose={handleClose}
          input={<OutlinedInput label="Select existing credential" />}
          renderValue={() => (
            <div>{selectedCredential !== null ? selectedCredential.name : ''}</div>
          )}
          MenuProps={{
            anchorOrigin: {
              vertical: 'bottom',
              horizontal: 'left',
            },
            transformOrigin: {
              vertical: 'top',
              horizontal: 'left',
            },
            getContentAnchorEl: null,
            style: {
              maxHeight: 48 * 4.5 + 8,
              width: 250,
              zIndex: 10000,
            },
            PaperProps: {
              style: {
                zIndex: 10000,
              },
            },
          }}
        >
          {existingCredentials &&
            existingCredentials?.map((credential) => (
              <MenuItem key={credential.id} value={credential.id} name={credential.name}>
                <Checkbox checked={selectedCredential?.id === credential.id} />
                <ListItemText primary={credential.name} />
              </MenuItem>
            ))}
        </Select>
      </FormControl>
      <p style={{ display: 'flex', justifyContent: 'center' }}>-OR-</p>
      <p>Configure a new credential to use for this connection</p>
      <RJSFWrapper
        key="register-connection-rjsf-form"
        jsonSchema={sharedData?.schemas?.credential}
        liveValidate={true}
        formRef={formRef}
        disabled={selectedCredential !== null || credentialLocked}
        onChange={handleChange}
      />
      <Box
        style={{
          background: 'rgba(0, 211, 169, 0.05)',
          padding: '0.4rem',
          margin: '1rem 0',
        }}
      >
        <Typography style={{ fontSize: 'inherit' }}>
          <Checkbox
            id="bypass_verification"
            disabled={credentialLocked}
            color="success"
            onChange={(e) => {
              setSkipCredentialVerification(e.target.checked);
              setDisableVerify(!e.target.checked);
            }}
          />
          <label fontSize="inherit" for="bypass_verification">
            Bypass connection verification
          </label>
        </Typography>
      </Box>
      {isSuccess !== null && (
        <Notification
          type={isSuccess ? 'success' : 'error'}
          title={!isSuccess && failedStep === 'connect' ? 'Connection Failed' : undefined}
          message={
            isSuccess
              ? `Credential for ${sharedData?.kind} created`
              : failedStep === 'connect'
                ? `Connecting to ${sharedData?.kind} failed`
                : `Credential for ${sharedData?.kind} verification failed`
          }
          retry={!isSuccess}
          onRetry={retryFailedStep}
        />
      )}
      {connectFailed && (
        <Typography variant="body2" color="text.secondary" style={{ paddingLeft: '16px' }}>
          This credential is saved for this connection and can&apos;t be changed here. To try a
          different one, cancel and register the connection again.
        </Typography>
      )}
    </StepperContent>
  );
};

export const Finish = ({ sharedData }) => {
  const cancelCallback = () => {
    sharedData.onClose();
  };

  return (
    <StepperContent
      {...FinishContent}
      handleCallback={cancelCallback}
      disabled={false}
    ></StepperContent>
  );
};
