import React, { useEffect, useMemo, useRef, useState } from 'react';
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
import { useDispatch, useStore } from 'react-redux';
import type { RootState, store as mesheryStore } from '@/store';
import { useGetConnectionsQuery } from '@/rtk-query/connection';
import grafanaApi, {
  useGetPinnedBoardsQuery,
  usePingGrafanaConnectionQuery,
  useUpdatePinnedBoardsMutation,
} from '@/rtk-query/telemetryGrafana';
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
import BoardLibrary from './BoardLibrary';
import BoardView from './BoardView';
import type { PinnedBoard } from './types';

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
  display: 'flex',
  flexDirection: 'column',
  gap: theme.spacing(2),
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

/**
 * TelemetryDashboards is the root of the Telemetry section. It lets a user pick
 * a registered Grafana connection, browse and add its dashboards, and render
 * the added dashboards' panels live with a shared time range and refresh.
 */
const TelemetryDashboards: React.FC = () => {
  const theme = useTheme();
  const store = useStore<RootState>();
  const dispatch = useDispatch<typeof mesheryStore.dispatch>();
  const { openCreateConnection } = useConnectionWizardModal();

  const canViewMetrics = useHasPermission(Keys.MesherySystemViewMetrics);

  // kind is a plain repeated query param (?kind=grafana) — never JSON-encoded.
  // JSON.stringify(['grafana']) becomes kind=["grafana"] and matches nothing.
  // Use CoreConnectionKinds (schemas) so literals stay single-sourced after #20949.
  const { data: connectionsData, isLoading: connectionsLoading } = useGetConnectionsQuery(
    {
      kind: CoreConnectionKinds.grafana,
      pageSize: 100,
    },
    { skip: !canViewMetrics },
  );

  const connections: TelemetryConnection[] = useMemo(
    () =>
      ((connectionsData as any)?.connections ?? [])
        .filter((c: any) => c.kind === CoreConnectionKinds.grafana && c.status !== 'deleted')
        .map((c: any) => ({ id: c.id, name: c.name, kind: c.kind, metadata: c.metadata })),
    [connectionsData],
  );

  const [connectionID, setConnectionID] = useState('');
  const [durationSec, setDurationSec] = useState(DEFAULT_RANGE.durationSec);
  const [refreshMs, setRefreshMs] = useState(0);
  const [refreshSignal, setRefreshSignal] = useState(0);
  const [libraryOpen, setLibraryOpen] = useState(false);
  const writePending = useRef(false);
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState<{ connectionID: string; error: unknown } | null>(null);

  // Default the selection to the first connection once loaded, and keep it valid.
  useEffect(() => {
    if (connections.length === 0) {
      if (connectionID) setConnectionID('');
      return;
    }
    if (!connections.some((c) => c.id === connectionID)) {
      setConnectionID(connections[0].id);
    }
  }, [connections, connectionID]);

  const selectedConnection = connections.find((c) => c.id === connectionID);
  const baseURL = selectedConnection?.metadata?.url as string | undefined;

  const read = useGetPinnedBoardsQuery(
    { connectionID },
    { skip: !canViewMetrics || !connectionID, refetchOnMountOrArgChange: true },
  );
  const pinned = (read.currentData as PinnedBoard[] | undefined) ?? [];
  const canEdit = !!connectionID && read.isSuccess && !read.isFetching && !read.error && !saving;
  const [updatePinnedBoards] = useUpdatePinnedBoardsMutation();

  // Resolve a fresh absolute timeWindow whenever the range or refresh signal changes,
  // so every panel re-queries against an aligned, current timeWindow.
  const timeWindow = useMemo(
    () => resolveWindow(durationSec),

    [durationSec, refreshSignal],
  );

  const handleTogglePin = async (board: PinnedBoard, shouldPin: boolean) => {
    // Check the store at click time: a refetch may start before React rerenders.
    const current = grafanaApi.endpoints.getPinnedBoards.select({ connectionID })(store.getState());
    if (!current.isSuccess || writePending.current) return;
    const pins = current.data as PinnedBoard[];
    const next = shouldPin
      ? [...pins.filter((b) => b.uid !== board.uid), board]
      : pins.filter((b) => b.uid !== board.uid);
    writePending.current = true;
    setSaving(true);
    setSaveError(null);
    try {
      await updatePinnedBoards({ connectionID, boards: next }).unwrap();
    } catch (error) {
      setSaveError({ connectionID, error });
    } finally {
      // A read started during the write can still return the old list. Wait for
      // it, then require a fresh read before another replacement is allowed.
      await dispatch(grafanaApi.util.getRunningQueryThunk('getPinnedBoards', { connectionID }));
      await dispatch(
        grafanaApi.endpoints.getPinnedBoards.initiate(
          { connectionID },
          { subscribe: false, forceRefetch: true },
        ),
      );
      writePending.current = false;
      setSaving(false);
    }
  };

  const pinFeedback = (
    <>
      {connectionID && (read.isFetching || saving) && (
        <Box role="status" sx={{ px: 2, py: 1 }}>
          <Typography variant="body2">
            {saving ? 'Saving dashboard selection…' : 'Loading saved dashboards…'}
          </Typography>
        </Box>
      )}
      {connectionID && read.error && (
        <Box role="alert" sx={{ p: 2 }}>
          <TelemetryError error={read.error} fallback="Could not load saved dashboards" />
          <Button onClick={() => read.refetch()} disabled={read.isFetching || saving}>
            Retry
          </Button>
        </Box>
      )}
      {saveError?.connectionID === connectionID && (
        <Box role="alert" sx={{ p: 2 }}>
          <TelemetryError error={saveError.error} fallback="Could not save dashboard selection" />
        </Box>
      )}
    </>
  );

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
      <Centered data-testid="telemetry-grafana-empty">
        <InsertChartIcon style={{ width: 56, height: 56, fill: theme.palette.icon.secondary }} />
        <Box>
          <Typography variant="h6" gutterBottom>
            No Grafana connections yet
          </Typography>
          <Typography color="textSecondary" sx={{ maxWidth: 460 }}>
            Add a Grafana connection to browse and render its dashboards here. You can manage all
            connections anytime under Lifecycle → Connections.
          </Typography>
        </Box>
        <Button
          variant="contained"
          startIcon={<AddIcon />}
          onClick={() =>
            openCreateConnection({
              kind: CoreConnectionKinds.grafana,
              skipKindSelection: true,
            })
          }
          permissionKey={Keys.MesherySystemConnectMetrics}
        >
          Add a Grafana connection
        </Button>
      </Centered>
    );
  }

  return (
    <Box sx={{ display: 'flex', flexDirection: 'column', height: '100%' }}>
      <Toolbar data-testid="telemetry-grafana-toolbar">
        <ConnectionPicker
          connections={connections}
          value={connectionID}
          onChange={setConnectionID}
          label="Grafana connection"
        />
        {connectionID && (
          <PingStatus
            connectionID={connectionID}
            usePingQuery={usePingGrafanaConnectionQuery}
            productName="Grafana"
          />
        )}
        <Box sx={{ flex: 1 }} />
        <Button
          variant="outlined"
          startIcon={<AddIcon />}
          onClick={() => setLibraryOpen(true)}
          disabled={!canEdit}
        >
          Add dashboards
        </Button>
        <TimeRangePicker durationSec={durationSec} onChange={setDurationSec} />
        <RefreshControl
          intervalMs={refreshMs}
          onIntervalChange={setRefreshMs}
          onRefresh={() => setRefreshSignal((s) => s + 1)}
        />
      </Toolbar>

      {!libraryOpen && pinFeedback}

      {pinned.length === 0 ? (
        canEdit ? (
          <Centered>
            <InsertChartIcon
              style={{ width: 56, height: 56, fill: theme.palette.icon.secondary }}
            />
            <Box>
              <Typography variant="h6" gutterBottom>
                No dashboards added
              </Typography>
              <Typography color="textSecondary" sx={{ maxWidth: 460 }}>
                Browse this Grafana instance and add the dashboards you want to monitor from
                Meshery.
              </Typography>
            </Box>
            <Button
              variant="contained"
              startIcon={<AddIcon />}
              onClick={() => setLibraryOpen(true)}
            >
              Browse dashboards
            </Button>
          </Centered>
        ) : null
      ) : (
        <Content>
          {pinned.map((board) => (
            <BoardView
              key={board.uid}
              connectionID={connectionID}
              board={board}
              timeWindow={timeWindow}
              onRemove={canEdit ? (b) => handleTogglePin(b, false) : undefined}
            />
          ))}
        </Content>
      )}

      <Drawer anchor="right" open={libraryOpen} onClose={() => setLibraryOpen(false)}>
        <DrawerBody>
          <Typography variant="h6">Add dashboards</Typography>
          <Typography variant="body2" color="textSecondary" sx={{ mb: 1 }}>
            {selectedConnection?.name
              ? `Browsing ${selectedConnection.name}`
              : 'Browse and add dashboards'}
          </Typography>
          {pinFeedback}
          {connectionID && (
            <BoardLibrary
              connectionID={connectionID}
              baseURL={baseURL}
              pinned={pinned}
              canEdit={canEdit}
              onTogglePin={handleTogglePin}
            />
          )}
        </DrawerBody>
      </Drawer>
    </Box>
  );
};

export default TelemetryDashboards;
