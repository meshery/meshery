import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  NoSsr,
  ErrorBoundary,
  AppBar,
  InfoTooltip,
  useHasPermission,
  useTheme,
} from '@sistent/sistent';
import Modal from '../shared/Modal/Modal';
import { ConnectionIconText, ConnectionTab, ConnectionTabs } from './styles';
import MeshSyncTable from './meshSync';
import ConnectionIcon from '../../assets/icons/Connection';
import MeshsyncIcon from '../../assets/icons/Meshsync';

import { Keys } from '@meshery/schemas/permissions';
import DefaultError from '../general/error-404/index';
import { useGetSchemaQuery } from '@/rtk-query/schema';
import CustomErrorFallback from '../shared/ErrorBoundary/ErrorBoundary';
import ConnectionTable from './ConnectionTable';
import { CREATE_CONNECTION_QUERY, isCreateConnectionQuery } from './ConnectionWizard.helpers';
import { useConnectionWizardModal } from '@/utils/context/ConnectionWizardContextProvider';
import { useRouter } from 'next/router';

/**
 * Parent Component for Connection Component
 *
 * @important
 * - Keep the component's responsibilities focused on connection management. Avoid adding unrelated functionality and state.
 */

/**
 * Renders the Connections and MeshSync management views with RBAC gating and
 * deferred schema loading.
 */
