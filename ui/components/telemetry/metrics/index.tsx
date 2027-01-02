import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useSelector, useStore } from 'react-redux';
import type { RootState } from '../../../store';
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
import prometheusApi, {
  useGetPrometheusPanelsQuery,
  usePingPrometheusConnectionQuery,
  useUpdatePrometheusPanelsMutation,
} from '@/rtk-query/telemetryPrometheus';
import { CONNECTION_STATES, CoreConnectionKinds } from '@/utils/Enum';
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

type PanelEditor = { id: string; saving: boolean; error?: unknown };

/**
 * TelemetryMetrics is the root of the Prometheus-native telemetry experience. A
 * user picks a connected Prometheus connection, explores its metrics, writes PromQL, and
 * saves panels that render live on a shared time range via MetricsGrid.
 */
const TelemetryMetrics: React.FC = () => {
  const theme = useTheme();
  const store = useStore<RootState>();
  const { openCreateConnection } = useConnectionWizardModal();
  const canViewMetrics = useHasPermission(Keys.MesherySystemViewMetrics);

  // kind is a plain repeated query param (?kind=prometheus) — never JSON-encoded.
  // JSON.stringify(['prometheus']) becomes kind=["prometheus"] and matches nothing.
  // Use CoreConnectionKinds (schemas) so literals stay single-sourced after #20949.
  const {
    data: connectionsData,
    isFetching: connectionsFetching,
    isError: connectionsError,
    refetch: retryConnections,
  } = useGetConnectionsQuery(
    {
      kind: CoreConnectionKinds.prometheus,
      // Fetch all matching connections so every connection is selectable.
      // This trades bounded response size for completeness in the picker.
      pageSize: 'all',
    },
    { skip: !canViewMetrics },
  );

  const matchingConnections: any[] = useMemo(
    () =>
      ((connectionsData as any)?.connections ?? []).filter(
        (c: any) =>
          c.kind === CoreConnectionKinds.prometheus && c.status !== CONNECTION_STATES.DELETED,
      ),
    [connectionsData],
  );

  const connections: TelemetryConnection[] = useMemo(
    () =>
      matchingConnections
        .filter((c: any) => c.status === CONNECTION_STATES.CONNECTED)
        .map((c: any) => ({ id: c.id, name: c.name, kind: c.kind, metadata: c.metadata })),
    [matchingConnections],
  );

  const [connectionID, setActiveConnection] = useState('');
  const activeConnectionID = useRef(connectionID);
  const [durationSec, setDurationSec] = useState(DEFAULT_RANGE.durationSec);
  const [refreshMs, setRefreshMs] = useState(0);
  const [refreshSignal, setRefreshSignal] = useState(0);
  const [editor, setEditor] = useState<PanelEditor | null>(null);
  const [updatePanels] = useUpdatePrometheusPanelsMutation();
  const [removePanels, { error: removeError, reset: resetRemoval }] =
    useUpdatePrometheusPanelsMutation();

  const setConnectionID = useCallback(
    (id: string) => {
      setActiveConnection(id);
      activeConnectionID.current = id;
      setEditor(null);
      resetRemoval();
    },
    [resetRemoval],
  );

  useEffect(() => {
    if (connections.length === 0) {
      if (connectionID) setConnectionID('');
      return;
    }
    if (!connections.some((c) => c.id === connectionID)) {
      setConnectionID(connections[0].id);
    }
  }, [connections, connectionID, setConnectionID]);

  const selectedConnection = connections.find((c) => c.id === connectionID);

  const read = useGetPrometheusPanelsQuery(
    { connectionID },
    { skip: !canViewMetrics || !connectionID, refetchOnMountOrArgChange: true },
  );
  const panels = read.isFetching || read.error ? undefined : read.currentData;

  // Fresh absolute window whenever range or refresh signal changes.
  const timeWindow = useMemo(() => resolveWindow(durationSec), [durationSec, refreshSignal]);

  const selectPanels = prometheusApi.endpoints.getPrometheusPanels.select({ connectionID });
  const write = useSelector((state: RootState) => state.panelWrites[connectionID]);
  const canWrite = panels && !write;

  const openExplorer = () => {
    if (selectPanels(store.getState()).isSuccess) setEditor({ id: newId(), saving: false });
  };

  const persist = (edit: (current: MetricPanel[]) => MetricPanel[], save = updatePanels) => {
    const state = store.getState();
    const current = selectPanels(state);
    if (!current.isSuccess || state.panelWrites[connectionID]) return;
    return save({ connectionID, panels: edit(current.data) });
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
    const result = await request;
    // The connection may have changed while this save was pending.
    if (!('error' in result) && activeConnectionID.current === connectionID) resetRemoval();
    setEditor((active) => {
      if (active !== pending) return active;
      return 'error' in result ? { ...editor, error: result.error } : null;
    });
  };

  const handleRemove = (panel: MetricPanel) =>
    persist((list) => list.filter((p) => p.id !== panel.id), removePanels);

  if (!canViewMetrics) {
    return <DefaultError permissionKey={Keys.MesherySystemViewMetrics} />;
  }

  if (connectionsFetching && connections.length === 0) {
    return (
      <Centered>
        <CircularProgress />
      </Centered>
    );
  }

  if (connectionsError && connections.length === 0) {
    return (
      <Centered>
        <Typography role="alert" variant="body2" color="error">
          Could not load Prometheus connections
        </Typography>
        <Button onClick={() => retryConnections()}>Retry</Button>
      </Centered>
    );
  }

  if (connections.length === 0) {
    if (matchingConnections.length > 0) {
      return (
        <Centered data-testid="telemetry-prometheus-no-connected">
          <InsertChartIcon style={{ width: 56, height: 56, fill: theme.palette.icon.secondary }} />
          <Box>
            <Typography variant="h6" gutterBottom>
              No connected Prometheus connections
            </Typography>
            <Typography color="textSecondary" sx={{ maxWidth: 460 }}>
              Connect an existing Prometheus connection from Lifecycle → Connections to explore its
              metrics and build panels here.
            </Typography>
          </Box>
        </Centered>
      );
    }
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

  const panelListRetry = !read.isFetching &&
    (read.error || (panels && write === 'awaitingRead')) && (
      <>
        {read.error ? (
          <TelemetryError error={read.error} fallback="Could not load saved panels" />
        ) : (
          <Typography>Reload the saved panels to continue editing.</Typography>
        )}
        <Button variant="outlined" onClick={() => read.refetch()}>
          Retry
        </Button>
      </>
    );

  const removalAlert = removeError !== undefined && (
    <TelemetryError
      error={removeError}
      title="Could not save panel removal"
      fallback="Try the Remove panel action again after the saved panels reload."
    />
  );

  return (
    <Box sx={{ display: 'flex', flexDirection: 'column', height: '100%' }}>
      <Toolbar data-testid="telemetry-prometheus-toolbar">
        <ConnectionPicker
          connections={connections}
          value={connectionID}
          onChange={setConnectionID}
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

      {!editor && removalAlert && <Box sx={{ px: 2, py: 1 }}>{removalAlert}</Box>}
      {!editor && panelListRetry && <Centered>{panelListRetry}</Centered>}
      {!panels ? (
        !panelListRetry && (
          <Centered>
            <CircularProgress aria-label="Loading saved panels" />
          </Centered>
        )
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
          {editor && panelListRetry}
          {editor && removalAlert}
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
