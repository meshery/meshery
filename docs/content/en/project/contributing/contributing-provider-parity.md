---
title: Provider Parity
description: How the local and remote Provider implementations are kept in sync, and the parity test suite that guards them
categories: [contributing]
---

Meshery's `Provider` interface (`server/models/providers.go`) has two implementations that callers treat as interchangeable:

- `DefaultLocalProvider` answers from Meshery's own local database.
- `RemoteProvider` forwards to a remote provider backend over HTTP.

Because callers depend on both behaving the same way, an input that one implementation honours and the other silently ignores is a bug that only surfaces in production: a search box that filters nothing, an order that is never applied, a filter that returns the wrong set. `GetPerformanceProfiles` (the local provider dropped `search` and `order`) and `GetK8sContexts` (the local provider ignored `withStatus`) were two instances of this class, each found and fixed one at a time only after it caused a bug.

## The parity suite

`server/models/provider_parity_test.go` is a parity harness. For each list method it runs the same inputs against both implementations and asserts each one lets the input take effect, so a divergence fails in CI instead of in production.

The two implementations are observed differently by necessity:

- The **local** provider answers from its own stores, so "did the input take effect?" is read from the returned set: seed records, call the method, and assert the returned names reflect the search or order.
- The **remote** provider forwards to a backend, so the same question is read from the query params it sends. A fake backend (`httptest.Server`) records the query, and the test asserts the method forwarded `search` and `order`.

### Adding a domain

1. Seed the local provider through the matching persister, reusing `newMigratedDB` or an existing `newTestLocalProviderWith...` helper.
2. Add the method's case to the shared behaviour table (`listParitySearchOrderCases`), or a method-specific table if its inputs differ.
3. For the remote side, call `assertRemoteForwardsSearchOrder` with the method's capability `Feature` and a closure that invokes the method.

## Input-handling inventory

List methods on the `Provider` interface and how each implementation handles the list inputs. For the remote provider, "both" means it forwards the input as a query param; for the local provider, it means the input is passed through to its persister.

| Method | `search` | `order` | Other inputs |
| --- | --- | --- | --- |
| `GetPerformanceProfiles` | both | both | fixed in [#26733](https://github.com/meshery/meshery/pull/26733) |
| `GetEnvironments` | both | both | `filter` both |
| `GetMesheryPatterns` | both | both | `updatedAfter`, `visibility` both; `includeMetrics`, `populate` remote only |
| `GetMesheryFilters` | both | both | `visibility` both |
| `GetMesheryApplications` | both | both | `updatedAfter` both |
| `GetConnections` | both | both | `filter`, `status`, `kind`, `connType`, `name` both |
| `GetK8sContexts` | both | both | `withStatus`, `withCredentials` both |

### Known asymmetries

- `GetMesheryPatterns` forwards `includeMetrics` and `populate` on the remote provider, but the local provider does not apply them: the local persister neither computes per-design metrics nor populates related designs. This is a property of the local store rather than a dropped input, so the parity suite does not assert it.

## Related

- Issue [#26666](https://github.com/meshery/meshery/issues/26666): provider parity test suite.
