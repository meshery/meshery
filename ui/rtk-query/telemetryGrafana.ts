import { createReducer, isAnyOf } from '@reduxjs/toolkit';
import { api, mesheryApiPath } from './index';
import type { PinnedBoard } from '@/components/telemetry/dashboards/types';

/**
 * RTK Query slice for the clean, connection-driven Grafana telemetry API
 * (backend routes under /api/telemetry/grafana/{connectionID}/*).
 *
 * This is intentionally separate from the legacy ./telemetry.ts slice, which
 * targets the deprecated /api/telemetry/metrics/grafana/* endpoints.
 */

const TAGS = {
  PINNED_BOARDS: 'GrafanaPinnedBoards',
};

const base = (connectionID: string) => `telemetry/grafana/${connectionID}`;

// Mirrors maxBatchQueries in server/handlers/telemetry_grafana_handler.go.
const MAX_BATCH_QUERIES = 200;
export const PANEL_LOAD_ERROR = 'Failed to load panel data';
type BatchResult = { id: string; response?: unknown; error?: string };
interface BatchArgs {
  connectionID: string;
  start: string;
  end: string;
  step: string;
  queries: { id: string; ds: string; query: string }[];
}

// Match Go unicode.IsSpace (used by the server's strings.TrimSpace) rather
// than JavaScript trim(), which omits U+0085 and includes U+FEFF.
export const isBlankPinUID = (uid: string) =>
  /^[\u0009-\u000D\u0020\u0085\u00A0\u1680\u2000-\u200A\u2028\u2029\u202F\u205F\u3000]*$/u.test(
    uid,
  );

const isPinnedBoard = (board: unknown): board is PinnedBoard =>
  board !== null &&
  typeof board === 'object' &&
  'uid' in board &&
  typeof board.uid === 'string' &&
  'title' in board &&
  typeof board.title === 'string';

const isPinnedBoardList = (body: unknown): body is PinnedBoard[] =>
  Array.isArray(body) && body.every((board) => isPinnedBoard(board) && !isBlankPinUID(board.uid));

// A rejected legacy list is repairable only when blank UIDs are its sole defect.
// Normal reads remain strict: never silently omit records before a replacement write.
export function blankUidPinRepair(error: unknown) {
  if (
    !error ||
    typeof error !== 'object' ||
    !('status' in error) ||
    error.status !== 200 ||
    !('data' in error) ||
    !Array.isArray(error.data) ||
    !error.data.every(isPinnedBoard)
  )
    return null;
  const boards = error.data.filter((board) => !isBlankPinUID(board.uid));
  const removed = error.data.length - boards.length;
  return removed ? { boards, removed, snapshot: JSON.stringify(error.data) } : null;
}

