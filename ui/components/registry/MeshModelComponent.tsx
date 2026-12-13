import React, { useState, useEffect, useLayoutEffect, useCallback, useMemo, useRef } from 'react';
import {
  MODELS,
  COMPONENTS,
  RELATIONSHIPS,
  REGISTRANTS,
  CONNECTIONS,
} from '../../constants/navigator';
import {
  MainContainer,
  TreeWrapper,
  DetailsContainer,
  InnerContainer,
  WorkloadsContainer,
} from '@/assets/styles/general/tool.styles';
import TabCard from './TabCard';
import MesheryTreeView from './MesheryTreeView';
import MeshModelDetails from './MeshModelDetails';
import { useRouter } from 'next/router';
import {
  useLazyGetMeshModelsQuery,
  useLazyGetComponentsQuery,
  useLazyGetRelationshipsQuery,
  useLazyGetRegistrantsQuery,
  useLazyGetConnectionDefinitionsQuery,
  useGetMeshModelsQuery,
  useGetComponentsQuery,
  useGetRelationshipsQuery,
  useGetRegistrantsQuery,
  useGetConnectionDefinitionsQuery,
} from '@/rtk-query/meshModel';
import { groupRelationshipsByKind, removeDuplicateVersions } from './helper';
import { MeshModelTabBar } from './MeshModelTabBar';
import { fetchRegistryViewData } from './registryFetch';
import _ from 'lodash';
import { NoSsr, useHasPermission, useMediaQuery } from '@sistent/sistent';
import { Keys } from '@meshery/schemas/permissions';
import DefaultError from '../general/error-404/index';
import { useTheme } from '@/theme';
import { useInfiniteScrollRef, useMeshModelComponentRouter } from './hooks';
import ImportModelModal from './ImportModelModal';
import CreateModelModal from './CreateModelModal';
import CreateRelationshipModal from './CreateRelationshipModal';
import MeshModelMobileDetails from './MeshModelMobileDetails';

type MeshModelComponentProps = {
  settingsRouter?: (_router: any) => { handleChangeSelectedTab?: (_tab: string) => void };
  externalView?: string | null;
  externalSearchText?: string | null;
  externalSelectedItemUUID?: string | null;
};

