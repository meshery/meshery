import React, { useCallback, useEffect, useRef, useState } from 'react';
import {
  Button,
  Divider,
  MenuItem,
  SettingsIcon,
  TextField,
  Grid2,
  Typography,
  styled,
  gray,
  charcoal,
  NoSsr,
  useHasPermission,
} from '@sistent/sistent';
import { useRouter } from 'next/router';
import MesheryAdapterPlayComponent from './MesheryAdapterPlayComponent';
import { useDispatch, useSelector } from 'react-redux';
import { setAdapter } from '@/store/slices/adapter';
import { Keys } from '@meshery/schemas/permissions';
import DefaultError from './general/error-404/index';

const StyledButton = styled(Button)(({ theme }) => ({
  marginTop: theme.spacing(3),
  marginLeft: theme.spacing(1),
}));

const StyledIcon = styled(SettingsIcon)(({ theme }) => ({
  fontSize: 23,
  width: theme.spacing(2.5),
  marginRight: theme.spacing(0.5),
  alignSelf: 'flex-start',
}));

const PlayRoot = styled('div')(({ theme }) => ({
  padding: theme.spacing(0),
  marginBottom: theme.spacing(2),
}));

export const PaneSection = styled('div')(({ theme }) => ({
  backgroundColor: theme.palette.mode === 'dark' ? gray[20] : charcoal[90],
  padding: theme.spacing(2.5),
  borderRadius: 4,
}));

const AlreadyConfigured = styled('div')({
  textAlign: 'center',
  height: '100%',
  display: 'flex',
  justifyContent: 'center',
  alignItems: 'center',
  flexDirection: 'column',
});

const MesheryPlayComponent = () => {
  const router = useRouter();
  const dispatch = useDispatch();
  const { meshAdapters } = useSelector((state) => state.adapter);
  const canViewAdapter = useHasPermission(
    Keys.InfrastructureManagementViewCloudNativeInfrastructure,
  );
  // Initialize state
  const [adapter, setAdapterState] = useState(() => {
    if (meshAdapters && meshAdapters.length > 0) {
      return meshAdapters[0];
    }
    return {};
  });

  const prevAdaptersLengthRef = useRef<number | undefined>(undefined);

  // Only `?adapter=` query navigations are supported (not hash-only deep links).
  const handleRouteChange = useCallback(() => {
    const queryParam = router?.query?.adapter;
    if (queryParam) {
      const selectedAdapter = meshAdapters.find(
        ({ adapterLocation }) => adapterLocation === queryParam,
      );
      if (selectedAdapter) {
        setAdapterState(selectedAdapter);
        return;
      }
    }

    if (meshAdapters && meshAdapters.length > 0) {
      setAdapterState(meshAdapters[0]);
    }
  }, [router?.query?.adapter, meshAdapters]);

  useEffect(() => {
    router.events.on('routeChangeComplete', handleRouteChange);

    return () => {
      router.events.off('routeChangeComplete', handleRouteChange);
    };
  }, [router.events, handleRouteChange]);

  useEffect(() => {
    const currentLength = meshAdapters?.length;
    if (prevAdaptersLengthRef.current === currentLength) {
      return;
    }
    prevAdaptersLengthRef.current = currentLength;
    if (currentLength > 0) {
      handleRouteChange();
    }
  }, [meshAdapters?.length, handleRouteChange]);

  const handleConfigure = () => {
    router.push('/settings?settingsCategory=Adapters');
  };

  const pickImage = (adapter) => {
    let image = '/static/img/meshery-logo/meshery-logo.png';
    let imageIcon = <img src={image} style={{ width: '24px' }} alt="Meshery Logo" />;
    if (adapter && adapter.name) {
      image = `/static/img/${adapter.name.toLowerCase()}.svg`;
      imageIcon = <img src={image} style={{ width: '24px' }} alt={`${adapter.name} Logo`} />;
    }
    return imageIcon;
  };

  const handleAdapterChange = () => {
    return (event) => {
      if (event.target.value !== '') {
        const selectedAdapter = meshAdapters.find(
          ({ adapterLocation }) => adapterLocation === event.target.value,
        );
        if (selectedAdapter) {
          setAdapterState(selectedAdapter);
          dispatch(setAdapter({ selectedAdapter: selectedAdapter.name }));
        }
      }
    };
  };

  const renderIndividualAdapter = () => {
    const queryParam = router?.query?.adapter;
    if (!queryParam) return '';
    let adapCount = 0;
    const targetAdapter = meshAdapters.find((adap) => adap.adapterLocation === queryParam);
    if (targetAdapter) {
      meshAdapters.forEach((ad) => {
        if (ad.name === targetAdapter.name) adapCount += 1;
      });
      const imageIcon = pickImage(targetAdapter);
      return (
        <>
          <MesheryAdapterPlayComponent
            adapter={targetAdapter}
            adapCount={adapCount}
            adapter_icon={imageIcon}
          />
        </>
      );
    }
    return '';
  };

  if (!canViewAdapter) {
    return (
      <DefaultError permissionKey={Keys.InfrastructureManagementViewCloudNativeInfrastructure} />
    );
  }

  if (meshAdapters.length === 0) {
    return (
      <NoSsr>
        <>
          <AlreadyConfigured>
            <Typography variant="h6">Adapter Unavailable</Typography>
            <Typography variant="subtitle1">Connect Meshery Adapter(s) in Settings</Typography>
            <StyledButton
              variant="contained"
              color="primary"
              size="large"
              onClick={handleConfigure}
              startIcon={<StyledIcon />}
            >
              Configure Settings
            </StyledButton>
          </AlreadyConfigured>
        </>
      </NoSsr>
    );
  }

  if (router?.query?.adapter) {
    const indContent = renderIndividualAdapter();
    if (indContent !== '') {
      return indContent;
    }
  }

  const imageIcon = pickImage(adapter);

  return (
    <>
      <NoSsr>
        <PlayRoot>
          <Grid2 container size="grow">
            <Grid2 size={{ xs: 12 }}>
              <PaneSection>
                <TextField
                  select
                  id="adapter_id"
                  name="adapter_name"
                  label="Select Meshery Adapter"
                  data-cy="lifecycle-service-mesh-type"
                  fullWidth
                  value={adapter && adapter.adapterLocation ? adapter.adapterLocation : ''}
                  margin="normal"
                  variant="outlined"
                  sx={{
                    display: 'flex',
                  }}
                  onChange={handleAdapterChange()}
                  SelectProps={{
                    MenuProps: {
                      anchorOrigin: {
                        vertical: 'bottom',
                        horizontal: 'left',
                      },
                      transformOrigin: {
                        vertical: 'top',
                        horizontal: 'left',
                      },
                    },
                  }}
                >
                  {meshAdapters.map((ada) => (
                    <MenuItem
                      key={ada.adapterLocation}
                      value={ada.adapterLocation}
                      sx={{
                        display: 'flex',
                      }}
                    >
                      {pickImage(ada)}
                      <Typography variant="body1" sx={{ ml: 1 }}>
                        {ada.adapterLocation}
                      </Typography>
                    </MenuItem>
                  ))}
                </TextField>
              </PaneSection>
            </Grid2>
          </Grid2>
        </PlayRoot>
        <Divider variant="fullWidth" light />
        {adapter && adapter.adapterLocation && (
          <MesheryAdapterPlayComponent adapter={adapter} adapter_icon={imageIcon} />
        )}
      </NoSsr>
    </>
  );
};

export default MesheryPlayComponent;
