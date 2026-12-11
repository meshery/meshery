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

type ExistingCredential = NonNullable<
  ReturnType<typeof useAllUserCredentials>['credentials']
>[number];

const CONNECTION_TYPES = ['Prometheus Connection', 'Grafana Connection'];

const schema = selectCompSchema(
  CONNECTION_TYPES,
  'Select one of the available Connection type',
  'Select type of Connection to register',
  'selectedConnectionType',
);

export const SelectConnection = ({ setSharedData, handleNext }) => {
  const formRef = useRef();
  const [processConnectionRegistration] = useProcessConnectionRegistrationMutation();

  const handleRegisterConnection = async (componentName: string) => {
    try {
      // `initialize` returns the registration bootstrap: the kind's connection
      // (and credential) registry component definitions plus the tracker id.
      const result = await processConnectionRegistration({
        body: {
          kind: componentName,
          status: 'initialize',
        },
      }).unwrap();

      // Component definitions carry their RJSF form schema as a JSON-encoded
      // string under `schema`; the generated response types them as plain
      // objects.
      const connectionComponent = result?.connection as { schema?: string } | undefined;
      const credentialComponent = result?.credential as { schema?: string } | undefined;
      const schemaObj = {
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
      console.error('Failed to register connection:', error);
    }
  };

  const handleCallback = () => {
    handleNext();
  };

  const handleChange = (data) => {
    if (data?.selectedConnectionType) {
      const selectedConnectionType = data.selectedConnectionType;
      // The selectedConnectionType is the concatentaion of connectionType, ' ' and 'Connection' suffix.
      // Therefore, when initiating connection we are removing ' ' and suffix so that correct schema is retrieved.
      handleRegisterConnection(
        selectedConnectionType.slice(0, selectedConnectionType.indexOf(' ')),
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
        onChange={handleChange}
      />
    </StepperContent>
  );
};

export const ConnectionDetails = ({ sharedData, setSharedData, handleNext }) => {
  const formRef = React.createRef();
  const [selectedEndpoint, setSelectedEndpoint] = useState<string | null>(null);
  // stores selected endpoint just before dropdown is closed
  const [prevSelectedEndpoint, setPrevSelectedEndpoint] = useState<string | null>(null);

  useEffect(() => {
    ConnectionDetailContent.title = `Connecting to ${sharedData?.kind}`;
  }, [sharedData?.connection]);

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
  const [processConnectionRegistration] = useProcessConnectionRegistrationMutation();
  const [selectedCredential, setSelectedCredential] =
    useState<ExistingCredential | null>(null);
  const [prevSelectedCredential, setPrevSelectedCredential] = useState<string | null>(null);
  const [formState, setFormState] = useState<Record<string, unknown> | null>(null);
  const [skipCredentialVerification, setSkipCredentialVerification] = useState(false);
  const [isSuccess, setIsSuccess] = React.useState<boolean | null>(null);
  const formRef = React.createRef();

  useEffect(() => {
    CredentialDetailContent.title = `Credential for ${sharedData?.kind}`;
  }, [sharedData?.kind]);

  // Enable verification only when the user has supplied a credential or opted to bypass it.
  const hasSelectedCredential = Boolean(selectedCredential);
  const hasSecret =
    typeof formState?.secret === 'string' &&
    formState.secret.trim().length > 0;
  const disableVerify =
    !skipCredentialVerification &&
    !hasSelectedCredential &&
    !hasSecret;

  const buildCredentialSecret = () => {
    if (!selectedCredential) {
      return formState;
    }

    return {
      id: selectedCredential.id,
      name: selectedCredential.name,
      // Which persisted shape holds the auth material is not this component's
      // business - see ui/utils/credentialSecret.ts for the shape catalogue.
      secret: resolveCredentialAuthSecret(selectedCredential.secret),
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

  const verifyConnection = async () => {
    try {
      // A 2xx (empty body) is the success signal for non-initialize events;
      // failures reject through unwrap().
      await processConnectionRegistration({ body: buildRegistrationEvent('register') }).unwrap();
      setIsSuccess(true);
      handleConnectToConnection();
    } catch (error) {
      console.error('Error verifying connection:', error);
      setIsSuccess(false);
    }
  };

  const handleConnectToConnection = async () => {
    try {
      await processConnectionRegistration({ body: buildRegistrationEvent('connect') }).unwrap();
      setIsSuccess(true);
    } catch (error) {
      console.error('Error connecting to connection:', error);
      setIsSuccess(false);
    }
  };

  const handleCallback = () => {
    if (isSuccess === null || isSuccess === false) {
      verifyConnection();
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
    const credential = existingCredentials?.find((credential) => credential.id === id) ?? null;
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

  return (
    <StepperContent
      {...CredentialDetailContent}
      handleCallback={handleCallback}
      cancelCallback={cancelCallback}
      disabled={disableVerify}
      btnText={isSuccess === null || isSuccess === false ? 'Verify Connection' : 'Next'}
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
          id="credential-checkbox"
          onChange={handleSelectCredential}
          value={selectedCredential?.id ?? ''}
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
          {existingCredentials?.map((credential) => (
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
        disabled={Boolean(selectedCredential)}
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
            color="success"
            checked={skipCredentialVerification}
            onChange={(e) => {
              setSkipCredentialVerification(e.target.checked);
            }}
          />
          <label htmlFor="bypass_verification">
            Bypass connection verification
          </label>
        </Typography>
      </Box>
      {isSuccess !== null && (
        <Notification
          type={isSuccess ? 'success' : 'error'}
          message={`Credential for ${sharedData?.kind} ${
            isSuccess ? 'created' : 'verification failed'
          }`}
          retry={!isSuccess}
          onRetry={() => verifyConnection()}
        />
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
    />
  );
};
