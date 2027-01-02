import React, { useEffect, useMemo, useState, useSyncExternalStore } from 'react';
import { useNotification } from '../../../utils/hooks/useNotification';
import { EVENT_TYPES } from '../../../lib/event-types';
import { formatApiError } from '@/utils/helpers/meshkitError';
import { useLazyGetMeshSyncResourcesQuery } from '@/rtk-query/meshsync';
import {
  CustomColumnVisibilityControl,
  ResponsiveDataTable,
  SearchBar,
  Slide,
  UniversalFilter,
} from '@sistent/sistent';
import View from '../view';
import { ALL_VIEW, SINGLE_VIEW } from './config';
import { getK8sClusterIdsFromCtxId } from '../../../utils/multi-ctx';
import { updateVisibleColumns } from '../../../utils/responsive-column';
import { useWindowDimensions } from '../../../utils/dimension';
import { camelcaseToSnakecase } from '../../../utils/utils';
import { useSelector } from 'react-redux';

import { useRouter } from 'next/router';
import { ToolWrapper } from '@/assets/styles/general/tool.styles';
import { useGetMeshSyncResourceKindsQuery } from '@/rtk-query/meshsync';

const DEPLOYMENT_REFRESH_MS = 10_000;

function subscribeToActivity(onChange: () => void) {
  document.addEventListener('visibilitychange', onChange);
  window.addEventListener('focus', onChange);
  window.addEventListener('blur', onChange);
  return () => {
    document.removeEventListener('visibilitychange', onChange);
    window.removeEventListener('focus', onChange);
    window.removeEventListener('blur', onChange);
  };
}

export const ACTION_TYPES = {
  FETCH_MESHSYNC_RESOURCES: {
    name: 'FETCH_MESHSYNC_RESOURCES',
    error_msg: 'Failed to fetch meshsync resources',
  },
};

// `name` alone is not unique: several columns can read the same field.
const columnKey = (col: { name: string; label: string }) => `${col.name}:${col.label}`;

type ResourcesTableProps = {
  updateProgress?: (value: { showProgress: boolean }) => void;
  k8sConfig: unknown;
  // Custom hook (e.g. useWorkloadTableConfig); `use`-prefixed so its hook nature
  // is explicit and lint-enforced. Must be called at the top level of a render.
  useResourceConfig: (...args: any[]) => any;
  submenu?: boolean;
  workloadType: string;
  selectedK8sContexts: unknown;
};

const ResourcesTable = (props: ResourcesTableProps) => {
  const router = useRouter();

  // Wait for router to be ready before rendering query-dependent content.
  // Static export has no query params; they're only available after hydration.
  if (!router.isReady) {
    return null;
  }

  return <ResourcesTableInner {...props} />;
};

