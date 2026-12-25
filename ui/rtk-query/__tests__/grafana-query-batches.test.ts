import { configureStore } from '@reduxjs/toolkit';
import { afterAll, afterEach, describe, expect, it, vi } from 'vitest';
import api from '../telemetryGrafana';

vi.hoisted(() => vi.stubEnv('RTK_MESHERY_ENDPOINT_PREFIX', 'http://localhost'));
afterAll(() => vi.unstubAllEnvs());
afterEach(() => vi.unstubAllGlobals());

const connectionId = '21dd6b64-38c6-410a-a061-e8da403cd3b9';
const window = { start: '100', end: '400', step: '15' };
const query = (i: number) => ({ id: `${i}:A`, ds: 'prometheus', query: `metric_${i}` });
type Query = ReturnType<typeof query>;
const success = ({ id }: Query) => ({
  id,
  response: { status: 'success', data: { resultType: 'matrix', result: [] } },
});

function runBoard(
  count: number,
  failAt?: number,
  resultsFor: (queries: Query[]) => unknown[] = (queries) => queries.map(success),
) {
  const requests: Query[][] = [];
  vi.stubGlobal('fetch', async (request: Request) => {
    expect(request.method).toBe('POST');
    expect(new URL(request.url).pathname).toBe(
      `/api/telemetry/grafana/${connectionId}/query_range_batch`,
    );
    const { queries, ...range } = await request.json();
    expect(range).toEqual(window);
    requests.push(queries);
    if (queries.length > 200 || requests.length === failAt) {
      return Response.json({ error: 'Batch unavailable' }, { status: 400 });
    }
    return Response.json({ results: resultsFor(queries) });
  });
  const store = configureStore({
    reducer: { [api.reducerPath]: api.reducer },
    middleware: (defaults) => defaults().concat(api.middleware),
  });
  const queries = Array.from({ length: count }, (_, i) => query(i));
  const result = store
    .dispatch(
      api.endpoints.queryGrafanaRangeBatch.initiate(
        { connectionID: connectionId, ...window, queries },
        { subscribe: false },
      ),
    )
    .unwrap();
  return { requests, queries, result };
}

describe('Grafana board query batches', () => {
  it.each([
    [200, [200]],
    [201, [200, 1]],
    [291, [200, 91]],
  ] as const)('loads all %i targets within the per-request limit', async (count, sizes) => {
    const { requests, queries, result } = runBoard(count);
    await expect(result).resolves.toEqual({ results: queries.map(success) });
    expect(requests.map((batch) => batch.length)).toEqual(sizes);
    expect(requests.flat()).toEqual(queries);
  });

  it.each([1, 200])(
    'flags %i omitted IDs in the first batch and keeps other results',
    async (count) => {
      const missing = Array.from({ length: count }, (_, i) => query(i).id);
      const { queries, result } = runBoard(201, undefined, (batch) =>
        batch.filter(({ id }) => !missing.includes(id)).map(success),
      );
      await expect(result).resolves.toEqual({
        results: queries.map((q) =>
          missing.includes(q.id)
            ? expect.objectContaining({ id: q.id, error: expect.any(String) })
            : success(q),
        ),
      });
    },
  );

  it('rejects a response with no requested IDs', async () => {
    await expect(runBoard(1, undefined, () => []).result).rejects.toBeDefined();
  });

  it('rejects when a failed batch is followed only by an unanswered ID', async () => {
    const { result } = runBoard(201, 1, (batch) => batch.map(({ id }) => ({ id })));
    await expect(result).rejects.toMatchObject({ status: 400 });
  });

  it.each([1, 2])('keeps successful targets when batch %i fails', async (failAt) => {
    const { queries, result } = runBoard(201, failAt);
    const { results } = await result;
    expect(results).toEqual(
      queries.map((q, i) =>
        (i < 200 ? 1 : 2) === failAt
          ? expect.objectContaining({ id: q.id, error: expect.any(String) })
          : success(q),
      ),
    );
  });
});
