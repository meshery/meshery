import { useCallback } from 'react';
import { ctxUrl } from '../utils/multi-ctx';
import { api, mesheryApiPath } from './index';
import { initiateQuery } from './utils';
import { useGetOrgsQuery } from './organization';
import { isResolvableOwnerId, useGetWorkspacesQuery } from './workspace';
import { normalizeLoadTestPrefs } from '../lib/load-test-prefs';
import { normalizeLoggedInUser, normalizeProviderCapabilities } from './transforms';
import { normalizeUserProfileSummary } from './userProfile';
import { isPreferenceSavedLocallyError } from './preferenceSyncError';
import { resolveSelectedOrganization } from './organizationSelection';

export { isPreferenceSavedLocallyError };
export { useGetSystemVersionQuery } from '@meshery/schemas/mesheryApi';

const Tags = {
  USER_PREF: 'userPref',
  LOAD_TEST_PREF: 'loadTestPref',
  PROVIDER_CAP: 'provider_capabilities',
  TEAMS: 'teams',
  USERS: 'users',
};

export const userApi = api
  .enhanceEndpoints({
    addTagTypes: [Tags.USER_PREF, Tags.LOAD_TEST_PREF, Tags.PROVIDER_CAP, Tags.TEAMS, Tags.USERS],
  })
  .injectEndpoints({
    endpoints: (builder) => ({
      getLoadTestPrefs: builder.query({
        query: (selectedK8sContexts) => ({
          url: ctxUrl('/api/user/prefs', selectedK8sContexts),
          method: 'GET',
          credentials: 'include',
        }),
        providesTags: [Tags.LOAD_TEST_PREF],
        // Transform response to directly get the loadTestPrefs
        transformResponse: (response) => normalizeLoadTestPrefs(response?.loadTestPrefs),
      }),

      updateLoadTestPrefs: builder.mutation({
        query: (queryArg) => ({
          url: ctxUrl('/api/user/prefs', queryArg.selectedK8sContexts),
          method: 'POST',
          credentials: 'include',
          headers: { 'Content-Type': 'application/json;charset=UTF-8' },
          body: JSON.stringify({ loadTestPrefs: queryArg.loadTestPrefs }),
        }),
        invalidatesTags: [Tags.LOAD_TEST_PREF],
      }),
      getToken: builder.query({
        query: () => ({ url: `/api/token`, method: 'GET', credentials: 'include' }),
        method: 'GET',
      }),
      getUserPref: builder.query({
        query: () => '/api/user/prefs',
        method: 'GET',
        providesTags: [Tags.USER_PREF],
      }),
      updateUserPref: builder.mutation({
        query: (queryArg) => ({
          url: '/api/user/prefs',
          method: 'POST',
          body: queryArg,
          credentials: 'include',
        }),
        invalidatesTags: (_result, error) =>
          !error || isPreferenceSavedLocallyError(error) ? [Tags.USER_PREF] : [],
      }),
      getUserPrefWithContext: builder.query({
        query: (selectedK8sContexts) => ({
          url: ctxUrl('/api/user/prefs', selectedK8sContexts),
          method: 'GET',
          credentials: 'same-origin',
        }),
        providesTags: [Tags.USER_PREF],
      }),
      updateUserPrefWithContext: builder.mutation({
        query: (queryArg) => ({
          url: ctxUrl('/api/user/prefs', queryArg.selectedK8sContexts),
          method: 'POST',
          headers: {
            'Content-Type': 'application/json;charset=UTF-8',
          },
          body: queryArg.body,
        }),
        invalidatesTags: (_result, error) =>
          !error || isPreferenceSavedLocallyError(error) ? [Tags.USER_PREF] : [],
        // Perform optimistic update
        onQueryStarted: async (queryArg, { dispatch, queryFulfilled }) => {
          // Optimistically update the cache with the new preferences
          const patchResult = dispatch(
            api.util.updateQueryData('getUserPref', queryArg.selectedK8sContexts, (draft) => {
              if (!draft) return;
              const { remoteProviderPreferences, ...otherPreferences } = queryArg.body;
              Object.assign(draft, otherPreferences);
              // Deep-merge remoteProviderPreferences so sibling keys (e.g.
              // catalogContent) are preserved when only the theme is being
              // updated via a partial body.
              if (remoteProviderPreferences && typeof remoteProviderPreferences === 'object') {
                draft.remoteProviderPreferences = {
                  ...(draft.remoteProviderPreferences ?? {}),
                  ...remoteProviderPreferences,
                };
              } else if ('remoteProviderPreferences' in queryArg.body) {
                draft.remoteProviderPreferences = remoteProviderPreferences;
              }
            }),
          );
          try {
            // Wait for the mutation to complete
            await queryFulfilled;
          } catch (rejection) {
            // A locally saved preference is still authoritative when only
            // remote synchronization enqueueing failed.
            if (!isPreferenceSavedLocallyError(rejection)) {
              patchResult.undo();
            }
          }
        },
      }),
      getLoggedInUser: builder.query({
        query: () => ({
          url: '/api/user',
          method: 'GET',
        }),
        transformResponse: normalizeLoggedInUser,
        // All callers share one cache entry per user session (client-side Redux store).
        // This does not affect other users—each browser has its own isolated store.
        serializeQueryArgs: ({ endpointName }) => endpointName,
      }),
      // Stopgap, not a duplicated schemas endpoint: @meshery/schemas does not
      // yet expose a provider-capabilities operation. It is explicitly "pending
      // the provider-capabilities schema tracked separately in the
      // identifier-uniformity program" (see @meshery/schemas cloudApi). Once
      // that schema lands, replace this with the generated mesheryApi query and
      // migrate consumers (incl. ui/utils/provider.ts).
      getProviderCapabilities: builder.query({
        query: () => '/api/provider/capabilities',
        method: 'GET',
        transformResponse: normalizeProviderCapabilities,
      }),
      getUserProfileSummaryById: builder.query({
        query: (queryArg) => ({
          url: `/api/user/profile/${queryArg.id}`,
          // Attempt JSON parsing on every response — success bodies are JSON,
          // and most error paths also return structured JSON via
          // writeJSONError. Fall back to the raw text for any non-JSON error
          // body (legacy upstreams, reverse proxies, etc.) so RTK Query
          // surfaces a readable error.data instead of throwing SyntaxError.
          responseHandler: async (response) => {
            const text = await response.text();
            if (!text) {
              return undefined;
            }
            try {
              return JSON.parse(text);
            } catch {
              return text;
            }
          },
        }),
        transformResponse: normalizeUserProfileSummary,
      }),
      getExtensionsByType: builder.query({
        query: () => ({
          url: '/api/provider/capabilities',
          method: 'GET',
          credentials: 'include',
        }),
        transformResponse: (response, _, type) => {
          if (!response?.extensions || !response?.extensions[type]) {
            return [];
          }

          try {
            const ExtensionPointSchemaValidator =
              require('../utils/ExtensionPointSchemaValidator').default;
            return ExtensionPointSchemaValidator(type)(response?.extensions[type]);
          } catch (error) {
            console.group('extension error');
            console.error(error);
            console.groupEnd();
            return [];
          }
        },
        providesTags: [Tags.PROVIDER_CAP],
      }),
      getFullPageExtensions: builder.query({
        query: () => ({
          url: '/api/provider/capabilities',
          method: 'GET',
          credentials: 'include',
        }),
        transformResponse: (response) => {
          if (!response?.extensions) {
            return [];
          }

          let extNames = [];
          for (var key of Object.keys(response.extensions)) {
            if (Array.isArray(response.extensions[key])) {
              response.extensions[key].forEach((comp) => {
                if (comp?.type === 'full_page') {
                  let ext = {
                    name: key,
                    uri: comp?.href?.uri,
                  };
                  extNames.push(ext);
                }
              });
            }
          }

          return extNames;
        },
        // Make sure we have proper tag
        providesTags: [Tags.PROVIDER_CAP],
      }),
      installProviderExtension: builder.mutation({
        query: (queryArg) => ({
          url: '/api/provider/extension/install',
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: queryArg,
        }),
        invalidatesTags: [Tags.PROVIDER_CAP],
      }),
      removeProviderExtension: builder.mutation({
        query: (queryArg) => ({
          url: '/api/provider/extension/remove',
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: queryArg,
        }),
        invalidatesTags: [Tags.PROVIDER_CAP],
      }),
      handleFeedbackFormSubmission: builder.mutation({
        query: (queryArg) => ({
          url: mesheryApiPath(`extensions/api/identity/users/notify/feedback`),
          method: 'POST',
          body: queryArg.userFeedbackRequestBody,
        }),
        invalidatesTags: ['users'],
      }),
      getAllUsers: builder.query({
        query: (queryArg) => ({
          url: `/api/identity/users`,
          params: {
            page: queryArg.page,
            pagesize: queryArg.pagesize,
            search: queryArg.search,
            order: queryArg.order,
            filter: queryArg.filter,
          },
        }),
        providesTags: ['users'],
      }),
      // Hand-written since @meshery/schemas 1.3.25: the teams endpoints were
      // reclassified as cloud-only in the schemas spec (meshery/schemas#1015),
      // which removed getTeams from the generated mesheryApi surface. Meshery
      // Server serves no /api/identity/orgs/{orgId}/teams route; it proxies the
      // provider's endpoint under /api/extensions, as for the other team calls
      // below, so the query lives here now, mirroring the generated hook's
      // argument shape.
      getTeams: builder.query({
        query: (queryArg) => ({
          url: mesheryApiPath(`extensions/api/identity/orgs/${queryArg.orgId}/teams`),
          params: {
            search: queryArg.search,
            order: queryArg.order,
            page: queryArg.page,
            pagesize: queryArg.pagesize,
          },
        }),
        providesTags: ['teams'],
      }),
      // Deliberately overrides the generated getUsersForOrg (this block sets
      // overrideExisting). Schemas points it at /api/identity/orgs/{orgId}/users,
      // which Meshery Server does not serve; the provider's endpoint is reached
      // through the server's /api/extensions proxy, like the other team calls
      // here, with the same parameters. It provides User_users, the tag the
      // user and team mutations below invalidate. Drop this override once
      // meshery/schemas#1650 is resolved.
      getUsersForOrg: builder.query({
        query: (queryArg) => ({
          url: mesheryApiPath(`extensions/api/identity/orgs/${queryArg.orgId}/users`),
          params: {
            page: queryArg.page,
            pageSize: queryArg.pageSize,
            search: queryArg.search,
            order: queryArg.order,
            filter: queryArg.filter,
            teamId: queryArg.teamId,
          },
        }),
        providesTags: ['User_users'],
      }),
      removeUserFromTeam: builder.mutation({
        query: (queryArg) => ({
          url: mesheryApiPath(
            `extensions/api/identity/orgs/${queryArg.orgId}/teams/${queryArg.teamId}/users/${queryArg.userId}`,
          ),
          method: 'DELETE',
        }),
        invalidatesTags: ['teams', 'User_users'],
      }),
      handleUserInvite: builder.mutation({
        query: (queryArg) => ({
          url: mesheryApiPath(`extensions/api/identity/orgs/${queryArg.orgId}/users/invite`),
          method: 'POST',
          body: queryArg.userInvite,
        }),
        // User_users is provided by getUsersForOrg above
        invalidatesTags: ['users', 'User_users'],
      }),
      getAccessToken: builder.query({
        query: () => ({
          url: `/api/token`,
        }),
        transformResponse: (response) => {
          return response?.token;
        },
      }),
    }),
    overrideExisting: true,
  });

