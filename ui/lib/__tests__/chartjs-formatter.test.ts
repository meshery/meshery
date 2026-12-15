import { describe, expect, it } from 'vitest';
import {
  linearXAxe,
  logXAxe,
  linearYAxe,
  logYAxe,
  getMetadata,
  makeTitle,
  fortioResultToJsChartData,
  myRound,
  pad,
  formatDate,
  makeChart,
  makeOverlayChartTitle,
  makeOverlayChart,
  makeMultiChart,
} from '../chartjs-formatter';

const makeResult = (overrides: any = {}) => ({
  Labels: 'My Test -_- https://example.com',
  StartTime: '2024-01-15T10:30:00Z',
  RequestedQPS: 100,
  ActualQPS: 99.5,
  NumThreads: 4,
  RequestedDuration: '30s',
  ActualDuration: 30_000_000_000, // 30s in ns
  RetCodes: { 200: 100 },
  DurationHistogram: {
    Count: 100,
    Min: 0.001,
    Avg: 0.005,
    Max: 0.02,
    Percentiles: [
      { Percentile: 50, Value: 0.004 },
      { Percentile: 75, Value: 0.006 },
      { Percentile: 90, Value: 0.01 },
      { Percentile: 99, Value: 0.018 },
      { Percentile: 99.9, Value: 0.02 },
    ],
    Data: [
      { Start: 0.001, End: 0.005, Count: 50, Percent: 50 },
      { Start: 0.005, End: 0.01, Count: 30, Percent: 80 },
      { Start: 0.01, End: 0.02, Count: 20, Percent: 100 },
    ],
  },
  URL: 'https://example.com',
  ...overrides,
});

describe('axis definitions', () => {
  it('linearXAxe has type "linear"', () => {
    expect(linearXAxe.type).toBe('linear');
    expect(linearXAxe.scaleLabel.labelString).toBe('Response time in ms');
  });

  it('logXAxe has type "logarithmic" and a numeric tick callback', () => {
    expect(logXAxe.type).toBe('logarithmic');
    expect(typeof (logXAxe as any).ticks.callback).toBe('function');
    expect((logXAxe as any).ticks.callback(1000)).toBe((1000).toLocaleString());
  });

  it('linearYAxe is linear, begins at zero, and is labelled "Count"', () => {
    expect(linearYAxe.type).toBe('linear');
    expect(linearYAxe.ticks.beginAtZero).toBe(true);
    expect(linearYAxe.scaleLabel.labelString).toBe('Count');
    expect(linearYAxe.id).toBe('H');
  });

  it('logYAxe is logarithmic and stringifies tick values', () => {
    expect(logYAxe.type).toBe('logarithmic');
    expect(typeof (logYAxe as any).ticks.callback).toBe('function');
    expect((logYAxe as any).ticks.callback(10)).toBe('10');
  });
});

describe('myRound', () => {
  it('rounds to 2 decimal places by default', () => {
    expect(myRound(1.2345)).toBe(1.23);
    expect(myRound(1.235)).toBe(1.24);
  });

  it('rounds to the requested number of digits', () => {
    expect(myRound(1.234567, 3)).toBe(1.235);
    expect(myRound(1.234567, 0)).toBe(1);
  });

  it('handles zero and negative numbers', () => {
    expect(myRound(0)).toBe(0);
    expect(myRound(-1.234)).toBe(-1.23);
  });

  it('handles very small numbers', () => {
    expect(myRound(0.0001, 4)).toBe(0.0001);
  });
});

describe('pad', () => {
  it('left-pads single-digit numbers with a leading zero', () => {
    expect(pad(0)).toBe('00');
    expect(pad(5)).toBe('05');
    expect(pad(9)).toBe('09');
  });

  it('returns two-digit numbers unchanged as strings/numbers', () => {
    expect(pad(10)).toBe(10);
    expect(pad(59)).toBe(59);
    expect(pad(100)).toBe(100);
  });
});

