import React, { useEffect, useState, useRef } from 'react';
import {
  Grid2,
  Chip,
  Button,
  TextField,
  Tooltip,
  Avatar,
  styled,
  PROMPT_VARIANTS,
} from '@sistent/sistent';
import { NoSsr } from '@sistent/sistent';
import ReactSelectWrapper from './general/ReactSelectWrapper';
import _PromptComponent, { PromptRef } from './general/PromptComponent';

import changeAdapterState from '@/graphql/mutations/AdapterStatusMutation';
import { useNotification } from '../utils/hooks/useNotification';
import { EVENT_TYPES } from '../lib/event-types';
import BadgeAvatars from './general/CustomAvatar';
import { Keys } from '@meshery/schemas/permissions';

import { iconMedium } from 'css/icons.styles';
import {
  getRunningAdaptersQuery,
  useGetAdaptersQuery,
  useGetAvailableAdaptersQuery,
  useLazyPingAdapterQuery,
  useManageAdapterMutation,
} from '@/rtk-query/system';
import { isPreferenceSavedLocallyError, useLazyGetUserPrefQuery } from '@/rtk-query/user';
import { updateProgress } from '@/store/slices/mesheryUi';
import { useDispatch, useSelector } from 'react-redux';
import type { store } from '@/store';
import { updateAdaptersInfo } from '@/store/slices/adapter';

const WrapperStyledDiv = styled('div')(({ theme }) => ({
  padding: theme.spacing(5),
  backgroundColor: theme.palette.background.card,
  borderBottomLeftRadius: theme.spacing(1),
  borderBottomRightRadius: theme.spacing(1),
  marginTop: theme.spacing(2),
  marginBottom: theme.spacing(2),
}));

const AdapterButtons = styled('div')({
  display: 'flex',
  justifyContent: 'flex-end',
  paddingTop: '2rem',
});

const AdapterButton = styled(Button)(({ theme }) => ({
  marginLeft: theme.spacing(1),
}));

const AlignRight = styled('div')(({ theme }) => ({
  textAlign: 'right',
  marginBottom: theme.spacing(2),
}));

const AdapterChipStyled = styled(Chip)(({ theme }) => ({
  marginRight: theme.spacing(1),
  marginBottom: theme.spacing(1),
}));

const STATUS = {
  DEPLOYED: 'DEPLOYED',
  UNDEPLOYED: 'UNDEPLOYED',
  DEPLOYING: 'DEPLOYING',
  UNDEPLOYING: 'UNDEPLOYING',
};