export const {
  useGetExtensionsByTypeQuery,
  useLazyGetExtensionsByTypeQuery,
  useGetFullPageExtensionsQuery,
  useLazyGetFullPageExtensionsQuery,
  useGetLoadTestPrefsQuery,
  useUpdateLoadTestPrefsMutation,
  useHandleUserInviteMutation,
  useLazyGetTokenQuery,
  useGetUserPrefQuery,
  useLazyGetUserPrefQuery,
  useUpdateUserPrefMutation,
  useGetUserPrefWithContextQuery,
  useUpdateUserPrefWithContextMutation,
  useGetLoggedInUserQuery,
  useGetProviderCapabilitiesQuery,
  useHandleFeedbackFormSubmissionMutation,
  useGetAllUsersQuery,
  useRemoveUserFromTeamMutation,
  useInstallProviderExtensionMutation,
  useRemoveProviderExtensionMutation,
  useGetUserProfileSummaryByIdQuery,
} = userApi;

export const useGetUserByIdQuery = (id, options = {}) =>
  useGetUserProfileSummaryByIdQuery(
    {
      id,
    },
    // Absent or nil-UUID ids must always skip - a caller's explicit skip can
    // tighten but not loosen that invariant. Merging options first and forcing
    // skip last prevents `{skip: false}` in options from re-enabling the query
    // with an empty/zero UUID and reintroducing the 400/404 loop this wrapper
    // exists to prevent.
    { ...options, skip: !isResolvableOwnerId(id) || options?.skip },
  );

