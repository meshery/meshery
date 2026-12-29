import type { ChartSeries, TimeWindow } from './types';

export interface RangePreset {
  label: string;
  // window duration in seconds
  durationSec: number;
}

// Selectable relative time ranges, all ending at "now".
export const RANGE_PRESETS: RangePreset[] = [
  { label: 'Last 5 minutes', durationSec: 5 * 60 },
  { label: 'Last 15 minutes', durationSec: 15 * 60 },
  { label: 'Last 30 minutes', durationSec: 30 * 60 },
  { label: 'Last 1 hour', durationSec: 60 * 60 },
  { label: 'Last 3 hours', durationSec: 3 * 60 * 60 },
  { label: 'Last 6 hours', durationSec: 6 * 60 * 60 },
  { label: 'Last 12 hours', durationSec: 12 * 60 * 60 },
  { label: 'Last 24 hours', durationSec: 24 * 60 * 60 },
  { label: 'Last 7 days', durationSec: 7 * 24 * 60 * 60 },
];

export const DEFAULT_RANGE = RANGE_PRESETS[3]; // 1 hour

// Auto-refresh interval options, in milliseconds (0 = off).
export const REFRESH_INTERVALS: Array<{ label: string; ms: number }> = [
  { label: 'Off', ms: 0 },
  { label: '5s', ms: 5_000 },
  { label: '10s', ms: 10_000 },
  { label: '30s', ms: 30_000 },
  { label: '1m', ms: 60_000 },
  { label: '5m', ms: 300_000 },
];

// Target number of points across a panel's width; step is derived from this so
// charts stay readable and queries stay cheap regardless of range.
const TARGET_POINTS = 300;
const MIN_STEP_SEC = 15;

// resolveWindow turns a relative duration into an absolute [start, end] window
// ending now, with a sensible step.
export function resolveWindow(durationSec: number, nowMs = Date.now()): TimeWindow {
  const end = Math.floor(nowMs / 1000);
  const start = end - durationSec;
  const step = Math.max(MIN_STEP_SEC, Math.round(durationSec / TARGET_POINTS));
  return { start, end, step };
}

