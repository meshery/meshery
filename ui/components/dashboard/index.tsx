import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useRouter } from 'next/router';
import { useNotificationHandlers } from '../../utils/hooks/useNotification';
import { ResourcesConfig } from './resources/config';
import ResourcesTable from './resources/resources-table';
import ResourcesSubMenu, { CRDsResourcesSubMenu } from './resources/resources-sub-menu';
import MesheryIcon from './images/meshery-icon';
import GetKubernetesNodeIcon from './utils';
import { TabPanel } from './tabpanel';
import { iconLarge } from '../../css/icons.styles';
import { useWindowDimensions } from '@/utils/dimension';
import {
  Tab,
  Tabs,
  CustomTooltip,
  Box,
  Stack,
  EditIcon,
  CloseIcon,
  SaveAsIcon,
  OutlinedValidateIcon,
  OutlinedResetIcon,
  useTheme,
  ErrorBoundary,
} from '@sistent/sistent';
import { DashboardActionsContainer, WrapperPaper } from './style';
import { AddWidgetsToLayoutPanel, LayoutActionButton, LayoutWidget } from './components';
import { getBreakpointFromWidth } from 'react-grid-layout/core';
import { GridLayout } from 'react-grid-layout';
import debounceWidthProvider from './debounceWidthProvider';
import { DEFAULT_LAYOUT, LOCAL_PROVIDER_LAYOUT, OVERVIEW_LAYOUT } from './defaultLayout';
import { applyMinSizeConstraints } from './layoutConstraints';
import { addWidgetToLayouts, dedupeLayoutWidgets, removeWidgetFromLayout } from './layoutWidgets';
import { useGetUserPrefQuery, useUpdateUserPrefMutation } from '@/rtk-query/user';
import getWidgets from './widgets/getWidgets';
import WidgetErrorFallback from './widgets/WidgetErrorFallback';
import { TABS_SCROLL_BUTTONS_CLASS } from './constants';
import { useSelector } from 'react-redux';
import useUnsavedChanges from './useUnsavedChanges';
import UnsavedChangesModal from '@/components/shared/Modal/UnsavedChangesModal';

const DashboardGrid = debounceWidthProvider(GridLayout);

const cols = { lg: 12, md: 10, sm: 6, xs: 4, xxs: 2 };
const breakpoints = { lg: 1200, md: 996, sm: 768, xs: 480, xxs: 0 };

const getQueryParamValue = (value: string | string[] | undefined, fallback?: string) => {
  if (Array.isArray(value)) {
    return value[0] ?? fallback;
  }

  return value ?? fallback;
};

const useDashboardRouter = () => {
  const router = useRouter();
  const { query, push: pushRoute, route, isReady } = router;

  // Use 'Overview' until router is hydrated with query params
  const resourceCategory = isReady
    ? getQueryParamValue(query.resourceCategory, 'Overview')
    : 'Overview';
  const selectedResource = isReady ? getQueryParamValue(query.resource) : undefined;

  const changeResourceTab = (resourceCategory) => {
    if (query.resourceCategory === resourceCategory) {
      return;
    }
    pushRoute(
      `${route}?resourceCategory=${resourceCategory || query.resourceCategory}`,
      undefined,
      { shallow: true },
    );
  };

  const handleChangeSelectedResource = (resource) => {
    if (query.resource === resource) {
      return;
    }
    pushRoute(`${route}?resourceCategory=${resourceCategory}&resource=${resource}`, undefined, {
      shallow: true,
    });
  };

  return { resourceCategory, changeResourceTab, selectedResource, handleChangeSelectedResource };
};

const ResourceCategoryTabs = ['Overview', ...Object.keys(ResourcesConfig)];

const CATEGORY_ICON_KIND: Record<string, string> = {
  Node: 'Node',
  Namespace: 'Namespace',
  Workload: 'Deployment',
  Configuration: 'ConfigMap',
  Network: 'Service',
  Security: 'ClusterRole',
  Storage: 'PersistentVolume',
  CRDS: 'CustomResourceDefinition',
};

