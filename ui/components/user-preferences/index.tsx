import React, { useState, useEffect, useRef } from 'react';
import {
  Tab,
  Tabs,
  Typography,
  Grid2,
  FormGroup,
  FormControlLabel,
  Switch,
  IconButton,
  CardContent,
  CardHeader,
  CustomTooltip,
  NoSsr,
  TachometerIcon,
  SettingsCellIcon,
  SettingsRemoteIcon,
  useTheme,
  ErrorBoundary,
  useHasPermission,
} from '@sistent/sistent';
import CopyIcon from '../../assets/icons/CopyIcon';
import {
  StatsWrapper,
  ProviderCard,
  RootContainer,
  BoxWrapper,
  Divider,
  GridCapabilityHeader,
  GridExtensionHeader,
  GridExtensionItem,
  StyledPaper,
  TabLabel,
  HideScrollbar,
  IconStyled,
  FormLegend,
  FormContainerWrapper,
  FormGroupWrapper,
} from './style';
import ExtensionSandbox from '../ExtensionSandbox';
import RemoteComponent from '../general/RemoteComponent';
import ExtensionPointSchemaValidator from '../../utils/ExtensionPointSchemaValidator';
import MesherySettingsPerformanceComponent from '../settings/MesherySettingsPerformanceComponent';
import { iconMedium } from '../../css/icons.styles';
import { EVENT_TYPES } from '../../lib/event-types';
import { useNotification } from '../../utils/hooks/useNotification';
import { useWindowDimensions } from '@/utils/dimension';
import { isLocalProvider } from '@/utils/provider';
import {
  useGetProviderCapabilitiesQuery,
  useGetUserPrefQuery,
  useUpdateUserPrefMutation,
  useUpdateUserPrefWithContextMutation,
  isPreferenceSavedLocallyError,
} from '@/rtk-query/user';
import { PREFERENCE_SAVED_LOCALLY_WARNING } from '@/rtk-query/preferenceSyncError';
import { ThemeTogglerCore } from '@/theme/hooks';
import { SecondaryTab, SecondaryTabs } from '../dashboard/style';
import { useDispatch, useSelector } from 'react-redux';
import { toggleCatalogContent, updateProgress } from '@/store/slices/mesheryUi';
import { Keys } from '@meshery/schemas/permissions';
import DefaultError from '../general/error-404/index';
import { CATALOG_CONTENT_PREFERENCE_KEY } from '@/utils/hooks/useSyncCatalogContentPreference';
import { copyTextToClipboard } from '@/utils/clipboard';

interface ThemeComponentProps {
  mode: 'light' | 'dark';
  toggleTheme: () => void;
}

interface UserPreferenceProps {
  anonymousStats?: boolean;
  perfResultStats?: boolean;
  classes?: Record<string, string>;
}

interface ProviderCapability {
  feature: string;
  endpoint: string;
}

interface ProviderExtension {
  component: string;
  type: string;
}

interface _ProviderInfo {
  providerName?: string;
  providerType?: string;
  providerUrl?: string;
  providerDescription?: string[];
  capabilities?: ProviderCapability[];
  extensions?: Record<string, ProviderExtension[]>;
  [key: string]: unknown;
}

interface ExtensionPreferences {
  catalogContent?: boolean;
  [key: string]: unknown;
}

interface _UserData {
  usersExtensionPreferences?: ExtensionPreferences;
  remoteProviderPreferences?: {
    theme?: string;
  };
}

const ThemeToggler: React.FC = () => {
  const Component: React.FC<ThemeComponentProps> = ({ mode, toggleTheme }) => {
    return (
      <div>
        <Switch
          color="primary"
          checked={mode === 'dark'}
          onChange={() => {
            toggleTheme();
          }}
        />
        Dark Mode
      </div>
    );
  };

  return <ThemeTogglerCore Component={Component}></ThemeTogglerCore>;
};

