---
title: Provider Parity
description: How the local and remote Provider implementations are kept in sync, and the parity test suite that guards them
categories: [contributing]
weight: 28
---

Meshery's `Provider` interface (`server/models/providers.go`) has two implementations that callers treat as interchangeable:

- `DefaultLocalProvider` answers from Meshery's own local database.
- `RemoteProvider` forwards to a remote provider backend over HTTP.

Because callers depend on both behaving the same way, an input that one implementation honours and the other silently ignores is a bug that only surfaces in production: a search box that filters nothing, an order that is never applied, a filter that returns the wrong set. `GetPerformanceProfiles` (the local provider dropped `search` and `order`) and `GetK8sContexts` (the local provider ignored `withStatus`) were two instances of this class, each found and fixed one at a time only after it caused a bug.

## The parity suite

`server/models/provider_parity_test.go` is a parity harness for the original list cases. It runs the same search and order inputs against both implementations and asserts each one lets the input take effect, so a divergence fails in CI instead of in production. The suite and the `GetPerformanceProfiles` fix it guards were added in [#26733](https://github.com/meshery/meshery/pull/26733).

The two implementations are observed differently by necessity:

- The **local** provider answers from its own stores, so "did the input take effect?" is read from the returned set: seed records, call the method, and assert the returned names reflect the search or order.
- The **remote** provider forwards to a backend, so the same question is read from the query params it sends. A fake backend (`httptest.Server`) records the query, and the test asserts the method forwarded `search` and `order`.

`server/models/provider_parity_inputs_test.go` extends the harness to the other list methods and to the inputs the shared table does not cover:

- **Paging**: the second page of a list, on every method the suite covers.
- **Filters**: the inputs only some methods take, such as `status` or `visibility`. Each case stores one record the input selects and one it does not.
- **Unknown IDs**: looking up an ID that does not exist must be reported as not found by both implementations, not as an empty record or a failure. For each covered get-by-ID method, the remote check also asserts that the requested ID is a segment of the URL path, so a 404 from the wrong path cannot pass.

### Adding a domain

1. Seed the local provider through the matching persister, reusing `newMigratedDB` (and `stampUpdatedAt` to give records a deterministic order).
2. Reuse the shared `listParityCases` table: the same `search` and `order` cases drive every domain. Only add a method-specific case when the method takes inputs that table does not cover.
3. For a list method, add an entry to `parityLists`: how to seed it, and how to call it on each implementation. The search, order and paging tests then run on it. Add its other inputs to `TestProviderParity_FilterInputs`.
4. For a method that needs its own test, run both sides: `runLocalParity` reads whether the input took effect from the returned set, and `runRemoteParity` asserts the method forwarded the inputs by recording the query a fake backend receives (capability `Feature` plus a closure that invokes the method).

## Input-handling inventory

List methods on the `Provider` interface and how each implementation handles the list inputs. For the remote provider, "both" means it forwards the input as a query param, or in the URL path for an ID; for the local provider, it means the input is passed through to its persister. The "Enforced by" column says whether the parity suite asserts the "both" entries of the row ("suite") or the row rests on reading the code ("inspection"). "Paging" is `page` and `pagesize`.

| Method | `search` | `order` | Paging | Other inputs | Enforced by |
| --- | --- | --- | --- | --- | --- |
| `GetPerformanceProfiles` | both | both | both | none | suite |
| `GetEnvironments` | both | both | both | `filter`, `orgID` both | suite |
| `GetMesheryPatterns` | both | both | both | `updatedAfter`, `visibility` both; `includeMetrics`, `populate` remote only | suite |
| `GetMesheryFilters` | both | both | both | `visibility` both | suite |
| `GetMesheryApplications` | both | both | both | `updatedAfter` both | suite |
| `GetConnections` | both | both | both | `filter`, `status`, `kind`, `connType`, `name` both | suite |
| `GetK8sContexts` | both | both | both | `withStatus` both; `withCredentials` remote only | suite |
| `GetUserCredentials` | both | both | both | `userID` local only, the remote backend knows the user from the token | suite |
| `GetOrganizations` | both | both | both | `filter` remote only | suite |
| `GetWorkspaces` | both | both | both | `filter`, `orgID` both | suite |
| `GetConnectionsOfEnvironment` | both | both | both | `filter` both | suite |
| `GetEnvironmentsOfWorkspace` | both | both | both | `filter` both | suite |
| `GetDesignsOfWorkspace` | both | both | both | `filter` both; `visibility` remote only | suite |
| `GetMesheryPatternResources` | both | both | both | `name`, `namespace`, `typ`, `oamType` both | suite |
| `GetCatalogMesheryPatterns` | both | both | both | `class`, `technology`, `patternType` both; `includeMetrics`, `populate`, `orgID`, `workspaceID`, `userid` remote only | suite |
| `GetCatalogMesheryFilters` | both | both | both | none | suite |
| `GetUsersKeys` | both | both | remote only | `orgID` both, though the local provider only checks that it exists; `filter` remote only | inspection |
| `GetEvents` | both | both | both | `Category`, `Action`, `Severity`, `Status`, `ActedUpon` both; `Provider`, `Owner`, `SystemID` remote only. The local provider pages by `Offset` and `Limit` and only echoes `page`; the remote provider sends `page` and `Limit` | inspection |
| `FetchResults` | remote only | remote only | both | `profileID` both | suite for remote, inspection for local |
| `FetchAllResults` | remote only | remote only | both | `from`, `to` both | suite for remote and for local `from`, `to`; inspection for the other local inputs |
| `FetchSmiResults` | remote only | remote only | both | none | suite for remote, inspection for local |
| `SMPTestConfigFetch` | remote only | remote only | both | none | suite for remote, inspection for local |
| `GetViewsOfWorkspace` | both | both | both | `filter` both | inspection |
| `GetTeamsOfWorkspace` | both | both | both | `filter` both | inspection |
| `GetUsers` | remote only | remote only | remote only | `filter` remote only | inspection |
| `GetSchedules` | not an input | remote only | remote only | none | inspection |

### Known asymmetries

- `GetMesheryPatterns` forwards `includeMetrics` and `populate` on the remote provider, but the local provider does not apply them: the local persister neither computes per-design metrics nor populates related designs. This is a property of the local store rather than a dropped input, so the parity suite does not assert it.
- `GetUsers`, `GetSchedules` and `GetSchedule` are not supported by the local provider, which answers `ErrLocalProviderSupport`.
- `GetViewsOfWorkspace` and `GetTeamsOfWorkspace` pass their inputs on locally, but Meshery's own database has no views or teams tables, so the local provider always lists none.
- `GetOrganizations` and `GetUsersKeys` forward `filter` on the remote provider. The local provider reads the same argument as an `updated_at` lower bound instead.

The other "remote only" entries are inputs the local provider drops. When you make it honour one, change the entry to "both" and add the input to the suite in the same pull request.

## Related

- Issue [#26666](https://github.com/meshery/meshery/issues/26666): provider parity test suite.

## Inventory of the other methods

The table above lists the methods that return a page of records. This section covers every other method on the `Provider` interface, including the ones it embeds. It rests on reading the code, except for the get-by-ID methods that the parity suite looks up with an unknown ID.

The request and token arguments are left out. The remote provider uses them to authenticate with its backend, and the local provider has a single user and needs neither, with one exception: `DeleteUserCredential` reads the user from the request context and reports the credential as not found without one. For the same reason the local provider ignores `skipTokenCheck` on `SaveConnection`, `SaveEnvironment` and `SaveWorkspace`. The remote provider ignores it on `SaveConnection` too.

### Both providers act on the inputs

The local provider reads or writes its own database, and the remote provider sends the same IDs and payloads to its backend.

| Area | Methods | Input differences |
| --- | --- | --- |
| Designs | `SaveMesheryPattern`, `GetMesheryPattern`, `DeleteMesheryPattern`, `DeleteMesheryPatterns`, `CloneMesheryPattern`, `RemotePatternFile`, `GetDesignSourceContent` | `includeMetrics` of `GetMesheryPattern` is remote only. The local provider uses `path` of `RemotePatternFile` only for GitHub URLs; the remote provider always sends it |
| Design resources | `SaveMesheryPatternResource`, `GetMesheryPatternResource`, `DeleteMesheryPatternResource` | none |
| Filters | `SaveMesheryFilter`, `GetMesheryFilter`, `GetMesheryFilterFile`, `DeleteMesheryFilter`, `CloneMesheryFilter`, `RemoteFilterFile` | `resource`, the filter configuration, of `RemoteFilterFile` is remote only. The local provider uses its `path` only for GitHub URLs; the remote provider always sends it |
| Applications | `GetMesheryApplication`, `DeleteMesheryApplication`, `GetApplicationSourceContent` | none |
| Performance | `SavePerformanceProfile`, `GetPerformanceProfile`, `DeletePerformanceProfile`, `PublishResults`, `GetResult`, `PublishSmiResults`, `FetchSmiResult`, `SMPTestConfigStore`, `SMPTestConfigGet`, `SMPTestConfigDelete` | `page`, `pageSize`, `search` and `order` of `FetchSmiResult` are remote only |
| Connections | `SaveConnection`, `GetConnectionByID`, `UpdateConnection`, `UpdateConnectionById`, `UpdateConnectionStatusByID`, `UpdateConnectionStatusIf`, `DeleteConnection`, `DeleteMesheryConnection` | none |
| Kubernetes contexts | `SaveK8sContext`, `GetK8sContext`, `LoadAllK8sContext` | none |
| Credentials | `SaveUserCredential`, `GetCredentialByID`, `UpdateUserCredential`, `DeleteUserCredential` | none |
| Environments | `SaveEnvironment`, `GetEnvironmentByID`, `UpdateEnvironment`, `DeleteEnvironment`, `AddConnectionToEnvironment`, `RemoveConnectionFromEnvironment` | `orgID` of `GetEnvironmentByID` is remote only |
| Workspaces | `SaveWorkspace`, `GetWorkspaceByID`, `UpdateWorkspace`, `DeleteWorkspace`, `AddEnvironmentToWorkspace`, `RemoveEnvironmentFromWorkspace`, `AddDesignToWorkspace`, `RemoveDesignFromWorkspace`, `AddViewToWorkspace`, `RemoveViewFromWorkspace`, `AddTeamToWorkspace`, `RemoveTeamFromWorkspace` | `orgID` of `GetWorkspaceByID` is remote only |
| Events | `GetEventTypes`, `UpdateEventStatus`, `BulkUpdateEventStatus`, `MarkAllEventsRead`, `DeleteEvent`, `BulkDeleteEvent`, `PersistEvent`, `PersistClientEvent` | `userID` and `sysID` of `GetEventTypes` and `userID` of `MarkAllEventsRead` are local only, the remote backend knows the user from the token |
| Preferences | `RecordPreferences` | none |

### Stored on the server by both providers

These methods never contact the remote backend. Both providers act on the inputs and keep the data on the Meshery server:

- `PersistSystemEvent` writes the event to Meshery's own database.
- `ReadFromPersister`, `WriteToPersister` and `DeleteFromPersister` handle a user's preferences. On the remote provider, `RecordPreferences` also sends them to the backend.
- `ReadCapabilitiesForUser`, `WriteCapabilitiesForUser` and `DeleteCapabilitiesForUser` handle the provider capabilities saved for a user.
- `GetGenericPersister` returns the database handle and takes no input.

### Not supported by the local provider

These methods need a backend that can share content or run schedules. The local provider ignores their inputs and returns `ErrLocalProviderSupport`: `PublishCatalogPattern`, `UnPublishCatalogPattern`, `UnPublishCatalogFilter`, `ShareDesign`, `ShareFilter`, `SaveSchedule`, `GetSchedule`, `DeleteSchedule` and `ExtensionProxy`.

### No-ops on the local provider

These methods ignore their inputs and report no error, so a caller cannot tell that nothing happened:

- `PublishCatalogFilter` returns an empty body, unlike the other publish methods, which return `ErrLocalProviderSupport`.
- `SaveMesheryPatternSourceContent` stores nothing.
- `TokenHandler`, `SetJWTCookie`, `UnSetJWTCookie`, `GetSession`, `Logout` and `LogoutMesheryServer` do nothing, because the local provider has no session. `GetProviderToken` and `UpdateToken` return an empty token.

### Different by design

- `GetUserDetails` always returns the local user. `GetUserByID` returns that user for its own ID, and an empty body without an error for any other ID.
- `InitiateLogin`, `ExtractToken`, `HandleUnAuthenticated` and `GetProviderCapabilities` answer the HTTP request themselves. The local provider redirects or responds without contacting a backend. Only the local provider uses the `fromMiddleWare` flag of `InitiateLogin`.
- `PublishMetrics` sends the metrics to a remote backend on both providers. The local provider has no user token, so it uses the shared key for anonymous results.
- `CorrelatesConditions` tells callers whether the provider correlates event conditions.
- `Initialize`, `Name`, `GetProviderURL`, `GetProviderType`, `PackageLocation`, `SetProviderProperties`, `GetProviderProperties`, `SetKubeClient` and `GetKubeClient` read or set the provider's own state and take no input that could be dropped.
