import { configureStore } from '@reduxjs/toolkit';
import { afterAll, afterEach, expect, it, vi } from 'vitest';
vi.hoisted(() => vi.stubEnv('RTK_MESHERY_ENDPOINT_PREFIX', 'http://localhost'));
import api from '../telemetryPrometheus';

const stores: ReturnType<typeof makeStore>[] = [];

function makeStore() {
  const store = configureStore({
    reducer: { [api.reducerPath]: api.reducer },
    middleware: (d) => d().concat(api.middleware),
  });
  stores.push(store);
  return store;
}

afterEach(() => {
  stores.splice(0).forEach((s) => s.dispatch(api.util.resetApiState()));
  vi.unstubAllGlobals();
});

afterAll(() => {
  vi.unstubAllEnvs();
});

it.each([
  ['uuid', '21dd6b64-38c6-410a-a061-e8da403cd3b9', '21dd6b64-38c6-410a-a061-e8da403cd3b9'],
  ['hash', 'conn#1', 'conn%231'],
  ['query', 'conn?tab=1', 'conn%3Ftab%3D1'],
  ['percent', '100%conn', '100%25conn'],
  ['spaces', 'my conn', 'my%20conn'],
  // Pins client-side encodeURIComponent output only (mux routing of %2F is separate).
  ['slash', 'group/conn', 'group%2Fconn'],
])('encodes %s characters in Prometheus connectionID', async (_label, connectionID, encoded) => {
  let requestedUrl = '';
  vi.stubGlobal('fetch', async (input: RequestInfo | URL) => {
    requestedUrl =
      typeof input === 'string' ? input : input instanceof URL ? input.href : input.url;
    return Response.json({ reachable: true });
  });

  const result = await makeStore().dispatch(
    api.endpoints.pingPrometheusConnection.initiate({ connectionID }),
  );

  expect(result.error).toBeUndefined();
  expect(requestedUrl).toBe(`http://localhost/api/telemetry/prometheus/${encoded}/ping`);
});

it('encodes connectionID for panel requests using the shared base helper', async () => {
  let requestedUrl = '';
  vi.stubGlobal('fetch', async (input: RequestInfo | URL) => {
    requestedUrl =
      typeof input === 'string' ? input : input instanceof URL ? input.href : input.url;
    return Response.json([]);
  });

  const result = await makeStore().dispatch(
    api.endpoints.getPrometheusPanels.initiate({ connectionID: 'conn#a?b' }),
  );

  expect(result.error).toBeUndefined();
  expect(requestedUrl).toBe('http://localhost/api/telemetry/prometheus/conn%23a%3Fb/panels');
});