const UserPreference: React.FC<UserPreferenceProps> = (props) => {
  const [anonymousStats, setAnonymousStats] = useState(props.anonymousStats);
  const [perfResultStats, setPerfResultStats] = useState(props.perfResultStats);
  // Both analytics switches are saved in one request that carries both
  // values, so only one save runs at a time and a failed save restores the
  // last values the server confirmed.
  const [isAnalyticsSaving, setIsAnalyticsSaving] = useState(false);
  const analyticsSaveInFlightRef = useRef(false);
  const lastSavedAnalyticsRef = useRef({
    anonymousUsageStats: props.anonymousStats,
    anonymousPerfResults: props.perfResultStats,
  });
  const [tabVal, setTabVal] = useState(0);
  const [userPrefs, setUserPrefs] = useState(ExtensionPointSchemaValidator('userPrefs')());
  const [catalogContent, setCatalogContent] = useState(true);
  const lastSavedCatalogContentRef = useRef(true);
  const catalogSaveInFlightRef = useRef(false);
  const [extensionPreferences, setExtensionPreferences] = useState({});
  const [capabilitiesLoaded, setCapabilitiesLoaded] = useState(false);
  const { width } = useWindowDimensions();
  const [value, setValue] = useState(0);
  const [providerInfo, setProviderInfo] = useState<_ProviderInfo>({});
  const theme = useTheme();
  const dispatch = useDispatch();
  const { providerCapabilities } = useSelector((state) => state.ui);
  const canViewUserPreferences = useHasPermission(Keys.ExtensibilityViewMesheryUserPreferences);
  const {
    data: userData,
    isSuccess: isUserDataFetched,
    isFetching: isUserDataFetching,
    isError: isUserDataError,
    error: userDataError,
  } = useGetUserPrefQuery(undefined, { skip: !canViewUserPreferences });

  const { data: capabilitiesData, isSuccess: isCapabilitiesDataFetched } =
    useGetProviderCapabilitiesQuery(undefined, { skip: !canViewUserPreferences });

  const [updateUserPref] = useUpdateUserPrefMutation();
  const [updateCatalogPreference, { isLoading: isCatalogSaving }] = useUpdateUserPrefMutation({
    fixedCacheKey: CATALOG_CONTENT_PREFERENCE_KEY,
  });
  const [updateUserPrefWithContext] = useUpdateUserPrefWithContextMutation();

  const { notify } = useNotification();

  const handleValChange = (event, newVal) => {
    setValue(newVal);
  };

  const handleCatalogContentToggle = () => {
    if (
      catalogSaveInFlightRef.current ||
      isCatalogSaving ||
      isUserDataFetching ||
      !isUserDataFetched
    ) {
      return;
    }
    catalogSaveInFlightRef.current = true;
    dispatch(toggleCatalogContent({ catalogVisibility: !catalogContent }));
    setCatalogContent(!catalogContent);
    handleCatalogPreference(!catalogContent);
  };

  const handleCatalogPreference = (catalogContent) => {
    let body = Object.assign({}, extensionPreferences);
    body['catalogContent'] = catalogContent;
    updateCatalogPreference({ usersExtensionPreferences: body })
      .unwrap()
      .then(() => {
        lastSavedCatalogContentRef.current = catalogContent;
        notify({
          message: `Catalog Content was ${catalogContent ? 'enab' : 'disab'}led`,
          event_type: EVENT_TYPES.SUCCESS,
        });
      })
      .catch((error) => {
        if (isPreferenceSavedLocallyError(error)) {
          lastSavedCatalogContentRef.current = catalogContent;
          notify({
            message: PREFERENCE_SAVED_LOCALLY_WARNING,
            event_type: EVENT_TYPES.WARNING,
          });
          return;
        }
        const saved = lastSavedCatalogContentRef.current;
        setCatalogContent(saved);
        dispatch(toggleCatalogContent({ catalogVisibility: saved }));
        handleError('There was an error sending your preference')();
      })
      .finally(() => {
        catalogSaveInFlightRef.current = false;
      });
  };

  const handleToggle = (name) => () => {
    if (analyticsSaveInFlightRef.current) {
      return;
    }
    if (name === 'anonymousUsageStats') {
      setAnonymousStats(!anonymousStats);
      handleChange(name, !anonymousStats);
    } else {
      setPerfResultStats(!perfResultStats);
      handleChange(name, !perfResultStats);
    }
  };

  const handleError = (name) => () => {
    updateProgress({ showProgress: false });
    notify({ message: name, event_type: EVENT_TYPES.ERROR });
  };

  const handleChange = (name, resultState) => {
    let val = resultState,
      msg;
    if (name === 'anonymousUsageStats') {
      msg = val
        ? 'Sending anonymous usage statistics was enabled'
        : 'Sending anonymous usage statistics was disabled';
    } else {
      msg = val
        ? 'Sending anonymous performance results was enabled'
        : 'Sending anonymous performance results was disabled';
    }

    const requestBody = JSON.stringify({
      anonymousUsageStats: name === 'anonymousUsageStats' ? val : anonymousStats,
      anonymousPerfResults: name === 'anonymousPerfResults' ? val : perfResultStats,
    });

    analyticsSaveInFlightRef.current = true;
    setIsAnalyticsSaving(true);
    updateProgress({ showProgress: true });
    updateUserPrefWithContext({ body: requestBody })
      .unwrap()
      .then((result) => {
        lastSavedAnalyticsRef.current = JSON.parse(requestBody);
        updateProgress({ showProgress: false });
        if (typeof result !== 'undefined') {
          notify({ message: msg, event_type: val ? EVENT_TYPES.SUCCESS : EVENT_TYPES.INFO });
        }
      })
      .catch((error) => {
        if (isPreferenceSavedLocallyError(error)) {
          // The backend committed this preference locally. Keep the UI in
          // sync with that saved value, while warning that remote sync is pending.
          lastSavedAnalyticsRef.current = JSON.parse(requestBody);
          updateProgress({ showProgress: false });
          notify({
            message: PREFERENCE_SAVED_LOCALLY_WARNING,
            event_type: EVENT_TYPES.WARNING,
          });
          return;
        }

        // The switch was flipped before the request; put it back so it
        // matches the preference that is still saved.
        const saved = lastSavedAnalyticsRef.current;
        if (name === 'anonymousUsageStats') {
          setAnonymousStats(saved.anonymousUsageStats);
        } else {
          setPerfResultStats(saved.anonymousPerfResults);
        }
        handleError('There was an error sending your preference')();
      })
      .finally(() => {
        analyticsSaveInFlightRef.current = false;
        setIsAnalyticsSaving(false);
      });
  };

  const handleTabValChange = (event, newVal) => {
    setTabVal(newVal);
  };

  useEffect(() => {
    if (providerCapabilities && !capabilitiesLoaded) {
      setCapabilitiesLoaded(true); // to prevent re-compute
      setUserPrefs(
        ExtensionPointSchemaValidator('userPrefs')(providerCapabilities?.extensions?.userPrefs),
      );
    }
  }, [providerCapabilities]);

  useEffect(() => {
    if (isUserDataFetched && userData) {
      setExtensionPreferences(userData?.usersExtensionPreferences);
    } else if (isUserDataError) {
      console.error(userDataError);
    }
  }, [isUserDataFetched, userData]);

  const savedCatalogContent = userData?.usersExtensionPreferences?.catalogContent;
  useEffect(() => {
    if (
      isUserDataFetched &&
      typeof savedCatalogContent === 'boolean' &&
      !catalogSaveInFlightRef.current
    ) {
      lastSavedCatalogContentRef.current = savedCatalogContent;
      setCatalogContent(savedCatalogContent);
    }
  }, [isUserDataFetched, savedCatalogContent]);

  useEffect(() => {
    if (isCapabilitiesDataFetched && capabilitiesData) {
      setProviderInfo(capabilitiesData);
    }
  }, [isCapabilitiesDataFetched, capabilitiesData]);

  function convertToTitleCase(str) {
    const words = str.split('_');
    for (let i = 0; i < words.length; i++) {
      words[i] = words[i].charAt(0).toUpperCase() + words[i].slice(1);
    }
    return words.join(' ');
  }

  const RemoteProviderInfoTab = () => {
    const [copied, setCopied] = useState<string | null>(null);
    const [openTooltip, setOpenTooltip] = useState<string | null>(null);
    const timeoutRef = useRef<ReturnType<typeof setTimeout> | null>(null);
    const requestIdRef = useRef<number>(0);
    const copyToClipboard = (text: string, key: string, container: HTMLElement | null): void => {
      const requestId = ++requestIdRef.current;
      copyTextToClipboard(text, container ?? undefined)
        .then(() => {
          if (requestId !== requestIdRef.current) {
            return;
          }

          if (timeoutRef.current !== null) {
            clearTimeout(timeoutRef.current);
          }
          setCopied(key);
          timeoutRef.current = setTimeout(() => {
            setCopied((prev) => (prev === key ? null : prev));
            timeoutRef.current = null;
          }, 2000);
        })
        .catch((error) => {
          console.error('error copying to clipboard:', error);
          notify({
            message: `Failed to copy ${convertToTitleCase(key)}`,
            event_type: EVENT_TYPES.ERROR,
          });
        });
    };

    useEffect(() => {
      return () => {
        if (timeoutRef.current !== null) {
          clearTimeout(timeoutRef.current);
        }
        requestIdRef.current++;
      };
    }, []);

    return (
      <NoSsr>
        <ErrorBoundary>
          <RootContainer>
            <Typography variant="h5">Provider Information</Typography>
            <ErrorBoundary>
              <Grid2 container spacing={2} size="grow">
                {providerInfo &&
                  Object.entries(providerInfo).map(
                    ([providerName, provider], index) =>
                      (index < 2 || index === 3) && (
                        <Grid2 key={index} size={{ xs: 12, md: 4 }}>
                          <ProviderCard>
                            <CardHeader
                              title={
                                <Typography
                                  variant="h6"
                                  style={{
                                    textDecoration: 'underline',
                                    textDecorationColor: 'rgba(116,147,161,0.5)',
                                    textUnderlineOffset: 10,
                                  }}
                                >
                                  {convertToTitleCase(providerName)}
                                </Typography>
                              }
                            />
                            <CardContent>
                              {' '}
                              <BoxWrapper>
                                <Typography
                                  variant="body1"
                                  component={HideScrollbar}
                                  style={{ marginRight: '20px' }}
                                >
                                  {provider}
                                </Typography>
                              </BoxWrapper>
                            </CardContent>
                          </ProviderCard>
                        </Grid2>
                      ),
                  )}
              </Grid2>
              {providerInfo &&
                Object.entries(providerInfo).map(
                  ([providerName, provider], index) =>
                    (index === 2 || index === 5) && (
                      <ProviderCard key={index} sx={{ margin: '20px' }}>
                        <CardHeader
                          title={
                            <Typography
                              variant="h6"
                              style={{
                                textDecoration: 'underline',
                                textDecorationColor: 'rgba(116,147,161,0.5)',
                                textUnderlineOffset: 10,
                              }}
                            >
                              {convertToTitleCase(providerName)}
                            </Typography>
                          }
                        />
                        <CardContent>
                          {' '}
                          <BoxWrapper>
                            <Typography
                              variant="body1"
                              component={HideScrollbar}
                              style={{ marginRight: '20px' }}
                            >
                              {provider}
                            </Typography>

                            <CustomTooltip
                              title={copied === providerName ? 'Copied!' : 'Copy'}
                              placement="top"
                              // The HTTP copy fallback blurs the button, which would close the tooltip.
                              open={copied === providerName || openTooltip === providerName}
                              onOpen={() => setOpenTooltip(providerName)}
                              onClose={() =>
                                setOpenTooltip((prev) => (prev === providerName ? null : prev))
                              }
                              describeChild
                            >
                              <IconButton
                                aria-label={
                                  copied === providerName
                                    ? `Copied ${convertToTitleCase(providerName)}`
                                    : `Copy ${convertToTitleCase(providerName)}`
                                }
                                onClick={(event) =>
                                  copyToClipboard(
                                    provider,
                                    providerName,
                                    event.currentTarget.parentElement,
                                  )
                                }
                                style={{ padding: '0.25rem', float: 'right' }}
                              >
                                <CopyIcon />
                              </IconButton>
                            </CustomTooltip>
                          </BoxWrapper>
                        </CardContent>
                      </ProviderCard>
                    ),
                )}
            </ErrorBoundary>
            <ProviderCard>
              <CardHeader
                title={
                  <Typography
                    variant="h6"
                    style={{
                      textDecoration: 'underline',
                      textDecorationColor: 'rgba(116,147,161,0.5)',
                      textUnderlineOffset: 10,
                    }}
                  >
                    Description
                  </Typography>
                }
              />
              <CardContent>
                <ul>
                  {providerInfo.providerDescription &&
                    providerInfo.providerDescription.map((desc, index) => (
                      <li key={index}>
                        <Typography>{desc}</Typography>
                      </li>
                    ))}
                </ul>
              </CardContent>
            </ProviderCard>

            <Divider />
            <Typography variant="h5" style={{ margin: '20px 0' }}>
              Capabilities
            </Typography>

            <Grid2
              container
              size="grow"
              style={{ display: 'flex', justifyContent: 'space-between' }}
            >
              <GridCapabilityHeader
                size={{ xs: 6 }}
                style={{ borderRadius: '10px 0 0 0', padding: '10px 20px' }}
              >
                <Typography variant="body1" style={{ fontWeight: 'bold' }}>
                  Feature
                </Typography>
              </GridCapabilityHeader>
              <GridCapabilityHeader
                size={{ xs: 6 }}
                style={{ borderRadius: '0 10px 0 0', padding: '10px 20px' }}
              >
                <Typography variant="body1" style={{ fontWeight: 'bold' }}>
                  Endpoint
                </Typography>
              </GridCapabilityHeader>
              {providerInfo.capabilities &&
                providerInfo.capabilities.map((capability, index) => (
                  <React.Fragment key={`${index}-${capability.feature}`}>
                    <GridCapabilityHeader
                      size={{ xs: 6 }}
                      style={{
                        padding: '20px 20px',
                        backgroundColor:
                          userData?.remoteProviderPreferences?.theme === 'dark'
                            ? index % 2 === 0
                              ? '#3D4F57'
                              : '#293B43'
                            : index % 2 === 0
                              ? '#E7EFF3'
                              : '#C9DBE3',
                      }}
                    >
                      <Typography variant="body1" style={{ overflowWrap: 'anywhere' }}>
                        {capability.feature}
                      </Typography>
                    </GridCapabilityHeader>
                    <GridCapabilityHeader
                      size={{ xs: 6 }}
                      style={{
                        padding: '20px 20px',
                        backgroundColor:
                          userData?.remoteProviderPreferences?.theme === 'dark'
                            ? index % 2 === 0
                              ? '#3D4F57'
                              : '#293B43'
                            : index % 2 === 0
                              ? '#E7EFF3'
                              : '#C9DBE3',
                      }}
                    >
                      <Typography variant="body1" style={{ overflowWrap: 'anywhere' }}>
                        {capability.endpoint}
                      </Typography>
                    </GridCapabilityHeader>
                  </React.Fragment>
                ))}
            </Grid2>
            <Divider />
            <Typography variant="h5" style={{ margin: '20px 0' }}>
              Extensions
            </Typography>
            {providerInfo.extensions &&
              Object.entries(providerInfo.extensions).map(([extensionName, extension], index) => (
                <div key={index} margin="20px 0px">
                  <Typography variant="h6"> {convertToTitleCase(extensionName)}</Typography>
                  <Grid2 container spacing={2} size="grow" style={{ margin: '10px 0 20px 0' }}>
                    <GridExtensionHeader
                      size={{ xs: 6 }}
                      style={{
                        borderRadius: '10px 0 0 0',
                        padding: '10px 20px',
                      }}
                    >
                      <Typography variant="body1" style={{ fontWeight: 'bold' }}>
                        Component
                      </Typography>
                    </GridExtensionHeader>
                    <GridExtensionHeader
                      size={{ xs: 6 }}
                      style={{
                        borderRadius: '0 10px 0 0',
                        padding: '10px 20px',
                      }}
                    >
                      <Typography variant="body1" style={{ fontWeight: 'bold' }}>
                        Type
                      </Typography>
                    </GridExtensionHeader>

                    <GridExtensionItem
                      size={{ xs: 6 }}
                      style={{
                        borderRadius: '0 0 0 10px',
                        padding: '20px 20px',
                      }}
                    >
                      <Typography variant="body1" style={{ overflowWrap: 'anywhere' }}>
                        {extension[0]?.component || ''}
                      </Typography>
                    </GridExtensionItem>
                    <GridExtensionItem
                      size={{ xs: 6 }}
                      style={{
                        borderRadius: '0 0 10px 0',
                        padding: '20px 20px',
                      }}
                    >
                      <Typography variant="body1" style={{ overflowWrap: 'anywhere' }}>
                        {extension[0]?.type ? convertToTitleCase(extension[0].type) : ''}
                      </Typography>
                    </GridExtensionItem>
                  </Grid2>
                </div>
              ))}
          </RootContainer>
        </ErrorBoundary>
      </NoSsr>
    );
  };

  if (!canViewUserPreferences) {
    return <DefaultError permissionKey={Keys.ExtensibilityViewMesheryUserPreferences} />;
  }

  return (
    <>
      <NoSsr>
        <StyledPaper>
          <Tabs
            value={tabVal}
            onChange={handleTabValChange}
            variant={width < 600 ? 'scrollable' : 'fullWidth'}
            scrollButtons="on"
            allowScrollButtonsMobile={true}
            indicatorColor="primary"
            textColor="primary"
          >
            <CustomTooltip title="General preferences" placement="top">
              <Tab
                icon={<IconStyled as={SettingsCellIcon} />}
                label={<TabLabel>General</TabLabel>}
              />
            </CustomTooltip>
            <CustomTooltip title="Choose Performance Test Defaults" placement="top">
              <Tab
                icon={<TachometerIcon {...iconMedium} fill={theme.palette.icon.default} />}
                label={<TabLabel>Performance</TabLabel>}
              />
            </CustomTooltip>
            {/* NOTE: This tab's appearance is logical hence it must be put at last here! Otherwise added logic will need to be added for tab numbers!*/}
            {userPrefs && !isLocalProvider(providerCapabilities) && (
              <CustomTooltip title="Remote Provider preferences" placement="top">
                <Tab
                  icon={<SettingsRemoteIcon style={iconMedium} />}
                  label={<TabLabel>Remote Provider</TabLabel>}
                />
              </CustomTooltip>
            )}
          </Tabs>
        </StyledPaper>
        <StatsWrapper>
          {tabVal === 0 && (
            <>
              <FormContainerWrapper>
                <FormGroupWrapper component="fieldset">
                  <FormLegend component="legend">Extensions</FormLegend>
                  <FormGroup>
                    <FormControlLabel
                      key="CatalogContentPreference"
                      control={
                        <Switch
                          checked={catalogContent}
                          onChange={handleCatalogContentToggle}
                          disabled={isCatalogSaving || isUserDataFetching || !isUserDataFetched}
                          color="primary"
                          data-cy="CatalogContentPreference"
                        />
                      }
                      labelPlacement="end"
                      label="Meshery Catalog Content"
                    />
                  </FormGroup>
                </FormGroupWrapper>
              </FormContainerWrapper>
              <FormContainerWrapper>
                <FormGroupWrapper component="fieldset">
                  <FormLegend component="legend">Analytics and Improvement Program</FormLegend>
                  <FormGroup>
                    <FormControlLabel
                      key="UsageStatsPreference"
                      control={
                        <Switch
                          checked={anonymousStats}
                          onChange={handleToggle('anonymousUsageStats')}
                          disabled={isAnalyticsSaving}
                          color="primary"
                          data-cy="UsageStatsPreference"
                        />
                      }
                      labelPlacement="end"
                      label="Send Anonymous Usage Statistics"
                    />
                    <FormControlLabel
                      key="PerfResultPreference"
                      control={
                        <Switch
                          checked={perfResultStats}
                          onChange={handleToggle('anonymousPerfResults')}
                          disabled={isAnalyticsSaving}
                          color="primary"
                          data-cy="PerfResultPreference"
                        />
                      }
                      labelPlacement="end"
                      label="Send Anonymous Performance Results"
                    />
                  </FormGroup>
                </FormGroupWrapper>
              </FormContainerWrapper>
              <FormContainerWrapper>
                <FormGroupWrapper component="fieldset">
                  <FormLegend component="legend">Theme</FormLegend>

                  <FormGroup>
                    <ThemeToggler />
                  </FormGroup>
                </FormGroupWrapper>
              </FormContainerWrapper>
            </>
          )}
          {tabVal === 1 && <MesherySettingsPerformanceComponent />}
          {tabVal === 2 && userPrefs && !isLocalProvider(providerCapabilities) && (
            <>
              <SecondaryTabs
                value={value}
                onChange={handleValChange}
                variant={width < 600 ? 'scrollable' : 'fullWidth'}
                scrollButtons="on"
                allowScrollButtonsMobile={true}
                indicatorColor="primary"
                textColor="primary"
              >
                <CustomTooltip title="Details" placement="top">
                  <SecondaryTab label={<TabLabel>Details</TabLabel>} />
                </CustomTooltip>
                <CustomTooltip title="Plugins" placement="top">
                  <SecondaryTab label={<TabLabel>Plugins</TabLabel>} />
                </CustomTooltip>
              </SecondaryTabs>
              <StatsWrapper>
                {value === 0 && <RemoteProviderInfoTab />}

                {value === 1 && (
                  <ExtensionSandbox
                    type="userPrefs"
                    Extension={(url) => RemoteComponent({ url })}
                  />
                )}
              </StatsWrapper>
            </>
          )}
        </StatsWrapper>
      </NoSsr>
    </>
  );
};

export default UserPreference;
