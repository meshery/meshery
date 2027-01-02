import { deleteEvent, deleteEvents, updateEventStatus, updateEvents } from '../store/slices/events';
import { isLocalEventId } from '../utils/localEvents';
import { api } from './index';
import { appendInvalidatesTags } from './utils';

/**
 * Converts an object with filters into a parsed object.
 *
 * This function takes an input object containing filters and returns a parsed object
 * where empty or non-string values are removed, and non-string values (like Sets)
 * are stringified using JSON.stringify.
 *
 * @param {Object} filters - The input object containing filters.
 * @returns {Object} - The parsed object with filters.
 *
 * @example
 * // Example 1: Basic usage
 * const filters = {
 *   name: 'John',
 *   age: 30,
 *   active: true,
 *   interests: new Set(['reading', 'gaming']),
 *   city: null
 * };
 *
 * const parsed = parseFilters(filters);
 * // Result:
 * // {
 * //   name: 'John',
 * //   age: '30',
 * //   active: 'true',
 * //   interests: '["reading","gaming"]'
 * // }
 *
 * @example
 * // Example 2: Empty values are filtered out
 * const filters = {
 *   name: '',
 *   age: 0,
 *   active: false,
 *   city: undefined
 * };
 *
 * const parsed = parseFilters(filters);
 * // Result: {} (empty object)
 *
 * @example
 * // Example 3: Nested objects are not supported
 * const filters = {
 *   person: {
 *     name: 'Alice',
 *     age: 25
 *   }
 * };
 *
 * const parsed = parseFilters(filters);
 * // Result: { person: {} }
 */
function parseFilters(filters) {
  return Object.entries(filters).reduce((parsedFilters, [key, value]) => {
    if (value || typeof value === 'string') {
      parsedFilters[key] =
        typeof value === 'string'
          ? value
          : JSON.stringify(value, (_key, val) => (val instanceof Set ? [...val] : val));
    }
    return parsedFilters;
  }, {});
}
export const PROVIDER_TAGS = {
  EVENT: 'event',
};

const safeQueryResolve = async (queryFulfilled) => {
  try {
    return await queryFulfilled;
  } catch {
    console.error('Error while resolving query', queryFulfilled);
    return null;
  }
};

// Local events are unknown to the server, so changing them succeeds without a request.
const LOCAL_ONLY_RESULT = { data: null };

const splitEventIds = (ids) => ({
  localIds: ids.filter((id) => isLocalEventId(id)),
  serverIds: ids.filter((id) => !isLocalEventId(id)),
});

