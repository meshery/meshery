import { configureStore } from '@reduxjs/toolkit';
import { afterEach, expect, it, vi } from 'vitest';
vi.hoisted(() => vi.stubEnv('RTK_MESHERY_ENDPOINT_PREFIX', 'http://localhost'));
import api, { pinWrites } from '../telemetryGrafana';
const stores: ReturnType<typeof makeStore>[] = [];
function makeStore() {
  const store = configureStore({
    reducer: { [api.reducerPath]: api.reducer, pinWrites },
    middleware: (d) => d().concat(api.middleware),
  });
  stores.push(store);
  return store;
}
afterEach(() => {
  stores.splice(0).forEach((s) => s.dispatch(api.util.resetApiState()));
  vi.useRealTimers();
  vi.unstubAllGlobals();
});
it('preserves invalid list data and supplies a validation diagnostic', async () => {
  const data = [{ uid: '', title: 'Invalid' }];
  vi.stubGlobal('fetch', async () => Response.json(data));
  const result = await makeStore().dispatch(
    api.endpoints.getPinnedBoards.initiate({ connectionID: 'a' }),
  );
  expect(result.error).toMatchObject({
    status: 200,
    data,
    error: expect.stringContaining('failed validation'),
  });
});
it('bounds a stalled pin read so it can be retried', async () => {
  vi.useFakeTimers();
  vi.stubGlobal(
    'fetch',
    (request: Request) =>
      new Promise((_resolve, reject) =>
        request.signal.addEventListener('abort', () => reject(request.signal.reason)),
      ),
  );
  const store = makeStore();
  const request = store.dispatch(api.endpoints.getPinnedBoards.initiate({ connectionID: 'a' }));
  await vi.advanceTimersByTimeAsync(60001);
  expect((await request).error).toMatchObject({ status: 'TIMEOUT_ERROR' });
  vi.stubGlobal('fetch', async () => Response.json([]));
  expect((await request.refetch()).data).toEqual([]);
});
