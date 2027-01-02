import React from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, renderHook, waitFor } from '@testing-library/react';
import { configureStore } from '@reduxjs/toolkit';
import { Provider } from 'react-redux';

vi.hoisted(() => {
  process.env.RTK_MESHERY_ENDPOINT_PREFIX = 'http://localhost';
});

import { api } from '../../../rtk-query/index';
import { notificationCenterApi } from '../../../rtk-query/notificationCenter';
import eventsReducer, { loadEvents, selectEvents } from '../../../store/slices/events';
import {
  MAX_PAGES,
  deleteAllNotifications,
  fetchAfterPendingRead,
  useDeleteAllNotifications,
  useIsDeletingAllNotifications,
} from './deleteAllNotifications';

const makeIds = (count: number, prefix = 'n') =>
  Array.from({ length: count }, (_, i) => `${prefix}${i + 1}`);

const pageOf = (ids: string[], page: number, pageSize = 15) => ({
  events: ids.slice(page * pageSize, (page + 1) * pageSize).map((id) => ({ id, status: 'unread' })),
  totalCount: ids.length,
});

describe('deleteAllNotifications', () => {
  it('keeps each id once when a new notification shifts rows onto the next page', async () => {
    let ids = makeIds(20);
    const fetchPage = async (page: number) => {
      const response = pageOf(ids, page);
      ids = page === 0 ? ['fresh', ...ids] : ids;
      return response;
    };
    const deleteIds = vi.fn(async (_ids: string[]) => null);

    await deleteAllNotifications(fetchPage, deleteIds);

    expect(deleteIds.mock.calls.map(([chunk]) => [...chunk].sort())).toEqual([makeIds(20).sort()]);
  });

  it('Clear all notifications: deletes exactly 15 * MAX_PAGES notifications when the reported total stays the same', async () => {
    const ids = makeIds(15 * MAX_PAGES);
    const fetchPage = vi.fn(async (page: number) => pageOf(ids, page));
    const deleteIds = vi.fn(async (_ids: string[]) => null);

    await deleteAllNotifications(fetchPage, deleteIds);

    expect(fetchPage).toHaveBeenCalledTimes(MAX_PAGES);
    expect(deleteIds.mock.calls.flatMap(([chunk]) => chunk)).toHaveLength(15 * MAX_PAGES);
  });

  it.each([
    { reported: 'the reported total drops', staleTotal: false },
    { reported: 'the reported total stays stale', staleTotal: true },
  ])(
    'Clear all notifications: deletes nothing when another tab removes a listed notification and $reported',
    async ({ staleTotal }) => {
      let ids = makeIds(40);
      const seen: string[] = [];
      const fetchPage = async (page: number) => {
        const response = { ...pageOf(ids, page), ...(staleTotal && { totalCount: 40 }) };
        seen.push(...response.events.map(({ id }) => id));
        ids = page === 0 ? ids.filter((id) => id !== 'n1') : ids;
        return response;
      };
      const deleteIds = vi.fn(async () => null);

      await expect(deleteAllNotifications(fetchPage, deleteIds)).rejects.toMatchObject({
        stage: 'incomplete',
      });
      expect(seen).not.toContain('n16');
      expect(deleteIds).not.toHaveBeenCalled();
    },
  );

  const fullPage = (page: number) => makeIds(15, `p${page}-`).map((id) => ({ id }));
  it.each([
    { when: 'there are more notifications than the page bound', totalCount: 15 * MAX_PAGES + 1 },
    { when: 'pages stay full past the reported total', totalCount: 30 },
    { when: 'the server repeats the same full page', totalCount: undefined, repeat: true },
  ])('deletes nothing when $when', async ({ totalCount, repeat }) => {
    const fetchPage = vi.fn(async (page: number) => ({
      events: fullPage(repeat ? 0 : page),
      totalCount,
    }));
    const deleteIds = vi.fn(async () => null);

    await expect(deleteAllNotifications(fetchPage, deleteIds)).rejects.toMatchObject({
      stage: 'incomplete',
      message: 'Clear all notifications: listing incomplete. No notifications were deleted.',
    });
    expect(deleteIds).not.toHaveBeenCalled();
    expect(fetchPage.mock.calls.length).toBeLessThanOrEqual(MAX_PAGES);
  });
});