// escapeLabelValue escapes a label value the way PromQL string literals and the
// Prometheus text format do (backslash, double quote, newline), so a generated
// `key="value"` pair maps to exactly one label.
function escapeLabelValue(value: string): string {
  return value.replace(/\\/g, '\\\\').replace(/"/g, '\\"').replace(/\n/g, '\\n');
}

// formatLabelKey leaves legacy Prometheus label names ([a-zA-Z_][a-zA-Z0-9_]*)
// as they are and quotes-and-escapes any other key (UTF-8 names are valid in
// Prometheus 3), so a key such as `a="x", b` cannot read as two labels.
const LEGACY_LABEL_NAME = /^[a-zA-Z_][a-zA-Z0-9_]*$/;
// Characters that act as label-set syntax in the fallback legend. A metric name
// containing any of them could read as a name plus labels, so it is quoted;
// other names (including UTF-8 names and synthetic ids such as "42:A") stay bare.
const AMBIGUOUS_METRIC_NAME = /[{}",=\s\\]/;
function formatLabelKey(key: string): string {
  return LEGACY_LABEL_NAME.test(key) ? key : `"${escapeLabelValue(key)}"`;
}

// renderLegend resolves a Grafana legendFormat template (e.g. "{{pod}}")
// against a Prometheus series' metric labels, falling back to a compact
// label-set representation. Values substituted through a legendFormat template
// stay raw (as in Grafana); only the fallback representation is escaped.
export function renderLegend(
  legendFormat: string | undefined,
  metric: Record<string, string>,
): string {
  // Grafana uses the sentinel "__auto" to mean "derive the series name from the
  // metric labels" — treat it the same as an unset legendFormat.
  if (legendFormat && legendFormat.trim() !== '' && legendFormat.trim() !== '__auto') {
    return legendFormat.replace(
      /\{\{(?!\{)((?:[^{}]|\{(?!\{)|\}(?!\}))+?)\}\}/g,
      (placeholder, token: string) => {
        if (Object.prototype.hasOwnProperty.call(metric, token)) return metric[token];
        const key = token.trim();
        if (!key || /[\r\n]/.test(key)) return placeholder;
        const value = Object.prototype.hasOwnProperty.call(metric, key) ? metric[key] : undefined;
        return value ?? (/^[\w.]+$/.test(key) ? '' : placeholder);
      },
    );
  }
  // A metric name stays a bare prefix unless it contains label-set syntax, in
  // which case it is rendered as an escaped __name__="..." label so it cannot
  // read as a name plus labels.
  const rawName = metric.__name__ ?? '';
  const bareName = AMBIGUOUS_METRIC_NAME.test(rawName) ? '' : rawName;
  const entries = Object.entries(metric).filter(([k]) => k !== '__name__');
  if (rawName && !bareName) entries.unshift(['__name__', rawName]);
  const labels = entries
    .map(([k, v]) => `${formatLabelKey(k)}="${escapeLabelValue(String(v))}"`)
    .join(', ');
  if (bareName && labels) return `${bareName}{${labels}}`;
  // An empty label set renders as {} so it cannot collide with a series whose
  // __name__ is the literal string "value".
  return bareName || `{${labels}}`;
}

// parsePromMatrix converts a Prometheus query_range response into chart series.
// It tolerates both matrix (range) and vector (instant) result types.
export function parsePromMatrix(
  resp: any,
  legendFormat?: string,
  preserveInfinity = false,
): ChartSeries[] {
  const result = resp?.data?.result;
  if (!Array.isArray(result)) return [];
  const resultType = resp?.data?.resultType;
  const parsePoint = ([timestamp, sample]: [number, string]): [number, number] => {
    if (preserveInfinity && sample === '+Inf') return [Number(timestamp), Infinity];
    if (preserveInfinity && sample === '-Inf') return [Number(timestamp), -Infinity];
    return [Number(timestamp), Number(sample)];
  };

  return result.map((s: any) => {
    const metric: Record<string, string> = s.metric ?? {};
    let points: Array<[number, number]> = [];
    if (resultType === 'vector' && Array.isArray(s.value)) {
      points = [parsePoint(s.value)];
    } else if (Array.isArray(s.values)) {
      points = s.values.map(parsePoint);
    }
    const name = renderLegend(legendFormat, metric);
    if (Array.isArray(s.histograms) && s.histograms.length > 0) {
      const histogramTimestamps = s.histograms.flatMap((sample: unknown) =>
        Array.isArray(sample) && Number.isFinite(sample[0]) ? [sample[0]] : [],
      );
      return {
        name,
        points: [],
        unsupportedTimestamps: [...points.map(([ts]) => ts), ...histogramTimestamps],
      };
    }
    return { name, points };
  });
}

export function partitionChartSeries(series: ChartSeries[]) {
  const numericSeries: ChartSeries[] = [];
  const unsupportedSeriesTimestamps: number[][] = [];
  for (const item of series) {
    if (item.unsupportedTimestamps) unsupportedSeriesTimestamps.push(item.unsupportedTimestamps);
    else numericSeries.push(item);
  }
  return { numericSeries, unsupportedSeriesTimestamps };
}

// formatValue renders a numeric metric value with light unit awareness for
// stat panels.
export function formatValue(value: number, unit?: string, showInfinity = false): string {
  if (showInfinity && value === Infinity) return '+∞';
  if (showInfinity && value === -Infinity) return '−∞';
  if (!isFinite(value)) return '—';
  const abs = Math.abs(value);
  let formatted: string;
  if (abs >= 1_000_000_000) formatted = `${(value / 1_000_000_000).toFixed(2)}B`;
  else if (abs >= 1_000_000) formatted = `${(value / 1_000_000).toFixed(2)}M`;
  else if (abs >= 1_000) formatted = `${(value / 1_000).toFixed(2)}K`;
  else if (abs < 1 && abs > 0) formatted = value.toFixed(4);
  else formatted = value.toFixed(2);

  switch (unit) {
    case 'percent':
      return `${formatted}%`;
    case 'percentunit':
      return `${(value * 100).toFixed(2)}%`;
    case 'bytes':
      return `${formatted} B`;
    case 's':
      return `${formatted} s`;
    default:
      return formatted;
  }
}
