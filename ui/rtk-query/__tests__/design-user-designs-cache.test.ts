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

  it('preserves loaded later pages when an intermediate page is refetched', async () => {
    const { store } = setup();
    const args = { ...widgetArgs, pagesize: 2 };
    const pages = [0, 1, 2].map((page) => ({ ...args, page }));
    let refetchPageOne = false;
    vi.stubGlobal('fetch', async (request: Request) => {
      const url = new URL(request.url);
      const page = Number(url.searchParams.get('page'));
      const size = Number(url.searchParams.get('pagesize'));
      const ids =
        page === 1 && refetchPageOne
          ? ['x', 'y']
          : [
              ['a', 'b'],
              ['c', 'd'],
              ['e', 'f'],
            ][page]!;
      return Response.json({
        patterns: ids.map((id) => ({ id })),
        page,
        pageSize: size,
        totalCount: 6,
      });
    });

    const list = designsApi.endpoints.getUserDesigns;
    const subscribe = (page: typeof args) => store.dispatch(list.initiate(page));
    const requests: ReturnType<typeof subscribe>[] = [];
    for (const page of pages) {
      const request = subscribe(page);
      await request;
      requests.push(request);
    }
    expect(idsFor(store, args)).toEqual(['a', 'b', 'c', 'd', 'e', 'f']);

    refetchPageOne = true;
    await requests[1]!.refetch().unwrap();
    expect(idsFor(store, args)).toEqual(['a', 'b', 'x', 'y', 'e', 'f']);

    requests.forEach((request) => request.unsubscribe());
  });

  it.each([
    {
      name: 'overlapping prefix',
      size: 2,
      incoming: ['b', 'c'],
      expected: ['a', 'b', 'c', 'e', 'f'],
    },
    {
      name: 'zero response page size',
      size: 0,
      incoming: ['x', 'y'],
      expected: ['a', 'b', 'x', 'y', 'e', 'f'],
    },
  ])('merges an intermediate refetch with $name', async ({ size, incoming, expected }) => {
    const { store } = setup();
    const args = { ...widgetArgs, pagesize: 2 };
    const list = designsApi.endpoints.getUserDesigns;
    const rows = [
      ['a', 'b'],
      ['c', 'd'],
      ['e', 'f'],
    ];
    let replay = false;
    vi.stubGlobal('fetch', async (request: Request) => {
      const page = Number(new URL(request.url).searchParams.get('page'));
      const ids = replay && page === 1 ? incoming : rows[page]!;
      return Response.json({
        patterns: ids.map((id) => ({ id })),
        page,
        pageSize: replay ? size : 2,
        totalCount: 6,
      });
    });
    for (const page of [0, 1, 2]) {
      await store.dispatch(list.initiate({ ...args, page }, { subscribe: false })).unwrap();
    }
    replay = true;
    await store
      .dispatch(list.initiate({ ...args, page: 1 }, { subscribe: false, forceRefetch: true }))
      .unwrap();
    expect(idsFor(store, args)).toEqual(expected);
    expect(list.select(args)(store.getState()).data).toMatchObject({ page: 2, pageSize: 2 });
  });

  it.each([4, 1])(
    'stops rebuilding pages when a later response reduces the total to %i',
    async (total) => {
      const { store } = setup();
      const args = { ...widgetArgs, pagesize: 2 };
      const list = designsApi.endpoints.getUserDesigns;
      const ids = ['a', 'b', 'c', 'd', 'e', 'f', 'g'];
      const refreshed: number[] = [];
      let deleted = false;
      vi.stubGlobal('fetch', async (request: Request) => {
        if (request.method === 'DELETE') {
          deleted = true;
          return Response.json({});
        }
        const page = Number(new URL(request.url).searchParams.get('page'));
        // After deleting g, another client removes rows before page 1 returns.
        if (deleted) refreshed.push(page);
        const totalCount = deleted ? (page === 0 ? 6 : total) : ids.length;
        const start = page * args.pagesize;
        const patterns = ids
          .slice(0, totalCount)
          .slice(start, start + args.pagesize)
          .map((id) => ({ id }));
        return Response.json({ patterns, page, pageSize: args.pagesize, totalCount });
      });
      for (const page of [0, 1, 2]) {
        await store.dispatch(list.initiate({ ...args, page }, { subscribe: false })).unwrap();
      }

      await store.dispatch(designsApi.endpoints.deletePatternFile.initiate({ id: 'g' })).unwrap();
      expect(refreshed).toEqual([0, 1]);
      expect(idsFor(store, args)).toEqual(ids.slice(0, total));
      expect(list.select(args)(store.getState()).data).toMatchObject({
        page: total === 4 ? 1 : 0,
        totalCount: total,
      });
    },
  );

  it.each([
    { status: 200, expected: ['a', 'c', 'd'] },
    { status: 403, expected: ['a', 'b', 'c', 'd'] },
  ])(
    'updates a paged subscriber without a page reset after DELETE returns $status',
    async ({ status, expected }) => {
      const { store } = setup();
      const args = { ...widgetArgs, pagesize: 2 };
      const list = designsApi.endpoints.getUserDesigns;
      vi.stubGlobal('fetch', async (request: Request) => {
        if (request.method === 'DELETE') return Response.json({}, { status });
        const page = Number(new URL(request.url).searchParams.get('page'));
        const ids = page === 0 ? ['a', 'b'] : ['c', 'd'];
        return Response.json({
          patterns: ids.map((id) => ({ id })),
          page,
          pageSize: 2,
          totalCount: 4,
        });
      });
      await store.dispatch(list.initiate(args, { subscribe: false })).unwrap();
      const active = store.dispatch(list.initiate({ ...args, page: 1 }));
      await active.unwrap();
      await store.dispatch(designsApi.endpoints.deletePatternFile.initiate({ id: 'b' }));
      expect(idsFor(store, args)).toEqual(expected);
      expect(list.select(args)(store.getState()).data?.totalCount).toBe(expected.length);
      active.unsubscribe();
    },
  );

  it('drops overlapping stale tail rows and trims the cache to the new total', async () => {
    const { store } = setup();
    const args = { ...widgetArgs, pagesize: 2 };
    const pages = [0, 1, 2].map((page) => ({ ...args, page }));
    let refetchPageOne = false;
    vi.stubGlobal('fetch', async (request: Request) => {
      const url = new URL(request.url);
      const page = Number(url.searchParams.get('page'));
      const size = Number(url.searchParams.get('pagesize'));
      const ids =
        page === 1 && refetchPageOne
          ? ['d', 'e']
          : [
              ['a', 'b'],
              ['c', 'd'],
              ['e', 'f'],
            ][page]!;
      return Response.json({
        patterns: ids.map((id) => ({ id })),
        page,
        pageSize: size,
        totalCount: refetchPageOne ? 5 : 6,
      });
    });

    const list = designsApi.endpoints.getUserDesigns;
    const subscribe = (page: typeof args) => store.dispatch(list.initiate(page));
    const requests: ReturnType<typeof subscribe>[] = [];
    for (const page of pages) {
      const request = subscribe(page);
      await request;
      requests.push(request);
    }
    refetchPageOne = true;

    await requests[1]!.refetch().unwrap();
    expect(idsFor(store, args)).toEqual(['a', 'b', 'd', 'e', 'f']);
    expect(list.select(args)(store.getState()).data?.totalCount).toBe(5);

    requests.forEach((request) => request.unsubscribe());
  });

  it('preserves the highest loaded page on refetch and clamps it when totals shrink', async () => {
    const { store } = setup();
    const args = { ...widgetArgs, pagesize: 10 };
    const pages = [0, 1, 2].map((page) => ({ ...args, page }));
    let totalCount = 25;
    vi.stubGlobal('fetch', async (request: Request) => {
      const url = new URL(request.url);
      const page = Number(url.searchParams.get('page'));
      const size = Number(url.searchParams.get('pagesize'));
      const ids = Array.from({ length: totalCount }, (_, index) => `design-${index}`).slice(
        page * size,
        (page + 1) * size,
      );
      return Response.json({
        patterns: ids.map((id) => ({ id })),
        page,
        pageSize: size,
        totalCount,
      });
    });

    const list = designsApi.endpoints.getUserDesigns;
    const subscribe = (page: typeof args) => store.dispatch(list.initiate(page));
    const requests: ReturnType<typeof subscribe>[] = [];
    for (const page of pages) {
      const request = subscribe(page);
      await request;
      requests.push(request);
    }

    await requests[1]!.refetch().unwrap();
    const afterRefetch = list.select(args)(store.getState()).data;
    expect(afterRefetch?.page).toBe(2);
    expect(afterRefetch?.totalCount! > args.pagesize * (afterRefetch!.page + 1)).toBe(false);

    totalCount = 15;
    await requests[1]!.refetch().unwrap();
    const afterShrink = list.select(args)(store.getState()).data;
    expect(afterShrink?.page).toBe(1);
    expect(afterShrink?.patterns).toHaveLength(15);
    expect(afterShrink?.totalCount! > args.pagesize * (afterShrink!.page + 1)).toBe(false);

    requests.forEach((request) => request.unsubscribe());
  });

  it.each(['a', 'c'])(
    'refreshes from page zero after deleting %s with two pages loaded',
    async (id) => {
      const { store } = setup();
      const args = { ...widgetArgs, pagesize: 2 };
      const next = { ...args, page: 1 };
      const pages: number[] = [];
      let ids = ['a', 'b', 'c', 'd'];
      vi.stubGlobal('fetch', async (request: Request) => {
        const url = new URL(request.url);
        if (request.method === 'DELETE') {
          ids = ids.filter((key) => url.pathname !== `/api/pattern/${key}`);
          return Response.json({});
        }
        const page = Number(url.searchParams.get('page'));
        const size = Number(url.searchParams.get('pagesize'));
        if (size === args.pagesize) pages.push(page);
        const patterns = ids.slice(page * size, (page + 1) * size).map((key) => ({ id: key }));
        return Response.json({ patterns, page, pageSize: size, totalCount: ids.length });
      });

      const list = designsApi.endpoints.getUserDesigns;
      const widget = store.dispatch(list.initiate(widgetArgs));
      await widget;
      const first = store.dispatch(list.initiate(args));
      await first;
      first.unsubscribe();
      const second = store.dispatch(list.initiate(next));
      await second;
      expect(idsFor(store, args)).toEqual(['a', 'b', 'c', 'd']);

      await store.dispatch(designsApi.endpoints.deletePatternFile.initiate({ id })).unwrap();
      // The switcher resets its page after the mutation resolves.
      second.unsubscribe();
      const reset = store.dispatch(list.initiate(args));
      await reset;
      await Promise.all(store.dispatch(designsApi.util.getRunningQueriesThunk()));
      expect(pages).toEqual([0, 1, 0]);
      expect(idsFor(store, args)).toEqual(ids.slice(0, 2));
      expect(idsFor(store, widgetArgs)).toEqual(ids);
      reset.unsubscribe();

      const more = store.dispatch(list.initiate(next));
      await more;
      expect(idsFor(store, args)).toEqual(ids);
      expect(list.select(args)(store.getState()).data?.totalCount).toBe(3);

      // Replaying the last page must replace the existing rows at its offset.
      await more.refetch().unwrap();
      expect(idsFor(store, args)).toEqual(ids);
      more.unsubscribe();
      widget.unsubscribe();
    },
  );
});