describe('useDeleteAllNotifications with the real store', () => {
  let serverIds: string[];
  let requests: string[];
  let fail: { get?: number; delete?: number };
  let gate: Promise<void> | undefined;
  let unreadGate: Promise<void> | undefined;
  let allGate: Promise<void> | undefined;

  const respond = (status: number, body?: unknown) =>
    new Response(body === undefined ? '' : JSON.stringify(body), { status });

  beforeEach(() => {
    serverIds = makeIds(40);
    requests = [];
    fail = {};
    gate = undefined;
    unreadGate = undefined;
    allGate = undefined;
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input: any) => {
      const request = input as Request;
      const params = new URL(request.url).searchParams;
      if (request.method === 'GET') {
        const page = Number(params.get('page'));
        requests.push(`GET ${page} ${params.get('status') ?? 'all'}`);
        await gate;
        const rows = pageOf(serverIds, page, Number(params.get('pagesize')));
        if (params.get('status') === 'unread') await unreadGate;
        if (!params.has('status')) await allGate;
        if (fail.get === page) return respond(500, {});
        return respond(200, rows);
      }
      const { ids } = JSON.parse(await request.text());
      requests.push(`DELETE ${ids.length}`);
      if (fail.delete === requests.filter((r) => r.startsWith('DELETE')).length) {
        return respond(500, {});
      }
      serverIds = serverIds.filter((id) => !ids.includes(id));
      return respond(200);
    });
  });

  afterEach(() => vi.restoreAllMocks());

  const setup = async () => {
    const store = configureStore({
      reducer: { events: eventsReducer, [api.reducerPath]: api.reducer },
      middleware: (getDefault) =>
        getDefault({ serializableCheck: false, immutableCheck: false }).concat(api.middleware),
    });
    const { getEvents } = notificationCenterApi.endpoints;
    const fetchEvents = fetchAfterPendingRead(store, (args: any) =>
      store.dispatch(getEvents.initiate(args, { forceRefetch: true })),
    );
    const reload = vi.fn(() =>
      store.dispatch(loadEvents(fetchEvents, 0, { status: 'unread' }) as any),
    );
    await reload();
    reload.mockClear();
    requests = [];
    const wrapper = ({ children }: any) => <Provider store={store}>{children}</Provider>;
    const mount = () => renderHook(() => useDeleteAllNotifications(reload), { wrapper });
    return { store, reload, mount, fetchEvents, hook: mount() };
  };

  it('deletes notifications beyond the loaded page, listing them all first', async () => {
    const { store, reload, hook } = await setup();

    act(() => hook.result.current.deleteAll());

    await waitFor(() => expect(selectEvents(store.getState())).toEqual([]));
    expect(reload).toHaveBeenCalledTimes(1);
    expect(hook.result.current).toMatchObject({ error: null, isPending: false });
    expect(requests.slice(0, 4)).toEqual(['GET 0 all', 'GET 1 all', 'GET 2 all', 'DELETE 40']);
  });

  it.each([
    {
      failure: 'listing',
      fail: { get: 1 },
      message: /No notifications were deleted/,
      kept: 150,
      reloads: 0,
    },
    { failure: 'a delete', fail: { delete: 2 }, message: /100 of 150/, kept: 50, reloads: 1 },
  ])('reports $failure failing, shows what the server kept and retries', async (scenario) => {
    serverIds = makeIds(150);
    fail = scenario.fail;
    const { store, reload, hook } = await setup();

    act(() => hook.result.current.deleteAll());

    await waitFor(() => expect(hook.result.current.error?.message).toMatch(scenario.message));
    expect(serverIds).toHaveLength(scenario.kept);
    expect(reload).toHaveBeenCalledTimes(scenario.reloads);

    fail = {};
    act(() => hook.result.current.deleteAll());

    await waitFor(() => expect(selectEvents(store.getState())).toEqual([]));
    expect(hook.result.current.error).toBeNull();
    expect(serverIds).toEqual([]);
  });

  it('Clear all notifications: reports the shared run as pending to a hook mounted after it started', async () => {
    const { hook } = await setup();
    let release = () => {};
    gate = new Promise((resolve) => (release = resolve));

    act(() => hook.result.current.deleteAll());
    hook.unmount();
    const remounted = renderHook(() => useIsDeletingAllNotifications());
    expect(remounted.result.current).toBe(true);
    release();

    await waitFor(() => expect(remounted.result.current).toBe(false));
  });

  it('runs once across a closed and reopened drawer and reloads only the open one', async () => {
    const { reload, mount, hook } = await setup();
    let release = () => {};
    gate = new Promise((resolve) => (release = resolve));

    act(() => hook.result.current.deleteAll());
    hook.unmount();
    const reopened = mount();
    expect(reopened.result.current.isPending).toBe(true);
    act(() => reopened.result.current.deleteAll());
    release();

    await waitFor(() => expect(reopened.result.current.isPending).toBe(false));
    expect(requests.filter((r) => r === 'GET 0 all')).toHaveLength(1);
    expect(serverIds).toEqual([]);
    expect(reload).toHaveBeenCalledTimes(1);
  });

  it('Clear all notifications: fetchAfterPendingRead', async () => {
    const { store, hook, fetchEvents } = await setup();
    let release = () => {};
    allGate = new Promise((resolve) => (release = resolve));
    const older = store.dispatch(loadEvents(fetchEvents, 0, {}) as any);
    await waitFor(() => expect(requests).toEqual(['GET 0 all']));
    serverIds = ['fresh', ...serverIds];

    act(() => hook.result.current.deleteAll());
    allGate = undefined;
    release();
    await older;

    await waitFor(() => expect(hook.result.current.isPending).toBe(false));
    expect(hook.result.current.error).toBeNull();
    expect(serverIds).toEqual([]);
  });

  it.each([
    { result: 'every delete succeeding', fail: {}, shown: [] as string[], switchTo: undefined },
    { result: 'a delete failing', fail: { delete: 2 }, shown: makeIds(150).slice(100, 115) },
    { result: 'the filter changing meanwhile', fail: {}, shown: [], switchTo: { status: 'read' } },
  ])(
    'Clear all notifications: reloads the view from a read sent after the last delete, with $result',
    async ({ fail: failures, shown, switchTo }) => {
      serverIds = makeIds(150);
      const { store, reload, hook, fetchEvents } = await setup();
      let release = () => {};
      unreadGate = new Promise((resolve) => (release = resolve));
      const older = store.dispatch(loadEvents(fetchEvents, 0, { status: 'unread' }) as any);
      await waitFor(() => expect(requests).toEqual(['GET 0 unread']));
      fail = failures;

      act(() => hook.result.current.deleteAll());
      await waitFor(() => expect(reload).toHaveBeenCalledTimes(1));
      unreadGate = undefined;
      if (switchTo) store.dispatch(loadEvents(fetchEvents, 0, switchTo) as any);
      release();
      await older;
      await reload.mock.results[0]!.value;

      await waitFor(() =>
        expect(selectEvents(store.getState()).map(({ id }: any) => id)).toEqual(shown),
      );
      const lastDelete = requests.findLastIndex((r) => r.startsWith('DELETE'));
      expect(requests.slice(lastDelete + 1)).toContain('GET 0 unread');
      expect(store.getState().events.current_view.filters).toEqual(
        switchTo ?? { status: 'unread' },
      );
    },
  );
});
