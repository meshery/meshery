import React from 'react';
import { Provider } from 'react-redux';
import { configureStore } from '@reduxjs/toolkit';
import { act, renderHook, waitFor } from '@testing-library/react';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('@/utils/utils', () => ({
  urlEncodeArrayParam: () => '',
  urlEncodeParams: () => '',
}));

vi.mock('../utils', () => ({
  appendInvalidatesTags: () => () => {},
  initiateQuery: vi.fn(),
}));

vi.mock('../utils/ExtensionPointSchemaValidator', () => ({
  default: () => (items: unknown) => items,
}));

beforeAll(() => {
  process.env.RTK_MESHERY_ENDPOINT_PREFIX = 'http://localhost';
});

const setupStore = async () => {
  vi.resetModules();
  const apiMod = await import('../index');
  const userMod = await import('../user');
  const store = configureStore({
    reducer: { [apiMod.api.reducerPath]: apiMod.api.reducer },
    middleware: (g) => g().concat(apiMod.api.middleware),
  });
  return { store, userMod };
};

describe('useGetUserByIdQuery', () => {
  let fetchMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    fetchMock = vi.fn();
    global.fetch = fetchMock as unknown as typeof fetch;
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('skips when id is the nil UUID even if options.skip is false', async () => {
    const { store, userMod } = await setupStore();
    fetchMock.mockResolvedValue({
      ok: true,
      status: 200,
      redirected: false,
      headers: new Headers({ 'content-type': 'application/json' }),
      url: '',
      text: () => Promise.resolve('{}'),
      json: () => Promise.resolve({}),
      clone() {
        return this;
      },
    });

    const wrapper = ({ children }: { children: React.ReactNode }) =>
      React.createElement(Provider, { store, children });

    renderHook(
      () => userMod.useGetUserByIdQuery('00000000-0000-0000-0000-000000000000', { skip: false }),
      { wrapper },
    );
    await act(async () => {});
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('fetches profile summary when id is a non-nil user id', async () => {
    const { store, userMod } = await setupStore();
    fetchMock.mockResolvedValue({
      ok: true,
      status: 200,
      redirected: false,
      headers: new Headers({ 'content-type': 'application/json' }),
      url: '',
      text: () => Promise.resolve(JSON.stringify({ id: 'user-1' })),
      json: () => Promise.resolve({ id: 'user-1' }),
      clone() {
        return this;
      },
    });

    const wrapper = ({ children }: { children: React.ReactNode }) =>
      React.createElement(Provider, { store, children });

    renderHook(() => userMod.useGetUserByIdQuery('user-1'), { wrapper });
    await waitFor(() => expect(fetchMock).toHaveBeenCalled());
    const req = fetchMock.mock.calls[0][0] as Request;
    expect(req.url).toContain('/api/user/profile/user-1');
  });
});
