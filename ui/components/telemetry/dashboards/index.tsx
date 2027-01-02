import React, { useEffect, useMemo, useState, useRef } from 'react';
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
import { useSelector, useStore } from 'react-redux';
import type { RootState } from '@/store';
import { useGetConnectionsQuery } from '@/rtk-query/connection';
import grafanaApi, {
  blankUidPinRepair,
  isBlankPinUID,
  useGetPinnedBoardsQuery,
  usePingGrafanaConnectionQuery,
  useUpdatePinnedBoardsMutation,
} from '@/rtk-query/telemetryGrafana';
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
import BoardLibrary from './BoardLibrary';
import BoardView from './BoardView';
import type { PinnedBoard } from './types';
import ConfirmModal from '@/components/shared/Modal/ConfirmModal';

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
 * a connected Grafana connection, browse and add its dashboards, and render
 * the added dashboards' panels live with a shared time range and refresh.
 */
const TelemetryDashboards: React.FC = () => {
  const theme = useTheme();
  const store = useStore<RootState>();
  const { openCreateConnection } = useConnectionWizardModal();

  const canViewMetrics = useHasPermission(Keys.MesherySystemViewMetrics);

  // kind is a plain repeated query param (?kind=grafana) — never JSON-encoded.
  // JSON.stringify(['grafana']) becomes kind=["grafana"] and matches nothing.
  // Use CoreConnectionKinds (schemas) so literals stay single-sourced after #20949.
  const {
    data: connectionsData,
    isFetching: connectionsFetching,
    isError: connectionsError,
    refetch: retryConnections,
  } = useGetConnectionsQuery(
    {
      kind: CoreConnectionKinds.grafana,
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
          c.kind === CoreConnectionKinds.grafana && c.status !== CONNECTION_STATES.DELETED,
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

  const [connectionID, setConnectionID] = useState('');
  const [durationSec, setDurationSec] = useState(DEFAULT_RANGE.durationSec);
  const [refreshMs, setRefreshMs] = useState(0);
  const [refreshSignal, setRefreshSignal] = useState(0);
  const [libraryOpen, setLibraryOpen] = useState(false);
  type Repair = NonNullable<ReturnType<typeof blankUidPinRepair>> & {
    connectionID: string;
    changed?: boolean;
  };
  const [repair, setRepair] = useState<Repair | null>(null);
  const repairRef = useRef<Repair | null>(null);
  const setRepairPlan = (plan: Repair | null) => {
    repairRef.current = plan;
    setRepair(plan);
  };
  useEffect(
    () => () => {
      repairRef.current = null;
    },
    [],
  );

  useEffect(() => {
    repairRef.current = null;
    setRepair(null);
  }, [connectionID, canViewMetrics]);
  const saving = useSelector((state: RootState) => !!state.pinWrites[connectionID]);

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
  const [updatePinnedBoards, { error: saveError }] = useUpdatePinnedBoardsMutation({
    fixedCacheKey: `pinned-boards:${connectionID}`,
  });

  // Resolve a fresh absolute timeWindow whenever the range or refresh signal changes,
  // so every panel re-queries against an aligned, current timeWindow.
  const timeWindow = useMemo(
    () => resolveWindow(durationSec),

    [durationSec, refreshSignal],
  );

  const handleTogglePin = (board: PinnedBoard, shouldPin: boolean) => {
    if (typeof board?.uid !== 'string' || isBlankPinUID(board.uid)) return;
    // Check the store at click time: a refetch may start before React rerenders.
    const current = grafanaApi.endpoints.getPinnedBoards.select({ connectionID })(store.getState());
    if (!current.isSuccess || store.getState().pinWrites[connectionID]) return;
    const pins = current.data as PinnedBoard[];
    const next = shouldPin
      ? [...pins.filter((b) => b.uid !== board.uid), board]
      : pins.filter((b) => b.uid !== board.uid);
    updatePinnedBoards({ connectionID, boards: next });
  };

  const repairable = blankUidPinRepair(read.error);
  const confirmRepair = async () => {
    const plan = repairRef.current;
    if (!plan || plan.connectionID !== connectionID || saving || read.isFetching) return;
    const result = await read.refetch();
    if (repairRef.current !== plan) return;
    const fresh = blankUidPinRepair(result.error);
    if (!fresh) {
      setRepairPlan(null);
      return;
    }
    if (fresh.snapshot !== plan.snapshot) {
      setRepairPlan({ ...fresh, connectionID, changed: true });
      return;
    }
    const state = store.getState();
    const current = grafanaApi.endpoints.getPinnedBoards.select({ connectionID })(state);
    if (
      state.pinWrites[connectionID] ||
      current.isLoading ||
      blankUidPinRepair(current.error)?.snapshot !== fresh.snapshot
    )
      return;
    updatePinnedBoards({ connectionID, boards: fresh.boards });
    setRepairPlan(null);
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
          {repairable && (
            <Button
              disabled={read.isFetching || saving}
              onClick={() => setRepairPlan({ ...repairable, connectionID })}
            >
              Repair saved dashboards
            </Button>
          )}
        </Box>
      )}
      {saveError !== undefined && (
        <Box role="alert" sx={{ p: 2 }}>
          <TelemetryError error={saveError} fallback="Could not save dashboard selection" />
        </Box>
      )}
    </>
  );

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
          Could not load Grafana connections
        </Typography>
        <Button onClick={() => retryConnections()}>Retry</Button>
      </Centered>
    );
  }

  if (connections.length === 0) {
    if (matchingConnections.length > 0) {
      return (
        <Centered data-testid="telemetry-grafana-no-connected">
          <InsertChartIcon style={{ width: 56, height: 56, fill: theme.palette.icon.secondary }} />
          <Box>
            <Typography variant="h6" gutterBottom>
              No connected Grafana connections
            </Typography>
            <Typography color="textSecondary" sx={{ maxWidth: 460 }}>
              Connect an existing Grafana connection from Lifecycle → Connections to browse and
              render its dashboards here.
            </Typography>
          </Box>
        </Centered>
      );
    }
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
          onChange={(id) => {
            setRepairPlan(null);
            setConnectionID(id);
          }}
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
          disabled={!connectionID}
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

      <ConfirmModal
        isOpen={!!repair && repair.connectionID === connectionID}
        onClose={() => setRepairPlan(null)}
        onConfirm={confirmRepair}
        title="Remove invalid dashboard pins?"
        message={
          repair
            ? `${repair.changed ? 'Saved pins changed. Review and confirm again. ' : ''}Remove ${repair.removed} blank-UID entries and keep all ${repair.boards.length} valid pins. This cannot be undone.`
            : ''
        }
        confirmText="Remove invalid pins"
        variant="danger"
        isConfirmDisabled={read.isFetching || saving}
      />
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
