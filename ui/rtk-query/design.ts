import { urlEncodeParams } from '@/utils/utils';
import { api, mesheryApiPath } from './index';
import { ctxUrl } from '@/utils/multi-ctx';
import { appendInvalidatesTags, initiateQuery } from './utils';
import _ from 'lodash';
import { defaultSerializeQueryArgs } from '@reduxjs/toolkit/query';
import type { BaseQueryApi } from '@reduxjs/toolkit/query';

const TAGS = {
  DESIGNS: 'designs',
} as const;

const DESIGN_LIST = { type: TAGS.DESIGNS, id: 'LIST' } as const;

const userDesignsUrl = (queryArg) => {
  const params = urlEncodeParams({
    page: queryArg.page,
    pagesize: queryArg.pagesize,
    order: queryArg.order,
    userId: queryArg.userId,
    expandUser: queryArg.expandUser,
    metrics: queryArg.metrics,
    search: queryArg.search,
    visibility: queryArg.visibility,
    orgId: queryArg.orgId,
    shared: queryArg.shared || false,
  });
  return mesheryApiPath(`extensions/api/content/patterns?${params}`);
};

const uniqueDesigns = <T extends { id?: string | null }>(patterns: T[]) => {
  const seenIds = new Set<string>();
  return patterns.filter(({ id }) => {
    if (id == null) return true;
    if (seenIds.has(id)) return false;
    seenIds.add(id);
    return true;
  });
};

type UserDesignsPage = {
  patterns?: { id?: string | null }[];
  pageSize?: number;
  totalCount?: number;
};

const lastDesignPage = (totalCount: number, pageSize: number) =>
  Math.max(0, Math.ceil(totalCount / pageSize) - 1);