describe('formatDate', () => {
  it('formats ISO dates as "YYYY-MM-DD HH:MM:SS"', () => {
    const formatted = formatDate('2024-01-05T03:04:05Z');
    // We don't assert exact local-tz output (test env may vary), only structure
    expect(formatted).toMatch(/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$/);
  });

  it('formats a date with two-digit padded segments', () => {
    const formatted = formatDate('2024-12-31T23:59:59Z');
    expect(formatted).toMatch(/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$/);
  });

  it.each([null, undefined, '', 'not-a-date'])('returns "N/A" for invalid date %s', (bad) => {
    expect(formatDate(bad)).toBe('N/A');
  });
});

describe('Fortio error reporting', () => {
  const checkErrors = (result, metadata: string, title = metadata) => {
    expect(getMetadata(null, result).errors.display.value).toBe(metadata);
    expect(makeTitle(null, result)).toContain(`Errors: ${title}`);
  };

  it.each([201, 204, 299, 418])('counts HTTP %i as successful in older results', (status) => {
    checkErrors(makeResult({ RetCodes: { [status]: 100 } }), 'No Errors', 'No Error');
  });

  it('counts mixed HTTP outcomes when only status codes are available', () => {
    checkErrors(makeResult({ RetCodes: { 200: 20, 204: 60, 500: 20 } }), '20% errors');
  });

  it.each([
    [0, 'No Errors', 'No Error'],
    [100, '100% errors!', '100% errors!'],
  ] as const)('uses the measured failure count of %i', (count, metadata, title) => {
    const result = makeResult({ ErrorsDurationHistogram: { Count: count }, RetCodes: null });
    checkErrors(result, metadata, title);
  });

  it('prefers two measured failures in ten requests even when all returned HTTP 200', () => {
    const result = makeResult({
      DurationHistogram: {
        ...makeResult().DurationHistogram,
        Count: 10,
        Data: [{ Start: 0.001, End: 0.02, Count: 10, Percent: 100 }],
      },
      ErrorsDurationHistogram: { Count: 2 },
      RetCodes: { 200: 10 },
    });
    checkErrors(result, '20% errors');
  });

  it('falls back to status codes for an invalid measured count', () => {
    const result = makeResult({ ErrorsDurationHistogram: { Count: 101 }, RetCodes: { 204: 75 } });
    checkErrors(result, '25% errors');
  });

  it.each([-1, 100.5])('reports N/A for an invalid request total of %s', (total) => {
    const result = makeResult({
      DurationHistogram: { ...makeResult().DurationHistogram, Count: total },
      ErrorsDurationHistogram: { Count: 0 },
    });
    checkErrors(result, 'N/A');
  });

  it('reports N/A when successful status counts add up to more than the request total', () => {
    checkErrors(makeResult({ RetCodes: { 200: 60, 204: 41 } }), 'N/A');
  });

  it.each([-1, 0.5])('reports N/A for an invalid successful status count of %s', (count) => {
    checkErrors(makeResult({ RetCodes: { 204: count } }), 'N/A');
  });

  it('keeps gRPC health checks compatible with older results', () => {
    checkErrors(makeResult({ RetCodes: { SERVING: 75, NOT_SERVING: 25 } }), '25% errors');
  });
});