export const useGetUsersForOrgQuery = (queryArg, options = {}) =>
  userApi.endpoints.getUsersForOrg.useQuery(
    {
      orgId: queryArg?.orgId,
      page: queryArg?.page?.toString(),
      pageSize: queryArg?.pagesize?.toString(),
      search: queryArg?.search,
      order: queryArg?.order,
      filter: queryArg?.filter,
      teamId: queryArg?.teamId,
    },
    // Without an organization the request would go to orgs/undefined/users;
    // a caller's skip can tighten this but not loosen it.
    { ...options, skip: !queryArg?.orgId || options?.skip },
  );

export const useGetTeamsQuery = (queryArg, options) =>
  userApi.endpoints.getTeams.useQuery(
    {
      orgId: queryArg?.orgId,
      search: queryArg?.search,
      order: queryArg?.order,
      page: queryArg?.page?.toString(),
      pagesize: queryArg?.pagesize?.toString(),
    },
    options,
  );

export const useLazyGetTeamsQuery = () => {
  const [trigger, result, lastPromiseInfo] = userApi.endpoints.getTeams.useLazyQuery();

  // Keep the trigger's identity across renders: Sistent's team search field
  // rebuilds its debounced search from it and runs an empty search whenever it
  // changes, which would replace each search's results with the unfiltered list.
  const wrappedTrigger = useCallback(
    (queryArg, preferCacheValue?: boolean) =>
      trigger(
        {
          orgId: queryArg?.orgId,
          search: queryArg?.search,
          order: queryArg?.order,
          page: queryArg?.page?.toString(),
          pagesize: queryArg?.pagesize?.toString(),
        },
        preferCacheValue,
      ),
    [trigger],
  );

  return [wrappedTrigger, result, lastPromiseInfo] as const;
};

