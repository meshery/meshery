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
| `FetchAllResults` | remote only | remote only | both | `from`, `to` remote only | suite for remote, inspection for local |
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