export const designsApi = api
  .enhanceEndpoints({
    addTagTypes: [TAGS.DESIGNS],
    endpoints: {
      // `importDesign` (POST /api/pattern/import) is the schemas-generated
      // endpoint - the request is NOT re-declared here. `appendInvalidatesTags`
      // adds the local `designs` tag the design lists provide on top of the tags
      // schemas already declares. This is the cache-tag ergonomics wrapper
      // AGENTS.md permits, not a second declaration of the request.
      importDesign: appendInvalidatesTags('importDesign', { type: TAGS.DESIGNS }),
    },
  })
  .injectEndpoints({
    endpoints: (builder) => ({
      getPatterns: builder.query({
        query: (queryArg) => {
          const params = urlEncodeParams({
            page: queryArg.page,
            pagesize: queryArg.pagesize,
            search: queryArg.search,
            order: queryArg.order,
            visibility: queryArg.visibility,
            populate: queryArg.populate,
          });
          return mesheryApiPath(`pattern?${params}`);
        },
        providesTags: [DESIGN_LIST],
      }),
      getDesign: builder.query({
        query: ({ design_id }) => ({
          url: mesheryApiPath(`pattern/${design_id}`),
          method: 'GET',
        }),
        providesTags: (_result, _error, { design_id }) => [{ type: TAGS.DESIGNS, id: design_id }],
      }),
      getUserDesigns: builder.query({
        async queryFn(arg, { getState }, _extraOptions, baseQuery) {
          const cached = selectUserDesigns(arg, getState()).data;
          const rebuilding = arg.page > 0 && (!cached || cached.needsRefresh);
          if (!rebuilding) return baseQuery(userDesignsUrl(arg));

          // Deleting a row can shift every subsequent offset. Read the loaded
          // range from the beginning and replace it as one cache update.
          const first = await baseQuery(userDesignsUrl({ ...arg, page: 0 }));
          if (first.error) return { error: first.error };

          let data = first.data as UserDesignsPage;
          const pageSize = data.pageSize && data.pageSize > 0 ? data.pageSize : arg.pagesize;
          const requestedPage = Math.max(arg.page, cached?.page ?? 0);
          const refreshThrough = (total?: number) =>
            typeof total === 'number' && pageSize > 0
              ? Math.min(requestedPage, lastDesignPage(total, pageSize))
              : requestedPage;
          let lastPage = refreshThrough(data.totalCount);
          const patterns = [...(data.patterns ?? [])];
          for (let page = 1; page <= lastPage; page++) {
            const result = await baseQuery(userDesignsUrl({ ...arg, page }));
            if (result.error) return { error: result.error };
            data = result.data as UserDesignsPage;
            // Another deletion can shrink the range between page requests.
            lastPage = refreshThrough(data.totalCount);
            patterns.push(...(data.patterns ?? []));
          }
          return {
            data: {
              ...data,
              page: lastPage,
              pageSize,
              patterns: uniqueDesigns(patterns).slice(0, data.totalCount),
            },
          };
        },
        // Key the cache on every filter except `page`, so infinite scroll still
        // merges pages of one list while callers with different filters (the
        // dashboard widget, the workspace switcher tabs) keep separate entries.
        // `shared` is defaulted as the query does, so requests that send the
        // same params share an entry.
        serializeQueryArgs: ({ endpointName, queryArgs, endpointDefinition }) =>
          defaultSerializeQueryArgs({
            endpointName,
            queryArgs: { ..._.omit(queryArgs, 'page'), shared: queryArgs?.shared || false },
            endpointDefinition,
          }),

        // Replace a refetched page instead of appending its rows twice.
        merge: (currentCache, newItems, { arg }) => {
          if (arg.page === 0 || currentCache.needsRefresh) {
            return newItems;
          }
          const previous = currentCache?.patterns || [];
          const pageSize = newItems?.pageSize > 0 ? newItems.pageSize : arg.pagesize;
          const pageStart = pageSize > 0 ? arg.page * pageSize : previous.length;
          const prefix = previous.slice(0, pageStart);
          const tail = pageSize > 0 ? previous.slice(pageStart + pageSize) : [];
          // A design can cross either page boundary between requests. Keep its
          // first occurrence without conflating rows that have no ID.
          const patterns = uniqueDesigns([...prefix, ...(newItems?.patterns || []), ...tail]);
          const highestLoadedPage = Math.max(currentCache?.page ?? arg.page, arg.page);
          const lastPage =
            typeof newItems?.totalCount === 'number' && pageSize > 0
              ? lastDesignPage(newItems.totalCount, pageSize)
              : highestLoadedPage;
          return {
            ...(currentCache || {}),
            ...(newItems || {}),
            pageSize,
            page: Math.min(highestLoadedPage, lastPage),
            patterns:
              typeof newItems?.totalCount === 'number'
                ? patterns.slice(0, newItems.totalCount)
                : patterns,
          };
        },

        // Refetch when any arg changes
        forceRefetch({ currentArg, previousArg, endpointState }) {
          return endpointState?.data?.needsRefresh || !_.isEqual(currentArg, previousArg);
        },
        // Deletion reconciles paged entries explicitly. List invalidation
        // refreshes page-zero consumers such as the dashboard widget.
        providesTags: (_result, _error, arg) =>
          arg.page > 0 ? [{ type: TAGS.DESIGNS }] : [DESIGN_LIST],
      }),
      deployPattern: builder.mutation({
        query: ({
          patternFile,
          patternId,
          selectedK8sContexts,
          verify = false,
          dryRun = false,
          skipCRD = false,
        }) => ({
          url: mesheryApiPath(
            `${ctxUrl('pattern/deploy', selectedK8sContexts)}${verify ? '&verify=true' : ''}${
              dryRun ? '&dryRun=true' : ''
            }${skipCRD ? '&skipCRD=true' : ''}`,
          ),
          method: 'POST',
          body: {
            patternFile,
            patternId,
          },
        }),
        invalidatesTags: [{ type: TAGS.DESIGNS }],
      }),
      undeployPattern: builder.mutation({
        query: ({
          patternFile,
          patternId,
          selectedK8sContexts,
          verify = false,
          dryRun = false,
        }) => ({
          url: mesheryApiPath(
            `${ctxUrl('pattern/deploy', selectedK8sContexts)}${verify ? '&verify=true' : ''}${
              dryRun ? '&dryRun=true' : ''
            }`,
          ),
          method: 'DELETE',
          body: {
            patternFile,
            patternId,
          },
        }),
        invalidatesTags: [{ type: TAGS.DESIGNS }],
      }),
      clonePattern: builder.mutation({
        query: (queryArg) => ({
          url: mesheryApiPath(`pattern/clone/${queryArg.patternID}`),
          method: 'POST',
          body: queryArg.body,
        }),
        invalidatesTags: [{ type: TAGS.DESIGNS }],
      }),
      publishPattern: builder.mutation({
        query: (queryArg) => ({
          url: mesheryApiPath(`pattern/catalog/publish`),
          method: 'POST',
          body: queryArg.publishBody,
        }),
        invalidatesTags: [{ type: TAGS.DESIGNS }],
      }),
      unpublishPattern: builder.mutation({
        query: (queryArg) => ({
          url: mesheryApiPath(`pattern/catalog/unpublish`),
          method: 'DELETE',
          body: queryArg.unpublishBody,
        }),
        invalidatesTags: [{ type: TAGS.DESIGNS }],
      }),
      deletePattern: builder.mutation({
        query: (queryArg) => ({
          url: mesheryApiPath(`patterns/delete`),
          method: 'POST',
          body: queryArg.deleteBody,
        }),
        invalidatesTags: [{ type: TAGS.DESIGNS }],
      }),
      deletePatternFile: builder.mutation({
        async queryFn({ id }, { dispatch, getState }, _extraOptions, baseQuery) {
          const result = await baseQuery({
            url: mesheryApiPath(`pattern/${id}`),
            method: 'DELETE',
          });
          if (!result.error) await reconcileDeletedDesign(id, { dispatch, getState });
          return result;
        },
        invalidatesTags: (_result, error, { id }) =>
          error ? [] : [DESIGN_LIST, { type: TAGS.DESIGNS, id }],
      }),
      updatePatternFile: builder.mutation({
        query: (queryArg) => ({
          url: mesheryApiPath(`pattern`),
          method: 'POST',
          credentials: 'include',
          body: queryArg.updateBody,
        }),
        invalidatesTags: [{ type: TAGS.DESIGNS }],
      }),
      uploadPatternFile: builder.mutation({
        query: (queryArg) => ({
          url: mesheryApiPath(`pattern/`),
          method: 'POST',
          body: queryArg.uploadBody,
        }),
        invalidatesTags: [{ type: TAGS.DESIGNS }],
      }),
      downloadPatternFile: builder.query({
        query: (queryArg) => mesheryApiPath(`pattern/${queryArg.id}`),
      }),
    }),
  });

