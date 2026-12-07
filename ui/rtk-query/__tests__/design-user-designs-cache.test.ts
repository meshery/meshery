import { describe, expect, it, vi, afterEach, afterAll } from 'vitest';
import { configureStore } from '@reduxjs/toolkit';

// Pin an absolute base URL before the schemas client is imported, as the other
// store-level rtk-query suites do, and restore it afterwards.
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

// design.ts pulls in @/utils/utils + @/utils/multi-ctx, which transitively
// import non-test-safe modules (SVG-in-JS). Mock the small surface it uses.
vi.mock('@/utils/utils', () => ({
  urlEncodeParams: (params: Record<string, unknown>) => {
    const sp = new URLSearchParams();
    Object.entries(params).forEach(([k, v]) => {
      if (v != null) sp.append(k, String(v));
    });
    return sp.toString();
  },
}));
vi.mock('@/utils/multi-ctx', () => ({ ctxUrl: (url: string) => url }));
const { dispatch } = vi.hoisted(() => ({ dispatch: vi.fn() }));
vi.mock('../../store', () => ({ store: { dispatch } }));

import { api } from '../index';
import { designsApi } from '../design';

// Arguments copied from the call sites that subscribe at the same time.
const widgetArgs = {
  expandUser: true,
  page: 0,
  pagesize: 7,
  order: 'updated_at desc',
  userId: 'user-1',
  metrics: true,
}; // components/dashboard/widgets/MyDesignsWidget.tsx
const sharedTabArgs = {
  expandUser: true,
  page: 0,
  pagesize: 10,
  order: 'updated_at desc',
  metrics: true,
  search: '',
  visibility: ['public', 'private'],
  shared: true,
  userId: '',
}; // components/workspaces/SpacesSwitcher/SharedContent.tsx

const patternsFor = (url: URL) => {
  if (url.searchParams.get('shared') === 'true') {
    return [{ id: 'shared-from-alice' }];
  }
  return [{ id: `mine-page-${url.searchParams.get('page')}` }];
};

const setup = () => {
  const fetchMock = vi.fn((input: RequestInfo | URL) => {
    const url = new URL(typeof input === 'string' ? input : (input as Request).url);
    return Promise.resolve(
      new Response(JSON.stringify({ patterns: patternsFor(url) }), {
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
  return { store };
};

const idsFor = (store: ReturnType<typeof setup>['store'], args: object) =>
  designsApi.endpoints.getUserDesigns
    .select(args)(store.getState())
    .data?.patterns.map((p: { id: string }) => p.id);

const userDesignsKeys = (store: ReturnType<typeof setup>['store']) =>
  Object.keys(store.getState()[api.reducerPath].queries).filter((k) =>
    k.startsWith('getUserDesigns'),
  );

describe('getUserDesigns cache key', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('keeps the dashboard widget list when a switcher tab loads other designs', async () => {
    const { store } = setup();

    const widget = store.dispatch(designsApi.endpoints.getUserDesigns.initiate(widgetArgs));
    await widget;
    expect(idsFor(store, widgetArgs)).toEqual(['mine-page-0']);

    const sharedTab = store.dispatch(designsApi.endpoints.getUserDesigns.initiate(sharedTabArgs));
    await sharedTab;
    sharedTab.unsubscribe();

    expect(idsFor(store, sharedTabArgs)).toEqual(['shared-from-alice']);
    expect(idsFor(store, widgetArgs)).toEqual(['mine-page-0']);
    expect(userDesignsKeys(store)).toHaveLength(2);

    widget.unsubscribe();
  });

  it('keeps separate entries when only one filter differs', async () => {
    const { store } = setup();
    const sharedOnly = { ...widgetArgs, shared: true };

    const mine = store.dispatch(designsApi.endpoints.getUserDesigns.initiate(widgetArgs));
    await mine;
    const shared = store.dispatch(designsApi.endpoints.getUserDesigns.initiate(sharedOnly));
    await shared;

    expect(idsFor(store, widgetArgs)).toEqual(['mine-page-0']);
    expect(idsFor(store, sharedOnly)).toEqual(['shared-from-alice']);
    expect(userDesignsKeys(store)).toHaveLength(2);

    mine.unsubscribe();
    shared.unsubscribe();
  });

  it('shares one entry for equivalent requests: other key order, shared omitted vs false', async () => {
    const { store } = setup();
    const { userId, ...rest } = widgetArgs;
    const reordered = { userId, ...rest, shared: false };
    expect(Object.keys(reordered)).not.toEqual(Object.keys(widgetArgs));

    const first = store.dispatch(designsApi.endpoints.getUserDesigns.initiate(widgetArgs));
    await first;
    const second = store.dispatch(designsApi.endpoints.getUserDesigns.initiate(reordered));
    await second;

    expect(userDesignsKeys(store)).toHaveLength(1);
    expect(idsFor(store, reordered)).toEqual(['mine-page-0']);

    first.unsubscribe();
    second.unsubscribe();
  });

  it('still merges later pages of the same filters into one entry', async () => {
    const { store } = setup();

    const first = store.dispatch(designsApi.endpoints.getUserDesigns.initiate(widgetArgs));
    await first;
    const second = store.dispatch(
      designsApi.endpoints.getUserDesigns.initiate({ ...widgetArgs, page: 1 }),
    );
    await second;

    expect(idsFor(store, widgetArgs)).toEqual(['mine-page-0', 'mine-page-1']);
    expect(userDesignsKeys(store)).toHaveLength(1);

    first.unsubscribe();
    second.unsubscribe();
  });
});