export const notificationCenterApi = api
  .enhanceEndpoints({
    addTagTypes: Object.values(PROVIDER_TAGS),
    endpoints: {
      // The request itself is the schemas-generated endpoint (operationId markAllEventsRead);
      // only the cache tag is local, so the unread counts and the bell badge refetch.
      markAllEventsRead: appendInvalidatesTags('markAllEventsRead', PROVIDER_TAGS.EVENT),
    },
  })
  .injectEndpoints({
    endpoints: (builder) => ({
      getEvents: builder.query({
        query: ({ page = 0, filters = {} }) => {
          const parsedFilters = parseFilters(filters);
          return {
            url: `/api/system/events`,
            params: {
              ...parsedFilters,
              page: page,
              // `sort` here is the SQL column name, not a JSON field — the
              // server passes it through to GORM via SanitizeOrderInput which
              // whitelists DB column names (created_at, updated_at, severity,
              // category, action, status).
              sort: 'created_at',
              order: 'desc',
              pagesize: 15,
            },
          };
        },
        providesTags: [PROVIDER_TAGS.EVENT],
      }),

      getEventsSummary: builder.query({
        query: ({ status }) => {
          return {
            url: '/api/system/events',
            params: {
              page: 0,
              pagesize: 1,
              status,
            },
          };
        },
        transformResponse: (response) => {
          return {
            countBySeverityLevel: response.countBySeverityLevel,
            totalCount: response.totalCount,
            readCount: response.readCount || 0,
          };
        },
        providesTags: [PROVIDER_TAGS.EVENT],
      }),

      updateStatus: builder.mutation({
        queryFn: ({ id, status }, _api, _extraOptions, baseQuery) =>
          isLocalEventId(id)
            ? LOCAL_ONLY_RESULT
            : baseQuery({
                url: `/api/system/events/status/${id}`,
                method: 'PUT',
                body: {
                  status: status,
                },
              }),
        onQueryStarted: async ({ id, status }, { dispatch, queryFulfilled }) => {
          const res = await safeQueryResolve(queryFulfilled);
          res && dispatch(updateEventStatus({ id, status }));
        },
        invalidatesTags: (_result, _error, { id }) =>
          isLocalEventId(id) ? [] : [PROVIDER_TAGS.EVENT],
      }),

      deleteEvent: builder.mutation({
        queryFn: ({ id }, _api, _extraOptions, baseQuery) =>
          isLocalEventId(id)
            ? LOCAL_ONLY_RESULT
            : baseQuery({
                url: `/api/system/events/${id}`,
                method: 'DELETE',
              }),
        async onQueryStarted({ id }, { dispatch, queryFulfilled }) {
          const res = await safeQueryResolve(queryFulfilled);
          res && dispatch(deleteEvent({ id }));
        },
        invalidatesTags: (_result, _error, { id }) =>
          isLocalEventId(id) ? [] : [PROVIDER_TAGS.EVENT],
      }),

      getEventFilters: builder.query({
        query: () => `/api/system/events/types`,
      }),

      //Bulk Operations
      updateEvents: builder.mutation({
        queryFn: ({ ids, updatedFields }, _api, _extraOptions, baseQuery) => {
          const { serverIds } = splitEventIds(ids);
          if (serverIds.length === 0) return LOCAL_ONLY_RESULT;
          return baseQuery({
            url: `/api/system/events/status/bulk`,
            method: 'PUT',
            body: {
              ids: serverIds,
              ...updatedFields,
            },
          });
        },

        async onQueryStarted({ ids, updatedFields }, { dispatch, queryFulfilled }) {
          const { localIds, serverIds } = splitEventIds(ids);
          const applyTo = (eventIds, changes) =>
            dispatch(updateEvents(eventIds.map((id) => ({ id, changes }))));

          // Local events don't depend on the server accepting the request.
          if (localIds.length > 0) applyTo(localIds, { ...updatedFields, checked: false });
          const res = await safeQueryResolve(queryFulfilled);
          if (res && serverIds.length > 0) applyTo(serverIds, { ...updatedFields });
        },

        invalidatesTags: (_result, _error, { ids }) =>
          ids.some((id) => !isLocalEventId(id)) ? [PROVIDER_TAGS.EVENT] : [],
      }),

      deleteEvents: builder.mutation({
        queryFn: ({ ids }, _api, _extraOptions, baseQuery) => {
          const { serverIds } = splitEventIds(ids);
          if (serverIds.length === 0) return LOCAL_ONLY_RESULT;
          return baseQuery({
            url: `/api/system/events/bulk`,
            method: 'DELETE',
            body: {
              ids: serverIds,
            },
          });
        },
        async onQueryStarted({ ids }, { dispatch, queryFulfilled }) {
          const { localIds, serverIds } = splitEventIds(ids);

          // Local events don't depend on the server accepting the request.
          if (localIds.length > 0) dispatch(deleteEvents({ ids: localIds }));
          const res = await safeQueryResolve(queryFulfilled);
          if (res && serverIds.length > 0) dispatch(deleteEvents({ ids: serverIds }));
        },
        invalidatesTags: (_result, _error, { ids }) =>
          ids.some((id) => !isLocalEventId(id)) ? [PROVIDER_TAGS.EVENT] : [],
      }),

      // Event Configuration Endpoints
      // TODO: yet to be integrated
      getEventConfig: builder.query({
        query: () => ({
          url: `/api/system/events/config`,
          method: 'GET',
        }),
        transformResponse: (response) => ({
          logLevel: response.eventLogLevel,
          availableLevels: response.availableLevels,
        }),
        providesTags: [PROVIDER_TAGS.EVENT],
      }),

      updateEventConfig: builder.mutation({
        query: (logLevel) => ({
          url: `/api/system/events/config`,
          method: 'PUT',
          body: {
            eventLogLevel: logLevel,
          },
        }),
        invalidatesTags: [PROVIDER_TAGS.EVENT],
      }),
    }),
    // `deleteEvent` is the one endpoint name here that @meshery/schemas also
    // defines, and schemas points it at `/api/events/{eventId}` - the path
    // Meshery Server is *going* to serve. Today it serves `/api/system/events/{id}`
    // (see the comment beside that route in server/router/server.go, and
    // meshery/schemas#1134).
    //
    // With `overrideExisting: false` the local definition was silently dropped
    // and the schemas one served every call, so deleting a notification issued
    // `DELETE /api/events/undefined` - wrong path, and `undefined` because
    // callers pass `{ id }` while the schemas endpoint reads `eventId`.
    // Overriding is deliberate and temporary: drop it, and this whole module's
    // `/api/system/events` endpoints, once the server moves to `/api/events`.
    overrideExisting: true,
  });

export const {
  useGetEventsSummaryQuery,
  useUpdateStatusMutation,
  useDeleteEventMutation,
  useLazyGetEventsQuery,
  useGetEventFiltersQuery,
  useDeleteEventsMutation,
  useUpdateEventsMutation,
  useMarkAllEventsReadMutation,
} = notificationCenterApi;