describe('getMetadata', () => {
  it('uses Labels when rawdata is not supplied', () => {
    const md = getMetadata(null, makeResult());
    expect(md.title.display.value).toBe('My Test');
    expect(md.url.display.value).toBe('https://example.com');
    expect(md.qps.display.value).toContain('Achieved 99.5');
    expect(md.qps.display.value).toContain('Requested 100');
    expect(md.numberOfConnections.display.value).toBe(4);
  });

  it('uses rawdata when supplied (over Labels)', () => {
    const rawdata = [
      {
        name: 'Raw Title',
        runner_results: { URL: 'https://raw.example.com' },
      },
    ];
    const md = getMetadata(rawdata, makeResult());
    expect(md.title.display.value).toBe('Raw Title');
    expect(md.url.display.value).toBe('https://raw.example.com');
  });

  it('uses schema camelCase rawdata URL when supplied', () => {
    const rawdata = [
      {
        name: 'Raw Title',
        runnerResults: { URL: 'https://raw.example.com' },
      },
    ];
    const md = getMetadata(rawdata, makeResult());
    expect(md.title.display.value).toBe('Raw Title');
    expect(md.url.display.value).toBe('https://raw.example.com');
  });

  it('falls back to "No Title" / "No URL" when both are missing', () => {
    const res = makeResult({ Labels: '' });
    const md = getMetadata(null, res);
    expect(md.title.display.value).toBe('No Title');
    expect(md.url.display.value).toBe('No URL');
  });

  it('reports "No Errors" when all responses are 200', () => {
    const md = getMetadata(null, makeResult());
    expect(md.errors.display.value).toBe('No Errors');
  });

  it('reports a percentage when some requests failed', () => {
    const res = makeResult({
      RetCodes: { 200: 75 },
      DurationHistogram: { ...makeResult().DurationHistogram, Count: 100 },
    });
    const md = getMetadata(null, res);
    expect(md.errors.display.value).toBe('25% errors');
  });

  it('reports "100% errors!" when no successful responses exist', () => {
    const res = makeResult({
      RetCodes: {},
      DurationHistogram: { ...makeResult().DurationHistogram, Count: 100 },
    });
    const md = getMetadata(null, res);
    expect(md.errors.display.value).toBe('100% errors!');
  });

  it('uses SERVING status code as a success indicator (grpc)', () => {
    const res = makeResult({ RetCodes: { SERVING: 100 } });
    const md = getMetadata(null, res);
    expect(md.errors.display.value).toBe('No Errors');
  });

  it('formats percentiles correctly', () => {
    const md = getMetadata(null, makeResult());
    const percentiles = md.percentiles.display.value;
    expect(Array.isArray(percentiles)).toBe(true);
    expect(percentiles).toHaveLength(5);
    expect(percentiles[0].display.key).toBe('p50');
    expect(percentiles[0].display.value).toBe('4 ms');
  });

  it('renders min/max/avg in ms with 3 decimal rounding', () => {
    const md = getMetadata(null, makeResult());
    expect(md.minimum.display.value).toBe('1 ms');
    expect(md.average.display.value).toBe('5 ms');
    expect(md.maximum.display.value).toBe('20 ms');
  });

  it('exposes kubernetes node info when present', () => {
    const res = makeResult({
      kubernetes: {
        server_version: 'v1.28',
        nodes: [
          {
            hostname: 'node-1',
            allocatableCpu: '4',
            allocatableMemory: '16Gi',
            architecture: 'amd64',
            operatingSystem: 'linux',
            kubeletVersion: 'v1.28.0',
            containerRuntimeVersion: 'containerd://1.7',
          },
        ],
      },
    });
    const md = getMetadata(null, res);
    expect(md.kubernetes.display.value[0].display.value).toBe('v1.28');
    const nodes = md.kubernetes.display.value[1].display.value;
    expect(Array.isArray(nodes)).toBe(true);
    expect(nodes[0].display.key).toBe('Node 1');
  });
});

