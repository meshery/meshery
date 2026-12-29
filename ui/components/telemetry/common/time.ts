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
    return { name: renderLegend(legendFormat, metric), points };
  });
}

const SHORT_SUFFIXES = ['', 'K', 'M', 'B'];
const IEC_PREFIXES = ['', 'Ki', 'Mi', 'Gi', 'Ti', 'Pi', 'Ei'];
const SI_PREFIXES = ['', 'k', 'M', 'G', 'T', 'P', 'E'];

// Time units in seconds, largest first.
const TIME_UNITS: Array<[number, string]> = [
  [365 * 24 * 60 * 60, 'year'],
  [7 * 24 * 60 * 60, 'week'],
  [24 * 60 * 60, 'day'],
  [60 * 60, 'hour'],
  [60, 'min'],
  [1, 's'],
];

// fixed is toFixed without the minus sign on values that round to zero, so a
// tiny negative value prints 0.00 rather than -0.00.
function fixed(value: number, digits: number): string {
  const text = value.toFixed(digits);
  return Number(text) === 0 ? (0).toFixed(digits) : text;
}

// scale divides value by base until it fits below base, choosing the matching
// entry of suffixes. It compares the rounded value so 999.999 becomes 1.00K
// rather than 1000.00.
function scale(value: number, base: number, suffixes: string[]): [string, string] {
  let scaled = value;
  let i = 0;
  while (i < suffixes.length - 1 && Math.abs(Number(scaled.toFixed(2))) >= base) {
    scaled /= base;
    i++;
  }
  return [fixed(scaled, 2), suffixes[i]];
}

function formatShort(value: number): string {
  const abs = Math.abs(value);
  if (abs < 1 && abs > 0) return fixed(value, 4);
  const [num, suffix] = scale(value, 1000, SHORT_SUFFIXES);
  return `${num}${suffix}`;
}

function formatPrefixed(value: number, base: number, prefixes: string[], unit: string): string {
  const [num, prefix] = scale(value, base, prefixes);
  return `${num} ${prefix}${unit}`;
}

function formatSeconds(seconds: number): string {
  const abs = Math.abs(seconds);
  const ms = fixed(seconds * 1000, 2);
  if (abs > 0 && Math.abs(Number(ms)) < 1000) return `${ms} ms`;
  let i = TIME_UNITS.findIndex(([size]) => abs >= size);
  if (i === -1) i = TIME_UNITS.length - 1;
  // Move up a unit only when rounding reaches it: 59.999 s is 1.00 min, 59.8 s is not.
  if (i > 0) {
    const [size] = TIME_UNITS[i];
    if (Number((abs / size).toFixed(2)) * size >= TIME_UNITS[i - 1][0]) i--;
  }
  const [size, label] = TIME_UNITS[i];
  return `${fixed(seconds / size, 2)} ${label}`;
}

// formatValue renders a numeric metric value for chart axes, tooltips and stat
// panels, following Grafana's unit ids (fieldConfig.defaults.unit).
export function formatValue(value: number, unit?: string, showInfinity = false): string {
  if (showInfinity && value === Infinity) return '+∞';
  if (showInfinity && value === -Infinity) return '−∞';
  if (!isFinite(value)) return '—';

  if (unit?.startsWith('suffix:')) return `${formatShort(value)}${unit.slice('suffix:'.length)}`;
  if (unit?.startsWith('prefix:')) return `${unit.slice('prefix:'.length)}${formatShort(value)}`;

  switch (unit) {
    case undefined:
    case '':
    case 'none':
    case 'short':
      return formatShort(value);
    case 'percent':
      return `${formatShort(value)}%`;
    case 'percentunit':
      return `${fixed(value * 100, 2)}%`;
    case 'bytes':
      return formatPrefixed(value, 1024, IEC_PREFIXES, 'B');
    case 'decbytes':
      return formatPrefixed(value, 1000, SI_PREFIXES, 'B');
    case 'binBps':
      return formatPrefixed(value, 1024, IEC_PREFIXES, 'B/s');
    case 'Bps':
      return formatPrefixed(value, 1000, SI_PREFIXES, 'B/s');
    case 's':
      return formatSeconds(value);
    case 'ms':
      // Zero keeps the panel's own unit rather than falling through to seconds.
      return value === 0 ? '0.00 ms' : formatSeconds(value / 1000);
    case 'reqps':
      return `${formatShort(value)} req/s`;
    case 'ops':
      return `${formatShort(value)} ops/s`;
    default:
      return `${formatShort(value)} ${unit}`;
  }
}