describe('deletePatternFile pagination reconciliation', () => {
  const args = { ...widgetArgs, pagesize: 2 };
  const list = designsApi.endpoints.getUserDesigns;
  const remove = designsApi.endpoints.deletePatternFile;

  const setupLists = () => {
    const { store } = setup();
    let ids = ['a', 'b', 'c', 'd', 'e', 'f', 'g'];
    const unrelated = ['w', 'x', 'y', 'z', 'zz'];
    const fetchPage = (request: Request) => {
      const url = new URL(request.url);
      const page = Number(url.searchParams.get('page'));
      const pageSize = Number(url.searchParams.get('pagesize'));
      const rows = url.searchParams.get('search') ? unrelated : ids;
      return Response.json({
        patterns: rows.slice(page * pageSize, (page + 1) * pageSize).map((id) => ({ id })),
        page,
        pageSize,
        totalCount: rows.length,
      });
    };
    const fetchDesigns = async (request: Request) => {
      if (request.method === 'DELETE') {
        ids = ids.filter((id) => !request.url.endsWith('/' + id));
        return Response.json({});
      }
      return fetchPage(request);
    };
    vi.stubGlobal('fetch', fetchDesigns);

    const load = (page: number, filters = args) =>
      store.dispatch(list.initiate({ ...filters, page }));
    const data = (filters = args) => list.select(filters)(store.getState()).data;
    const deleteDesign = (id: string) => store.dispatch(remove.initiate({ id })).unwrap();
    const settle = async () => {
      await Promise.all(store.dispatch(designsApi.util.getRunningQueriesThunk()));
    };

    return { store, load, data, deleteDesign, settle, fetchPage, fetchDesigns };
  };

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('refreshes the total for a deleted design outside the loaded range without changing an unrelated total', async () => {
    const { load, data, deleteDesign, settle } = setupLists();
    const otherFilter = { ...args, search: 'unrelated' };
    const first = load(0);
    await first.unwrap();
    first.unsubscribe();
    const active = load(1);
    await active.unwrap();
    const otherFirst = load(0, otherFilter);
    await otherFirst.unwrap();
    otherFirst.unsubscribe();
    const otherActive = load(1, otherFilter);
    await otherActive.unwrap();

    await deleteDesign('f');
    await settle();

    expect(data()?.totalCount).toBe(6);
    expect(data(otherFilter)?.totalCount).toBe(5);
    active.unsubscribe();
    otherActive.unsubscribe();
  });

  it.each(['b', 'd'])('fills the loaded boundary after deleting %s without a reset', async (id) => {
    const { store, load, data, deleteDesign, settle } = setupLists();
    const first = load(0);
    await first.unwrap();
    first.unsubscribe();
    const active = load(1);
    await active.unwrap();

    await deleteDesign(id);
    await settle();
    const next = load(2);
    await next.unwrap();

    expect(idsFor(store, args)).toEqual(
      ['a', 'b', 'c', 'd', 'e', 'f', 'g'].filter((key) => key !== id),
    );
    expect(data()).toMatchObject({ page: 2, pageSize: 2, totalCount: 6 });
    active.unsubscribe();
    next.unsubscribe();
  });

  it('discards a pre-delete page response even when it arrives after the delete succeeds', async () => {
    const { store, load, data, deleteDesign, settle, fetchPage, fetchDesigns } = setupLists();
    const first = load(0);
    await first.unwrap();
    first.unsubscribe();
    const second = load(1);
    await second.unwrap();
    second.unsubscribe();
    const active = load(2);
    await active.unwrap();

    const requested = Promise.withResolvers<void>();
    const release = Promise.withResolvers<void>();
    let held = false;
    vi.stubGlobal('fetch', async (request: Request) => {
      if (request.method === 'GET' && !held) {
        held = true;
        const stale = fetchPage(request);
        requested.resolve();
        await release.promise;
        return stale;
      }
      return fetchDesigns(request);
    });

    const preDelete = active.refetch();
    await requested.promise;
    try {
      await deleteDesign('e');
    } finally {
      release.resolve();
    }
    const snapshots: { ids?: string[]; total?: number }[] = [];
    const unsubscribe = store.subscribe(() => {
      snapshots.push({ ids: idsFor(store, args), total: data()?.totalCount });
    });
    await preDelete;
    await settle();
    unsubscribe();

    expect(idsFor(store, args)).toEqual(['a', 'b', 'c', 'd', 'f', 'g']);
    expect(data()).toMatchObject({ page: 2, pageSize: 2, totalCount: 6 });
    expect(snapshots.every(({ ids, total }) => !ids?.includes('e') && total === 6)).toBe(true);
    active.unsubscribe();
  });

  it('allows a page-zero reset immediately after repairing a partial list', async () => {
    const { store, load, data, deleteDesign } = setupLists();
    const first = load(0);
    await first.unwrap();
    first.unsubscribe();
    const active = load(1);
    await active.unwrap();

    await deleteDesign('b');
    active.unsubscribe();
    const reset = load(0);
    await reset.unwrap();

    expect(idsFor(store, args)).toEqual(['a', 'c']);
    expect(data()).toMatchObject({ page: 0, totalCount: 6 });
    reset.unsubscribe();
  });

  it('restarts a repair when another delete succeeds during the first repair', async () => {
    const { store, load, data, deleteDesign, fetchPage, fetchDesigns } = setupLists();
    const first = load(0);
    await first.unwrap();
    first.unsubscribe();
    const active = load(1);
    await active.unwrap();

    const requested = Promise.withResolvers<void>();
    const release = Promise.withResolvers<void>();
    let held = false;
    vi.stubGlobal('fetch', async (request: Request) => {
      if (request.method === 'GET' && !held) {
        held = true;
        const stale = fetchPage(request);
        requested.resolve();
        await release.promise;
        return stale;
      }
      return fetchDesigns(request);
    });

    const firstDelete = deleteDesign('a');
    try {
      await requested.promise;
      await Promise.all([firstDelete, deleteDesign('e')]);
    } finally {
      release.resolve();
    }

    expect(idsFor(store, args)).toEqual(['b', 'c', 'd', 'f']);
    expect(data()).toMatchObject({ page: 1, totalCount: 5 });
    active.unsubscribe();
  });
});
