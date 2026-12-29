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
import TimeSeriesChart, { NativeHistogramNotice } from './TimeSeriesChart';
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
 * The parent grid owns data fetching. Panel renders the supplied series as a
 * time-series chart or as stat values.
 */
const Panel: React.FC<PanelProps> = ({ panel, series, loading, error, showDataOnError }) => {
  const theme = useTheme();

  const isStat = STAT_TYPES.has(panel.type);
  const calc = panel.statCalculation;
  const hasHistograms = series.some((s) => s.hasNativeHistograms);
  // A numeric reduction over just the float samples can misreport a mixed series.
  const numericSeries = hasHistograms ? series.filter((s) => !s.hasNativeHistograms) : series;
  const firstWithData = numericSeries.find((s) => s.points.length > 0);
  const partialFailure = error && showDataOnError && !!firstWithData;
  const showLoading = loading && series.length === 0;
  const showError = error && !partialFailure;
  const showChart = !isStat && !showLoading && !showError && calc !== 'unsupported';

  let body: React.ReactNode;
  if (showLoading) {
    body = (
      <Center>
        <CircularProgress size={22} />
      </Center>
    );
  } else if (showError) {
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
  } else if (calc === 'unsupported') {
    body = (
      <Center>
        <Typography variant="caption" role="status">
          This Grafana stat calculation is unsupported.
        </Typography>
      </Center>
    );
  } else if (showChart) {
    body = (
      <ChartFill>
        <TimeSeriesChart
          series={series}
          unit={panel.unit}
          filled={FILLED_TYPES.has(panel.type)}
          bar={panel.type === 'bar'}
        />
      </ChartFill>
    );
  } else if (!firstWithData && hasHistograms) {
    body = null;
  } else if (!firstWithData) {
    body = (
      <Center>
        <Typography variant="caption" color="textSecondary">
          No data
        </Typography>
      </Center>
    );
  } else {
    const stats = calc
      ? numericSeries.filter((s) => s.points.length > 0)
      : [partialFailure ? firstWithData : numericSeries[0]];
    body = (
      <Center>
        <Box sx={{ overflow: 'auto', maxHeight: '100%' }}>
          {stats.map((stat, index) => (
            <Box key={index}>
              <StatValue variant="h3" color="primary">
                {formatValue(reduceStat(stat.points, calc ?? 'last'), panel.unit, !!calc)}
              </StatValue>
              {stat.name && (
                <Typography variant="caption" color="textSecondary" noWrap display="block">
                  {stat.name}
                </Typography>
              )}
            </Box>
          ))}
        </Box>
      </Center>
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
        {!showChart && hasHistograms && <NativeHistogramNotice />}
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
