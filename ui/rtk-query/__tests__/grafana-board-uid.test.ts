import { configureStore } from '@reduxjs/toolkit';
import { afterAll, afterEach, expect, it, vi } from 'vitest';
vi.hoisted(() => vi.stubEnv('RTK_MESHERY_ENDPOINT_PREFIX', 'http://localhost'));
import api from '../telemetryGrafana';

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
  ['plain', 'board-v1', 'board-v1'],
  ['hash', 'board#v1', 'board%23v1'],
  ['query', 'board?tab=1', 'board%3Ftab%3D1'],
  ['percent', '100%cpu', '100%25cpu'],
  ['spaces', 'my board', 'my%20board'],
  ['slash', 'folder/board', 'folder%2Fboard'],
])('encodes %s characters in Grafana board uid', async (_label, uid, encoded) => {
  let requestedUrl = '';
  vi.stubGlobal('fetch', async (input: RequestInfo | URL) => {
    requestedUrl =
      typeof input === 'string' ? input : input instanceof URL ? input.href : input.url;
    return Response.json({ uid, title: 'Test', panels: [] });
  });

  const result = await makeStore().dispatch(
    api.endpoints.getGrafanaBoard.initiate({ connectionID: 'conn-1', uid }),
  );

  expect(result.error).toBeUndefined();
  expect(requestedUrl).toBe(`http://localhost/api/telemetry/grafana/conn-1/boards/${encoded}`);
});