const Dashboard = () => {
  const { data: userData, isLoading } = useGetUserPrefQuery();
  const [updateUserPref] = useUpdateUserPrefMutation();
  const defaultLayout = useMemo(
    () =>
      isLoading
        ? OVERVIEW_LAYOUT
        : userData?.remoteProviderPreferences
          ? DEFAULT_LAYOUT
          : LOCAL_PROVIDER_LAYOUT,
    [isLoading, userData?.remoteProviderPreferences],
  ); //TODO: Use capability to determine default layout
  const { resourceCategory, changeResourceTab, selectedResource, handleChangeSelectedResource } =
    useDashboardRouter();

  const getResourceCategoryIndex = (resourceCategory) => {
    return ResourceCategoryTabs.findIndex((resource) => resource === resourceCategory);
  };

  const getResourceCategory = (index) => {
    return ResourceCategoryTabs[index];
  };

  const { width } = useWindowDimensions();
  const theme = useTheme();

  const [currentBreakPoint, setCurrentBreakpoint] = useState('lg');
  const { selectedK8sContexts, k8sConfig } = useSelector((state) => state.ui);
  const [isEditMode, setIsEditMode] = useState(false);

  useEffect(() => {
    if (!ResourceCategoryTabs.includes(resourceCategory)) {
      changeResourceTab('Overview');
    }
  }, [changeResourceTab, resourceCategory]);

  const iconsProps = useMemo(
    () => ({
      fill: theme.palette.icon.default,
      primaryFill: theme.palette.icon.default,
      secondaryFill: theme.palette.icon.secondary,
      width: '40',
    }),
    [theme.palette.icon.default, theme.palette.icon.secondary],
  );

  const widgets = useMemo(() => getWidgets({ iconsProps, isEditMode }), [iconsProps, isEditMode]);
  const widgetSizing = useMemo(
    () =>
      Object.fromEntries(
        Object.entries(widgets).map(([key, widget]) => [key, widget.defaultSizing]),
      ),
    [widgets],
  );
  const availableHandles = ['s', 'w', 'e', 'n', 'sw', 'nw', 'se', 'ne'];

  const getBreakpointLayout = (layout, breakpoint) => {
    return layout?.[breakpoint] ?? defaultLayout[breakpoint] ?? [];
  };

  const isWidgetAlreadyAdded = (key, layout, breakpoint) => {
    return Boolean(getBreakpointLayout(layout, breakpoint).find((item) => item.i == key));
  };

  const getWidgetsAvailableToBeAdded = (layout, breakpoint) => {
    return Object.entries(widgets)
      .map(([key, value]) => ({ key, ...value }))
      .filter(
        (widget) => widget?.isEnabled?.() && !isWidgetAlreadyAdded(widget.key, layout, breakpoint),
      );
  };
  // Memoized: the effect that copies this into dashboardLayout depends on its identity.
  const orgDashboardLayout = useMemo(() => {
    if (!userData?.dashboardPreferences) {
      return defaultLayout;
    }
    const saved = dedupeLayoutWidgets(userData.dashboardPreferences);
    const validSaved = Object.fromEntries(
      Object.entries(saved).filter(([, items]) => Array.isArray(items)),
    );
    return { ...defaultLayout, ...validSaved };
  }, [userData?.dashboardPreferences, defaultLayout]);
  const [dashboardLayout, setDashboardLayout] = useState(orgDashboardLayout);

  const {
    showModal: showUnsavedModal,
    confirmNavigation,
    cancelNavigation,
  } = useUnsavedChanges({
    isEditMode,
    dashboardLayout,
    savedLayout: orgDashboardLayout,
  });

  const handleDiscardAndNavigate = () => {
    cancelEditing();
    confirmNavigation();
  };

  const handleSaveAndNavigate = async () => {
    const isSaved = await saveLayout();
    if (!isSaved) {
      return;
    }
    setIsEditMode(false);
    confirmNavigation();
  };

  const widgetsToAdd = useMemo(
    () => getWidgetsAvailableToBeAdded(dashboardLayout, currentBreakPoint),
    [dashboardLayout, currentBreakPoint, widgets],
  );

  const editModeStyles = {
    padding: '0.87rem',
    paddingBottom: '4rem',
    backgroundColor: theme.palette?.background?.tabs,
  };

  const onAddWidget = (widget, key) => {
    const newComponent = {
      i: key,
      x: 0,
      static: false,
      moved: false,
      y: 10,
      ...widget.defaultSizing,
    };
    setDashboardLayout(addWidgetToLayouts(dashboardLayout, newComponent));
  };
  const { handleError, handleSuccess } = useNotificationHandlers();

  const updateLayout = async (dashboardLayout) => {
    const constrainedLayoutToSave = applyMinSizeConstraints(
      dashboardLayout,
      defaultLayout,
      cols,
      widgetSizing,
    );
    const res = await updateUserPref({ dashboardPreferences: constrainedLayoutToSave });
    if (res.error) {
      handleError('failed to save layout');
      return false;
    }
    handleSuccess('Layout saved');
    return true;
  };

  const toggleEditMode = () => {
    setIsEditMode(!isEditMode);
  };
  const cancelEditing = () => {
    setIsEditMode(false);
    setDashboardLayout(orgDashboardLayout);
  };

  const saveLayout = () => {
    return updateLayout(dashboardLayout);
  };

  const resetLayout = () => {
    setDashboardLayout(defaultLayout);
    updateLayout(defaultLayout);
  };
  const LayoutActions = {
    START_EDIT: {
      label: 'Edit',
      Icon: EditIcon,
      action: toggleEditMode,
      description: 'Configure dashboard layout for the current organization',
      isShown: !isEditMode,
      alwaysShowLabel: true,
    },
    CANCEL_EDIT: {
      label: 'Cancel',
      Icon: CloseIcon,
      action: cancelEditing,
      description: 'Stop editing and discard any unsaved changes',
      isShown: isEditMode,
    },

    SAVE_LAYOUT: {
      label: 'Save',
      Icon: SaveAsIcon,
      description: 'Save the current layout',
      action: saveLayout,
      isShown: isEditMode,
    },
    SAVE_AND_CLOSE: {
      label: 'Save and Close',
      Icon: OutlinedValidateIcon,
      action: async () => {
        const isSaved = await saveLayout();
        if (!isSaved) {
          return;
        }
        toggleEditMode();
      },

      isShown: isEditMode,
      description: 'Save the current layout and close edit mode',
    },

    RESET_LAYOUT: {
      label: 'Reset',
      description: 'Delete custom configuration and reset to default layout',
      Icon: OutlinedResetIcon,
      action: resetLayout,
      isShown: isEditMode,
    },
  };

  const topBarActions = Object.entries(LayoutActions)
    .filter(([, action]) => action.isShown)
    .map(([key, layoutAction]) => ({ key, ...layoutAction }));

  const isInteractingRef = useRef(false);
  const allowLayoutSyncRef = useRef(false);
  const pendingWidthRef = useRef<number | null>(null);
  const [interactionEndCount, setInteractionEndCount] = useState(0);

  const onInteractionStart = useCallback(() => {
    isInteractingRef.current = true;
    allowLayoutSyncRef.current = true;
  }, []);

  const onInteractionStop = useCallback(() => {
    isInteractingRef.current = false;
    setInteractionEndCount((count) => count + 1);
  }, []);

  const onWidthChange = useCallback((gridWidth) => {
    if (isInteractingRef.current || allowLayoutSyncRef.current) {
      pendingWidthRef.current = gridWidth;
      return;
    }
    pendingWidthRef.current = null;
    setCurrentBreakpoint(getBreakpointFromWidth(breakpoints, gridWidth));
  }, []);

  useEffect(() => {
    if (interactionEndCount === 0 || isInteractingRef.current) {
      return;
    }
    allowLayoutSyncRef.current = false;
    if (pendingWidthRef.current !== null) {
      const widthToApply = pendingWidthRef.current;
      pendingWidthRef.current = null;
      setCurrentBreakpoint(getBreakpointFromWidth(breakpoints, widthToApply));
    }
  }, [interactionEndCount]);

  useEffect(
    () => () => {
      isInteractingRef.current = false;
      allowLayoutSyncRef.current = false;
      pendingWidthRef.current = null;
    },
    [resourceCategory],
  );

  useEffect(() => {
    setDashboardLayout(orgDashboardLayout);
  }, [orgDashboardLayout]);

  const onLayoutChange = (layout) => {
    if (!isEditMode || !allowLayoutSyncRef.current) {
      return;
    }
    setDashboardLayout((currentLayouts) => ({ ...currentLayouts, [currentBreakPoint]: layout }));
  };

  const widgetsToRenderForLayout = (layout, breakpoint) => {
    return getBreakpointLayout(layout, breakpoint)
      .map((layoutItem) => ({
        key: layoutItem.i,
        ...(widgets[layoutItem.i] || {}), // old widgets might still be in the layout and now no longer available
      }))
      .filter((widget) => widget?.isEnabled?.());
  };

  const removeWidget = (key) => {
    setDashboardLayout((currentLayouts) =>
      removeWidgetFromLayout(currentLayouts, currentBreakPoint, key),
    );
  };

  const constrainedLayouts = useMemo(
    () => applyMinSizeConstraints(dashboardLayout, defaultLayout, cols, widgetSizing),
    [dashboardLayout, defaultLayout, widgetSizing],
  );

  return (
    <>
      <>
        {resourceCategory === 'Overview' && (
          <DashboardActionsContainer>
            <Stack
              direction="row"
              useFlexGap
              spacing={{ xs: 1, sm: 2 }}
              justifyContent="flex-end"
              alignItems="center"
              flexWrap="wrap"
              sx={{
                width: '100%',
                maxWidth: '100%',
              }}
            >
              {topBarActions.map(({ key, ...layoutAction }) => (
                <LayoutActionButton {...layoutAction} key={key} />
              ))}
            </Stack>
          </DashboardActionsContainer>
        )}

        <WrapperPaper>
          <Tabs
            sx={{
              [`& .${TABS_SCROLL_BUTTONS_CLASS}`]: {
                '&.Mui-disabled': { display: 'none' },
              },
            }}
            value={getResourceCategoryIndex(resourceCategory)}
            indicatorColor="primary"
            onChange={(_e, val) => {
              changeResourceTab(getResourceCategory(val));
            }}
            variant={width < 1080 ? 'scrollable' : 'fullWidth'}
            allowScrollButtonsMobile
            scrollButtons
            textColor="primary"
          >
            {ResourceCategoryTabs.map((resource, idx) => {
              return (
                <CustomTooltip
                  key={`${resource}-${idx}`}
                  title={`View ${resource}`}
                  placement="top"
                >
                  <Tab
                    style={{
                      gap: '0.4rem',
                    }}
                    key={resource}
                    icon={
                      resource === 'Overview' ? (
                        <MesheryIcon style={iconLarge} />
                      ) : (
                        <GetKubernetesNodeIcon
                          kind={CATEGORY_ICON_KIND[resource] ?? resource}
                          size={iconLarge}
                        />
                      )
                    }
                    label={resource}
                  />
                </CustomTooltip>
              );
            })}
          </Tabs>
        </WrapperPaper>

        <TabPanel value={resourceCategory} index={'Overview'}>
          <Box sx={{ display: 'flex', flexDirection: 'column', gap: '1rem' }}>
            <Box sx={{ padding: 0, width: '100%' }}>
              {/* Keep these on the same breakpoint, or the grid shrinks and misplaces widgets. */}
              <DashboardGrid
                layout={getBreakpointLayout(constrainedLayouts, currentBreakPoint)}
                gridConfig={{ cols: cols[currentBreakPoint], containerPadding: [0, 8] }}
                dragConfig={{
                  enabled: isEditMode,
                  handle: '.react-grid-dragHandleExample',
                  threshold: 3,
                }}
                resizeConfig={{ enabled: isEditMode, handles: availableHandles }}
                onWidthChange={onWidthChange}
                onDragStart={onInteractionStart}
                onDragStop={onInteractionStop}
                onResizeStart={onInteractionStart}
                onResizeStop={onInteractionStop}
                onLayoutChange={onLayoutChange}
                measureBeforeMount={false}
                style={{
                  backgroundColor: 'transparent',
                }}
              >
                {widgetsToRenderForLayout(dashboardLayout, currentBreakPoint).map((widget) => {
                  return (
                    <div key={widget.key} style={isEditMode ? editModeStyles : {}}>
                      <ErrorBoundary
                        customFallback={(fallbackProps) => (
                          <WidgetErrorFallback {...fallbackProps} widgetTitle={widget.title} />
                        )}
                      >
                        <LayoutWidget
                          isEditMode={isEditMode}
                          key={widget.key}
                          widget={widget}
                          removeWidget={removeWidget}
                        />
                      </ErrorBoundary>
                    </div>
                  );
                })}
              </DashboardGrid>
            </Box>
            <AddWidgetsToLayoutPanel
              editMode={isEditMode}
              widgetsToAdd={widgetsToAdd}
              onAddWidget={onAddWidget}
            />
          </Box>
        </TabPanel>

        {Object.keys(ResourcesConfig).map((resource, idx) => {
          const isCRDS = resource === 'CRDS';
          const config = ResourcesConfig[resource];

          return (
            <TabPanel value={resourceCategory} index={resource} key={`${resource}-${idx}`}>
              {config.submenu ? (
                // CRDs resolve their kinds via a hook, so they render through a
                // dedicated component that invokes that hook at its own top level
                // rather than the parent calling it inside this render loop.
                isCRDS ? (
                  <CRDsResourcesSubMenu
                    key={idx}
                    resource={config}
                    selectedResource={selectedResource}
                    handleChangeSelectedResource={handleChangeSelectedResource}
                    k8sConfig={k8sConfig}
                    selectedK8sContexts={selectedK8sContexts}
                  />
                ) : (
                  <ResourcesSubMenu
                    key={idx}
                    resource={config}
                    selectedResource={selectedResource}
                    handleChangeSelectedResource={handleChangeSelectedResource}
                    k8sConfig={k8sConfig}
                    selectedK8sContexts={selectedK8sContexts}
                  />
                )
              ) : (
                <ResourcesTable
                  key={idx}
                  workloadType={resource}
                  k8sConfig={k8sConfig}
                  selectedK8sContexts={selectedK8sContexts}
                  useResourceConfig={config.useTableConfig}
                  submenu={config.submenu}
                />
              )}
            </TabPanel>
          );
        })}
      </>
      <UnsavedChangesModal
        open={showUnsavedModal}
        onClose={cancelNavigation}
        onDiscard={handleDiscardAndNavigate}
        onSave={handleSaveAndNavigate}
      />
    </>
  );
};

export default Dashboard;