const MeshModelComponent_ = ({
  settingsRouter,
  externalView = null, // External view from modal
  externalSearchText = null, // External search text from modal
  externalSelectedItemUUID = null, // External selected item UUID from modal
}: MeshModelComponentProps) => {
  const canViewRegistry = useHasPermission(Keys.MesherySystemViewRegistry);
  const canViewRegistryRef = useRef(canViewRegistry);
  const fetchRequestIdRef = useRef(0);
  const trackedQueryHandlesRef = useRef<Set<{ unsubscribe?: () => void; abort?: () => void }>>(
    new Set(),
  );

  // Sync synchronously in commit phase (before paint or promise continuations) so
  // neither aborted renders nor pre-passive-effect microtasks read a stale ref.
  useLayoutEffect(() => {
    canViewRegistryRef.current = canViewRegistry;
  }, [canViewRegistry]);
  const theme = useTheme();
  const isMobile = useMediaQuery(theme.breakpoints.down('sm'));
  const router = useRouter();
  // -> use settingsRouter when not in modal mode (Settings page)
  const { handleChangeSelectedTab } =
    settingsRouter && externalView === null
      ? settingsRouter(router)
      : { handleChangeSelectedTab: null };
  const [resourcesDetail, setResourcesDetail] = useState<any[]>([]);
  const { searchQuery, selectedPageSize, selectedTab } = useMeshModelComponentRouter();
  const [page, setPage] = useState<{ [key: string]: number }>({
    Models: 0,
    Components: 0,
    Relationships: 0,
    Registrants: 0,
    Connections: 0,
  });

  // Use external search text if provided, otherwise use query from router
  const [searchText, setSearchText] = useState<string | null>(externalSearchText || searchQuery);
  const [rowsPerPage, setRowsPerPage] = useState(selectedPageSize);
  // Use external view if provided, otherwise use selectedTab or default to 'Models'
  const [view, setView] = useState<string>(externalView || selectedTab || 'Models');
  const [showDetailsData, setShowDetailsData] = useState<{ type: string; data: any }>({
    type: '', // Type of selected data eg. (models, components)
    data: {},
  });
  const [checked, setChecked] = useState<boolean>(false);
  const [isImportModalOpen, setIsImportModalOpen] = useState<boolean>(false);
  const [isCreateModalOpen, setIsCreateModalOpen] = useState<boolean>(false);
  const [isRelationshipModalOpen, setIsRelationshipModalOpen] = useState<boolean>(false);
  const [modelFilters, setModelsFilters] = useState<{ page: number }>({ page: 0 });
  const [registrantFilters, setRegistrantsFilters] = useState<{ page: number }>({ page: 0 });
  const [componentsFilters, setComponentsFilters] = useState<{ page: number }>({ page: 0 });
  const [prevSearchText, setPrevSearchText] = useState(searchText);
  if (searchText !== prevSearchText) {
    setPrevSearchText(searchText);
    if (componentsFilters.page !== 0) setComponentsFilters({ page: 0 });
  }
  const [relationshipsFilters, setRelationshipsFilters] = useState<{ page: number }>({ page: 0 });
  const [connectionsFilters, setConnectionsFilters] = useState<{ page: number }>({ page: 0 });

  /**
   * RTK Lazy Queries
   */
  const [getMeshModelsData, modelsRes] = useLazyGetMeshModelsQuery();
  const [getComponentsData, componentsRes] = useLazyGetComponentsQuery();
  const [getRelationshipsData, relationshipsRes] = useLazyGetRelationshipsQuery();
  const [getRegistrantsData, registrantsRes] = useLazyGetRegistrantsQuery();
  const [getConnectionDefinitionsData, connectionsRes] = useLazyGetConnectionDefinitionsQuery();

  /**
   * RTK Queries for counts
   */
  const { data: modelsCountData } = useGetMeshModelsQuery(
    {
      params: { page: 0, pagesize: 1, components: false, relationships: false },
    },
    { skip: !canViewRegistry },
  );
  const { data: componentsCountData } = useGetComponentsQuery(
    {
      params: { page: 0, pagesize: 1, trim: true },
    },
    { skip: !canViewRegistry },
  );
  const { data: relationshipsCountData } = useGetRelationshipsQuery(
    {
      params: { page: 0, pagesize: 1 },
    },
    { skip: !canViewRegistry },
  );
  const { data: registrantsCountData } = useGetRegistrantsQuery(
    {
      params: { page: 0, pagesize: 1 },
    },
    { skip: !canViewRegistry },
  );
  const { data: connectionsCountData } = useGetConnectionDefinitionsQuery(
    {
      params: { page: 0, pagesize: 1 },
    },
    { skip: !canViewRegistry },
  );

  const modelsData = canViewRegistry ? modelsRes.data : undefined;
  const registrantsData = canViewRegistry ? registrantsRes.data : undefined;
  const componentsData = canViewRegistry ? componentsRes.data : undefined;
  const relationshipsData = canViewRegistry ? relationshipsRes.data : undefined;
  const connectionsData = canViewRegistry ? connectionsRes.data : undefined;

  const hasMoreModels =
    modelsData?.totalCount > modelsData?.pageSize * ((modelsData?.page || 0) + 1);
  const hasMoreRegistrants =
    registrantsData?.totalCount > registrantsData?.pageSize * ((registrantsData?.page || 0) + 1);
  const hasMoreComponents =
    componentsData?.totalCount > componentsData?.pageSize * ((componentsData?.page || 0) + 1);
  const hasMoreRelationships =
    relationshipsData?.totalCount >
    relationshipsData?.pageSize * ((relationshipsData?.page || 0) + 1);
  const hasMoreConnections =
    connectionsData?.totalCount > connectionsData?.pageSize * ((connectionsData?.page || 0) + 1);

  const loadNextModelsPage = useCallback(() => {
    if (!canViewRegistry || modelsRes.isLoading || modelsRes.isFetching || !hasMoreModels) {
      return;
    }
    setModelsFilters((prev) => ({ ...prev, page: prev.page + 1 }));
  }, [canViewRegistry, modelsRes, hasMoreModels]);

  const loadNextRegistrantsPage = useCallback(() => {
    if (
      !canViewRegistry ||
      registrantsRes.isLoading ||
      registrantsRes.isFetching ||
      !hasMoreRegistrants
    ) {
      return;
    }
    setRegistrantsFilters((prev) => ({ ...prev, page: prev.page + 1 }));
  }, [canViewRegistry, registrantsRes, hasMoreRegistrants]);

  // The scroll observer is created asynchronously and can call a callback from
  // an earlier render, so the guard reads the latest rendered state instead of
  // the closure. Otherwise a stale call bumps the page while a fetch is in
  // flight, which cancels that fetch (so no page is ever appended) or repeats
  // an active search request.
  const componentsPagingRef = useRef(null);
  componentsPagingRef.current = {
    canViewRegistry,
    searchText,
    isBusy: componentsRes.isLoading || componentsRes.isFetching,
    hasMore: hasMoreComponents,
    loadedPage: componentsData?.page || 0,
  };
  const loadNextComponentsPage = useCallback(() => {
    const latest = componentsPagingRef.current;
    const loadedPage = latest.loadedPage;
    // A search fetches every match in one request (page 0, pagesize 'all'),
    // so there is no next page to load; bumping the page would only repeat it.
    if (!latest.canViewRegistry || latest.searchText || latest.isBusy || !latest.hasMore) {
      return;
    }
    // Only advance once the page last requested has actually been received.
    setComponentsFilters((prev) =>
      prev.page === loadedPage ? { ...prev, page: prev.page + 1 } : prev,
    );
  }, [canViewRegistry, searchText, componentsRes, hasMoreComponents]);

  const loadNextRelationshipsPage = useCallback(() => {
    if (
      !canViewRegistry ||
      relationshipsRes.isLoading ||
      relationshipsRes.isFetching ||
      !hasMoreRelationships
    ) {
      return;
    }
    setRelationshipsFilters((prev) => ({ ...prev, page: prev.page + 1 }));
  }, [canViewRegistry, relationshipsRes, hasMoreRelationships]);

  const loadNextConnectionsPage = useCallback(() => {
    if (
      !canViewRegistry ||
      connectionsRes.isLoading ||
      connectionsRes.isFetching ||
      !hasMoreConnections
    ) {
      return;
    }
    setConnectionsFilters((prev) => ({ ...prev, page: prev.page + 1 }));
  }, [canViewRegistry, connectionsRes, hasMoreConnections]);
  /**
   * IntersectionObservers
   */
  const lastModelRef = useInfiniteScrollRef(loadNextModelsPage);
  const lastComponentRef = useInfiniteScrollRef(loadNextComponentsPage);
  const lastRelationshipRef = useInfiniteScrollRef(loadNextRelationshipsPage);
  const lastRegistrantRef = useInfiniteScrollRef(loadNextRegistrantsPage);
  const lastConnectionRef = useInfiniteScrollRef(loadNextConnectionsPage);

  const cancelActiveFetch = useCallback(() => {
    fetchRequestIdRef.current += 1;
    for (const handle of trackedQueryHandlesRef.current) {
      handle.unsubscribe?.();
      handle.abort?.();
    }
    trackedQueryHandlesRef.current.clear();
  }, []);

  const runTrackedQuery = useCallback((queryPromise) => {
    trackedQueryHandlesRef.current.add(queryPromise);
    return queryPromise;
  }, []);

  const fetchData = useCallback(async () => {
    if (!canViewRegistryRef.current) {
      return;
    }
    const requestId = ++fetchRequestIdRef.current;
    const isStale = () => !canViewRegistryRef.current || requestId !== fetchRequestIdRef.current;

    try {
      const response = await fetchRegistryViewData({
        view,
        searchText,
        checked,
        rowsPerPage,
        page,
        modelFilters,
        componentsFilters,
        relationshipsFilters,
        registrantFilters,
        connectionsFilters,
        getMeshModelsData,
        getComponentsData,
        getRelationshipsData,
        getRegistrantsData,
        getConnectionDefinitionsData,
        runTrackedQuery,
        isStale,
      });
      if (isStale()) {
        return;
      }
      if (view === REGISTRANTS) {
        setRowsPerPage(25);
      }
      if (response?.data && response.data[view.toLowerCase()]) {
        // When search or "show duplicates" functionality is active:
        // Avoid appending data to the previous dataset.
        // preventing duplicate entries and ensuring the UI reflects the API's response accurately.
        // For instance, during a search, display the data returned by the API instead of appending it to the previous results.
        // Use functional setState so we don't need resourcesDetail in the
        // useCallback dependency array (which caused a stale-closure re-fetch
        // loop and the 2304ms Redux middleware warning).
        setResourcesDetail((prev) => {
          const incoming = response.data[view.toLowerCase()];
          const combined =
            searchText || (checked && view === MODELS) || view === RELATIONSHIPS
              ? [...incoming]
              : [...prev, ...incoming];
          // Use _.uniqWith for safe deep equality deduplication, as
          // not all objects (e.g. static seed files) carry unique UUIDs.
          return _.uniqWith(combined, _.isEqual);
        });

        // Deeplink may contain higher rowsPerPage val for first time fetch
        // In such case set it to default as 14 after UI renders
        // This ensures the correct pagesize for subsequent API calls triggered on scrolling tree.
        if (rowsPerPage !== 25) {
          setRowsPerPage(25);
        }
      }
    } catch (error) {
      if (isStale()) {
        return;
      }
      console.error(`Failed to fetch ${view.toLowerCase()}:`, error);
      setResourcesDetail([]); // Set empty array on error
    }
  }, [
    runTrackedQuery,
    getMeshModelsData,
    getComponentsData,
    getRelationshipsData,
    getRegistrantsData,
    getConnectionDefinitionsData,
    modelFilters,
    componentsFilters,
    relationshipsFilters,
    registrantFilters,
    connectionsFilters,
    view,
    page,
    rowsPerPage,
    searchText,
    // resourcesDetail intentionally omitted — read via functional setState above
    // to avoid stale-closure re-fetch loop and O(n²) _.isEqual dedup.
    checked,
  ]);
  const handleTabClick = (selectedView) => {
    // -> use settingsRouter when not in modal mode (Settings page)
    if (handleChangeSelectedTab && externalView === null) {
      handleChangeSelectedTab(selectedView);
    }
    setView(selectedView);
    if (view !== selectedView) {
      setSearchText(null);
      setResourcesDetail([]);
    }
    setModelsFilters({ page: 0 });
    setRegistrantsFilters({ page: 0 });
    setComponentsFilters({ page: 0 });
    setRelationshipsFilters({ page: 0 });
    setConnectionsFilters({ page: 0 });
    setPage({
      Models: 0,
      Components: 0,
      Relationships: 0,
      Registrants: 0,
    });
    setShowDetailsData({
      type: '',
      data: {},
    });
  };
  const modifyData = () => {
    if (!resourcesDetail) return [];

    if (view === MODELS) {
      return removeDuplicateVersions(
        checked ? resourcesDetail.filter((model) => model.duplicates > 0) : resourcesDetail,
      );
    } else if (view === RELATIONSHIPS) {
      return groupRelationshipsByKind(resourcesDetail);
    } else if (view === REGISTRANTS) {
      return resourcesDetail || [];
    } else {
      return resourcesDetail;
    }
  };

  // Memoize so MesheryTreeView receives the same array reference when nothing
  // has changed. This is what makes the O(1) referential guard in
  // MesheryTreeView.tsx safe (prevState.data === data).
  const treeData = useMemo(modifyData, [resourcesDetail, view, checked]);

  useEffect(() => {
    if (searchText !== null && page[view] > 0) {
      setPage({
        Models: 0,
        Components: 0,
        Relationships: 0,
        Registrants: 0,
      });
    }
  }, [searchText]);

  useEffect(() => {
    if (!canViewRegistry) {
      cancelActiveFetch();
      setResourcesDetail([]);
      setShowDetailsData({ type: '', data: {} });
      setIsImportModalOpen(false);
      setIsCreateModalOpen(false);
      setIsRelationshipModalOpen(false);
      return undefined;
    }
    fetchData();
    return () => {
      cancelActiveFetch();
    };
  }, [
    canViewRegistry,
    cancelActiveFetch,
    view,
    // Only the Models page is read by a fetch (Registrants). The tree's scroll
    // handler bumps the other entries, which must not re-run (and abort or
    // repeat) the active request.
    page.Models,
    rowsPerPage,
    checked,
    searchText,
    modelFilters,
    componentsFilters,
    registrantFilters,
    connectionsFilters,
  ]);

  // Sync view state with externalView or selectedTab (for modal or route usage)
  useEffect(() => {
    const newView =
      externalView ?? (typeof selectedTab === 'string' ? selectedTab : selectedTab?.[0]);
    if (newView && newView !== view) {
      setView(newView);
      setResourcesDetail([]);
      setSearchText(externalSearchText || null);
      setModelsFilters({ page: 0 });
      setRegistrantsFilters({ page: 0 });
      setComponentsFilters({ page: 0 });
      setRelationshipsFilters({ page: 0 });
      setPage({
        Models: 0,
        Components: 0,
        Relationships: 0,
        Registrants: 0,
      });
      setShowDetailsData({
        type: '',
        data: {},
      });
    }
  }, [externalView, selectedTab, externalSearchText]);

  useEffect(() => {
    if (externalSearchText !== null && externalSearchText !== searchText) {
      setSearchText(externalSearchText);
    }
  }, [externalSearchText]);

  if (!canViewRegistry) {
    return <DefaultError permissionKey={Keys.MesherySystemViewRegistry} />;
  }

  return (
    <WorkloadsContainer data-test="workloads">
      <ImportModelModal
        isImportModalOpen={isImportModalOpen}
        setIsImportModalOpen={setIsImportModalOpen}
      />
      <CreateModelModal
        isCreateModalOpen={isCreateModalOpen}
        setIsCreateModalOpen={setIsCreateModalOpen}
      />
      <CreateRelationshipModal
        isRelationshipModalOpen={isRelationshipModalOpen}
        setIsRelationshipModalOpen={setIsRelationshipModalOpen}
      />

      <MainContainer>
        {(view === MODELS || view === RELATIONSHIPS) && (
          <MeshModelTabBar
            openImportModal={() => setIsImportModalOpen(true)}
            openCreateModal={() => setIsCreateModalOpen(true)}
            openRelationshipModal={() => setIsRelationshipModalOpen(true)}
            view={view}
          />
        )}
        {externalView === null && (
          <InnerContainer>
            <TabCard
              label="Models"
              count={modelsData?.totalCount ?? modelsCountData?.totalCount ?? 0}
              active={view === MODELS}
              onClick={() => handleTabClick(MODELS)}
            />
            <TabCard
              label="Components"
              count={componentsData?.totalCount ?? componentsCountData?.totalCount ?? 0}
              active={view === COMPONENTS}
              onClick={() => handleTabClick(COMPONENTS)}
            />
            <TabCard
              label="Relationships"
              count={relationshipsData?.totalCount ?? relationshipsCountData?.totalCount ?? 0}
              active={view === RELATIONSHIPS}
              onClick={() => handleTabClick(RELATIONSHIPS)}
            />
            <TabCard
              label="Registrants"
              count={registrantsData?.totalCount ?? registrantsCountData?.totalCount ?? 0}
              active={view === REGISTRANTS}
              onClick={() => handleTabClick(REGISTRANTS)}
            />
            <TabCard
              label="Connections"
              count={connectionsData?.totalCount ?? connectionsCountData?.totalCount ?? 0}
              active={view === CONNECTIONS}
              onClick={() => handleTabClick(CONNECTIONS)}
            />
          </InnerContainer>
        )}

        <TreeWrapper>
          <DetailsContainer
            isEmpty={!resourcesDetail.length}
            style={{
              padding: '0.6rem',
              overflow: 'auto',
              height: '100%',
              flex: 1,
              display: 'flex',
              flexDirection: 'column',
            }}
          >
            <MesheryTreeView
              data={treeData}
              view={view}
              setSearchText={setSearchText}
              setPage={setPage}
              checked={checked}
              setChecked={setChecked}
              searchText={searchText}
              setShowDetailsData={setShowDetailsData}
              showDetailsData={showDetailsData}
              setResourcesDetail={setResourcesDetail}
              setModelsFilters={setModelsFilters}
              externalSelectedItemUUID={externalSelectedItemUUID} // Pass external UUID
              isModalMode={externalView !== null} // Modal mode // external view
              lastItemRef={{
                [MODELS]: lastModelRef,
                [REGISTRANTS]: lastRegistrantRef,
                [COMPONENTS]: lastComponentRef,
                [RELATIONSHIPS]: lastRelationshipRef,
                [CONNECTIONS]: lastConnectionRef,
              }}
              isFetching={{
                [MODELS]: modelsRes.isFetching,
                [REGISTRANTS]: registrantsRes.isFetching,
                [COMPONENTS]: componentsRes.isFetching,
                [RELATIONSHIPS]: relationshipsRes.isFetching,
                [CONNECTIONS]: connectionsRes.isFetching,
              }}
              isLoading={{
                [MODELS]: modelsRes.isLoading,
                [REGISTRANTS]: registrantsRes.isLoading,
                [COMPONENTS]: componentsRes.isLoading,
                [RELATIONSHIPS]: relationshipsRes.isLoading,
                [CONNECTIONS]: connectionsRes.isLoading,
              }}
            />
          </DetailsContainer>
          {isMobile ? (
            <MeshModelMobileDetails
              view={view}
              showDetailsData={showDetailsData}
              setShowDetailsData={setShowDetailsData}
            />
          ) : (
            <MeshModelDetails view={view} showDetailsData={showDetailsData} />
          )}
        </TreeWrapper>
      </MainContainer>
    </WorkloadsContainer>
  );
};

/**
 * Renders the registry browser for models, components, relationships,
 * registrants, and connection definitions when permitted.
 */
const MeshModelComponent = (props) => {
  return (
    <NoSsr>
      <MeshModelComponent_ {...props} />
    </NoSsr>
  );
};
export default MeshModelComponent;
