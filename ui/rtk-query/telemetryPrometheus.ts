import { createReducer, isAnyOf } from '@reduxjs/toolkit';
import { api, mesheryApiPath } from './index';
import type { MetricPanel } from '@/components/telemetry/metrics/types';

/**
 * RTK Query slice for the Prometheus-native telemetry API (backend routes under
 * /api/telemetry/prometheus/{connectionID}/*).
 *
 * Unlike Grafana telemetry (which browses dashboards on a server), this module
 * is built around metric exploration: list metric names, inspect metadata,
 * resolve label values, run PromQL, and save panels per connection.
 */

const TAGS = {
  PANELS: 'PrometheusPanels' as const,
};

const base = (connectionID: string) => `telemetry/prometheus/${encodeURIComponent(connectionID)}`;
// Mirrors maxPrometheusBatchQueries in server/handlers/telemetry_prometheus_handler.go.
const MAX_BATCH_QUERIES = 200;
const PANEL_LOAD_ERROR = 'Failed to load panel data';

export interface PrometheusBatchResult {
  id: string;
  response?: unknown;
  error?: string;
}

interface PrometheusBatchArgs {
  connectionID: string;
  start: string;
  end: string;
  step: string;
  queries: { id: string; query: string }[];
}

const isPanelListResponse = (response: Response, body: unknown) =>
  response.ok && Array.isArray(body);

const taggedApi = api.enhanceEndpoints({ addTagTypes: [TAGS.PANELS] });
const telemetryPrometheusApi = taggedApi.injectEndpoints({
  endpoints: (builder) => ({
    // Health-check a Prometheus connection (reachability + version).
    pingPrometheusConnection: builder.query({
      query: ({ connectionID }) => ({
        url: mesheryApiPath(`${base(connectionID)}/ping`),
        method: 'GET',
        credentials: 'include',
      }),
    }),

    // List metric names, optionally filtered by a substring search.
    listPrometheusMetrics: builder.query({
      query: ({ connectionID, search, limit }) => ({
        url: mesheryApiPath(`${base(connectionID)}/metrics`),
        params: { search: search || undefined, limit: limit || undefined },
        method: 'GET',
        credentials: 'include',
      }),
    }),

    // Resolve a label's values (for building/refining PromQL matchers).
    prometheusLabelValues: builder.query({
      query: ({ connectionID, label, match }) => ({
        url: mesheryApiPath(`${base(connectionID)}/label_values`),
        params: { label, match: match || undefined },
        method: 'GET',
        credentials: 'include',
      }),
    }),

    // Metric metadata (type / help / unit) for a metric name.
    prometheusMetricMetadata: builder.query({
      query: ({ connectionID, metric }) => ({
        url: mesheryApiPath(`${base(connectionID)}/metadata`),
        params: { metric: metric || undefined },
        method: 'GET',
        credentials: 'include',
      }),
    }),

    // Single range query — used by the explorer's live preview.
    queryPrometheusRange: builder.query({
      query: ({ connectionID, query, start, end, step }) => ({
        url: mesheryApiPath(`${base(connectionID)}/query_range`),
        params: { query, start, end, step },
        method: 'GET',
        credentials: 'include',
      }),
    }),

    // Batch-proxy saved panel queries in sequential chunks within the backend's
    // per-request limit; the backend fans each chunk out to Prometheus
    // concurrently and returns one result per query id.
    queryPrometheusRangeBatch: builder.query<
      { results: PrometheusBatchResult[] },
      PrometheusBatchArgs
    >({
      async queryFn({ connectionID, start, end, step, queries }, { signal }, _extra, baseQuery) {
        const fetchBatch = (batch: PrometheusBatchArgs['queries']) =>
          baseQuery({
            url: mesheryApiPath(`${base(connectionID)}/query_range_batch`),
            method: 'POST',
            credentials: 'include',
            headers: { 'Content-Type': 'application/json' },
            body: { start, end, step, queries: batch },
          });

        const results: PrometheusBatchResult[] = [];
        let firstError;
        let hasResult = false;
        // Each request already fans out on the server. Send batches sequentially.
        for (let offset = 0; offset < queries.length; offset += MAX_BATCH_QUERIES) {
          signal.throwIfAborted();
          const batch = queries.slice(offset, offset + MAX_BATCH_QUERIES);
          const response = await fetchBatch(batch);
          const items = (response.data as { results?: PrometheusBatchResult[] } | null)?.results;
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
                error: 'Invalid Prometheus batch response',
              };
              results.push({ id, error: PANEL_LOAD_ERROR });
            }
          }
        }
        if (firstError && !hasResult) return { error: firstError };
        return { data: { results } };
      },
    }),

    // Read the user's saved panels for a connection.
    getPrometheusPanels: builder.query<MetricPanel[], { connectionID: string }>({
      query: ({ connectionID }) => ({
        url: mesheryApiPath(`${base(connectionID)}/panels`),
        method: 'GET',
        credentials: 'include',
        validateStatus: isPanelListResponse,
      }),
      providesTags: (_result, _err, arg) => [{ type: TAGS.PANELS, id: arg.connectionID }],
    }),

    // Replace the user's saved panels for a connection.
    updatePrometheusPanels: builder.mutation<
      MetricPanel[],
      { connectionID: string; panels: MetricPanel[] }
    >({
      query: ({ connectionID, panels }) => ({
        url: mesheryApiPath(`${base(connectionID)}/panels`),
        method: 'POST',
        credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
        body: panels,
        validateStatus: isPanelListResponse,
      }),
      invalidatesTags: (_result, _err, arg) => [{ type: TAGS.PANELS, id: arg.connectionID }],
    }),
  }),
});

const { getPrometheusPanels, updatePrometheusPanels } = telemetryPrometheusApi.endpoints;
const { matchPending, matchFulfilled, matchRejected } = updatePrometheusPanels;
type PanelWrites = Record<string, 'pending' | 'awaitingRead'>;
export const panelWrites = createReducer<PanelWrites>({}, (builder) => {
  builder
    .addCase(api.util.resetApiState, () => ({}))
    .addMatcher(isAnyOf(matchPending, matchFulfilled, matchRejected), (state, action) => {
      const { connectionID } = action.meta.arg.originalArgs;
      state[connectionID] = matchPending(action) ? 'pending' : 'awaitingRead';
    })
    .addMatcher(getPrometheusPanels.matchPending, (state, action) => {
      const { connectionID } = action.meta.arg.originalArgs;
      if (state[connectionID] === 'awaitingRead') delete state[connectionID];
    });
});

export const {
  usePingPrometheusConnectionQuery,
  useLazyPingPrometheusConnectionQuery,
  useListPrometheusMetricsQuery,
  useLazyListPrometheusMetricsQuery,
  usePrometheusLabelValuesQuery,
  useLazyPrometheusLabelValuesQuery,
  usePrometheusMetricMetadataQuery,
  useLazyPrometheusMetricMetadataQuery,
  useQueryPrometheusRangeQuery,
  useLazyQueryPrometheusRangeQuery,
  useQueryPrometheusRangeBatchQuery,
  useGetPrometheusPanelsQuery,
  useUpdatePrometheusPanelsMutation,
} = telemetryPrometheusApi;

export default telemetryPrometheusApi;