const ResourcesTableInner = (props: ResourcesTableProps) => {
  const {
    updateProgress,
    k8sConfig,
    useResourceConfig,
    submenu,
    workloadType,
    selectedK8sContexts,
  } = props;
  const router = useRouter();
  const [page, setPage] = useState(0);
  const [pageSize, setPageSize] = useState<number>();
  const [search, setSearch] = useState('');
  const [sortOrder, setSortOrder] = useState('');
  const [namespaceFilter, setNamespaceFilter] = useState('');
  const [selectedFilters, setSelectedFilters] = useState({
    namespace: 'All',
  });
  const [selectedResource, setSelectedResource] = useState({});
  const [view, setView] = useState(ALL_VIEW);
  const [isSearchExpanded, setIsSearchExpanded] = useState(false);
  const { width } = useWindowDimensions();
  const { connectionMetadataState } = useSelector((state) => state.ui);
  const handleApplyFilter = () => {
    const namespaceFilter = selectedFilters.namespace === 'All' ? null : selectedFilters.namespace;
    setNamespaceFilter(namespaceFilter);
    setPage(0);
  };
  const clusterIds = getK8sClusterIdsFromCtxId(selectedK8sContexts, k8sConfig);
  const { data: clusterSummary } = useGetMeshSyncResourceKindsQuery(
    {
      page: page,
      pagesize: 'all',
      clusterIds: clusterIds,
    },
    { skip: clusterIds.length === 0 },
  );

  const filters = useMemo(
    () => ({
      namespace: {
        name: 'Namespace',
        options: (clusterSummary?.namespaces || []).map((ns) => ({
          value: ns,
          label: ns,
        })),
      },
    }),
    [clusterSummary?.namespaces],
  );

  const switchView = (view, resource) => {
    setSelectedResource(resource);
    setView(view);
  };

  // The store does not install RTK Query's setupListeners. Pause the subscription's
  // polling directly when the document is hidden or the list is no longer active.
  const active = useSyncExternalStore(
    subscribeToActivity,
    () => !document.hidden && document.hasFocus(),
    () => false,
  );
  const hasClusters = clusterIds.length > 0;
  const isDeployment = (router.query.resource || workloadType) === 'Deployment';
  const shouldPoll = isDeployment && hasClusters && active && view === ALL_VIEW;
  const [fetchMeshSyncResources, { currentData }] = useLazyGetMeshSyncResourcesQuery({
    pollingInterval: shouldPoll ? DEPLOYMENT_REFRESH_MS : 0,
    selectFromResult: ({ currentData }) => ({ currentData }),
  });
  // Column callbacks and the table must use the same rows for the active query.
  const meshSyncResources = hasClusters ? (currentData?.resources ?? []) : [];
  const count = hasClusters ? (currentData?.totalCount ?? 0) : 0;
  const rowsPerPage = pageSize ?? currentData?.pageSize;

  const resolvedConfig = useResourceConfig(
    switchView,
    meshSyncResources,
    k8sConfig,
    connectionMetadataState,
    workloadType,
    selectedK8sContexts,
  );
  const tableConfig = submenu ? resolvedConfig[workloadType] : resolvedConfig;

  const encodedClusterIds = useMemo(() => JSON.stringify(clusterIds), [clusterIds]);

  const { notify } = useNotification();

  // Inlined so the deps below cover every value the fetch reads; cleanup flag drops responses from superseded requests.
  useEffect(() => {
    if (!hasClusters) {
      return;
    }

    const { query } = router;
    const resourceName =
      query.resourceName ||
      (['Node', 'Namespace'].includes(query.resource) ? query.resource : search);
    const resourceCategory = query.resource || tableConfig.name;

    let cancelled = false;

    const request = fetchMeshSyncResources({
      kind: resourceCategory,
      // Local query metadata. The endpoint explicitly selects the wire parameters.
      ...(isDeployment ? { deduplicateRefreshErrors: true } : {}),
      status: true,
      spec: true,
      annotations: true,
      labels: true,
      clusterIds: encodedClusterIds,
      page,
      pagesize: pageSize,
      search: resourceName,
      order: sortOrder || '',
      ...(namespaceFilter ? { namespace: namespaceFilter } : {}),
    });
    request
      .unwrap()
      .then((res) => {
        if (cancelled) return;
        if (query.resourceCategory && query.resourceName && res?.resources.length === 1) {
          setSelectedResource(res.resources[0]);
          setView(SINGLE_VIEW);
        }
      })
      .catch((err) => {
        if (cancelled) return;
        updateProgress?.({ showProgress: false });
        // unwrap() rejects with an RTK Query error object ({ status, data }),
        // which reads "[object Object]" when interpolated into a string.
        // Keep the toast resilient to error objects whose property access throws;
        // use the action message if formatting cannot read the error.
        const fallback = ACTION_TYPES.FETCH_MESHSYNC_RESOURCES.error_msg;
        let message: string;
        try {
          ({ message } = formatApiError(err, fallback));
        } catch {
          message = fallback;
        }
        if (!message?.trim()) message = fallback;
        notify({
          message,
          event_type: EVENT_TYPES.ERROR,
        });
      });

    return () => {
      cancelled = true;
      request.unsubscribe();
    };
  }, [
    page,
    pageSize,
    search,
    sortOrder,
    encodedClusterIds,
    hasClusters,
    isDeployment,
    namespaceFilter,
    router.query.resource,
    router.query.resourceName,
    router.query.resourceCategory,
    tableConfig.name,
    fetchMeshSyncResources,
    notify,
    updateProgress,
  ]);

  const showCols = updateVisibleColumns(tableConfig.colViews, width);
  const defaultVisibility = Object.fromEntries(
    tableConfig.columns.map((col) => [columnKey(col), showCols[col.name] ?? true]),
  );
  const [storedVisibility, setColumnVisibility] = useState(defaultVisibility);
  // The defaults cover columns that were added after the first render.
  const columnVisibility = { ...defaultVisibility, ...storedVisibility };
  const tableCols = tableConfig.columns.map((col) => ({
    ...col,
    options: { ...col.options, display: columnVisibility[columnKey(col)] },
  }));
  const appendNameToQuery = (name) => {
    const currentQuery = { ...router.query, resourceName: name };
    router.push(
      {
        pathname: router.pathname,
        query: currentQuery,
      },
      undefined,
      { shallow: true },
    );
  };
  const options = useMemo(
    () => ({
      filter: false,
      viewColumns: false,
      search: false,
      responsive: 'standard',
      serverSide: true,
      selectableRows: 'none',
      count,
      rowsPerPage,
      fixedHeader: true,
      page,
      print: false,
      download: false,
      textLabels: {
        selectedRows: {
          text: `${tableConfig.name}(s) selected`,
        },
      },
      enableNestedDataAccess: '.',
      onCellClick: (_, meta) => {
        // `console` holds buttons that open a terminal or log stream; clicking
        // one must not also navigate into the resource's detail view.
        if (meta.columnName !== 'cluster_id' && meta.columnName !== 'console') {
          const currentResource = meshSyncResources[meta.rowIndex];
          if (currentResource) {
            switchView(SINGLE_VIEW, currentResource);
            appendNameToQuery(currentResource.metadata.name);
          }
        }
      },
      expandableRowsOnClick: true,
      onTableChange: (action, tableState) => {
        const sortInfo = tableState.announceText ? tableState.announceText.split(' : ') : [];
        // The server orders by its own columns, so "metadata.namespace" becomes "namespace".
        const columnName = camelcaseToSnakecase(
          tableConfig.columns[tableState.activeColumn]?.name,
        )?.replace(/^metadata\./, '');

        let order = '';
        if (tableState.activeColumn) {
          order = `${columnName} desc`;
        }
        switch (action) {
          case 'changePage':
            setPage(tableState.page);
            break;
          case 'changeRowsPerPage':
            setPageSize(tableState.rowsPerPage);
            break;
          case 'sort':
            // The direction is the last segment, so a label containing " : " still parses.
            const direction = sortInfo[sortInfo.length - 1];
            if (sortInfo.length >= 2) {
              if (direction === 'ascending') {
                order = `${columnName} asc`;
              } else if (direction === 'descending') {
                order = `${columnName} desc`;
              } else {
                // The third click on a sortThirdClickReset column announces "none".
                order = '';
              }
            }
            // sortOrder here can be stale (it is not a memo dep), so let React
            // skip the update when the order hasn't changed.
            setSortOrder(order);
            break;
        }
      },
    }),
    [page, rowsPerPage, count, meshSyncResources, sortOrder, tableConfig],
  );

  return (
    <>
      <Slide in={view === SINGLE_VIEW} timeout={400} direction="left" mountOnEnter unmountOnExit>
        <div>
          {view === SINGLE_VIEW && (
            <View
              type={`${tableConfig.name}`}
              setView={setView}
              resource={selectedResource}
              k8sConfig={k8sConfig}
              connectionMetadataState={connectionMetadataState}
            />
          )}
        </div>
      </Slide>

      <Slide in={view === ALL_VIEW} timeout={400} direction="right" mountOnEnter unmountOnExit>
        <div>
          {view === ALL_VIEW && (
            <>
              <ToolWrapper style={{ marginBottom: '5px', marginTop: '1rem' }}>
                <div
                  style={{
                    display: 'flex',
                    justifyContent: 'end',
                    width: '100%',
                    alignItems: 'center',
                    gap: '0.5rem',
                  }}
                >
                  <SearchBar
                    onSearch={(value) => {
                      setSearch(value);
                      setPage(0);
                    }}
                    expanded={isSearchExpanded}
                    setExpanded={setIsSearchExpanded}
                    placeholder={`Search ${tableConfig.name}...`}
                  />
                  <UniversalFilter
                    filters={filters}
                    selectedFilters={selectedFilters}
                    setSelectedFilters={setSelectedFilters}
                    handleApplyFilter={handleApplyFilter}
                  />
                  <CustomColumnVisibilityControl
                    id="ref"
                    columns={tableConfig.columns.map((col) => ({ ...col, name: columnKey(col) }))}
                    customToolsProps={{ columnVisibility, setColumnVisibility }}
                  />
                </div>
              </ToolWrapper>
              <ResponsiveDataTable
                data={meshSyncResources}
                columns={tableConfig.columns}
                options={options}
                tableCols={tableCols}
                // It looks visibility up by `name`; tableCols already carries it per column.
                // Its date formatting for names like `createdAt` doesn't reach tableCols either.
                // See https://github.com/layer5io/sistent/issues/1968
                columnVisibility={undefined}
              />
            </>
          )}
        </div>
      </Slide>
    </>
  );
};

export default ResourcesTable;
