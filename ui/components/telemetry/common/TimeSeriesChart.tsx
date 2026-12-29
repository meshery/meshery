import React, { useMemo } from 'react';
import {
  Area,
  AreaChart,
  Bar,
  BarChart,
  CartesianGrid,
  Legend,
  Line,
  LineChart,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from 'recharts';
import { Box, Typography, useTheme } from '@sistent/sistent';
import type { ChartSeries } from './types';
import { formatValue, partitionChartSeries } from './time';

interface TimeSeriesChartProps {
  series: ChartSeries[];
  unit?: string;
  // explicit pixel height; defaults to filling the parent container
  height?: number | string;
  // when true, render filled areas instead of plain lines
  filled?: boolean;
  bar?: boolean;
}

type Row = Record<string, number>;

const formatClockTick = (ts: number) => {
  const d = new Date(ts * 1000);
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
};

const formatFullTime = (ts: number) => new Date(ts * 1000).toLocaleString();

export const NativeHistogramNotice = () => (
  <Typography role="status" variant="caption">
    Series containing native histogram samples cannot be displayed.
  </Typography>
);

/**
 * TimeSeriesChart renders one or more metric series as a responsive,
 * theme-aware time-series line, area, or bar chart using recharts. Series are aligned on
 * a shared timestamp axis so they share one X scale.
 */
const TimeSeriesChart: React.FC<TimeSeriesChartProps> = ({
  series,
  unit,
  height = '100%',
  filled = false,
  bar = false,
}) => {
  const theme = useTheme();
  const { numericSeries, unsupportedSeriesTimestamps } = useMemo(
    () => partitionChartSeries(series),
    [series],
  );
  const hasHistograms = unsupportedSeriesTimestamps.length > 0;

  const palette = useMemo(
    () => [
      theme.palette.primary.main,
      theme.palette.success.main,
      theme.palette.warning.main,
      theme.palette.error.main,
      theme.palette.info?.main ?? theme.palette.secondary.main,
      theme.palette.secondary.main,
    ],
    [theme],
  );

  // Align all series on the union of their timestamps so recharts can render
  // them against one shared X scale.
  const data = useMemo<Row[]>(() => {
    const byTs = new Map<number, Row>();
    let firstTimestamp = Infinity;
    let lastTimestamp = -Infinity;
    numericSeries.forEach((s, i) => {
      const key = `s${i}`;
      s.points.forEach(([ts, val]) => {
        let row = byTs.get(ts);
        if (!row) {
          row = { ts };
          byTs.set(ts, row);
          if (ts < firstTimestamp) firstTimestamp = ts;
          if (ts > lastTimestamp) lastTimestamp = ts;
        }
        if (isFinite(val)) row[key] = val;
      });
    });
    if (!bar) {
      for (const timestamps of unsupportedSeriesTimestamps) {
        for (const ts of timestamps) {
          if (ts > firstTimestamp && ts < lastTimestamp && !byTs.has(ts)) {
            byTs.set(ts, { ts });
          }
        }
      }
    }
    return Array.from(byTs.values()).sort((a, b) => a.ts - b.ts);
  }, [bar, numericSeries, unsupportedSeriesTimestamps]);

  const showLegend = numericSeries.length > 0 && numericSeries.length <= 12;
  const Chart = bar ? BarChart : filled ? AreaChart : LineChart;

  if (data.length === 0) {
    if (hasHistograms) return <NativeHistogramNotice />;
    return (
      <Box sx={{ display: 'flex', alignItems: 'center', justifyContent: 'center', height }}>
        <Typography variant="caption" color="textSecondary">
          No data
        </Typography>
      </Box>
    );
  }

  // Numeric time axes center bars on their timestamps. Leave half a sample
  // interval and a small pixel inset for rounding at each edge, or use a band
  // for a single timestamp.
  const singleBar = bar && data.length === 1;
  const barPadding =
    bar && !singleBar
      ? data.reduce((min, row, i) => (i ? Math.min(min, row.ts - data[i - 1].ts) : min), Infinity) /
        2
      : 0;

  const plot = (
    <ResponsiveContainer width="100%" height={hasHistograms ? '100%' : height}>
      <Chart data={data} margin={{ top: 8, right: 16, bottom: 0, left: 4 }}>
        <CartesianGrid
          strokeDasharray="3 3"
          stroke={theme.palette.border.default}
          vertical={false}
        />
        <XAxis
          dataKey="ts"
          padding={bar && !singleBar ? { left: 2, right: 2 } : undefined}
          type={singleBar ? 'category' : 'number'}
          scale={singleBar ? 'band' : 'time'}
          domain={
            singleBar
              ? undefined
              : barPadding
                ? [data[0].ts - barPadding, data[data.length - 1].ts + barPadding]
                : ['dataMin', 'dataMax']
          }
          tickFormatter={formatClockTick}
          tick={{ fontSize: 11, fill: theme.palette.text.secondary }}
          stroke={theme.palette.border.strong}
          minTickGap={40}
        />
        <YAxis
          width={56}
          tickFormatter={(v: number) => formatValue(v, unit)}
          tick={{ fontSize: 11, fill: theme.palette.text.secondary }}
          stroke={theme.palette.border.strong}
        />
        <Tooltip
          contentStyle={{
            background: theme.palette.background.card,
            border: `1px solid ${theme.palette.border.default}`,
            borderRadius: 6,
            fontSize: 12,
          }}
          labelFormatter={(ts) => formatFullTime(Number(ts))}
          formatter={(value: number, name: string) => [formatValue(Number(value), unit), name]}
        />
        {showLegend && <Legend wrapperStyle={{ fontSize: 11 }} />}
        {numericSeries.map((s, i) => {
          const key = `s${i}`;
          const color = palette[i % palette.length];
          return bar ? (
            <Bar key={key} dataKey={key} name={s.name} fill={color} isAnimationActive={false} />
          ) : filled ? (
            <Area
              key={key}
              type="monotone"
              dataKey={key}
              name={s.name}
              stroke={color}
              fill={color}
              fillOpacity={0.15}
              strokeWidth={1.5}
              dot={false}
              isAnimationActive={false}
              connectNulls={false}
            />
          ) : (
            <Line
              key={key}
              type="monotone"
              dataKey={key}
              name={s.name}
              stroke={color}
              strokeWidth={1.5}
              dot={false}
              isAnimationActive={false}
              connectNulls={false}
            />
          );
        })}
      </Chart>
    </ResponsiveContainer>
  );

  return hasHistograms ? (
    <Box sx={{ display: 'flex', flexDirection: 'column', height }}>
      <NativeHistogramNotice />
      <Box sx={{ flex: 1, minHeight: 0 }}>{plot}</Box>
    </Box>
  ) : (
    plot
  );
};

// Memoized: recharts is the most expensive thing on the page. Series/unit/filled/bar
// are referentially stable (computed in memoized parents), so this skips
// re-rendering charts when the page re-renders for unrelated reasons (drawer
// open/close, toolbar changes, polling).
export default React.memo(TimeSeriesChart);