describe('makeTitle', () => {
  it('includes title, URL, and start time when Labels include URL info', () => {
    const result = makeTitle(null, makeResult());
    expect(result).toEqual(expect.arrayContaining([expect.stringMatching(/^Title:/)]));
    expect(result).toEqual(expect.arrayContaining([expect.stringMatching(/^URL:/)]));
    expect(result).toEqual(expect.arrayContaining([expect.stringMatching(/^Start Time:/)]));
  });

  it('falls back to grpc format when URL is missing', () => {
    const res = makeResult({ URL: undefined, Destination: 'grpc.example.com' });
    const result = makeTitle(null, res);
    expect(result.find((s: string) => s.startsWith('Destination:'))).toBeDefined();
  });

  it('omits Title/URL when Labels is empty', () => {
    const res = makeResult({ Labels: '' });
    const result = makeTitle(null, res);
    expect(result.find((s: string) => s.startsWith('Title:'))).toBeUndefined();
    expect(result.find((s: string) => s.startsWith('Destination:'))).toBeUndefined();
  });

  it('includes No Error when all responses succeeded', () => {
    const result = makeTitle(null, makeResult());
    expect(result).toContain('Errors: No Error');
  });

  it('reports percent errors when only some requests succeeded', () => {
    const res = makeResult({
      RetCodes: { 200: 50 },
      DurationHistogram: { ...makeResult().DurationHistogram, Count: 100 },
    });
    const result = makeTitle(null, res);
    expect(result).toContain('Errors: 50% errors');
  });

  it('reports 100% errors when no successful responses', () => {
    const res = makeResult({
      RetCodes: null,
      DurationHistogram: { ...makeResult().DurationHistogram, Count: 100 },
    });
    const result = makeTitle(null, res);
    expect(result).toContain('Errors: 100% errors!');
  });

  it('uses rawdata title and URL when supplied', () => {
    const rawdata = [{ name: 'RawName', runner_results: { URL: 'https://raw' } }];
    const result = makeTitle(rawdata, makeResult());
    expect(result).toContain('Title: RawName');
    expect(result).toContain('URL: https://raw');
  });

  it('uses schema camelCase rawdata URL when supplied', () => {
    const rawdata = [{ name: 'RawName', runnerResults: { URL: 'https://raw' } }];
    const result = makeTitle(rawdata, makeResult());
    expect(result).toContain('Title: RawName');
    expect(result).toContain('URL: https://raw');
  });

  it('appends kubernetes node info when present', () => {
    const res = makeResult({
      kubernetes: {
        server_version: 'v1.28',
        nodes: [
          {
            hostname: 'node-1',
            allocatable_cpu: '4',
            allocatable_memory: '16Gi',
            architecture: 'amd64',
            os_image: 'linux',
            kubelet_version: 'v1.28.0',
            container_runtime_version: 'containerd://1.7',
          },
        ],
      },
    });
    const result = makeTitle(null, res);
    expect(result.some((s: string) => s.includes('Kubernetes server version'))).toBe(true);
    expect(result.some((s: string) => s.includes('Node 1'))).toBe(true);
  });
});

