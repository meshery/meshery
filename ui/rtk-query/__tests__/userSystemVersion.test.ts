import React from 'react';
import { describe, expect, it, vi, beforeEach, afterEach, afterAll } from 'vitest';
import { renderHook, waitFor } from '@testing-library/react';

vi.mock('@/utils/utils', () => ({
  urlEncodeArrayParam: () => '',
  urlEncodeParams: () => '',
}));

vi.mock('../utils', () => ({
  appendInvalidatesTags: () => () => {},
  initiateQuery: vi.fn(),
}));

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

const okResponse = (body: unknown = {}) => ({
  ok: true,
  status: 200,
  redirected: false,
  headers: new Headers({ 'content-type': 'application/json' }),
  url: '',
  text: () => Promise.resolve(JSON.stringify(body)),
  json: () => Promise.resolve(body),
  clone() {
    return this;
  },
});

const setup = async () => {
  vi.resetModules();
  const apiMod = await import('../index');
  const schemasMod = await import('@meshery/schemas/mesheryApi');
  const userMod = await import('../user');
  const { configureStore } = await import('@reduxjs/toolkit');
  const { Provider } = await import('react-redux');

  const store = configureStore({
    reducer: { [apiMod.api.reducerPath]: apiMod.api.reducer },
    middleware: (g) => g().concat(apiMod.api.middleware),
  });

  const wrapper = ({ children }: { children: React.ReactNode }) =>
    React.createElement(Provider, { store }, children);

  return { apiMod, schemasMod, userMod, wrapper };
};

describe('user – getSystemVersion schemas migration', () => {
  let fetchMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    fetchMock = vi.spyOn(globalThis, 'fetch') as unknown as ReturnType<typeof vi.fn>;
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('re-exports useGetSystemVersionQuery directly from @meshery/schemas/mesheryApi', async () => {
    const { schemasMod, userMod } = await setup();
    expect(userMod.useGetSystemVersionQuery).toBe(schemasMod.useGetSystemVersionQuery);
    expect(userMod.userApi.endpoints.getSystemVersion).toBe(
      schemasMod.mesheryApi.endpoints.getSystemVersion,
    );
  });

  it('useGetSystemVersionQuery GETs /api/system/version and returns version payload', async () => {
    const payload = { build: 'v1.0.0', commitsha: 'abc1234', release_channel: 'stable' };
    fetchMock.mockResolvedValue(okResponse(payload));
    const { userMod, wrapper } = await setup();

    const { result } = renderHook(() => userMod.useGetSystemVersionQuery(), { wrapper });

    await waitFor(() => expect(result.current.isSuccess).toBe(true));

    const req = fetchMock.mock.calls[0][0] as Request;
    const url = new URL(req.url);
    expect(req.method).toBe('GET');
    expect(url.pathname).toBe('/api/system/version');
    expect(result.current.data).toEqual(payload);
  });
});