export const getProviderCapabilities = async () => {
  const res = await initiateQuery(userApi.endpoints.getProviderCapabilities);
  return res;
};

export const getUserAccessToken = async () => {
  const accessToken = await initiateQuery(userApi.endpoints.getAccessToken, {});
  return accessToken;
};

export const getUserProfile = async () => {
  const userProfile = await initiateQuery(userApi.endpoints.getLoggedInUser);
  return userProfile;
};

export const getSystemVersion = async () => {
  const res = await initiateQuery(api.endpoints.getSystemVersion);
  return res;
};

export const getAllUsers = async ({ page, pagesize, search }) => {
  // `skip` is a hook option and is not honored by the imperative
  // `query.initiate` call, so an empty search used to dispatch a users request
  // anyway. Return the empty result up front instead; the shape mirrors the
  // endpoint response the autocomplete caller reads (`data.data`).
  if (!search) {
    return {
      data: { data: [] },
      isSuccess: true,
      isError: false,
      isLoading: false,
      isFetching: false,
    };
  }
  const users = await initiateQuery(userApi.endpoints.getAllUsers, { page, pagesize, search });
  return users;
};

export { resolveSelectedOrganization };

export const useGetSelectedOrganization = () => {
  const {
    data: userPrefs,
    isLoading: isLoadingUserPrefs,
    error: errorLoadingUserPrefs,
  } = useGetUserPrefQuery();
  // Every organization, so the selected one is found even when it is not on
  // the server's default first page (otherwise this falls back to orgs[0]).
  const {
    data: allOrgs,
    isLoading: isLoadingAllOrgs,
    error: errorLoadingAllOrgs,
  } = useGetOrgsQuery({ pagesize: 'all' });

  const { selectedOrganization, didFallback } = resolveSelectedOrganization(
    allOrgs?.organizations,
    userPrefs,
  );

  return {
    selectedOrganization,
    allOrganizations: allOrgs?.organizations || [],
    didFallback,
    isLoading: isLoadingUserPrefs || isLoadingAllOrgs,
    isError: errorLoadingUserPrefs || errorLoadingAllOrgs,
    error: errorLoadingUserPrefs || errorLoadingAllOrgs,
  };
};