const selectUserDesigns = (args, state: unknown) => {
  const select = designsApi.endpoints.getUserDesigns.select(args);
  return select(state as Parameters<typeof select>[0]);
};

const reconcileDeletedDesign = async (
  id: string,
  { dispatch, getState }: Pick<BaseQueryApi, 'dispatch' | 'getState'>,
): Promise<void> => {
  const { getRunningQueryThunk, selectCachedArgsForQuery, updateQueryData } = designsApi.util;
  const query = designsApi.endpoints.getUserDesigns;
  const state = getState() as Parameters<typeof selectCachedArgsForQuery>[0];
  await Promise.all(
    selectCachedArgsForQuery(state, 'getUserDesigns').map(async (args) => {
      const { data, isLoading } = selectUserDesigns(args, state);
      const running = isLoading
        ? dispatch(getRunningQueryThunk('getUserDesigns', args))
        : undefined;
      const paged = args.page > 0;
      const complete =
        typeof data?.totalCount === 'number' && data.patterns?.length === data.totalCount;
      const needsRefresh = paged && (!complete || data?.needsRefresh || isLoading);

      // A pre-delete read could put back both the deleted row and the old total.
      // Abort the thunk before changing the cache, even if the transport ignores abort.
      running?.abort();
      if (data && (paged || isLoading)) {
        dispatch(
          updateQueryData('getUserDesigns', args, (draft) => {
            if (needsRefresh) draft.needsRefresh = true;
            const patterns = draft.patterns?.filter((pattern) => pattern.id !== id);
            if (patterns?.length === draft.patterns?.length) return;
            draft.patterns = patterns;
            if (typeof draft.totalCount === 'number') {
              draft.totalCount = Math.max(0, draft.totalCount - 1);
              if (draft.pageSize > 0) {
                draft.page = Math.min(draft.page, lastDesignPage(draft.totalCount, draft.pageSize));
              }
            }
          }),
        );
      }
      if (!needsRefresh && !isLoading) return;

      // Finish before the delete caller tries a page-zero reset on this key.
      await running;
      while (true) {
        const refresh =
          dispatch(getRunningQueryThunk('getUserDesigns', args)) ??
          dispatch(query.initiate(args, { subscribe: false, forceRefetch: true }));
        const { error } = await refresh;
        // A concurrent delete may cancel this read and start a newer refresh.
        if (!error || !('name' in error) || error.name !== 'AbortError') return;
      }
    }),
  );
};

export const getDesign = async ({ design_id }) => {
  return await initiateQuery(
    designsApi.endpoints.getDesign,
    { design_id },
    {
      forceRefetch: true,
    },
  );
};

export const {
  useGetPatternsQuery,
  useGetDesignQuery,
  useLazyGetDesignQuery,
  useGetUserDesignsQuery,
  useDeployPatternMutation,
  useUndeployPatternMutation,
  useClonePatternMutation,
  usePublishPatternMutation,
  useUnpublishPatternMutation,
  useDeletePatternMutation,
  // Re-exported from the schemas-generated client (see the `importDesign`
  // enhancement above) so design-import callers stay on the canonical
  // `@meshery/schemas` mutation instead of a locally declared one.
  useImportDesignMutation,
  useUpdatePatternFileMutation,
  useUploadPatternFileMutation,
  useDeletePatternFileMutation,
  useDownloadPatternFileQuery,
  useEvaluateRelationshipsMutation,
} = designsApi;
