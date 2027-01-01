import React from 'react';
import { describe, expect, it, vi, beforeEach, afterEach, afterAll } from 'vitest';
import { renderHook, act, waitFor } from '@testing-library/react';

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
  const meshResultMod = await import('../meshResult');
  const { configureStore } = await import('@reduxjs/toolkit');
  const { Provider } = await import('react-redux');

  const store = configureStore({
    reducer: { [apiMod.api.reducerPath]: apiMod.api.reducer },
    middleware: (g) => g().concat(apiMod.api.middleware),
  });

  const wrapper = ({ children }: { children: React.ReactNode }) =>
    React.createElement(Provider, { store }, children);

  return { meshResultMod, wrapper };
};

describe('meshResult – schemas wrapper hooks', () => {
  let fetchMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    fetchMock = vi.spyOn(globalThis, 'fetch') as unknown as ReturnType<typeof vi.fn>;
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('exports useGetResultsQuery and useLazyGetResultsQuery hooks', async () => {
    const mod = await import('../meshResult');
    expect(typeof mod.useGetResultsQuery).toBe('function');
    expect(typeof mod.useLazyGetResultsQuery).toBe('function');
  });

  it('useGetResultsQuery delegates to /api/performance/results and maps sortOrder to order', async () => {
    const payload = { results: [], page: 2, page_size: 25, total_count: 0 };
    fetchMock.mockResolvedValue(okResponse(payload));
    const { meshResultMod, wrapper } = await setup();

    const { result } = renderHook(
      () =>
        meshResultMod.useGetResultsQuery({
          page: 2,
          pagesize: 25,
          search: 'app',
          sortOrder: 'asc',
          from: '2026-01-01',
          to: '2026-01-31',
        }),
      { wrapper },
    );

    await waitFor(() => expect(result.current.isSuccess).toBe(true));

    const req = fetchMock.mock.calls[0][0] as Request;
    const url = new URL(req.url);
    expect(req.method).toBe('GET');
    expect(url.pathname).toBe('/api/performance/results');
    expect(url.searchParams.get('page')).toBe('2');
    expect(url.searchParams.get('pagesize')).toBe('25');
    expect(url.searchParams.get('search')).toBe('app');
    expect(url.searchParams.get('order')).toBe('asc');
    expect(url.searchParams.get('from')).toBe('2026-01-01');
    expect(url.searchParams.get('to')).toBe('2026-01-31');
    expect(result.current.data).toEqual(payload);
  });

  it('useLazyGetResultsQuery forwards mapped params and supports unwrap()', async () => {
    const payload = { results: [{ name: 'test-1' }], page: 0, page_size: 10, total_count: 1 };
    fetchMock.mockResolvedValue(okResponse(payload));
    const { meshResultMod, wrapper } = await setup();

    const { result } = renderHook(() => meshResultMod.useLazyGetResultsQuery(), { wrapper });

    let unwrapped: unknown;
    await act(async () => {
      unwrapped = await result.current[0]({
        page: 0,
        pagesize: 10,
        search: 'mesh',
        sortOrder: 'name desc',
      }).unwrap();
    });

    const req = fetchMock.mock.calls[0][0] as Request;
    const url = new URL(req.url);
    expect(req.method).toBe('GET');
    expect(url.pathname).toBe('/api/performance/results');
    expect(url.searchParams.get('page')).toBe('0');
    expect(url.searchParams.get('pagesize')).toBe('10');
    expect(url.searchParams.get('search')).toBe('mesh');
    expect(url.searchParams.get('order')).toBe('name desc');
    expect(unwrapped).toEqual(payload);
  });

  it('prefers canonical order over sortOrder when both are supplied and falls back when order is empty', async () => {
    fetchMock.mockResolvedValue(okResponse({ results: [] }));
    const { meshResultMod, wrapper } = await setup();

    const { result } = renderHook(() => meshResultMod.useLazyGetResultsQuery(), { wrapper });

    await act(async () => {
      await result.current[0]({ order: 'created_at desc', sortOrder: 'asc' }).unwrap();
    });

    const req1 = fetchMock.mock.calls[0][0] as Request;
    expect(new URL(req1.url).searchParams.get('order')).toBe('created_at desc');

    await act(async () => {
      await result.current[0]({ order: '', sortOrder: 'asc' }).unwrap();
    });

    const req2 = fetchMock.mock.calls[1][0] as Request;
    expect(new URL(req2.url).searchParams.get('order')).toBe('asc');
  });
});