describe('fortioResultToJsChartData', () => {
  it('returns an object with title, metadata, dataP, dataH, and percentiles', () => {
    const out = fortioResultToJsChartData(null, makeResult());
    expect(out).toHaveProperty('title');
    expect(out).toHaveProperty('metadata');
    expect(out).toHaveProperty('dataP');
    expect(out).toHaveProperty('dataH');
    expect(out).toHaveProperty('percentiles');
    expect(Array.isArray(out.dataP)).toBe(true);
    expect(Array.isArray(out.dataH)).toBe(true);
  });

  it('dataP first point is at the origin', () => {
    const out = fortioResultToJsChartData(null, makeResult());
    expect(out.dataP[0]).toEqual({ x: 0, y: 0 });
  });

  it('dataH contains all the histogram counts', () => {
    const out = fortioResultToJsChartData(null, makeResult());
    // 3 bins ⇒ 3 pairs of (start, end) points = at least 6 entries
    expect(out.dataH.length).toBeGreaterThanOrEqual(6);
    const ys = out.dataH.map((d: any) => d.y);
    expect(ys).toContain(50);
    expect(ys).toContain(30);
    expect(ys).toContain(20);
  });

  it('returns empty dataP and dataH without throwing when DurationHistogram has zero samples', () => {
    const emptyResult = {
      StartTime: '2026-12-12T00:00:00Z',
      DurationHistogram: { Count: 0, Data: [] },
    };
    let out: any;
    expect(() => {
      out = fortioResultToJsChartData(null, emptyResult);
    }).not.toThrow();
    expect(out.dataP).toEqual([]);
    expect(out.dataH).toEqual([]);
    expect(out.metadata.minimum.display.value).toBe('N/A');
    expect(out.metadata.average.display.value).toBe('N/A');
    expect(out.metadata.maximum.display.value).toBe('N/A');
    expect(out.title).toContain('Minimum: N/A');
    expect(out.title).toContain('Average: N/A');
    expect(out.title).toContain('Maximum: N/A');
  });

  it('handles missing DurationHistogram with N/A error rate while preserving 0 ms for genuine Min: 0', () => {
    const outMissing = fortioResultToJsChartData(null, {
      StartTime: '2026-12-12T00:00:00Z',
    });
    expect(outMissing.dataP).toEqual([]);
    expect(outMissing.dataH).toEqual([]);
    expect(outMissing.metadata.errors.display.value).toBe('N/A');
    expect(outMissing.metadata.minimum.display.value).toBe('N/A');

    const zeroMin = makeResult({
      DurationHistogram: { Count: 10, Min: 0, Avg: 0, Max: 0, Data: [], Percentiles: [] },
    });
    const outZero = fortioResultToJsChartData(null, zeroMin);
    expect(outZero.metadata.minimum.display.value).toBe('0 ms');
    expect(outZero.title).toContain('Minimum: 0 ms');
  });

  it('makeOverlayChart preserves non-empty datasets when one result has empty Data: []', () => {
    const a = fortioResultToJsChartData(null, {
      StartTime: '2026-12-12T00:00:00Z',
      DurationHistogram: { Count: 0, Data: [] },
    });
    const b = fortioResultToJsChartData(null, makeResult());
    const chart = makeOverlayChart(a, b);
    expect(chart.data.datasets[0].data).toEqual([]);
    expect(chart.data.datasets[2].data).toEqual([]);
    expect(chart.data.datasets[1].data.length).toBeGreaterThan(0);
    expect(chart.data.datasets[3].data.length).toBeGreaterThan(0);
  });

  it.each([null, undefined, {}])(
    'formats missing metadata and title fields cleanly without NaN or undefined for %o',
    (missing) => {
      let out: any;
      expect(() => {
        out = fortioResultToJsChartData(null, missing);
      }).not.toThrow();
      expect(out.dataP).toEqual([]);
      expect(out.dataH).toEqual([]);
      expect(out.metadata.startTime.display.value).toBe('N/A');
      expect(out.metadata.errors.display.value).toBe('N/A');
      expect(out.metadata.minimum.display.value).toBe('N/A');
      expect(out.metadata.qps.display.value).toBe('Achieved N/A (Requested N/A)');
      expect(out.metadata.numberOfConnections.display.value).toBe('N/A');
      expect(out.metadata.duration.display.value).toBe('Achieved N/A (Requested N/A)');
      expect(out.title).toContain('Errors: N/A');
      expect(out.title).toContain('Target QPS: N/A ( Actual QPS: N/A )');
      expect(out.title).toContain('No of Connections: N/A');
      expect(out.title).toContain('Requested Duration: N/A ( Actual Duration: N/A )');
      expect(out.title.join('\n')).not.toMatch(/\b(NaN|undefined)\b/);

      expect(() => getMetadata(null, missing)).not.toThrow();
      expect(() => makeTitle(null, missing)).not.toThrow();

      const valid = fortioResultToJsChartData(null, makeResult());
      const overlay = makeOverlayChart(out, valid);
      expect(overlay.data.datasets[0].data).toEqual([]);
      expect(overlay.data.datasets[2].data).toEqual([]);
      expect(overlay.data.datasets[1].data.length).toBeGreaterThan(0);
      expect(overlay.data.datasets[3].data.length).toBeGreaterThan(0);
      expect(overlay.options.title.text.join('\n')).not.toMatch(/\b(NaN|undefined)\b/);
    },
  );
});

