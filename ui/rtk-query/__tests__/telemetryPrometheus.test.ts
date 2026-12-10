import { configureStore } from '@reduxjs/toolkit';
import { afterEach, expect, it, vi } from 'vitest';

afterEach(() => {
  vi.unstubAllGlobals();
  vi.unstubAllEnvs();
});

it('rejects a provider error returned with HTTP 200 and accepts an empty list on retry', async () => {
  vi.stubEnv('RTK_MESHERY_ENDPOINT_PREFIX', 'http://localhost');
  const { default: api } = await import('../telemetryPrometheus');
  const store = configureStore({
    reducer: { [api.reducerPath]: api.reducer },
    middleware: (getDefaultMiddleware) => getDefaultMiddleware().concat(api.middleware),
  });
  const errorBody = { error: 'Unable to read connection' };
  vi.stubGlobal(
    'fetch',
    vi
      .fn()
      .mockResolvedValueOnce(Response.json(errorBody))
      .mockResolvedValueOnce(Response.json([])),
  );

  const read = store.dispatch(api.endpoints.getPrometheusPanels.initiate({ connectionID: 'prod' }));
  await expect(read.unwrap()).rejects.toMatchObject({ status: 200, data: errorBody });
  await expect(read.refetch().unwrap()).resolves.toEqual([]);
  read.unsubscribe();
  store.dispatch(api.util.resetApiState());
});
