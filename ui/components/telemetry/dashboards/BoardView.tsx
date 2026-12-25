import React, { useMemo, useState } from 'react';
import {
  Box,
  Button,
  Chip,
  CircularProgress,
  Collapse,
  DeleteIcon,
  ExpandMoreIcon,
  IconButton,
  Tooltip,
  Typography,
  WarningIcon,
  styled,
  useTheme,
} from '@sistent/sistent';
import {
  PANEL_LOAD_ERROR,
  useGetGrafanaBoardQuery,
  useGetGrafanaDatasourcesQuery,
  useQueryGrafanaRangeBatchQuery,
} from '@/rtk-query/telemetryGrafana';
import Panel from '../common/Panel';
import TelemetryError from '../common/TelemetryError';
import { parsePromMatrix } from '../common/time';
import { buildVarValues, resolveDatasource, resolveExpr } from './resolve';
import type { Board, ChartSeries, Datasource, PinnedBoard, TimeWindow } from './types';

interface BoardViewProps {
  connectionID: string;
  board: PinnedBoard;
  timeWindow: TimeWindow;
  onRemove?: (board: PinnedBoard) => void;
}

// One resolved query for the batch request, plus the client-side context needed
// to route its result back to a panel (panelId) and label it (legendFormat).
interface ResolvedQuery {
  id: string;
  panelId: number;
  legendFormat?: string;
  ds: string;
  query: string;
  // Set when the target's datasource reference cannot be resolved; the query
  // is then reported on its panel instead of being sent elsewhere.
  error?: string;
}

interface PanelState {
  series: ChartSeries[];
  loading: boolean;
  error: string | null;
}

const Section = styled(Box)(({ theme }) => ({
  border: `1px solid ${theme.palette.border.default}`,
  borderRadius: theme.shape.borderRadius,
  background: theme.palette.background.surfaces,
  overflow: 'hidden',
}));

const Header = styled(Box)(({ theme }) => ({
  display: 'flex',
  alignItems: 'center',
  gap: theme.spacing(1),
  padding: theme.spacing(1, 2),
  cursor: 'pointer',
  background: theme.palette.background.default,
  borderBottom: `1px solid ${theme.palette.border.default}`,
}));

// A 24-column grid mirrors Grafana's panel layout model.
const PanelGrid = styled(Box)(({ theme }) => ({
  display: 'grid',
  gridTemplateColumns: 'repeat(24, 1fr)',
  gridAutoRows: '30px',
  gap: theme.spacing(1),
  padding: theme.spacing(2),
}));

const ExpandButton = styled(IconButton, {
  shouldForwardProp: (prop) => prop !== 'open',
})<{ open: boolean }>(({ open, theme }) => ({
  transform: open ? 'rotate(0deg)' : 'rotate(-90deg)',
  transition: theme.transitions.create('transform', { duration: 150 }),
}));

/**
 * BoardView loads a Grafana dashboard, resolves every panel's queries, and
 * fetches them in bounded batches. Query IDs associate each result with its panel.
 */