describe('makeChart', () => {
  it('produces a chart config with two datasets', () => {
    const data = fortioResultToJsChartData(null, makeResult());
    const chart = makeChart(data);
    expect(chart.data.datasets).toHaveLength(2);
    expect(chart.data.datasets[0].label).toBe('Cumulative %');
    expect(chart.data.datasets[1].label).toBe('Histogram: Count');
  });

  it('passes percentiles through', () => {
    const data = fortioResultToJsChartData(null, makeResult());
    const chart = makeChart(data);
    expect(chart.percentiles).toBe(data.percentiles);
  });

  it('sets the title text from the data', () => {
    const data = fortioResultToJsChartData(null, makeResult());
    const chart = makeChart(data);
    expect(chart.options.title.text).toBe(data.title);
  });

  it('sets responsive and maintainAspectRatio options', () => {
    const data = fortioResultToJsChartData(null, makeResult());
    const chart = makeChart(data);
    expect(chart.options.responsive).toBe(true);
    expect(chart.options.maintainAspectRatio).toBe(false);
  });
});

describe('makeOverlayChartTitle', () => {
  it('combines two titles with "A:" and "B:" prefixes', () => {
    const result = makeOverlayChartTitle(['Alpha', 'second-line', 'third'], ['Bravo', 'b2', 'b3']);
    expect(result).toEqual(['A: Alpha', 'second-line', '', 'B: Bravo', 'b2']);
  });
});

describe('makeOverlayChart', () => {
  it('produces a chart config with four datasets', () => {
    const a = fortioResultToJsChartData(null, makeResult());
    const b = fortioResultToJsChartData(null, makeResult());
    const chart = makeOverlayChart(a, b);
    expect(chart.data.datasets).toHaveLength(4);
    expect(chart.data.datasets[0].label).toBe('A: Cumulative %');
    expect(chart.data.datasets[1].label).toBe('B: Cumulative %');
    expect(chart.data.datasets[2].label).toBe('A: Histogram: Count');
    expect(chart.data.datasets[3].label).toBe('B: Histogram: Count');
  });

  it('includes the combined title from both inputs', () => {
    const a = fortioResultToJsChartData(null, makeResult());
    const b = fortioResultToJsChartData(null, makeResult());
    const chart = makeOverlayChart(a, b);
    expect(chart.options.title.text[0]).toMatch(/^A: /);
    expect(chart.options.title.text[3]).toMatch(/^B: /);
  });
});

