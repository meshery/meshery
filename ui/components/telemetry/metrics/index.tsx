import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useStore } from 'react-redux';
import {
  AddIcon,
  Box,
  Button,
  CircularProgress,
  Drawer,
  InsertChartIcon,
  Typography,
  styled,
  useHasPermission,
  useTheme,
} from '@sistent/sistent';
import { useGetConnectionsQuery } from '@/rtk-query/connection';
import telemetryPrometheusApi, {
  useGetPrometheusPanelsQuery,
  usePingPrometheusConnectionQuery,
  useUpdatePrometheusPanelsMutation,
} from '@/rtk-query/telemetryPrometheus';
import { CoreConnectionKinds } from '@/utils/Enum';
import { Keys } from '@meshery/schemas/permissions';
import DefaultError from '../../general/error-404/index';
import { useConnectionWizardModal } from '@/utils/context/ConnectionWizardContextProvider';
import ConnectionPicker, { TelemetryConnection } from '../common/ConnectionPicker';
import PingStatus from '../common/PingStatus';
import TelemetryError from '../common/TelemetryError';
import TimeRangePicker from '../common/TimeRangePicker';
import RefreshControl from '../common/RefreshControl';
import { DEFAULT_RANGE, resolveWindow } from '../common/time';
import MetricsGrid from './MetricsGrid';
import MetricExplorer from './MetricExplorer';
import type { MetricPanel } from './types';

const Toolbar = styled(Box)(({ theme }) => ({
  position: 'sticky',
  top: 0,
  zIndex: 2,
  display: 'flex',
  alignItems: 'center',
  gap: theme.spacing(1.5),
  flexWrap: 'wrap',
  padding: theme.spacing(1.5, 2),
  background: theme.palette.background.default,
  borderBottom: `1px solid ${theme.palette.border.default}`,
}));

const Content = styled(Box)(({ theme }) => ({
  padding: theme.spacing(2),
}));

const Centered = styled(Box)(({ theme }) => ({
  display: 'flex',
  flexDirection: 'column',
  alignItems: 'center',
  justifyContent: 'center',
  gap: theme.spacing(2),
  textAlign: 'center',
  padding: theme.spacing(8, 2),
  color: theme.palette.text.secondary,
}));

const DrawerBody = styled(Box)(({ theme }) => ({
  width: 460,
  maxWidth: '90vw',
  height: '100%',
  display: 'flex',
  flexDirection: 'column',
  padding: theme.spacing(3),
  gap: theme.spacing(1),
}));

// Assigns a default 12-wide, 8-tall slot, flowing two panels per row.
const nextGridPos = (count: number) => ({
  x: (count % 2) * 12,
  y: Math.floor(count / 2) * 8,
  w: 12,
  h: 8,
});

const newId = () =>
  typeof crypto !== 'undefined' && 'randomUUID' in crypto
    ? crypto.randomUUID()
    : `${Date.now()}-${Math.floor(Math.random() * 1e6)}`;

/**
 * TelemetryMetrics is the root of the Prometheus-native telemetry experience. A
 * user picks a Prometheus connection, explores its metrics, writes PromQL, and
 * saves panels that render live on a shared time range — all backed by a single
 * batched query per refresh.
 */
