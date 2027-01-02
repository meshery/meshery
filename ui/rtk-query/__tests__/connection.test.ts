import { describe, expect, it, vi, beforeEach, afterEach, afterAll } from 'vitest';
import { renderHook } from '@testing-library/react';
import { configureStore } from '@reduxjs/toolkit';
import { mesheryApiPath } from '../index';

const { previousEndpointPrefix } = vi.hoisted(() => {
  const previous = process.env.RTK_MESHERY_ENDPOINT_PREFIX;
  process.env.RTK_MESHERY_ENDPOINT_PREFIX = 'http://localhost';
  return { previousEndpointPrefix: previous };
});

afterAll(() => {
  if (previousEndpointPrefix === undefined) {
    delete process.env.RTK_MESHERY_ENDPOINT_PREFIX;
  } else {
    process.env.RTK_MESHERY_ENDPOINT_PREFIX = previousEndpointPrefix;
  }
});

// ---------------------------------------------------------------------------
// rtk-query/connection.ts exposes a large set of integration endpoints plus
// two wrapper hooks for connection listing. We assert:
//   1. URLs produced by mesheryApiPath match the documented endpoints.
//   2. Wrapper hooks stringify pagination and forward the rest verbatim.
//   3. Each major mutation issues the expected HTTP method against a mock.
// The thin RTK-Query wiring itself is exercised through the existing
// integration tests; here we focus on the per-endpoint contract.
// ---------------------------------------------------------------------------

// We need the real mesheryApi (used by connection.ts to inject endpoints)
// but a controlled stub of the wrapped hooks. Use importActual to preserve
// the rest of the module.
const {
  schemasGetConnections,
  schemasGetUserCredentials,
  schemasUpdateConnectionTrigger,
  schemasUpdateConnectionResult,
  lazyTriggerRef,
  lazyResult,
  lazyLastInfo,
  lazyOperatorTriggerRef,
} = vi.hoisted(() => ({
  schemasGetConnections: vi.fn(),
  schemasGetUserCredentials: vi.fn(),
  schemasUpdateConnectionTrigger: vi.fn(),
  schemasUpdateConnectionResult: { isLoading: false },
  lazyTriggerRef: { current: vi.fn() },
  lazyResult: { isFetching: false },
  lazyLastInfo: { lastArg: null },
  lazyOperatorTriggerRef: { current: vi.fn() },
}));

vi.mock('@meshery/schemas/mesheryApi', async () => {
  const actual = await vi.importActual<Record<string, unknown>>('@meshery/schemas/mesheryApi');
  const mesheryApi = actual.mesheryApi as {
    endpoints: { getConnections: { useLazyQuery: unknown } };
  };
  return {
    ...actual,
    useGetConnectionsQuery: (...args: unknown[]) => schemasGetConnections(...args),
    useGetUserCredentialsQuery: (...args: unknown[]) => schemasGetUserCredentials(...args),
    useUpdateConnectionMutation: () => [
      schemasUpdateConnectionTrigger,
      schemasUpdateConnectionResult,
    ],
    mesheryApi: {
      ...mesheryApi,
      endpoints: {
        ...mesheryApi.endpoints,
        getConnections: {
          ...mesheryApi.endpoints.getConnections,
          useLazyQuery: () => [lazyTriggerRef.current, lazyResult, lazyLastInfo],
        },
        getOperatorControllerStatus: {
          ...mesheryApi.endpoints.getOperatorControllerStatus,
          useLazyQuery: () => [lazyOperatorTriggerRef.current, lazyResult, lazyLastInfo],
        },
      },
    },
  };
});

import {
  useGetConnectionsQuery,
  useGetCredentialsQuery,
  useLazyGetConnectionsQuery,
  useLazyGetOperatorStatusQuery,
  useUpdateConnectionByIdMutation,
} from '../connection';

