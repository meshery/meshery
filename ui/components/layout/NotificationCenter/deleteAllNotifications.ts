import { useEffect, useRef, useSyncExternalStore } from 'react';
import { useDispatch, useStore } from 'react-redux';
import { notificationCenterApi } from '../../../rtk-query/notificationCenter';

const DELETE_CHUNK_SIZE = 100;
export const MAX_PAGES = 1000;

type NotificationPage = { events?: { id: string }[] | null; totalCount?: number };

export class DeleteAllNotificationsError extends Error {
  constructor(
    readonly stage: 'collect' | 'incomplete' | 'delete',
    readonly deleted = 0,
    readonly total = 0,
    readonly reason?: unknown,
  ) {
    super(
      stage === 'collect'
        ? 'Failed to fetch notifications. No notifications were deleted.'
        : stage === 'incomplete'
          ? 'Clear all notifications: listing incomplete. No notifications were deleted.'
          : `Failed to delete notifications: ${deleted} of ${total} were deleted.`,
    );
  }
}

const collectNotificationIds = async (fetchPage: (page: number) => Promise<NotificationPage>) => {
  const ids = new Set<string>();
  const incomplete = new DeleteAllNotificationsError('incomplete');
  let pageSize = 0;
  let total: number | undefined;
  let reported: number | undefined;
  let maxPages = MAX_PAGES;
  for (let page = 0; page < maxPages; page++) {
    const response = await fetchPage(page).catch((error) => {
      throw new DeleteAllNotificationsError('collect', 0, 0, error);
    });
    const events = response?.events || [];
    const known = ids.size;
    events.forEach((event) => ids.add(event.id));
    reported = typeof response?.totalCount === 'number' ? response.totalCount : undefined;
    if (page === 0) {
      pageSize = events.length;
      total = reported;
      if (pageSize > 0 && total !== undefined) {
        maxPages = Math.min(MAX_PAGES, Math.ceil(total / pageSize) + 1);
      }
    } else if (total !== undefined && (reported === undefined || reported < total)) {
      throw incomplete;
    }
    if (events.length < pageSize || events.length === 0) {
      if (total !== undefined && ids.size < total) throw incomplete;
      return [...ids];
    }
    if (ids.size === known) throw incomplete;
  }
  if (total !== undefined && ids.size === total && reported === total) return [...ids];
  throw incomplete;
};

export const deleteAllNotifications = async (
  fetchPage: (page: number) => Promise<NotificationPage>,
  deleteIds: (ids: string[]) => Promise<unknown>,
) => {
  const ids = await collectNotificationIds(fetchPage);
  for (let start = 0; start < ids.length; start += DELETE_CHUNK_SIZE) {
    await deleteIds(ids.slice(start, start + DELETE_CHUNK_SIZE)).catch((error) => {
      throw new DeleteAllNotificationsError('delete', start, ids.length, error);
    });
  }
};

type RunError = Error & { stage?: DeleteAllNotificationsError['stage'] };
type RunState = { isPending: boolean; outcome?: { error: RunError | null; changed: boolean } };
let runState: RunState = { isPending: false };
const listeners = new Set<() => void>();
const setRunState = (next: RunState) => {
  runState = next;
  listeners.forEach((listener) => listener());
};
const subscribe = (listener: () => void) => {
  listeners.add(listener);
  return () => listeners.delete(listener);
};
const getRunState = () => runState;
const { getEvents, deleteEvents } = notificationCenterApi.endpoints;
const useRunState = () => useSyncExternalStore(subscribe, getRunState, getRunState);

type EventsStore = { getState: () => any; subscribe: (listener: () => void) => () => void };
type EventsRequest = PromiseLike<{ requestId?: string }> & { requestId: string };

export const fetchAfterPendingRead =
  <T, R extends EventsRequest>(store: EventsStore, fetch: (args: T) => R) =>
  async (args: T) => {
    const selectRead = getEvents.select(args as any);
    const isPending = () => selectRead(store.getState()).status === 'pending';
    for (;;) {
      await new Promise<void>((resolve) => {
        const finish = () => {
          if (isPending()) return;
          unsubscribe();
          resolve();
        };
        const unsubscribe = store.subscribe(finish);
        finish();
      });
      const request = fetch(args);
      const result = await request;
      if (result.requestId === request.requestId) return result;
    }
  };

export const useIsDeletingAllNotifications = () => useRunState().isPending;

export const useDeleteAllNotifications = (onSettled: () => void) => {
  const dispatch = useDispatch();
  const store = useStore();
  const { isPending, outcome } = useRunState();
  const outcomeOnMount = useRef(outcome);
  const isNew = outcome !== outcomeOnMount.current;

  useEffect(() => {
    if (isNew && outcome?.changed) onSettled();
  }, [outcome]);

  const deleteAll = () => {
    if (runState.isPending) return;
    setRunState({ ...runState, isPending: true });
    const fetchEvents = fetchAfterPendingRead(store, (args: { page: number; filters: object }) =>
      dispatch(getEvents.initiate(args, { subscribe: false, forceRefetch: true })),
    );
    const fetchPage = (page: number) =>
      fetchEvents({ page, filters: {} }).then((result) => {
        if (result.isError) throw result.error;
        return result.data;
      });
    const deleteIds = (ids: string[]) => {
      const request = dispatch(deleteEvents.initiate({ ids }));
      return request.unwrap().finally(request.reset);
    };
    deleteAllNotifications(fetchPage, deleteIds).then(
      () => setRunState({ isPending: false, outcome: { error: null, changed: true } }),
      (error) => {
        console.error(error?.reason ?? error);
        setRunState({ isPending: false, outcome: { error, changed: error?.stage === 'delete' } });
      },
    );
  };

  return { deleteAll, isPending, error: isNew ? (outcome?.error ?? null) : null };
};