function ConnectionManagementPage(props) {
  const hasViewConnections = useHasPermission(Keys.WorkspaceManagementViewConnections);
  const [createConnectionModal, setCreateConnectionModal] = useState({
    open: false,
  });

  const { data: schemaResponse } = useGetSchemaQuery(
    {
      schemaName: 'helmRepo',
    },
    { skip: !hasViewConnections },
  );

  const createConnection = (hasViewConnections ? schemaResponse : undefined) ?? {};

  const handleCreateConnectionModalOpen = () => {
    setCreateConnectionModal({ open: true });
  };

  const handleCreateConnectionModalClose = () => {
    setCreateConnectionModal({ open: false });
  };

  useEffect(() => {
    if (!hasViewConnections) {
      setCreateConnectionModal((prev) => (prev.open ? { open: false } : prev));
    }
  }, [hasViewConnections]);

  const handleCreateConnectionSubmit = () => {};

  return (
    <>
      <Connections
        hasViewConnections={hasViewConnections}
        createConnectionModal={createConnectionModal}
        onOpenCreateConnectionModal={handleCreateConnectionModalOpen}
        onCloseCreateConnectionModal={handleCreateConnectionModalClose}
        {...props}
      />
      {hasViewConnections && createConnectionModal.open && (
        <Modal
          open={true}
          schema={createConnection.rjsfSchema}
          uiSchema={createConnection.uiSchema}
          handleClose={handleCreateConnectionModalClose}
          handleSubmit={handleCreateConnectionSubmit}
          title="Connect Helm Repository"
          submitBtnText="Connect"
        />
      )}
    </>
  );
}
function Connections({ hasViewConnections }) {
  const theme = useTheme();
  const router = useRouter();
  const { query, pathname, push, isReady, replace } = router;
  const { openCreateConnection, closeCreateConnection } = useConnectionWizardModal();
  const prevHasViewConnectionsRef = useRef(hasViewConnections);
  const tabParam = typeof query.tab === 'string' ? query.tab.toLowerCase() : undefined;
  const connectionId = typeof query.connectionId === 'string' ? query.connectionId : undefined;

  const tab = useMemo(() => (tabParam === 'meshsync' ? 1 : 0), [tabParam]);

  // Optional shareable deep link: ?create=true&kind=kubernetes
  const createParam = query[CREATE_CONNECTION_QUERY.create];
  const kindParam = query[CREATE_CONNECTION_QUERY.kind];
  const createFlag = Array.isArray(createParam) ? createParam[0] : createParam;
  const kindFromQuery =
    typeof kindParam === 'string' && kindParam.length > 0
      ? kindParam
      : Array.isArray(kindParam) && kindParam[0]
        ? kindParam[0]
        : null;

  // Next.js's pages-router `router.query`, `router.push`, and `router.replace`
  // get fresh references on each render, which previously cascaded into a new
  // `updateUrlWithConnectionId` every commit (triggering ConnectionTable's
  // `options` memo and in-table useEffect into React error #185) and could
  // re-trigger the deep-link `useEffect` before `replace` settles. Mirror the
  // router state into a ref so the deep-link effect and callbacks below stay
  // stable across router reference churn.
  //
  // Assigning ref.current during render (rather than in a useEffect) is the
  // documented "latest value" pattern. Effects run child-first in the commit
  // phase, so deferring the sync to a parent useEffect would leave child
  // effects reading a stale `query`/`push`/`replace` on the same commit they
  // fire — and ConnectionTable's expansion-sync effect calls `updateUrlParams`
  // through this ref. Writing in render keeps the ref in lockstep with the
  // values React just rendered with, before any child effect can read it.
  const routerStateRef = useRef({ query, pathname, push, replace });
  routerStateRef.current = { query, pathname, push, replace };

  useEffect(() => {
    if (!hasViewConnections || !isReady || !isCreateConnectionQuery(createFlag)) {
      return;
    }
    openCreateConnection({
      kind: kindFromQuery,
      skipKindSelection: Boolean(kindFromQuery),
    });
    const {
      query: currentQuery,
      pathname: currentPathname,
      replace: currentReplace,
    } = routerStateRef.current;
    const nextQuery = { ...currentQuery };
    delete nextQuery[CREATE_CONNECTION_QUERY.create];
    delete nextQuery[CREATE_CONNECTION_QUERY.kind];
    currentReplace({ pathname: currentPathname, query: nextQuery }, undefined, { shallow: true });
  }, [hasViewConnections, isReady, createFlag, kindFromQuery, openCreateConnection]);

  useEffect(() => {
    if (prevHasViewConnectionsRef.current && !hasViewConnections) {
      closeCreateConnection();
    }
    prevHasViewConnectionsRef.current = hasViewConnections;
  }, [hasViewConnections, closeCreateConnection]);

  const updateUrlParams = useCallback((params) => {
    const {
      query: currentQuery,
      pathname: currentPathname,
      push: currentPush,
    } = routerStateRef.current;
    const newQuery = { ...currentQuery, ...params };

    Object.keys(newQuery).forEach((key) => {
      if (newQuery[key] === undefined || newQuery[key] === '') {
        delete newQuery[key];
      }
    });

    currentPush({ pathname: currentPathname, query: newQuery }, undefined, { shallow: true });
  }, []);

  // Handle tab change and update URL
  const handleTabChange = useCallback(
    (event, newTab) => {
      event.stopPropagation();

      if (newTab !== tab) {
        updateUrlParams({
          tab: newTab === 0 ? 'connections' : 'meshsync',
          connectionId: undefined,
        });
      }
    },
    [tab, updateUrlParams],
  );

  // Read latest selected connection id without re-creating the callback when
  // the URL changes — the dedupe guard would otherwise destabilize the prop.
  // Synced in render for the same reason as `routerStateRef`: child effects
  // run before parent effects in the commit phase.
  const connectionIdRef = useRef(connectionId);
  connectionIdRef.current = connectionId;

  // Update URL with connection ID
  const updateUrlWithConnectionId = useCallback(
    (id) => {
      if (id && id === connectionIdRef.current) {
        return;
      }

      updateUrlParams({ connectionId: id || undefined });
    },
    [updateUrlParams],
  );

  // Rendered by whichever table is active (ConnectionTable or MeshSyncTable) so
  // the tab switcher stays visible - and functional - on both tabs, above
  // that table's own toolbar. Memoized so the unstable JSX identity doesn't
  // cascade into the tables' props on every render (this page has previously
  // hit React error #185 from exactly this kind of churn).
  const tabs = useMemo(
    () => (
      <AppBar position="static" color="default" style={{ marginBottom: '3rem' }}>
        <ConnectionTabs
          value={tab}
          onChange={handleTabChange}
          indicatorColor="primary"
          textColor="primary"
          variant="fullWidth"
          sx={{
            height: '10%',
          }}
        >
          <ConnectionTab
            label={
              <ConnectionIconText>
                <span style={{ marginRight: '0.3rem' }}>Connections</span>
                <ConnectionIcon width="20" height="20" />
              </ConnectionIconText>
            }
          />
          <ConnectionTab
            label={
              <ConnectionIconText>
                <span style={{ marginRight: '0.3rem' }}>MeshSync</span>
                <MeshsyncIcon width="20" height="20" />
                <span
                  onClick={(e) => e.stopPropagation()}
                  onMouseDown={(e) => e.stopPropagation()}
                  style={{
                    display: 'inline-flex',
                    marginLeft: '5px',
                    // Info icon uses currentColor; keep it stable when the Tab
                    // is selected (selected tabs set color to primary.main).
                    color: theme.palette.icon.default,
                  }}
                >
                  <InfoTooltip
                    helpText={`MeshSync discovers and keeps Meshery in sync with your Kubernetes clusters. [Learn more](https://docs.meshery.io/concepts/architecture/meshsync/)`}
                    placement="top"
                    interactive
                  />
                </span>
              </ConnectionIconText>
            }
          />
        </ConnectionTabs>
      </AppBar>
    ),
    [tab, handleTabChange, theme.palette.icon.default],
  );

  if (!isReady) return null;

  return (
    <NoSsr>
      {hasViewConnections ? (
        <>
          {tab === 0 && (
            <ConnectionTable
              selectedConnectionId={connectionId}
              updateUrlWithConnectionId={updateUrlWithConnectionId}
              tabs={tabs}
            />
          )}
          {tab === 1 && (
            <MeshSyncTable
              selectedResourceId={connectionId}
              updateUrlWithResourceId={updateUrlWithConnectionId}
              tabs={tabs}
            />
          )}
        </>
      ) : (
        <DefaultError permissionKey={Keys.WorkspaceManagementViewConnections} />
      )}
    </NoSsr>
  );
}

const ConnectionManagementPageWithErrorBoundary = (props) => {
  return (
    <NoSsr>
      <ErrorBoundary customFallback={CustomErrorFallback}>
        <ConnectionManagementPage {...props} />
      </ErrorBoundary>
    </NoSsr>
  );
};

export default ConnectionManagementPageWithErrorBoundary;
