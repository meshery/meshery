import { configureStore } from '@reduxjs/toolkit';
import { createServer } from 'node:http';
import { afterEach, expect, it, vi } from 'vitest';
vi.hoisted(() => vi.stubEnv('RTK_MESHERY_ENDPOINT_PREFIX', 'http://127.0.0.1:43127'));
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

it.each([
  ['plain', 'board-v1', 'board-v1'],
  ['hash', 'board#v1', 'board%23v1'],
  ['query', 'board?tab=1', 'board%3Ftab%3D1'],
  ['percent', '100%cpu', '100%25cpu'],
  ['spaces', 'my board', 'my%20board'],
  ['slashes', 'folder/board', 'folder%2Fboard'],
])('encodes %s characters in Grafana board uid', async (_label, uid, encoded) => {
  let requestedUrl = '';
  const server = createServer((request, response) => {
    requestedUrl = `http://127.0.0.1:43127${request.url}`;
    response.writeHead(200, { 'Content-Type': 'application/json' });
    response.end(JSON.stringify({ uid, title: 'Test', panels: [] }));
  });
  await new Promise<void>((resolve) => server.listen(43127, '127.0.0.1', resolve));

  const result = await makeStore().dispatch(
    api.endpoints.getGrafanaBoard.initiate({ connectionID: 'conn-1', uid }),
  );

  await new Promise<void>((resolve, reject) => server.close((error) => (error ? reject(error) : resolve())));
  expect(result.error).toBeUndefined();
  expect(requestedUrl).toBe(`http://127.0.0.1:43127/api/telemetry/grafana/conn-1/boards/${encoded}`);
});