const MeshAdapterConfigComponent = () => {
  const labelRef = useRef(null);
  const modalRef = useRef<PromptRef>(null);
  const isDeletingRef = useRef(false);
  const isMountedRef = useRef(true);
  const isRefreshingAdaptersRef = useRef(false);
  const refreshAdaptersAgainRef = useRef(false);
  const { meshAdapters: globalAdapters, meshAdaptersts: meshAdapterStates } = useSelector(
    (state) => state.adapter,
  );
  const [meshAdapters, setMeshAdapters] = useState(globalAdapters);
  const [ts, setTs] = useState(meshAdapterStates);
  const [meshLocationURLError, setMeshLocationURLError] = useState(false);
  const [selectedAvailableAdapterError, setSelectedAvailableAdapterError] = useState(false);
  const [adapterStates, setAdapterStates] = useState(meshAdapterStates);
  const [meshLocationURL, setMeshLocationURL] = useState();
  const [meshDeployURL, setMeshDeployURL] = useState('');
  const [meshDeployURLError, setMeshDeployURLError] = useState();
  const [selectedAvailableAdapter, setSelectedAvailableAdapter] = useState();
  const { notify } = useNotification();

  const dispatch = useDispatch<typeof store.dispatch>();
  const { data: adapters, refetch: refetchAdapters } = useGetAdaptersQuery();
  const refreshAdapterURLs = async () => {
    if (!isMountedRef.current) {
      return;
    }

    if (isRefreshingAdaptersRef.current) {
      refreshAdaptersAgainRef.current = true;
      return;
    }

    isRefreshingAdaptersRef.current = true;

    try {
      do {
        while (isMountedRef.current) {
          const pendingQuery = dispatch(getRunningAdaptersQuery());

          if (!pendingQuery) break;

          await pendingQuery;
        }

        if (!isMountedRef.current) return;

        refreshAdaptersAgainRef.current = false;
        await refetchAdapters();
      } while (isMountedRef.current && refreshAdaptersAgainRef.current);
    } finally {
      isRefreshingAdaptersRef.current = false;
    }
  };
  const { data: availableAdaptersData } = useGetAvailableAdaptersQuery();
  const [pingAdapter] = useLazyPingAdapterQuery();
  const [manageAdapter] = useManageAdapterMutation();
  const [getUserPref] = useLazyGetUserPrefQuery();

  useEffect(() => {
    isMountedRef.current = true;

    return () => {
      isMountedRef.current = false;
    };
  }, []);

  const setAdapterURLs =
    adapters?.map((res) => ({
      value: res.adapterLocation,
      label: res.adapterLocation,
    })) || [];

  const availableAdapters =
    availableAdaptersData?.map((res) => ({
      value: res.adapterLocation,
      label: res.name,
    })) || [];

  useEffect(() => {
    if (meshAdapterStates > ts) {
      setMeshAdapters(meshAdapters);
      setTs(meshAdapterStates);
    }
  }, [meshAdapterStates, ts]);

  useEffect(() => {
    setAdapterStatesFunction();
  }, [meshAdapters]);

  const setAdapterStatesFunction = () => {
    const initialAdapterStates = {};

    meshAdapters.forEach((adapter) => {
      const label = adapter.name.toUpperCase();
      initialAdapterStates[label] = STATUS.UNDEPLOYED;
    });

    setAdapterStates(initialAdapterStates);
  };

  const getStatusColor = (status) => {
    if (status === STATUS.DEPLOYED) {
      return '#00B39F';
    } else if (status === STATUS.UNDEPLOYED) {
      return '#808080';
    } else if (status === STATUS.DEPLOYING) {
      return '#EBC017';
    } else if (status === STATUS.UNDEPLOYING) {
      return '#E75225';
    }
  };

  // const handleChange = (name) => (event) => {
  //   if (name === "meshLocationURL" && event.target.value !== "") {
  //     setMeshLocationURLError(false);
  //   }

  //   setStateValues(prevState => ({
  //     ...prevState,
  //     [name] : event.target.value
  //   }));
  // };
  const handleMeshLocURLChange = (newValue) => {
    if (typeof newValue !== 'undefined') {
      setMeshLocationURL(newValue);
      setMeshLocationURLError(false);
    }
  };
  const handleDeployPortChange = (newValue) => {
    if (typeof newValue !== 'undefined') {
      setMeshDeployURL(newValue.value);
      setMeshDeployURLError(false);
    }
  };

  const handleAvailableAdapterChange = (newValue) => {
    if (typeof newValue !== 'undefined') {
      // Trigger label animation manually
      labelRef.current.querySelector('label').classList.add('MuiInputLabel-shrink');
      setSelectedAvailableAdapter(newValue);
      setSelectedAvailableAdapterError(false);

      if (newValue && !newValue.__isNew__) {
        setMeshDeployURL(newValue.value);
        setMeshDeployURLError(false);
      } else {
        setMeshDeployURL('');
      }
    }
  };

  const handleSubmit = () => {
    if (!meshLocationURL || !meshLocationURL.value || meshLocationURL.value === '') {
      setMeshLocationURLError(true);
      return;
    }

    submitConfig();
  };

  const applyConfiguredAdapters = (updatedAdapters, message, eventType) => {
    updateProgress({ showProgress: false });
    setMeshAdapters(updatedAdapters);
    setMeshLocationURL('');
    notify({ message, event_type: eventType });
    dispatch(updateAdaptersInfo({ meshAdapters: updatedAdapters }));
  };

  const submitConfig = async () => {
    const submittedLocation = meshLocationURL.value;
    updateProgress({ showProgress: true });

    try {
      const result = await manageAdapter({
        meshLocationURL: submittedLocation,
      }).unwrap();

      if (result) {
        applyConfiguredAdapters(result, 'Adapter configured.', EVENT_TYPES.SUCCESS);
      } else {
        updateProgress({ showProgress: false });
      }
    } catch (error) {
      if (isPreferenceSavedLocallyError(error)) {
        let updatedAdapters;
        try {
          const refreshed = await getUserPref();
          if (
            !refreshed?.isError &&
            !refreshed?.error &&
            Array.isArray(refreshed?.data?.meshAdapters)
          ) {
            updatedAdapters = refreshed.data.meshAdapters;
          }
        } catch {
          updatedAdapters = undefined;
        }

        if (!updatedAdapters) {
          const alreadyPresent = meshAdapters.some(
            (adapter) => adapter.adapterLocation === submittedLocation,
          );
          updatedAdapters = alreadyPresent
            ? meshAdapters
            : [
                ...meshAdapters,
                {
                  adapterLocation: submittedLocation,
                  name: '',
                  version: '',
                  uniqueID: submittedLocation,
                },
              ];
        }

        applyConfiguredAdapters(
          updatedAdapters,
          'Adapter configured locally, but remote synchronization was not queued.',
          EVENT_TYPES.WARNING,
        );
        return;
      }

      handleError('Adapter was not configured due to an error')(error);
    }
  };

  const handleDelete = (adapterLoc) => async () => {
    if (!modalRef.current) {
      return;
    }

    let response: string;
    try {
      response = await modalRef.current.show({
        title: 'Delete Adapter?',
        subtitle: `Are you sure you want to delete adapter "${adapterLoc}"?`,
        primaryOption: 'DELETE',
        variant: PROMPT_VARIANTS.DANGER,
      });
    } catch (error) {
      handleError('Failed to display confirmation prompt')(error);
      return;
    }

    if (response !== 'DELETE') {
      return;
    }

    if (isDeletingRef.current) {
      return;
    }

    isDeletingRef.current = true;
    updateProgress({ showProgress: true });

    try {
      const result = await manageAdapter({
        method: 'DELETE',
        adapter: adapterLoc,
      }).unwrap();

      updateProgress({ showProgress: false });

      if (result) {
        setMeshAdapters(result);
        notify({ message: 'Adapter removed.', event_type: EVENT_TYPES.SUCCESS });
        dispatch(updateAdaptersInfo({ meshAdapters: result }));
      }
    } catch (error) {
      handleError('Adapter was not removed due to an error')(error);
    } finally {
      isDeletingRef.current = false;
    }
  };

  const handleClick = (adapterLoc) => async () => {
    updateProgress({ showProgress: true });

    try {
      const result = await pingAdapter(adapterLoc).unwrap();

      updateProgress({ showProgress: false });

      if (result) {
        notify({ message: 'Adapter was pinged.', event_type: EVENT_TYPES.SUCCESS });
      }
    } catch (error) {
      handleError('Error pinging adapter')(error);
    }
  };

  const handleAdapterDeploy = () => {
    if (
      !selectedAvailableAdapter ||
      !selectedAvailableAdapter.value ||
      selectedAvailableAdapter.value === ''
    ) {
      setSelectedAvailableAdapterError(true);
      return;
    }

    if (!meshDeployURL || meshDeployURL === '') {
      setMeshDeployURLError(true);
      return;
    }

    const adapterLabel = selectedAvailableAdapter.label.replace(/^meshery-/, '').toUpperCase();
    const stateBeforeDeploy = adapterStates[adapterLabel];
    setAdapterStates((prevState) => ({
      ...prevState,
      [adapterLabel]: STATUS.DEPLOYING,
    }));

    updateProgress({ showProgress: true });

    const variables = {
      status: 'ENABLED',
      adapter: selectedAvailableAdapter.label,
      targetPort: meshDeployURL,
    };

    changeAdapterState((response, errors) => {
      updateProgress({ showProgress: false });

      // Relay passes null for errors on success, so check for a value.
      if (errors) {
        handleError('Unable to deploy adapter')(errors);
        setAdapterStates((prevState) => ({
          ...prevState,
          [adapterLabel]: stateBeforeDeploy,
        }));
        return;
      }

      setAdapterStates((prevState) => ({
        ...prevState,
        [adapterLabel]: STATUS.DEPLOYED,
      }));
      void refreshAdapterURLs();
      notify({
        message: 'Adapter ' + response.adapterStatus.toLowerCase(),
        event_type: EVENT_TYPES.SUCCESS,
      });
    }, variables);
  };

  const handleAdapterUndeploy = () => {
    if (!meshLocationURL || !meshLocationURL.value || meshLocationURL.value === '') {
      setMeshLocationURLError(true);
      return;
    }

    const submittedURL = meshLocationURL.value;
    updateProgress({ showProgress: true });

    const targetPort = (() => {
      if (!meshLocationURL.value) {
        return null;
      }

      if (meshLocationURL.value.includes(':')) {
        return meshLocationURL.value.split(':')[1];
      }

      return meshLocationURL.value;
    })();

    const adapterName = (() => {
      if (!meshLocationURL.value) {
        return null;
      }

      if (meshLocationURL.value.includes(':')) {
        return meshLocationURL.value.split(':')[0];
      }

      return meshLocationURL.value;
    })();

    const adapterLabel = (
      availableAdapters.find((adapter) => adapter.value === targetPort)?.label || ''
    )
      .replace(/^meshery-/, '')
      .toUpperCase();

    const stateBeforeUndeploy = adapterStates[adapterLabel];
    setAdapterStates((prevState) => ({
      ...prevState,
      [adapterLabel]: STATUS.UNDEPLOYING,
    }));

    const variables = {
      status: 'DISABLED',
      adapter: adapterName,
      targetPort: targetPort,
    };

    changeAdapterState((response, errors) => {
      updateProgress({ showProgress: false });

      if (errors) {
        handleError('Unable to undeploy adapter')(errors);
        setAdapterStates((prevState) => ({
          ...prevState,
          [adapterLabel]: stateBeforeUndeploy,
        }));
        return;
      }

      notify({
        message: 'Adapter ' + response.adapterStatus.toLowerCase(),
        event_type: EVENT_TYPES.SUCCESS,
      });

      setAdapterStates((prevState) => ({
        ...prevState,
        [adapterLabel]: STATUS.UNDEPLOYED,
      }));
      setMeshLocationURL((currentURL) => (currentURL?.value === submittedURL ? '' : currentURL));
      void refreshAdapterURLs();
    }, variables);
  };

  const handleError = (msg) => (error) => {
    updateProgress({ showProgress: false });
    notify({ message: msg, event_type: EVENT_TYPES.ERROR, details: error.toString() });
  };

  const configureTemplate = () => {
    let showAdapters = '';
    if (meshAdapters.length > 0) {
      showAdapters = (
        <AlignRight>
          {meshAdapters.map((adapter) => {
            let image = '/static/img/meshery-logo/meshery-logo.png';
            if (adapter.name) {
              image = '/static/img/' + adapter.name.toLowerCase() + '.svg';
            }

            return (
              <Tooltip
                key={adapter.uniqueID}
                title={`Meshery Adapter for
                        ${adapter.name
                          .toLowerCase()
                          .split(' ')
                          .map((s) => s.charAt(0).toUpperCase() + s.substring(1))
                          .join(' ')} (${adapter.version})`}
              >
                <AdapterChipStyled
                  label={adapter.adapterLocation}
                  onDelete={handleDelete(adapter.adapterLocation)}
                  onClick={handleClick(adapter.adapterLocation)}
                  icon={
                    // logoIcon
                    <BadgeAvatars color={getStatusColor(adapterStates[adapter.name])}>
                      <Avatar alt={adapter.name} src={image} style={iconMedium} />
                    </BadgeAvatars>
                  }
                  variant="outlined"
                  data-cy="chipAdapterLocation"
                />
              </Tooltip>
            );
          })}
        </AlignRight>
      );
    }

    return (
      <NoSsr>
        <WrapperStyledDiv data-cy="mesh-adapter-connections">
          {showAdapters}

          <Grid2 container spacing={1} alignItems="flex-end" size="grow">
            <Grid2 data-cy="mesh-adapter-url" size={{ xs: 12 }}>
              <ReactSelectWrapper
                onChange={handleMeshLocURLChange}
                options={setAdapterURLs}
                value={meshLocationURL}
                // placeholder={'Mesh Adapter URL'}
                label="Mesh Adapter URL"
                error={meshLocationURLError}
              />
            </Grid2>
          </Grid2>
          <React.Fragment>
            <AdapterButtons>
              <AdapterButton
                type="submit"
                variant="contained"
                data-testid="adapter-undeploy-button"
                color="primary"
                size="large"
                onClick={handleAdapterUndeploy}
                permissionKey={Keys.InfrastructureManagementUndeployCloudNativeInfrastructure}
              >
                Undeploy
              </AdapterButton>
              <AdapterButton
                type="submit"
                variant="contained"
                data-testid="adapter-connect-button"
                color="primary"
                size="large"
                onClick={handleSubmit}
                data-cy="btnSubmitMeshAdapter"
                permissionKey={Keys.MesherySystemConnectAdapter}
              >
                Connect
              </AdapterButton>
            </AdapterButtons>
          </React.Fragment>
          <Grid2
            container
            spacing={1}
            alignItems="flex-end"
            style={{ marginTop: '50px' }}
            size="grow"
          >
            <Grid2 size={{ xs: 12 }}>
              <ReactSelectWrapper
                onChange={handleAvailableAdapterChange}
                options={availableAdapters}
                value={selectedAvailableAdapter}
                // placeholder={'Mesh Adapter URL'}
                label="Available Adapters"
                data-testid="adapters-available-label"
                error={selectedAvailableAdapterError}
              />
            </Grid2>
          </Grid2>
          <Grid2
            container
            spacing={1}
            alignItems="flex-end"
            justifyContent="flex-end"
            size="grow"
            sx={{ pt: 4 }}
          >
            <div ref={labelRef}>
              <TextField
                id="deployPort"
                type="text"
                label="Enter Port"
                variant="standard"
                onChange={(e) => handleDeployPortChange(e.target as HTMLInputElement)}
                value={meshDeployURL}
                error={meshDeployURLError}
              />
            </div>
            <React.Fragment>
              <AdapterButton
                type="submit"
                variant="contained"
                data-testid="adapter-deploy-button"
                color="primary"
                size="large"
                onClick={handleAdapterDeploy}
                permissionKey={Keys.InfrastructureManagementDeployCloudNativeInfrastructure}
              >
                Deploy
              </AdapterButton>
            </React.Fragment>
          </Grid2>
          <_PromptComponent ref={modalRef} />
        </WrapperStyledDiv>
      </NoSsr>
    );
  };

  return configureTemplate();
};

export default MeshAdapterConfigComponent;