const BoardView: React.FC<BoardViewProps> = ({ connectionID, board, timeWindow, onRemove }) => {
  const theme = useTheme();
  const [open, setOpen] = useState(true);
  const {
    currentData,
    isFetching,
    isError,
    error: boardError,
  } = useGetGrafanaBoardQuery(
    { connectionID, uid: board.uid },
    { skip: !connectionID || !board.uid },
  );
  // currentData, not data: RTK Query keeps the last successful result in `data`
  // across argument changes, which would leak the previous connection's board.
  const fullBoard = currentData as Board | undefined;

  // Datasources resolve `$datasource` variables and datasource names to concrete
  // UIDs; cached per connection by RTK Query. Wait for them before querying so
  // references resolve correctly on the first request.
  const {
    currentData: datasourcesCurrent,
    isFetching: datasourcesFetching,
    isSuccess: datasourcesSuccess,
    isError: datasourcesIsError,
    error: datasourcesError,
    refetch: refetchDatasources,
  } = useGetGrafanaDatasourcesQuery({ connectionID }, { skip: !connectionID });
  // currentData keeps a pending connection from borrowing the previous
  // connection's catalog. `isFetching` (not `isLoading`) covers a refetch of an
  // argument whose previous result is still cached.
  const datasources = (datasourcesCurrent as Datasource[] | undefined) ?? [];
  // The catalog has completed for this connection (successfully or not). Type
  // constraints are only trustworthy when it completed successfully: a failed
  // listing must not masquerade as an empty catalog and turn saved targets into
  // type errors.
  const datasourcesSettled =
    !!connectionID && !datasourcesFetching && (datasourcesSuccess || datasourcesIsError);
  const datasourcesReady = datasourcesSettled && !datasourcesIsError;

  // Resolve every panel target into an executable query once per board/window.
  const resolved = useMemo<ResolvedQuery[]>(() => {
    if (!fullBoard) return [];
    const varValues = buildVarValues(fullBoard.templateVars);
    const out: ResolvedQuery[] = [];
    for (const panel of fullBoard.panels) {
      (panel.targets ?? []).forEach((t, idx) => {
        if (!t.expr || t.expr.trim() === '') return;
        const { uid, error } = resolveDatasource(
          t.datasourceUid,
          fullBoard.templateVars,
          datasources,
          { typed: datasourcesReady },
        );
        let query = '';
        let queryError = error;
        if (!queryError) {
          try {
            query = resolveExpr(t.expr, varValues, timeWindow);
          } catch (err) {
            queryError =
              (err instanceof Error ? err.message : String(err)) ||
              'Failed to resolve query expression.';
          }
        }
        out.push({
          id: `${panel.id}:${t.refId || idx}`,
          panelId: panel.id,
          legendFormat: t.legendFormat,
          ds: uid,
          query,
          error: queryError,
        });
      });
    }
    return out;
  }, [fullBoard, datasources, datasourcesReady, timeWindow]);

  // Unresolvable targets are reported on their panel and never sent to a
  // datasource of a different type.
  const executable = useMemo(() => resolved.filter((q) => !q.error), [resolved]);

  const batchArg = useMemo(
    () => ({
      connectionID,
      start: String(timeWindow.start),
      end: String(timeWindow.end),
      step: String(timeWindow.step),
      queries: executable.map((q) => ({ id: q.id, ds: q.ds, query: q.query })),
    }),
    [connectionID, timeWindow, executable],
  );

  const {
    currentData: batchData,
    isFetching: batchFetching,
    isError: batchError,
  } = useQueryGrafanaRangeBatchQuery(batchArg, {
    skip: !datasourcesSettled || executable.length === 0,
  });

  // Index batch results by query id for distribution to panels.
  const resultsById = useMemo(
    () => new Map(batchData?.results.map((r) => [r.id, r] as const)),
    [batchData],
  );

  // Compute each panel's series / loading / error from the shared batch result.
  const panelStates = useMemo(() => {
    const states = new Map<number, PanelState>();
    if (!fullBoard) return states;
    for (const panel of fullBoard.panels) {
      const targets = resolved.filter((q) => q.panelId === panel.id);
      if (targets.length === 0) {
        states.set(panel.id, { series: [], loading: false, error: null });
        continue;
      }
      const series: ChartSeries[] = [];
      const calc = panel.statCalculation;
      const preserveInfinity = calc !== undefined && calc !== 'unsupported';
      // Every target can carry a distinct resolver error; report all of them
      // (in target order, without duplicates) instead of only the first.
      const resolverErrors: string[] = [];
      const resultErrors: string[] = [];
      let missingResult = false;
      for (const t of targets) {
        if (t.error) {
          if (!resolverErrors.includes(t.error)) resolverErrors.push(t.error);
          continue;
        }
        const r = resultsById.get(t.id);
        if (!r) continue;
        if (r.error) {
          if (r.error === PANEL_LOAD_ERROR) missingResult = true;
          else if (!resultErrors.includes(r.error)) resultErrors.push(r.error);
          continue;
        }
        series.push(...parsePromMatrix(r.response, t.legendFormat, preserveInfinity));
      }
      const errors = [...resolverErrors, ...resultErrors];
      if (missingResult && resultErrors.length === 0) errors.push(PANEL_LOAD_ERROR);
      if (batchError && targets.some((t) => !t.error) && !errors.includes(PANEL_LOAD_ERROR)) {
        errors.push(PANEL_LOAD_ERROR);
      }
      const error = errors.length > 0 ? errors.join(' ') : null;
      states.set(panel.id, {
        series,
        // A pending datasource catalog keeps the panel loading: resolution is
        // not final yet. A resolver-only panel has nothing to batch, so it can
        // report its resolution error immediately.
        loading: (batchFetching && targets.some((t) => !t.error)) || !datasourcesSettled,
        error,
      });
    }
    return states;
  }, [fullBoard, resolved, resultsById, batchFetching, batchError, datasourcesSettled]);

  return (
    <Section>
      <Header onClick={() => setOpen((o) => !o)}>
        <ExpandButton open={open} size="small" aria-label={open ? 'collapse' : 'expand'}>
          <ExpandMoreIcon />
        </ExpandButton>
        <Typography variant="subtitle1" sx={{ fontWeight: 600, flex: 1 }} noWrap>
          {fullBoard?.title || board.title || board.uid}
        </Typography>
        {(fullBoard?.tags ?? []).slice(0, 4).map((tag) => (
          <Chip key={tag} label={tag} size="small" variant="outlined" />
        ))}
        {(isFetching || batchFetching) && <CircularProgress size={16} />}
        {isError && (
          <Tooltip title="Failed to load this dashboard">
            <WarningIcon style={{ color: theme.palette.warning.main }} />
          </Tooltip>
        )}
        <Tooltip title="Remove from telemetry">
          <IconButton
            size="small"
            disabled={!onRemove}
            onClick={(e) => {
              e.stopPropagation();
              onRemove?.(board);
            }}
          >
            <DeleteIcon />
          </IconButton>
        </Tooltip>
      </Header>

      <Collapse in={open} unmountOnExit>
        {!isError && fullBoard && datasourcesIsError && (
          <Box sx={{ p: 2 }}>
            <TelemetryError
              error={datasourcesError}
              fallback="Could not load Grafana datasources. Retry to resolve datasource variables."
            />
            <Button
              size="small"
              variant="outlined"
              sx={{ mt: 1 }}
              onClick={() => refetchDatasources()}
              disabled={datasourcesFetching}
            >
              Retry
            </Button>
          </Box>
        )}
        {isError ? (
          <Box sx={{ p: 3 }}>
            <TelemetryError
              error={boardError}
              fallback="Could not load this dashboard from Grafana. Check the connection and try again."
            />
          </Box>
        ) : !fullBoard ? (
          <Box sx={{ p: 4, display: 'flex', justifyContent: 'center' }}>
            <CircularProgress size={26} />
          </Box>
        ) : fullBoard.panels.length === 0 ? (
          <Box sx={{ p: 3 }}>
            <Typography color="textSecondary">This dashboard has no renderable panels.</Typography>
          </Box>
        ) : (
          <PanelGrid>
            {fullBoard.panels.map((panel) => {
              const state = panelStates.get(panel.id)!;
              return (
                <Box
                  key={panel.id}
                  sx={{
                    gridColumn: `${(panel.gridPos?.x ?? 0) + 1} / span ${panel.gridPos?.w || 24}`,
                    gridRow: `${(panel.gridPos?.y ?? 0) + 1} / span ${panel.gridPos?.h || 8}`,
                    minWidth: 0,
                  }}
                >
                  <Panel
                    panel={panel}
                    series={state.series}
                    loading={state.loading}
                    error={state.error}
                    showDataOnError={!batchError}
                  />
                </Box>
              );
            })}
          </PanelGrid>
        )}
      </Collapse>
    </Section>
  );
};

export default BoardView;
