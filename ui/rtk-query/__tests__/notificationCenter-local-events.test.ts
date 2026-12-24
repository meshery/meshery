import { configureStore } from '@reduxjs/toolkit';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

vi.hoisted(() => {
  process.env.RTK_MESHERY_ENDPOINT_PREFIX ??= 'http://localhost';
});

import { notificationCenterApi } from '../notificationCenter';
import { rtkErrorMiddleware } from '../../store/middleware/rtkErrorMiddleware';
import eventsReducer, {
  pushEvent,
  selectEvents,
  selectIsEventVisible,
} from '../../store/slices/events';
import { createLocalEventId } from '../../utils/localEvents';

const SERVER_ID = '3f0c4a0e-3f5b-4c43-9a55-0d6d1c0f0001';
const { deleteEvent, deleteEvents, getEventsSummary, updateEvents, updateStatus } =
  notificationCenterApi.endpoints as any;

describe('notificationCenter – events that exist only in the browser', () => {
  let store: any;
  let localId: string;
  let requests: { method: string; path: string; body: any }[];
  let responseStatus: number;

  const visibleIds = () =>
    selectEvents(store.getState())
      .map(({ id }) => id)
      .filter((id) => selectIsEventVisible(store.getState(), id));
  const statusOf = (id: string) => store.getState().events.entities[id].status;

  beforeEach(() => {
    requests = [];
    responseStatus = 200;
    vi.spyOn(console, 'error').mockImplementation(() => {});
    vi.stubGlobal(
      'fetch',
      vi.fn(async (request: Request) => {
        const body = await request.clone().text();
        requests.push({
          method: request.method,
          path: new URL(request.url).pathname,
          body: body ? JSON.parse(body) : null,
        });
        return new Response('{}', { status: responseStatus });
      }),
    );
    store = configureStore({
      reducer: {
        [notificationCenterApi.reducerPath]: notificationCenterApi.reducer,
        events: eventsReducer,
      },
      middleware: (getDefault) =>
        getDefault().concat(notificationCenterApi.middleware, rtkErrorMiddleware),
    });
    localId = createLocalEventId();
    store.dispatch(pushEvent({ id: localId, severity: 'error', description: 'Unable to load' }));
    store.dispatch(pushEvent({ id: SERVER_ID, severity: 'error', description: 'Server event' }));
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it('deletes a local event without a request', async () => {
    await store.dispatch(deleteEvent.initiate({ id: localId }));

    expect(requests).toEqual([]);
    expect(visibleIds()).toEqual([SERVER_ID]);
  });

  it('changes the status of a local event without a request', async () => {
    await store.dispatch(updateStatus.initiate({ id: localId, status: 'read' }));

    expect(requests).toEqual([]);
    expect(statusOf(localId)).toBe('read');
  });

  it('sends only server ids in a bulk delete and removes both kinds', async () => {
    await store.dispatch(deleteEvents.initiate({ ids: [localId, SERVER_ID] }));

    expect(requests).toEqual([
      { method: 'DELETE', path: '/api/system/events/bulk', body: { ids: [SERVER_ID] } },
    ]);
    expect(visibleIds()).toEqual([]);
  });

  it('sends only server ids in a bulk status change and updates both kinds', async () => {
    await store.dispatch(
      updateEvents.initiate({ ids: [localId, SERVER_ID], updatedFields: { status: 'read' } }),
    );

    expect(requests).toEqual([
      {
        method: 'PUT',
        path: '/api/system/events/status/bulk',
        body: { ids: [SERVER_ID], status: 'read' },
      },
    ]);
    expect([statusOf(localId), statusOf(SERVER_ID)]).toEqual(['read', 'read']);
  });

  it('sends no bulk request when every selected event is local', async () => {
    await store.dispatch(
      updateEvents.initiate({ ids: [localId], updatedFields: { status: 'read' } }),
    );
    expect(statusOf(localId)).toBe('read');
    await store.dispatch(deleteEvents.initiate({ ids: [localId] }));

    expect(requests).toEqual([]);
    expect(visibleIds()).toEqual([SERVER_ID]);
  });

  it('refetches the summary only when a server event changes', async () => {
    const summary = store.dispatch(getEventsSummary.initiate({ status: 'unread' }));
    await summary;
    requests.length = 0;

    await store.dispatch(updateStatus.initiate({ id: localId, status: 'read' }));
    await store.dispatch(
      updateEvents.initiate({ ids: [localId], updatedFields: { status: 'unread' } }),
    );
    await store.dispatch(deleteEvents.initiate({ ids: [localId] }));
    await store.dispatch(deleteEvent.initiate({ id: localId }));
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(requests).toEqual([]);

    await store.dispatch(deleteEvents.initiate({ ids: [localId, SERVER_ID] }));
    await vi.waitFor(() => expect(requests.map(({ method }) => method)).toEqual(['DELETE', 'GET']));
    summary.unsubscribe();
  });

  it('still asks the server for its own events and keeps them when it refuses', async () => {
    responseStatus = 500;

    await store.dispatch(deleteEvent.initiate({ id: SERVER_ID }));

    expect(requests).toEqual([
      { method: 'DELETE', path: `/api/system/events/${SERVER_ID}`, body: null },
    ]);
    expect(visibleIds()).toContain(SERVER_ID);
  });

  it('still changes local events when the server refuses a mixed bulk request', async () => {
    responseStatus = 500;
    const serverStatus = statusOf(SERVER_ID);

    await store.dispatch(
      updateEvents.initiate({ ids: [localId, SERVER_ID], updatedFields: { status: 'read' } }),
    );
    expect([statusOf(localId), statusOf(SERVER_ID)]).toEqual(['read', serverStatus]);

    await store.dispatch(deleteEvents.initiate({ ids: [localId, SERVER_ID] }));
    expect(visibleIds()).not.toContain(localId);
    expect(visibleIds()).toContain(SERVER_ID);
  });
});
