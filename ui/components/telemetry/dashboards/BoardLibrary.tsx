import React, { useEffect, useMemo, useState } from 'react';
import {
  AddIcon,
  Box,
  Chip,
  CircularProgress,
  DoneIcon,
  IconButton,
  InputAdornment,
  LaunchIcon,
  SearchIcon,
  TextField,
  Tooltip,
  Typography,
  WarningIcon,
  styled,
  useTheme,
} from '@sistent/sistent';
import { useSearchGrafanaBoardsQuery } from '@/rtk-query/telemetryGrafana';
import TelemetryError from '../common/TelemetryError';
import type { BoardSummary, PinnedBoard } from './types';

interface BoardLibraryProps {
  connectionID: string;
  baseURL?: string;
  pinned: PinnedBoard[];
  canEdit: boolean;
  onTogglePin: (board: PinnedBoard, shouldPin: boolean) => void;
}

function dashboardHref(
  baseURL: string | undefined,
  { uid, url }: BoardSummary,
): string | undefined {
  if (!baseURL || !uid || !url?.startsWith('/') || url.startsWith('//')) return undefined;
  try {
    const base = new URL(baseURL);
    if (base.protocol !== 'http:' && base.protocol !== 'https:') return undefined;
    const dashboard = new URL(base.origin + url);
    if (dashboard.origin !== base.origin || dashboard.pathname.startsWith('//')) return undefined;

    const prefix = base.pathname.replace(/\/+$/, '');
    const path = dashboard.pathname.replace(/\/$/, '');
    const segments = path.split('/');
    let route = segments.slice(-2);
    if (segments.at(-3) === 'd') {
      const slugged = segments.slice(-3);
      if (decodeURIComponent(slugged[1]) === uid) {
        route = slugged;
      } else if (!prefix || path !== prefix + '/' + route.join('/')) {
        // Only the configured mount can disambiguate a slugless /d/d/<uid>.
        return undefined;
      }
    }
    if (route[0] !== 'd' || decodeURIComponent(route[1]) !== uid) return undefined;

    if (prefix) {
      const trailingSlash = dashboard.pathname.endsWith('/') ? '/' : '';
      dashboard.pathname = prefix + '/' + route.join('/') + trailingSlash;
    }
    return dashboard.href;
  } catch {
    return undefined;
  }
}

const Row = styled(Box)(({ theme }) => ({
  display: 'flex',
  alignItems: 'center',
  gap: theme.spacing(1),
  padding: theme.spacing(1, 1.5),
  borderRadius: theme.shape.borderRadius,
  border: `1px solid ${theme.palette.border.default}`,
  '&:hover': { background: theme.palette.background.hover ?? theme.palette.action?.hover },
}));

const List = styled(Box)(({ theme }) => ({
  display: 'flex',
  flexDirection: 'column',
  gap: theme.spacing(1),
  marginTop: theme.spacing(2),
  overflowY: 'auto',
}));

/**
 * BoardLibrary lets the user search a Grafana instance's dashboards and add or
 * remove them from the connection's pinned set.
 */
const BoardLibrary: React.FC<BoardLibraryProps> = ({
  connectionID,
  baseURL,
  pinned,
  canEdit,
  onTogglePin,
}) => {
  const theme = useTheme();
  const [input, setInput] = useState('');
  const [search, setSearch] = useState('');

  // Debounce the search input so we don't query Grafana on every keystroke.
  useEffect(() => {
    const t = setTimeout(() => setSearch(input.trim()), 350);
    return () => clearTimeout(t);
  }, [input]);

  const { currentData, isFetching, isError, error } = useSearchGrafanaBoardsQuery(
    { connectionID, search },
    { skip: !connectionID },
  );
  const boards = (currentData as BoardSummary[] | undefined) ?? [];
  const pinnedUIDs = useMemo(() => new Set(pinned.map((b) => b.uid)), [pinned]);

  return (
    <Box sx={{ display: 'flex', flexDirection: 'column', height: '100%' }}>
      <TextField
        autoFocus
        fullWidth
        size="small"
        placeholder="Search dashboards…"
        value={input}
        onChange={(e) => setInput(e.target.value)}
        InputProps={{
          startAdornment: (
            <InputAdornment position="start">
              <SearchIcon />
            </InputAdornment>
          ),
          endAdornment: isFetching ? <CircularProgress size={16} /> : null,
        }}
      />

      {isError ? (
        <Box sx={{ display: 'flex', alignItems: 'center', gap: 1, mt: 3 }}>
          <WarningIcon style={{ color: theme.palette.warning.main }} />
          <TelemetryError
            error={error}
            fallback="Could not reach Grafana. Check the connection and its credential."
          />
        </Box>
      ) : !isFetching && boards.length === 0 ? (
        <Typography color="textSecondary" sx={{ mt: 3 }}>
          {search ? `No dashboards match “${search}”.` : 'No dashboards found on this Grafana.'}
        </Typography>
      ) : (
        <List>
          {boards.map((board) => {
            const isPinned = pinnedUIDs.has(board.uid);
            const href = dashboardHref(baseURL, board);
            return (
              <Row key={board.uid}>
                <Box sx={{ flex: 1, minWidth: 0 }}>
                  <Typography variant="body2" noWrap sx={{ fontWeight: 500 }}>
                    {board.title}
                  </Typography>
                  <Box sx={{ display: 'flex', gap: 0.5, mt: 0.5, flexWrap: 'wrap' }}>
                    {(board.tags ?? []).slice(0, 5).map((tag) => (
                      <Chip key={tag} label={tag} size="small" variant="outlined" />
                    ))}
                  </Box>
                </Box>
                {href && (
                  <Tooltip title="Open in Grafana">
                    <IconButton
                      size="small"
                      aria-label="Open dashboard in Grafana"
                      component="a"
                      href={href}
                      target="_blank"
                      rel="noopener noreferrer"
                    >
                      <LaunchIcon fontSize="small" />
                    </IconButton>
                  </Tooltip>
                )}
                <Tooltip title={isPinned ? 'Remove from telemetry' : 'Add to telemetry'}>
                  <IconButton
                    size="small"
                    disabled={!canEdit || isFetching}
                    color={isPinned ? 'primary' : 'default'}
                    onClick={() => onTogglePin({ uid: board.uid, title: board.title }, !isPinned)}
                  >
                    {isPinned ? <DoneIcon /> : <AddIcon />}
                  </IconButton>
                </Tooltip>
              </Row>
            );
          })}
        </List>
      )}
    </Box>
  );
};

export default BoardLibrary;