describe('makeMultiChart', () => {
  it('produces a chart with the expected dataset labels', () => {
    const result = makeMultiChart(null, [makeResult(), makeResult()]);
    const labels = result.data.datasets.map((d: any) => d.label);
    expect(labels).toEqual(['Min', 'Median', 'Avg', 'p75', 'p90', 'p99', 'p99.9', 'Max', 'QPS']);
  });

  it('truncates dataset arrays to the number of results', () => {
    const results = [makeResult(), makeResult(), makeResult()];
    const chart = makeMultiChart(null, results);
    chart.data.datasets.forEach((d: any) => {
      expect(d.data.length).toBe(3);
    });
    expect(chart.data.labels.length).toBe(3);
  });

  it('uses ms-converted values for min/max/avg in series 0/2/7', () => {
    const chart = makeMultiChart(null, [makeResult()]);
    expect(chart.data.datasets[0].data[0]).toBeCloseTo(1, 5); // min 0.001s -> 1ms
    expect(chart.data.datasets[2].data[0]).toBeCloseTo(5, 5); // avg 0.005s -> 5ms
    expect(chart.data.datasets[7].data[0]).toBeCloseTo(20, 5); // max 0.02s -> 20ms
  });

  it('handles results without percentiles gracefully', () => {
    const res = makeResult();
    res.DurationHistogram.Percentiles = undefined;
    expect(() => makeMultiChart(null, [res])).not.toThrow();
  });

  it('handles labels without the " -_- " separator', () => {
    const res = makeResult({ Labels: 'simple-label' });
    const chart = makeMultiChart(null, [res]);
    // labels should still exist
    expect(chart.data.labels.length).toBe(1);
  });

  it('uses the QPS yAxisID for the QPS dataset', () => {
    const chart = makeMultiChart(null, [makeResult()]);
    const qps = chart.data.datasets.find((d: any) => d.label === 'QPS');
    expect(qps.yAxisID).toBe('qps');
  });

  it('keeps category and QPS with null latency points when the middle run is missing DurationHistogram', () => {
    const run1 = makeResult({ Labels: 'Run A', ActualQPS: 100 });
    const run2 = { Labels: 'Run B', StartTime: '2024-01-15T10:31:00Z', ActualQPS: 50 };
    const run3 = makeResult({ Labels: 'Run C', ActualQPS: 200 });
    const chart = makeMultiChart(null, [run1, run2, run3]);
    expect(chart.data.labels).toHaveLength(3);
    expect(chart.data.datasets[0].data).toEqual([1, null, 1]);
    expect(chart.data.datasets[2].data).toEqual([5, null, 5]);
    expect(chart.data.datasets[7].data).toEqual([20, null, 20]);
    expect(chart.data.datasets[8].data).toEqual([100, 50, 200]);
  });

  it('handles non-finite percentile values as N/A in getMetadata and makeTitle', () => {
    const res = makeResult({
      DurationHistogram: {
        ...makeResult().DurationHistogram,
        Percentiles: [
          { Percentile: 50, Value: undefined },
          { Percentile: 75, Value: null },
          { Percentile: 90, Value: Number.NaN },
          null,
          { Percentile: 99, Value: 0.018 },
        ],
      },
    });
    const md = getMetadata(null, res);
    expect(md.percentiles.display.value.map((p: any) => p.display.value)).toEqual([
      'N/A',
      'N/A',
      'N/A',
      'N/A',
      '18 ms',
    ]);
    const title = makeTitle(null, res);
    const percLine = title.find((s: string) => s.startsWith('Percentiles:'));
    expect(percLine).toContain('p50: N/A;');
    expect(percLine).toContain('p75: N/A;');
    expect(percLine).toContain('p90: N/A;');
    expect(percLine).toContain('p99: 18 ms;');
    expect(percLine).not.toContain('NaN');
  });

  it('omits NaN dates from multi-chart labels when StartTime and Labels are missing', () => {
    const run1 = makeResult({ Labels: 'Run A', ActualQPS: 100 });
    const run3 = makeResult({ Labels: 'Run C', ActualQPS: 200 });
    const chart = makeMultiChart(null, [run1, {}, run3]);
    expect(chart.data.labels[1]).toBe('');
    const withLabelOnly = makeMultiChart(null, [run1, { Labels: 'Run B' }, run3]);
    const label1 = withLabelOnly.data.labels[1];
    expect(Array.isArray(label1) ? label1.join(' ') : label1).toBe('Run B');
  });

  it('stores null instead of NaN or 0 in makeMultiChart when percentile Value is non-finite', () => {
    const runWithBadPercentiles = makeResult({
      DurationHistogram: {
        ...makeResult().DurationHistogram,
        Percentiles: [
          { Percentile: 50, Value: undefined },
          { Percentile: 75, Value: null },
          { Percentile: 90, Value: Number.NaN },
          { Percentile: 99, Value: 0.018 },
        ],
      },
    });
    const chart = makeMultiChart(null, [runWithBadPercentiles]);
    expect(chart.data.datasets[1].data).toEqual([null]);
    expect(chart.data.datasets[3].data).toEqual([null]);
    expect(chart.data.datasets[4].data).toEqual([null]);
    expect(chart.data.datasets[5].data).toEqual([18]);
  });

  it('stores null instead of NaN or Infinity in makeMultiChart when Min, Avg, Max, or ActualQPS is non-finite', () => {
    const nonFiniteRun = makeResult({
      ActualQPS: Number.POSITIVE_INFINITY,
      DurationHistogram: {
        ...makeResult().DurationHistogram,
        Min: Number.NaN,
        Avg: Number.POSITIVE_INFINITY,
        Max: Number.NEGATIVE_INFINITY,
      },
    });
    const chart = makeMultiChart(null, [nonFiniteRun]);
    expect(chart.data.datasets[0].data).toEqual([null]);
    expect(chart.data.datasets[2].data).toEqual([null]);
    expect(chart.data.datasets[7].data).toEqual([null]);
    expect(chart.data.datasets[8].data).toEqual([null]);
  });
});
