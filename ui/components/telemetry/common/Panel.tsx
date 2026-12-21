import React from 'react';
import {
  Box,
  Card,
  CardContent,
  CardHeader,
  CircularProgress,
  Tooltip,
  Typography,
  WarningIcon,
  styled,
  useTheme,
} from '@sistent/sistent';
import TimeSeriesChart from './TimeSeriesChart';
import { reduceStat } from './stat';
import { formatValue } from './time';
import type { ChartSeries, PanelMeta } from './types';

interface PanelProps {
  panel: PanelMeta;
  series: ChartSeries[];
  loading: boolean;
  error: string | null;
  showDataOnError?: boolean;
}

const STAT_TYPES = new Set(['stat', 'singlestat', 'gauge']);
const FILLED_TYPES = new Set(['timeseries', 'graph']);

const PanelCard = styled(Card)(({ theme }) => ({
  height: '100%',
  width: '100%',
  display: 'flex',
  flexDirection: 'column',
  border: `1px solid ${theme.palette.border.default}`,
  boxShadow: 'none',
}));

const Body = styled(CardContent)(() => ({
  flex: 1,
  display: 'flex',
  flexDirection: 'column',
  minHeight: 0,
  paddingTop: 0,
  '&:last-child': { paddingBottom: 8 },
}));

// Centers small states (loading / error / no-data / single stat).
const Center = styled(Box)(() => ({
  flex: 1,
  minHeight: 0,
  display: 'flex',
  alignItems: 'center',
  justifyContent: 'center',
  textAlign: 'center',
}));

// Lets the chart fill the panel body.
const ChartFill = styled(Box)(() => ({
  flex: 1,
  minHeight: 0,
  width: '100%',
}));

const StatValue = styled(Typography)(() => ({
  fontVariantNumeric: 'tabular-nums',
  fontWeight: 600,
  lineHeight: 1.1,
}));

/**
 * Panel renders a single panel from already-fetched series as either a
 * time-series chart or a single-stat value, with explicit loading / error /
 * empty states. The parent grid owns data fetching.
 */
const Panel: React.FC<PanelProps> = ({ panel, series, loading, error, showDataOnError }) => {
  const theme = useTheme();

  const isStat = STAT_TYPES.has(panel.type);
  const firstWithData = series.find((s) => s.points.length > 0);
  const partialFailure = error && showDataOnError && !!firstWithData;

  let body: React.ReactNode;
  if (loading && series.length === 0) {
    body = (
      <Center>
        <CircularProgress size={22} />
      </Center>
    );
  } else if (error && !partialFailure) {
    body = (
      <Center sx={{ overflow: 'auto' }}>
        <Box role="alert" sx={{ maxHeight: '100%', overflowY: 'auto', px: 1 }}>
          <WarningIcon style={{ color: theme.palette.warning.default }} />
          <Typography
            variant="caption"
            color="error"
            sx={{ display: 'block', overflowWrap: 'anywhere' }}
          >
            {error}
          </Typography>
        </Box>
      </Center>
    );
  } else if (!firstWithData) {
    body = (
      <Center>
        <Typography variant="caption" color="textSecondary">
          No data
        </Typography>
      </Center>
    );
  } else if (isStat) {
    const options = panel.type === 'stat' ? panel.reduceOptions : undefined;
    const calcs = options?.calcs;
    const explicit = Array.isArray(calcs) && calcs.length > 0;
    const calc = explicit ? calcs[0] : 'last';
    const stats = explicit
      ? series.filter((s) => s.points.length > 0)
      : [partialFailure ? firstWithData : series[0]];
    const unsupported =
      options &&
      (options.values ||
        options.fields ||
        (calcs != null && !Array.isArray(calcs)) ||
        (calcs?.length ?? 0) > 1);
    const values = unsupported ? [] : stats.map((s) => reduceStat(s.points, calc));
    body = (
      <Center>
        {unsupported || values.some((value) => value === undefined) ? (
          <Typography variant="caption" role="status">
            This Grafana stat calculation is unsupported.
          </Typography>
        ) : (
          <Box sx={{ overflow: 'auto', maxHeight: '100%' }}>
            {stats.map((stat, index) => (
              <Box key={index}>
                <StatValue variant="h3" color="primary">
                  {formatValue(values[index]!, panel.unit)}
                </StatValue>
                {stat.name && (
                  <Typography variant="caption" color="textSecondary" noWrap display="block">
                    {stat.name}
                  </Typography>
                )}
              </Box>
            ))}
          </Box>
        )}
      </Center>
    );
  } else {
    body = (
      <ChartFill>
        <TimeSeriesChart series={series} unit={panel.unit} filled={FILLED_TYPES.has(panel.type)} />
      </ChartFill>
    );
  }

  return (
    <PanelCard>
      <CardHeader
        title={
          <Tooltip title={panel.title || ''}>
            <Typography variant="subtitle2" noWrap sx={{ fontWeight: 600 }}>
              {panel.title || 'Untitled'}
            </Typography>
          </Tooltip>
        }
        action={loading && series.length > 0 ? <CircularProgress size={14} /> : null}
        sx={{ py: 1, px: 2 }}
      />
      <Body>
        {partialFailure && (
          <Typography
            role="alert"
            variant="caption"
            color="error"
            sx={{ display: 'block', overflowWrap: 'anywhere' }}
          >
            Some panel queries failed. {error}
          </Typography>
        )}
        {body}
      </Body>
    </PanelCard>
  );
};

// Memoized so a panel only re-renders when its own data/state changes. Parents
// pass referentially-stable series objects (computed in a memoized map), so a
// board/grid re-render doesn't cascade into every panel's chart.
export default React.memo(Panel);