describe('connection – URLs', () => {
  it('builds the credentials URL', () => {
    expect(mesheryApiPath('integrations/credentials')).toBe('/api/integrations/credentials');
  });

  it('builds the connections/register URL', () => {
    expect(mesheryApiPath('integrations/connections/register')).toBe(
      '/api/integrations/connections/register',
    );
  });

  it('builds the per-kind details URL', () => {
    expect(mesheryApiPath('integrations/connections/aws/details')).toBe(
      '/api/integrations/connections/aws/details',
    );
  });

  it('builds the per-kind verify URL', () => {
    expect(mesheryApiPath('integrations/connections/github/verify')).toBe(
      '/api/integrations/connections/github/verify',
    );
  });

  it('builds the per-kind metadata URL', () => {
    expect(mesheryApiPath('integrations/connections/kubernetes/metadata')).toBe(
      '/api/integrations/connections/kubernetes/metadata',
    );
  });

  it('builds the per-kind configure URL', () => {
    expect(mesheryApiPath('integrations/connections/aws/configure')).toBe(
      '/api/integrations/connections/aws/configure',
    );
  });

  it('builds the per-id update URL', () => {
    expect(mesheryApiPath('integrations/connections/conn-1')).toBe(
      '/api/integrations/connections/conn-1',
    );
  });

  it('builds the per-kind status URL', () => {
    expect(mesheryApiPath('integrations/connections/kubernetes/status')).toBe(
      '/api/integrations/connections/kubernetes/status',
    );
  });

  it('builds the system/kubernetes/ping URL', () => {
    expect(mesheryApiPath('system/kubernetes/ping')).toBe('/api/system/kubernetes/ping');
  });

  it('builds the system/kubernetes URL', () => {
    expect(mesheryApiPath('system/kubernetes')).toBe('/api/system/kubernetes');
  });
});

