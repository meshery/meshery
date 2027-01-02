import { defaultSerializeQueryArgs } from '@reduxjs/toolkit/query';
import { urlEncodeArrayParam, urlEncodeParams } from '@/utils/utils';
import { api, mesheryApiPath } from './index';
import { initiateQuery } from './utils';
import _ from 'lodash';

const TAGS = {
  VIEWS: 'view',
};

export const viewsApi = api
  .enhanceEndpoints({
    addTagTypes: [TAGS.VIEWS],
  })
  .injectEndpoints({
    endpoints: (builder) => ({
      getView: builder.query({
        query: ({ viewId }) => ({
          url: mesheryApiPath(`extensions/api/content/views/${viewId}`),
          method: 'GET',
        }),
        providesTags: (result, error, { viewId }) => [{ type: TAGS.VIEWS, id: viewId }],
      }),
      // The view mutations invalidate only the changed view's id, so an open
      // getView refetches. They deliberately leave fetchViews alone: it merges
      // every page within one filter context, so invalidating it would refetch
      // only the subscribed page while the merged rows from the other pages
      // stay stale. List callers refetch from page 0 themselves.
      deleteView: builder.mutation({
        query: ({ id }) => ({
          url: mesheryApiPath(`extensions/api/content/views/${id}`),
          method: 'DELETE',
        }),
        invalidatesTags: (result, error, { id }) => [{ type: TAGS.VIEWS, id }],
      }),
      updateViewVisibility: builder.mutation({
        query: ({ id, body }) => ({
          url: mesheryApiPath(`extensions/api/content/views/${id}`),
          method: 'PUT',
          body: body,
        }),
        invalidatesTags: (result, error, { id }) => [{ type: TAGS.VIEWS, id }],
      }),
      fetchViews: builder.query({
        query: (queryArg) => {
          const visibilityParam = queryArg.visibility
            ? typeof queryArg.visibility === 'string' && !queryArg.visibility.includes('=')
              ? `visibility=${encodeURIComponent(queryArg.visibility)}`
              : urlEncodeArrayParam('visibility', queryArg.visibility)
            : '';
          const otherParams = urlEncodeParams({
            page: queryArg.page,
            pagesize: queryArg.pagesize,
            search: queryArg.search || '',
            order: queryArg.order || '',
            trim: queryArg.trim || false,
            shared: queryArg.shared || false,
            userId: queryArg.userId,
          });
          const queryString = [visibilityParam, otherParams].filter(Boolean).join('&');
          return mesheryApiPath(
            `extensions/api/content/views${queryString ? `?${queryString}` : ''}`,
          );
        },

        // Key the cache on all filter args except page so that infinite-scroll
        // page merges stay within one filtered query while distinct callers
        // (MyViewsContent, RecentContent, SharedContent) remain isolated.
        serializeQueryArgs: ({ endpointName, queryArgs, endpointDefinition }) =>
          defaultSerializeQueryArgs({
            endpointName,
            queryArgs: _.omit(queryArgs, 'page'),
            endpointDefinition,
          }),
        // Always merge incoming data to the cache entry
        merge: (currentCache, newItems, { arg }) => {
          if (arg.page === 0) {
            return newItems;
          }
          const viewsById = new Map(
            [...(currentCache?.views || []), ...(newItems?.views || [])].map((view) => [
              view.id,
              view,
            ]),
          );
          return {
            ...(currentCache || {}),
            ...(newItems || {}),
            views: [...viewsById.values()],
          };
        },
        // Refetch when the page arg changes
        forceRefetch({ currentArg, previousArg }) {
          return !_.isEqual(currentArg, previousArg);
        },
        providesTags: () => [{ type: TAGS.VIEWS }],
      }),
    }),
  });

export const getView = async ({ viewId }) => {
  return await initiateQuery(viewsApi.endpoints.getView, { viewId });
};
export const {
  useGetViewQuery,
  useUpdateViewVisibilityMutation,
  useFetchViewsQuery,
  useDeleteViewMutation,
} = viewsApi;