const TelemetryMetrics: React.FC = () => {
  const theme = useTheme();
  const store = useStore<{
    [telemetryPrometheusApi.reducerPath]: ReturnType<typeof telemetryPrometheusApi.reducer>;
  }>();
  const { openCreateConnection } = useConnectionWizardModal();
  const canViewMetrics = useHasPermission(Keys.MesherySystemViewMetrics);

  // kind is a plain repeated query param (?kind=prometheus) — never JSON-encoded.
  // JSON.stringify(['prometheus']) becomes kind=["prometheus"] and matches nothing.
  // Use CoreConnectionKinds (schemas) so literals stay single-sourced after #20949.
  const { data: connectionsData, isLoading: connectionsLoading } = useGetConnectionsQuery(
    {
      kind: CoreConnectionKinds.prometheus,
      pageSize: 100,
    },
    { skip: !canViewMetrics },
  );

  const connections: TelemetryConnection[] = useMemo(
    () =>
      ((connectionsData as any)?.connections ?? [])
        .filter((c: any) => c.kind === CoreConnectionKinds.prometheus && c.status !== 'deleted')
        .map((c: any) => ({ id: c.id, name: c.name, kind: c.kind, metadata: c.metadata })),
    [connectionsData],
  );

  const [connectionID, setConnectionID] = useState('');
  const [durationSec, setDurationSec] = useState(DEFAULT_RANGE.durationSec);
  const [refreshMs, setRefreshMs] = useState(0);
  const [refreshSignal, setRefreshSignal] = useState(0);
  const [editor, setEditor] = useState<{ id: string; saving: boolean; error?: unknown } | null>(
    null,
  );

  const selectConnection = useCallback((id: string) => {
    setConnectionID(id);
    setEditor(null);
  }, []);

  useEffect(() => {
    if (connections.length === 0) {
      if (connectionID) selectConnection('');
      return;
    }
    if (!connections.some((c) => c.id === connectionID)) {
      selectConnection(connections[0].id);
    }
  }, [connections, connectionID, selectConnection]);

  const selectedConnection = connections.find((c) => c.id === connectionID);

  const {
    currentData: panelsData,
    requestId: panelsReadId,
    error: panelsError,
    isFetching: fetchingPanels,
    refetch: refetchPanels,
  } = useGetPrometheusPanelsQuery({ connectionID }, { skip: !canViewMetrics || !connectionID });
  // A save replaces the whole list. Only edit a confirmed list for this connection.
  const panels = fetchingPanels || panelsError ? undefined : panelsData;
  const [updatePanels, { isLoading: writingPanels }] = useUpdatePrometheusPanelsMutation({
    fixedCacheKey: connectionID,
  });
  const usedReads = useRef(new Map<string, string>());
  const canWrite =
    !!panels && !writingPanels && panelsReadId !== usedReads.current.get(connectionID);

  // Fresh absolute window whenever range or refresh signal changes.
  const timeWindow = useMemo(() => resolveWindow(durationSec), [durationSec, refreshSignal]);

  const selectPanels = telemetryPrometheusApi.endpoints.getPrometheusPanels.select({ connectionID });

  const openExplorer = () => {
    if (selectPanels(store.getState()).isSuccess) setEditor({ id: newId(), saving: false });
  };

  const persist = (edit: (current: MetricPanel[]) => MetricPanel[]) => {
    const state = store.getState();
    const read = selectPanels(state);
    const write = telemetryPrometheusApi.endpoints.updatePrometheusPanels.select(connectionID)(
      state,
    );
    if (
      !read.isSuccess ||
      write.isLoading ||
      read.requestId === usedReads.current.get(connectionID)
    ) {
      return;
    }
    usedReads.current.set(connectionID, read.requestId);
    return updatePanels({ connectionID, panels: edit(read.data) });
  };

  const handleAdd = async (draft: Omit<MetricPanel, 'id' | 'gridPos'>) => {
    if (!editor || editor.saving) return;
    const { id } = editor;
    const request = persist((current) => {
      if (current.some((panel) => panel.id === id)) {
        return current.map((panel) => (panel.id === id ? { ...panel, ...draft } : panel));
      }
      return [...current, { ...draft, id, gridPos: nextGridPos(current.length) }];
    });
    if (!request) return;
    const pending = { id, saving: true };
    setEditor(pending);
    // A response from a closed editor must not change a newer draft.
    try {
      await request.unwrap();
      setEditor((active) => (active === pending ? null : active));
    } catch (error) {
      setEditor((active) => (active === pending ? { id, saving: false, error } : active));
    }
  };

  const handleRemove = (panel: MetricPanel) => {
    persist((current) => current.filter((p) => p.id !== panel.id));
  };

  if (!canViewMetrics) {
    return <DefaultError permissionKey={Keys.MesherySystemViewMetrics} />;
  }

  if (connectionsLoading) {
    return (
      <Centered>
        <CircularProgress />
      </Centered>
    );
  }

  if (connections.length === 0) {
    return (
      <Centered data-testid="telemetry-prometheus-empty">
        <InsertChartIcon style={{ width: 56, height: 56, fill: theme.palette.icon.secondary }} />
        <Box>
          <Typography variant="h6" gutterBottom>
            No Prometheus connections yet
          </Typography>
          <Typography color="textSecondary" sx={{ maxWidth: 460 }}>
            Add a Prometheus connection to explore its metrics and build panels here. You can manage
            all connections anytime under Lifecycle → Connections.
          </Typography>
        </Box>
        <Button
          variant="contained"
          startIcon={<AddIcon />}
          onClick={() =>
            openCreateConnection({
              kind: CoreConnectionKinds.prometheus,
              skipKindSelection: true,
            })
          }
          permissionKey={Keys.MesherySystemConnectMetrics}
        >
          Add a Prometheus connection
        </Button>
      </Centered>
    );
  }

  const panelLoadError = panelsError && !fetchingPanels && (
    <>
      <TelemetryError error={panelsError} fallback="Could not load saved panels" />
      <Button variant="outlined" onClick={() => refetchPanels()}>
        Retry
      </Button>
    </>
  );

  return (
    <Box sx={{ display: 'flex', flexDirection: 'column', height: '100%' }}>
      <Toolbar data-testid="telemetry-prometheus-toolbar">
        <ConnectionPicker
          connections={connections}
          value={connectionID}
          onChange={selectConnection}
          label="Prometheus connection"
        />
        {connectionID && (
          <PingStatus
            connectionID={connectionID}
            usePingQuery={usePingPrometheusConnectionQuery}
            productName="Prometheus"
          />
        )}
        <Box sx={{ flex: 1 }} />
        <Button
          variant="outlined"
          startIcon={<AddIcon />}
          onClick={openExplorer}
          disabled={!panels}
        >
          Add metric
        </Button>
        <TimeRangePicker durationSec={durationSec} onChange={setDurationSec} />
        <RefreshControl
          intervalMs={refreshMs}
          onIntervalChange={setRefreshMs}
          onRefresh={() => setRefreshSignal((s) => s + 1)}
        />
      </Toolbar>

      {panelLoadError ? (
        !editor && <Centered>{panelLoadError}</Centered>
      ) : !panels ? (
        <Centered>
          <CircularProgress aria-label="Loading saved panels" />
        </Centered>
      ) : panels.length === 0 ? (
        <Centered>
          <InsertChartIcon style={{ width: 56, height: 56, fill: theme.palette.icon.secondary }} />
          <Box>
            <Typography variant="h6" gutterBottom>
              No panels yet
            </Typography>
            <Typography color="textSecondary" sx={{ maxWidth: 460 }}>
              Explore this Prometheus instance&apos;s metrics and save PromQL queries as panels to
              monitor them from Meshery.
            </Typography>
          </Box>
          <Button variant="contained" startIcon={<AddIcon />} onClick={openExplorer}>
            Explore metrics
          </Button>
        </Centered>
      ) : (
        <Content>
          <MetricsGrid
            connectionID={connectionID}
            panels={panels}
            timeWindow={timeWindow}
            onRemove={canWrite ? handleRemove : undefined}
          />
        </Content>
      )}

      <Drawer anchor="right" open={!!editor} onClose={() => setEditor(null)}>
        <DrawerBody>
          <Typography variant="h6">Explore metrics</Typography>
          <Typography variant="body2" color="textSecondary" sx={{ mb: 1 }}>
            {selectedConnection?.name
              ? `Browsing ${selectedConnection.name}`
              : 'Browse and add metrics'}
          </Typography>
          {panelLoadError}
          {editor?.error != null && (
            <TelemetryError error={editor.error} fallback="Could not save panel" />
          )}
          {editor && connectionID && (
            <MetricExplorer
              connectionID={connectionID}
              timeWindow={timeWindow}
              saving={editor.saving}
              onAdd={canWrite && !editor.saving ? handleAdd : undefined}
            />
          )}
        </DrawerBody>
      </Drawer>
    </Box>
  );
};

export default TelemetryMetrics;