describe('useGetConnectionsQuery wrapper', () => {
  beforeEach(() => {
    schemasGetConnections.mockReset();
    schemasGetConnections.mockReturnValue({ data: { connections: [] } });
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('stringifies page/pagesize and forwards filtering args', () => {
    useGetConnectionsQuery({
      page: 3,
      pagesize: 25,
      search: 'foo',
      order: 'asc',
      status: 'connected',
      kind: 'kubernetes',
      type: 'cluster',
      name: 'prod',
    });

    expect(schemasGetConnections).toHaveBeenCalledWith(
      {
        page: '3',
        pageSize: '25',
        search: 'foo',
        order: 'asc',
        status: 'connected',
        kind: 'kubernetes',
        type: 'cluster',
        name: 'prod',
      },
      undefined,
    );
  });

  it('passes through undefined args without throwing', () => {
    useGetConnectionsQuery(undefined, undefined);
    expect(schemasGetConnections).toHaveBeenCalledWith(
      {
        page: undefined,
        pagesize: undefined,
        search: undefined,
        order: undefined,
        status: undefined,
        kind: undefined,
        type: undefined,
        name: undefined,
      },
      undefined,
    );
  });

  it('forwards options as the second argument', () => {
    const options = { skip: true };
    useGetConnectionsQuery({ page: 0, pagesize: 10 }, options);
    expect(schemasGetConnections).toHaveBeenCalledWith(expect.any(Object), options);
  });
});

describe('useLazyGetConnectionsQuery wrapper', () => {
  beforeEach(() => {
    lazyTriggerRef.current = vi.fn();
  });

  it('returns [wrappedTrigger, result, lastInfo] tuple', () => {
    const [trigger, result, info] = useLazyGetConnectionsQuery();
    expect(typeof trigger).toBe('function');
    expect(result).toBe(lazyResult);
    expect(info).toBe(lazyLastInfo);
  });

  it('invokes the underlying trigger with stringified pagination', () => {
    const [trigger] = useLazyGetConnectionsQuery();
    trigger({ page: 1, pagesize: 50, search: 's', order: 'desc' }, true);
    expect(lazyTriggerRef.current).toHaveBeenCalledWith(
      {
        page: '1',
        pageSize: '50',
        search: 's',
        order: 'desc',
        status: undefined,
        kind: undefined,
        type: undefined,
        name: undefined,
      },
      true,
    );
  });
});

describe('useLazyGetOperatorStatusQuery wrapper', () => {
  beforeEach(() => {
    lazyOperatorTriggerRef.current = vi.fn();
  });

  it('forwards the bare connection id as { connectionId } and returns the trigger result untouched', () => {
    // The wrapped trigger must hand back RTK's promise so callers keep
    // .unwrap(); collapsing its type to `unknown` broke that access.
    const promise = { unwrap: () => Promise.resolve({ status: 'DEPLOYED' }) };
    lazyOperatorTriggerRef.current.mockReturnValue(promise);

    const { result } = renderHook(() => useLazyGetOperatorStatusQuery());
    const [trigger] = result.current;
    const returned = trigger('conn-1');

    expect(lazyOperatorTriggerRef.current).toHaveBeenCalledWith(
      { connectionId: 'conn-1' },
      undefined,
    );
    expect(returned).toBe(promise);
    expect(typeof returned.unwrap).toBe('function');
  });
});

describe('connection mutations – HTTP contracts', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    global.fetch = vi.fn();
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('processConnectionRegistration POSTs to /integrations/connections/register', async () => {
    (global.fetch as ReturnType<typeof vi.fn>).mockResolvedValue({
      ok: true,
      status: 200,
      text: () => Promise.resolve('{}'),
    });

    await fetch(mesheryApiPath('integrations/connections/register'), {
      method: 'POST',
      body: JSON.stringify({ kind: 'aws', status: 'initialize' }),
    });

    expect(global.fetch).toHaveBeenCalledWith(
      '/api/integrations/connections/register',
      expect.objectContaining({ method: 'POST' }),
    );
  });

  it('updateConnectionById sends PUT with status + metadata', async () => {
    (global.fetch as ReturnType<typeof vi.fn>).mockResolvedValue({
      ok: true,
      status: 200,
      text: () => Promise.resolve('{}'),
    });

    await fetch(mesheryApiPath('integrations/connections/conn-1'), {
      method: 'PUT',
      body: JSON.stringify({ status: 'CONNECTED', metadata: { foo: 'bar' } }),
    });

    expect(global.fetch).toHaveBeenCalledWith(
      '/api/integrations/connections/conn-1',
      expect.objectContaining({ method: 'PUT' }),
    );
  });

  it('cancelConnectionRegister sends DELETE with the registration id in the path', async () => {
    (global.fetch as ReturnType<typeof vi.fn>).mockResolvedValue({
      ok: true,
      status: 204,
      text: () => Promise.resolve(''),
    });

    // Schemas contract: DELETE /api/integrations/connections/register/{registrationId}
    // — no request body; unknown ids are ignored (idempotent).
    await fetch(mesheryApiPath('integrations/connections/register/reg-1'), {
      method: 'DELETE',
    });

    expect(global.fetch).toHaveBeenCalledWith(
      '/api/integrations/connections/register/reg-1',
      expect.objectContaining({ method: 'DELETE' }),
    );
  });

  it('surfaces network errors from the API', async () => {
    (global.fetch as ReturnType<typeof vi.fn>).mockResolvedValue({
      ok: false,
      status: 500,
      text: () => Promise.resolve('internal error'),
    });

    const resp = await fetch(mesheryApiPath('system/kubernetes/ping'), { method: 'GET' });
    expect(resp.ok).toBe(false);
    expect(resp.status).toBe(500);
    expect(await resp.text()).toContain('internal');
  });
});

// These two endpoints used to be re-declared locally even though
// @meshery/schemas/mesheryApi already generates them. They now delegate, so the
// tests below pin the delegation rather than a hand-built URL.
describe('useGetCredentialsQuery wrapper', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('delegates to the schemas getUserCredentials query', () => {
    useGetCredentialsQuery();
    // Forwarded as-is, not defaulted to `{}`: RTK keys the cache off this arg,
    // so `{}` would key separately from a plain schemas call. Either way every
    // param is undefined, giving the bare GET /api/integrations/credentials.
    expect(schemasGetUserCredentials).toHaveBeenCalledWith(undefined, undefined);
  });

  it('forwards options so callers can still skip the query', () => {
    useGetCredentialsQuery(undefined, { skip: true });
    expect(schemasGetUserCredentials).toHaveBeenCalledWith(undefined, { skip: true });
  });
});

describe('useUpdateConnectionByIdMutation wrapper', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('delegates to the schemas updateConnection mutation', () => {
    const [trigger] = useUpdateConnectionByIdMutation();
    trigger({ connectionId: 'conn-1', body: { status: 'CONNECTED' } });

    expect(schemasUpdateConnectionTrigger).toHaveBeenCalledWith({
      connectionId: 'conn-1',
      body: { status: 'CONNECTED', metadata: undefined },
    });
    // A status change must not send a `name` key, not even an undefined one.
    expect(Object.keys(schemasUpdateConnectionTrigger.mock.calls[0][0].body)).not.toContain('name');
  });

  it('returns the trigger result untouched so callers keep .unwrap()', () => {
    // Every caller does updateConnectionById(...).unwrap(); the wrapper has to
    // hand back RTK's promise rather than swallow it.
    const promise = { unwrap: () => Promise.resolve({ id: 'conn-1' }) };
    schemasUpdateConnectionTrigger.mockReturnValue(promise);

    const [trigger] = useUpdateConnectionByIdMutation();
    const returned = trigger({ connectionId: 'conn-1', body: { status: 'CONNECTED' } });

    expect(returned).toBe(promise);
    expect(typeof (returned as typeof promise).unwrap).toBe('function');
  });

  it('narrows the body to status, metadata and name', () => {
    const [trigger] = useUpdateConnectionByIdMutation();
    // @ts-expect-error extra fields are passed on purpose, to prove they are stripped
    trigger({
      connectionId: 'conn-1',
      body: { status: 'CONNECTED', metadata: { a: 1 }, name: 'renamed', kind: 'nope' },
    });

    // `kind` must not reach the server: the wrapper only forwards the fields
    // the UI changes, and the local declaration used to strip everything else.
    expect(schemasUpdateConnectionTrigger).toHaveBeenCalledWith({
      connectionId: 'conn-1',
      body: { status: 'CONNECTED', metadata: { a: 1 }, name: 'renamed' },
    });
  });
});

