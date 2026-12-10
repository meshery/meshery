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

const panelTag = 'PrometheusPanels';
const taggedApi = api.enhanceEndpoints({ addTagTypes: [panelTag] });

const base = (connectionID: string) => `telemetry/prometheus/${connectionID}`;
const isPanelListResponse = (response: Response, body: unknown) =>
  response.ok && Array.isArray(body);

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

    // Batch-proxy every saved panel's query in one request; the backend fans out
    // to Prometheus concurrently and returns one result per query id.
    queryPrometheusRangeBatch: builder.query({
      query: ({ connectionID, start, end, step, queries }) => ({
        url: mesheryApiPath(`${base(connectionID)}/query_range_batch`),
        method: 'POST',
        credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
        body: { start, end, step, queries },
      }),
    }),

    // Read the user's saved panels for a connection.
    getPrometheusPanels: builder.query<MetricPanel[], { connectionID: string }>({
      query: ({ connectionID }) => ({
        url: mesheryApiPath(`${base(connectionID)}/panels`),
        method: 'GET',
        credentials: 'include',
        validateStatus: isPanelListResponse,
      }),
      providesTags: (_result, _err, arg) => [{ type: panelTag, id: arg.connectionID }],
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
      invalidatesTags: (_result, _err, arg) => [{ type: panelTag, id: arg.connectionID }],
    }),
  }),
});

const { getPrometheusPanels, updatePrometheusPanels } = telemetryPrometheusApi.endpoints;
export const panelWrites = createReducer<Record<string, 'pending' | 'awaitingRead'>>(
  {},
  (builder) => {
    builder
      .addCase(api.util.resetApiState, () => ({}))
      .addMatcher(updatePrometheusPanels.matchPending, (state, action) => {
        state[action.meta.arg.originalArgs.connectionID] = 'pending';
      })
      .addMatcher(
        isAnyOf(updatePrometheusPanels.matchFulfilled, updatePrometheusPanels.matchRejected),
        (state, action) => {
          state[action.meta.arg.originalArgs.connectionID] = 'awaitingRead';
        },
      )
      .addMatcher(getPrometheusPanels.matchPending, (state, action) => {
        const { connectionID } = action.meta.arg.originalArgs;
        if (state[connectionID] === 'awaitingRead') delete state[connectionID];
      });
  },
);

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
