import { configureStore } from '@reduxjs/toolkit';
import { afterAll, afterEach, describe, expect, it, vi } from 'vitest';
import api from '../telemetryPrometheus';

vi.hoisted(() => vi.stubEnv('RTK_MESHERY_ENDPOINT_PREFIX', 'http://localhost'));
afterAll(() => vi.unstubAllEnvs());
afterEach(() => vi.unstubAllGlobals());

const connectionId = '21dd6b64-38c6-410a-a061-e8da403cd3b9';
const window = { start: '100', end: '400', step: '15' };
const query = (i: number) => ({ id: `panel-${i}`, query: `metric_${i}` });
type Query = ReturnType<typeof query>;
const success = ({ id }: Query) => ({
  id,
  response: {
    status: 'success',
    data: {
      resultType: 'matrix',
      result: [{ metric: { panel: id }, values: [[100, String(id)]] }],
    },
  },
});

function runPanels(
  count: number,
  failAt: number[] = [],
  resultsFor: (queries: Query[]) => unknown[] = (queries) => queries.map(success),
) {
  const requests: Query[][] = [];
  let inFlight = 0;
  let maxInFlight = 0;
  vi.stubGlobal('fetch', async (request: Request) => {
    inFlight += 1;
    maxInFlight = Math.max(maxInFlight, inFlight);
    try {
      expect(request.method).toBe('POST');
      expect(new URL(request.url).pathname).toBe(
        `/api/telemetry/prometheus/${connectionId}/query_range_batch`,
      );
      const { queries, ...range } = await request.json();
      expect(range).toEqual(window);
      requests.push(queries);
      // Yield once so any accidental parallel dispatch would raise maxInFlight.
      await Promise.resolve();
      if (queries.length > 200 || failAt.includes(requests.length)) {
        return Response.json({ error: 'Batch unavailable' }, { status: 400 });
      }
      return Response.json({ results: resultsFor(queries) });
    } finally {
      inFlight -= 1;
    }
  });
  const store = configureStore({
    reducer: { [api.reducerPath]: api.reducer },
    middleware: (defaults) => defaults().concat(api.middleware),
  });
  const queries = Array.from({ length: count }, (_, i) => query(i));
  const result = store
    .dispatch(
      api.endpoints.queryPrometheusRangeBatch.initiate(
        { connectionID: connectionId, ...window, queries },
        { subscribe: false },
      ),
    )
    .unwrap();
  return { requests, queries, result, getMaxInFlight: () => maxInFlight };
}

describe('Prometheus panel query batches', () => {
  it('returns an empty result without making a request for 0 panels', async () => {
    const { requests, result } = runPanels(0);
    await expect(result).resolves.toEqual({ results: [] });
    expect(requests).toHaveLength(0);
  });

  it.each([
    [1, [1]],
    [199, [199]],
    [200, [200]],
    [201, [200, 1]],
    [400, [200, 200]],
    [401, [200, 200, 1]],
  ] as const)(
    'loads all %i panels sequentially within the per-request limit',
    async (count, sizes) => {
      const { requests, queries, result, getMaxInFlight } = runPanels(count);
      await expect(result).resolves.toEqual({ results: queries.map(success) });
      expect(requests.map((batch) => batch.length)).toEqual(sizes);
      expect(requests.flat()).toEqual(queries);
      expect(getMaxInFlight()).toBe(1);
    },
  );

  it('maps reversed response items by id so no panel receives another panel data', async () => {
    const { queries, result } = runPanels(205, [], (batch) => [...batch].reverse().map(success));
    const { results } = await result;
    expect(results).toEqual(queries.map(success));
  });

  it.each([1, 2])('keeps successful panels when batch %i fails', async (failAt) => {
    const { queries, result } = runPanels(201, [failAt]);
    const { results } = await result;
    expect(results).toEqual(
      queries.map((q, i) =>
        (i < 200 ? 1 : 2) === failAt
          ? { id: q.id, error: 'Failed to load panel data' }
          : success(q),
      ),
    );
  });

  it('rejects when all batches fail', async () => {
    const { result } = runPanels(201, [1, 2]);
    await expect(result).rejects.toMatchObject({ status: 400 });
  });

  it.each([1, 200])(
    'flags %i omitted IDs in the first batch and keeps other results',
    async (count) => {
      const missing = Array.from({ length: count }, (_, i) => query(i).id);
      const { queries, result } = runPanels(201, [], (batch) =>
        batch.filter(({ id }) => !missing.includes(id)).map(success),
      );
      await expect(result).resolves.toEqual({
        results: queries.map((q) =>
          missing.includes(q.id) ? { id: q.id, error: 'Failed to load panel data' } : success(q),
        ),
      });
    },
  );

  it('rejects a 200 response with no requested IDs', async () => {
    await expect(runPanels(1, [], () => []).result).rejects.toMatchObject({
      status: 'CUSTOM_ERROR',
    });
  });

  it('rejects when a failed batch is followed only by an unanswered ID', async () => {
    const { result } = runPanels(201, [1], (batch) => batch.map(({ id }) => ({ id })));
    await expect(result).rejects.toMatchObject({ status: 400 });
  });

  it('rejects when a 200 response has only null responses or blank errors', async () => {
    const { result } = runPanels(2, [], (batch) => [
      { id: batch[0]!.id, response: null },
      { id: batch[1]!.id, error: '   ' },
    ]);
    await expect(result).rejects.toMatchObject({ status: 'CUSTOM_ERROR' });
  });

  it('preserves inline per-query errors returned inside a 200 response', async () => {
    const { queries, result } = runPanels(2, [], (batch) => [
      { id: batch[0]!.id, error: 'bad_data: invalid PromQL' },
      success(batch[1]!),
    ]);
    await expect(result).resolves.toEqual({
      results: [{ id: queries[0]!.id, error: 'bad_data: invalid PromQL' }, success(queries[1]!)],
    });
  });

  it('stops issuing batches after the request is aborted', async () => {
    const controller = new AbortController();
    const requests: Query[][] = [];
    vi.stubGlobal('fetch', async (request: Request) => {
      const { queries } = await request.json();
      requests.push(queries);
      controller.abort();
      return Response.json({ results: queries.map(success) });
    });
    const store = configureStore({
      reducer: { [api.reducerPath]: api.reducer },
      middleware: (defaults) => defaults().concat(api.middleware),
    });
    const queries = Array.from({ length: 201 }, (_, i) => query(i));
    const sub = store.dispatch(
      api.endpoints.queryPrometheusRangeBatch.initiate(
        { connectionID: connectionId, ...window, queries },
        { subscribe: false },
      ),
    );
    controller.signal.addEventListener('abort', () => sub.abort());
    await expect(sub.unwrap()).rejects.toBeDefined();
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(requests).toHaveLength(1);
  });
});