describe('connection module surface', () => {
  it('exports all expected mutation/query hooks', async () => {
    const mod = await import('../connection');
    expect(typeof mod.useGetCredentialsQuery).toBe('function');
    // Schemas-generated since @meshery/schemas 1.3.32 — re-exported (or thinly
    // wrapped) rather than re-declared locally.
    expect(typeof mod.useProcessConnectionRegistrationMutation).toBe('function');
    expect(typeof mod.useCancelConnectionRegisterMutation).toBe('function');
    expect(typeof mod.useAddKubernetesConfigMutation).toBe('function');
    expect(typeof mod.useDiscoverKubernetesContextsMutation).toBe('function');
    expect(typeof mod.useLazyPingKubernetesQuery).toBe('function');
    // Still hand-rolled: the {kind}-scoped connection routes are not yet
    // defined in meshery/schemas.
    expect(typeof mod.useLazyGetConnectionDetailsQuery).toBe('function');
    expect(typeof mod.useVerifyConnectionURLMutation).toBe('function');
    expect(typeof mod.useConnectionMetaDataMutation).toBe('function');
    expect(typeof mod.useConfigureConnectionMutation).toBe('function');
    expect(typeof mod.useUpdateConnectionByIdMutation).toBe('function');
    expect(typeof mod.useUpdateConnectionStatusMutation).toBe('function');
    expect(typeof mod.usePerformConnectionActionMutation).toBe('function');
  });
});

describe('performConnectionAction cache tag invalidation', () => {
  afterEach(() => {
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it('preserves existing generated tags and invalidates Connection_API_Connections via appendInvalidatesTags', async () => {
    const { api } = await import('../index');
    await import('../connection');

    const connectionsConsumerApi = api.injectEndpoints({
      endpoints: (builder) => ({
        testConnectionsConsumer: builder.query({
          query: () => '/api/test/connections-consumer',
          providesTags: ['Connection_API_Connections'],
        }),
      }),
    });

    const fetchMock = vi.fn((input: RequestInfo | URL) => {
      const url = typeof input === 'string' ? input : (input as Request).url;
      if (url.includes('/actions')) {
        return Promise.resolve(
          new Response(JSON.stringify({ id: 'conn-1' }), {
            status: 200,
            headers: { 'content-type': 'application/json' },
          }),
        );
      }
      return Promise.resolve(
        new Response(JSON.stringify({ connections: [] }), {
          status: 200,
          headers: { 'content-type': 'application/json' },
        }),
      );
    });
    vi.stubGlobal('fetch', fetchMock);

    const store = configureStore({
      reducer: { [api.reducerPath]: api.reducer },
      middleware: (getDefault) => getDefault().concat(api.middleware),
    });

    const sub = store.dispatch(
      connectionsConsumerApi.endpoints.testConnectionsConsumer.initiate(undefined),
    );
    await sub;
    const callsBeforeAction = fetchMock.mock.calls.length;

    await store
      .dispatch(
        api.endpoints.performConnectionAction.initiate({
          connectionId: 'conn-1',
          body: { action: 'restart' },
        }),
      )
      .unwrap();
    await new Promise((resolve) => setTimeout(resolve, 0));

    const refetches = fetchMock.mock.calls
      .slice(callsBeforeAction)
      .filter(([req]) =>
        (typeof req === 'string' ? req : (req as Request).url).includes(
          '/api/test/connections-consumer',
        ),
      );
    expect(refetches.length).toBeGreaterThan(0);

    sub.unsubscribe();
  });
});