export const useGetSelectedWorkspace = () => {
  const {
    selectedOrganization,
    isLoading: isLoadingOrganizations,
    error: errorGetSelectedOrg,
  } = useGetSelectedOrganization();
  const {
    data: workspacesData,
    isError: isWorkspacesError,
    isLoading: isLoadingingWorkspaces,
    error: errorGetWorkspaces,
  } = useGetWorkspacesQuery(
    {
      page: 0,
      pagesize: 'all',
      order: 'updated_at desc',
      orgId: selectedOrganization?.id,
    },
    {
      skip: !selectedOrganization?.id,
    },
  );
  // const [updateSelectedWorkspace] = useUpdateSelectedWorkspaceMutation();
  const { data: userPrefs, isLoading: isLoadingPrefs } = useGetUserPrefQuery();
  const selectedWorkspaceID =
    userPrefs?.selectedWorkspaceForOrganizations?.[selectedOrganization?.id];

  const existingSelectedWorkspace = (workspacesData?.workspaces ?? []).find(
    (workspace) => workspace.id === selectedWorkspaceID,
  );

  const selectedWorkspace = existingSelectedWorkspace ?? workspacesData?.workspaces?.[0];

  const didFallback = !existingSelectedWorkspace;

  return {
    selectedWorkspace,
    didFallback,
    allWorkspaces: workspacesData?.workspaces,
    isLoading: isLoadingOrganizations || isLoadingingWorkspaces || isLoadingPrefs,
    isError: isWorkspacesError || errorGetSelectedOrg,
    error: errorGetWorkspaces || errorGetSelectedOrg,
  };
};

export const useUpdateSelectedOrganizationMutation = () => {
  const [updateUserPref, response] = useUpdateUserPrefMutation();

  const updateSelectedOrganization = (orgId) => {
    return updateUserPref({ selectedOrganizationId: orgId });
  };

  return [updateSelectedOrganization, response];
};

export const useUpdateSelectedWorkspaceMutation = () => {
  const { data: userPrefs } = useGetUserPrefQuery();
  const [updateUserPref, response] = useUpdateUserPrefMutation();

  const updateSelectedWorkspace = async (orgId, workspaceId) => {
    if (!userPrefs) {
      throw new Error('User preferences are not available');
    }

    return await updateUserPref({
      selectedWorkspaceForOrganizations: {
        ...(userPrefs.selectedWorkspaceForOrganizations || {}),
        [orgId]: workspaceId,
      },
    }).unwrap();
  };

  return [updateSelectedWorkspace, response];
};