const telemetryGrafanaApi = api.injectEndpoints({
  endpoints: (builder) => ({
    // Health-check a Grafana connection (reachability + credential).
    pingGrafanaConnection: builder.query({
      query: ({ connectionID }) => ({
        url: mesheryApiPath(`${base(connectionID)}/ping`),
        method: 'GET',
        credentials: 'include',
      }),
    }),

    // Search dashboards on the Grafana instance.
    searchGrafanaBoards: builder.query({
      query: ({ connectionID, search }) => ({
        url: mesheryApiPath(`${base(connectionID)}/boards`),
        params: search ? { search } : undefined,
        method: 'GET',
        credentials: 'include',
      }),
    }),

    // Fetch a single dashboard's panels.
    getGrafanaBoard: builder.query({
      query: ({ connectionID, uid }) => ({
        url: mesheryApiPath(`${base(connectionID)}/boards/${encodeURIComponent(uid)}`),
        method: 'GET',
        credentials: 'include',
      }),
    }),

    // List the instance's datasources.
    getGrafanaDatasources: builder.query({
      query: ({ connectionID }) => ({
        url: mesheryApiPath(`${base(connectionID)}/datasources`),
        method: 'GET',
        credentials: 'include',
      }),
    }),

    // Proxy a Prometheus-style range query for rendering a panel.
    queryGrafanaRange: builder.query({
      query: ({ connectionID, ds, query, start, end, step }) => ({
        url: mesheryApiPath(`${base(connectionID)}/query_range`),
        params: { ds, query, start, end, step },
        method: 'GET',
        credentials: 'include',
      }),
    }),

    queryGrafanaRangeBatch: builder.query<{ results: BatchResult[] }, BatchArgs>({
      async queryFn({ connectionID, start, end, step, queries }, { signal }, _extra, baseQuery) {
        const fetchBatch = (batch: BatchArgs['queries']) =>
          baseQuery({
            url: mesheryApiPath(`${base(connectionID)}/query_range_batch`),
            method: 'POST',
            credentials: 'include',
            headers: { 'Content-Type': 'application/json' },
            body: { start, end, step, queries: batch },
          });

        const results: BatchResult[] = [];
        let firstError;
        let hasResult = false;
        // Each request already fans out on the server. Send batches sequentially.
        for (let offset = 0; offset < queries.length; offset += MAX_BATCH_QUERIES) {
          signal.throwIfAborted();
          const batch = queries.slice(offset, offset + MAX_BATCH_QUERIES);
          const response = await fetchBatch(batch);
          const items = (response.data as { results?: BatchResult[] } | null)?.results;
          const byId = new Map(
            !response.error && Array.isArray(items)
              ? items.map((item) => [item?.id, item] as const)
              : [],
          );
          for (const { id } of batch) {
            const item = byId.get(id);
            if (item?.response != null || (typeof item?.error === 'string' && item.error.trim())) {
              hasResult = true;
              results.push(item);
            } else {
              firstError ??= response.error ?? {
                status: 'CUSTOM_ERROR' as const,
                error: 'Invalid Grafana batch response',
              };
              results.push({ id, error: PANEL_LOAD_ERROR });
            }
          }
        }
        if (firstError && !hasResult) return { error: firstError };
        return { data: { results } };
      },
    }),

    // Read the user's pinned (added) boards for a connection.
    getPinnedBoards: builder.query({
      query: ({ connectionID }) => ({
        url: mesheryApiPath(`${base(connectionID)}/pinned`),
        method: 'GET',
        credentials: 'include',
        timeout: 60000,
        validateStatus: (response, body) => response.ok && isPinnedBoardList(body),
      }),
      transformErrorResponse: (error) =>
        error.status === 200
          ? {
              ...error,
              error: 'Saved dashboard list failed validation. Retry or repair invalid pins.',
            }
          : error,
      providesTags: (_result, _err, arg) => [{ type: TAGS.PINNED_BOARDS, id: arg.connectionID }],
    }),

    // Replace the user's pinned boards for a connection.
    updatePinnedBoards: builder.mutation({
      query: ({ connectionID, boards }) => ({
        url: mesheryApiPath(`${base(connectionID)}/pinned`),
        method: 'POST',
        credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
        body: boards,
      }),
      async onQueryStarted({ connectionID }, { dispatch, queryFulfilled }): Promise<void> {
        try {
          await queryFulfilled;
        } catch {
          // A failed acknowledgement can still leave a saved change. Read it back.
        }
        // Delayed tag invalidation can wait for unrelated panel requests or be
        // deduplicated against an older pin read. Wait only for that read, then
        // explicitly start a new one after the save has settled.
        await dispatch(
          telemetryGrafanaApi.util.getRunningQueryThunk('getPinnedBoards', { connectionID }),
        );
        await dispatch(
          telemetryGrafanaApi.endpoints.getPinnedBoards.initiate(
            { connectionID },
            { subscribe: false, forceRefetch: true },
          ),
        );
      },
    }),
  }),
});

const { getPinnedBoards, updatePinnedBoards } = telemetryGrafanaApi.endpoints;
const { matchPending, matchFulfilled, matchRejected } = updatePinnedBoards;
type PinWrites = Record<string, 'pending' | 'awaitingRead'>;
export const pinWrites = createReducer<PinWrites>({}, (builder) => {
  builder
    .addCase(api.util.resetApiState, () => ({}))
    .addMatcher(isAnyOf(matchPending, matchFulfilled, matchRejected), (state, action) => {
      const { connectionID } = action.meta.arg.originalArgs;
      state[connectionID] = matchPending(action) ? 'pending' : 'awaitingRead';
    })
    .addMatcher(getPinnedBoards.matchPending, (state, action) => {
      const { connectionID } = action.meta.arg.originalArgs;
      if (state[connectionID] === 'awaitingRead') delete state[connectionID];
    });
});

export const {
  usePingGrafanaConnectionQuery,
  useLazyPingGrafanaConnectionQuery,
  useSearchGrafanaBoardsQuery,
  useGetGrafanaBoardQuery,
  useGetGrafanaDatasourcesQuery,
  useLazyQueryGrafanaRangeQuery,
  useQueryGrafanaRangeBatchQuery,
  useGetPinnedBoardsQuery,
  useUpdatePinnedBoardsMutation,
} = telemetryGrafanaApi;

export default telemetryGrafanaApi;
