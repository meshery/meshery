---
title: GraphQL API Reference
description: Meshery GraphQL API Documentation and Reference
aliases:
- /reference/references/graphql-apis/
---

<!---
  This page mirrors the GraphQL schema at server/internal/graphql/schema/schema.graphql
  and is verified for parity by docs/tests/check_graphql_docs_sync.py in CI
  (.github/workflows/graphql-docs-sync-check.yml).
--->

Reference documentation for Meshery's GraphQL API. The API can be explored interactively using the GraphQL Playground at `http://localhost:9081/api/system/graphql/playground`, if you have built and are running Meshery Server from source. The authoritative source is the GraphQL schema at `server/internal/graphql/schema/schema.graphql`; CI verifies that every operation, type, enum, input, and field on this page matches it, and fails the check if the schema uses a construct the parity check cannot parse yet (for example field arguments, argument defaults, interfaces, unions, extensions, directives on type declarations, or several definitions on one line). Each table below documents a GraphQL type.

WARNING:
Fields that are deprecated are marked with **{warning-solid}**.

<!-- vale off -->

## `Query` type

The `Query` type contains the API's top-level entry points for all executable queries.

### `Query.fetchAllResults`

Query for fetching all results for profile ID.

###### **Returns** [`PerfPageResult!`](#perfpageresult).

#### **Arguments**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="queryfetchallresultsselector"></a>`selector` | [`PageFilter!`](#pagefilter) |  |

### `Query.fetchFilterCatalogContent`

Query for getting Filter Catalog from remote provider.

###### **Returns** [`[CatalogFilter!]!`](#catalogfilter).

#### **Arguments**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="queryfetchfiltercatalogcontentselector"></a>`selector` | [`CatalogSelector`](#catalogselector) |  |

### `Query.fetchPatternCatalogContent`

Query for getting Pattern Catalog from remote provider.

###### **Returns** [`[CatalogPattern!]!`](#catalogpattern).

#### **Arguments**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="queryfetchpatterncatalogcontentselector"></a>`selector` | [`CatalogSelector`](#catalogselector) |  |

### `Query.fetchPatterns`

Query for fetching all patterns with selector.

###### **Returns** [`PatternPageResult!`](#patternpageresult).

#### **Arguments**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="queryfetchpatternsselector"></a>`selector` | [`PageFilter!`](#pagefilter) |  |

### `Query.fetchResults`

Query for fetching all results for profile ID.

###### **Returns** [`PerfPageResult!`](#perfpageresult).

#### **Arguments**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="queryfetchresultsprofileid"></a>`profileID` | [`String!`](#string) |  |
| <a id="queryfetchresultsselector"></a>`selector` | [`PageFilter!`](#pagefilter) |  |

### `Query.fetchTelemetryComponents`

Query for telemetry components.

###### **Returns** [`[TelemetryComp]!`](#telemetrycomp).

#### **Arguments**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="queryfetchtelemetrycomponentscontexts"></a>`contexts` | [`[String!]`](#string) |  |

### `Query.getAvailableAddons`

Query details about Addons available (Eg. Prometheus and Grafana).

###### **Returns** [`[AddonList!]!`](#addonlist).

#### **Arguments**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="querygetavailableaddonsfilter"></a>`filter` | [`ServiceMeshFilter`](#servicemeshfilter) | Select Mesh Type. |

### `Query.getAvailableNamespaces`

Query available Namespaces in your cluster.

###### **Returns** [`[NameSpace!]!`](#namespace).

#### **Arguments**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="querygetavailablenamespacesk8sclusterids"></a>`k8sClusterIDs` | [`[String!]`](#string) |  |

### `Query.getControlPlanes`

Query Control Plane data for a Service Mesh (or all) in your cluster.

###### **Returns** [`[ControlPlane!]!`](#controlplane).

#### **Arguments**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="querygetcontrolplanesfilter"></a>`filter` | [`ServiceMeshFilter`](#servicemeshfilter) | Filter Control Plane Query. |

### `Query.getDataPlanes`

Query Data Plane information for a Service Mesh (or all) in your cluster.

For Linkerd, the proxy list includes both classic and native sidecars. When
`linkerd-proxy` runs as an init container with `restartPolicy: Always`, it can
appear as soon as Kubernetes reports its matching init container status, even
before application container statuses are available. Discovery skips one-shot
init containers such as `linkerd-init`.

For Istio and the `ALL_MESH` filter, the proxy list also includes `istio-proxy`
sidecars found in workload namespaces outside Istio's own control-plane
namespaces, still scoped to the requested cluster(s).

###### **Returns** [`[DataPlane!]!`](#dataplane).

#### **Arguments**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="querygetdataplanesfilter"></a>`filter` | [`ServiceMeshFilter`](#servicemeshfilter) | Filter Control Plane Query. |

### `Query.getKubectlDescribe`

Query for getting kubectl describe details with meshkit.

###### **Returns** [`KctlDescribeDetails!`](#kctldescribedetails).

#### **Arguments**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="querygetkubectldescribek8scontextid"></a>`k8scontextID` | [`String`](#string) |  |
| <a id="querygetkubectldescribekind"></a>`kind` | [`String!`](#string) | Built-in Kubernetes kind, case-insensitive (for example `Pod`). Custom resources and other unsupported kinds return an error; for causes and remediation, see [`ErrUnsupportedDescribeKind`]({{< ref "reference/error-codes.md#meshery-server-1540" >}}). |
| <a id="querygetkubectldescribename"></a>`name` | [`String!`](#string) |  |
| <a id="querygetkubectldescribenamespace"></a>`namespace` | [`String!`](#string) |  |

### `Query.getMeshModelSummary`

Query for MeshModel summary.

###### **Returns** [`MeshModelSummary!`](#meshmodelsummary).

#### **Arguments**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="querygetmeshmodelsummaryselector"></a>`selector` | [`MeshModelSummarySelector!`](#meshmodelsummaryselector) |  |

### `Query.getPerfResult`

Query for performance result.

###### **Returns** [`MesheryResult`](#mesheryresult).

#### **Arguments**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="querygetperfresultid"></a>`id` | [`ID!`](#id) |  |

### `Query.getPerformanceProfiles`

Query for fetching all results for profile ID.

###### **Returns** [`PerfPageProfiles!`](#perfpageprofiles).

#### **Arguments**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="querygetperformanceprofilesselector"></a>`selector` | [`PageFilter!`](#pagefilter) |  |

### `Query.resyncCluster`

Query to resync the cluster discovery.

###### **Returns** [`Status!`](#status).

#### **Arguments**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="queryresyncclusterk8scontextid"></a>`k8scontextID` | [`String!`](#string) |  |
| <a id="queryresyncclusterselector"></a>`selector` | [`ReSyncActions`](#resyncactions) | Selector to control several resync actions. |

## `Mutation` type

The `Mutation` type contains all the mutations you can execute.

All mutations receive their arguments in a single input object named `input`.

### `Mutation.changeAdapterStatus`

Change the Adapter Status.

###### **Input type:** `AdapterStatusInput`

#### **Arguments**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="mutationchangeadapterstatusadapter"></a>`adapter` | [`String!`](#string) | Name of the adapter to be deployed. |
| <a id="mutationchangeadapterstatustargetport"></a>`targetPort` | [`String!`](#string) | The port on which adapter will be deployed. |
| <a id="mutationchangeadapterstatustargetstatus"></a>`targetStatus` | [`Status!`](#status) | Desired status for the adapter: `ENABLED` deploys it, `DISABLED` undeploys it. Any other value is rejected with an error and changes nothing. |

###### **Returns** [`Status!`](#status).

### `Mutation.changeOperatorStatus`

Change the Operator Status.

Meshery Operator is installed once per cluster and shared by every connection to
that cluster. `targetStatus: DISABLED` uninstalls it for all of them - it is the
only way Meshery Server uninstalls the Operator; disconnecting, deleting, or
switching a connection to embedded mode never does. When other connections on
the same Meshery Server were using it, Meshery raises a warning event naming
them in `affectedConnectionIDs`. See
[One Operator per cluster]({{< ref "guides/infrastructure-management/kubernetes-connection-lifecycle.md#one-operator-per-cluster-shared-by-every-connection" >}}).

###### **Input type:** `OperatorStatusInput`

#### **Arguments**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="mutationchangeoperatorstatuscontextid"></a>`contextID` | [`String!`](#string) |  |
| <a id="mutationchangeoperatorstatustargetstatus"></a>`targetStatus` | [`Status!`](#status) | Desired status for Meshery Operator: `ENABLED` installs it, `DISABLED` uninstalls it. Any other value is rejected with an error and changes nothing. |

###### **Returns** [`Status!`](#status).

## Retired subscriptions and removed queries

GraphQL subscriptions (`type Subscription`) and the associated WebSocket transport have been retired from Meshery Server, along with the removed queries listed below (`server/internal/graphql/schema/schema.graphql`). Real-time surfaces now use Server-Sent Events (SSE), and other queries are served by the [REST API]({{< ref "reference/rest-apis/_index.md" >}}):

| Retired / Removed GraphQL Operation | Replacement Endpoint |
| ------------------------------------- | -------------------- |
| `Subscription.subscribeEvents` | `GET /api/system/events/subscribe` (SSE) |
| `Subscription.listenToMeshSyncEvents`, `Subscription.subscribeMeshSyncEvents` | No direct stream replacement exists (`GET /api/system/events/subscribe` streams user `events.Event` records only); use `GET /api/system/meshsync/resources` for a one-time resource snapshot |
| `Subscription.listenToOperatorState`, `Subscription.subscribeBrokerConnection`, `Subscription.subscribeMesheryControllersStatus` | `GET /api/system/controllers/status/subscribe` (SSE) |
| `Subscription.subscribeClusterResources`, `Query.getClusterResources` | `GET /api/system/meshsync/resources` and `GET /api/system/meshsync/resources/summary` (snapshot responses; clients must poll for changes) |
| `Subscription.subscribeConfiguration` | `GET /api/pattern` (designs/applications), `GET /api/filter` (no separate `/api/application` endpoint; poll for updates) |
| `Subscription.subscribeK8sContext` | `GET /api/integrations/connections?kind=kubernetes` (snapshot; refetch or poll for updates) |
| `Subscription.subscribeMeshModelSummary` | `GET /api/registry/components`, `GET /api/registry/relationships` (or deprecated `/api/meshmodels/{components,relationships}`; snapshot responses - refetch or poll for updates) |
| `Subscription.subscribePerfProfiles`, `Subscription.subscribePerfResults` | `GET /api/user/performance/profiles`, `GET /api/user/performance/profiles/{id}/results` (REST snapshots; clients must poll for updates - no live stream replacement exists) |
| `Query.getOperatorStatus` | `GET /api/system/controllers/operator/status` |
| `Query.getMeshsyncStatus`, `Query.deployMeshsync` | `GET /api/system/controllers/meshsync/status` (status); no direct REST replacement for `deployMeshsync` (see `PUT /api/integrations/connections/{connectionId}/controllers/config` or `POST /api/integrations/connections/{connectionId}/actions` with `setMeshsyncMode`) |
| `Query.getNatsStatus`, `Query.connectToNats` | `GET /api/system/controllers/broker/status` for status; `Query.connectToNats` has no direct REST replacement (`POST /api/integrations/connections/{connectionId}/actions` only accepts `setMeshsyncMode` and `flushMeshsync`) |

## Object types

Object types represent the resources that the Meshery GraphQL API can return.
They contain _fields_. Each field has its own type, which will either be one of the
basic GraphQL [scalar types](https://graphql.org/learn/schema/#scalar-types)
(e.g.: `String` or `Boolean`) or other object types. Fields may have arguments.
Fields with arguments are exactly like top-level queries, and are listed beneath
the table of fields for each object type.

For more information, see
[Object Types and Fields](https://graphql.org/learn/schema/#object-types-and-fields)
on `graphql.org`.

### `AddonList`

Details about the Addon Component.

#### **Fields**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="addonlistname"></a>`name` | [`String!`](#string) | Name. |
| <a id="addonlistowner"></a>`owner` | [`String!`](#string) | Owner. |

### `CatalogFilter`

#### **Fields**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="catalogfiltercatalog_data"></a>`catalog_data` | [`Map`](#map) |  |
| <a id="catalogfiltercreated_at"></a>`created_at` | [`String`](#string) |  |
| <a id="catalogfilterfilter_file"></a>`filter_file` | [`String!`](#string) |  |
| <a id="catalogfilterfilter_resource"></a>`filter_resource` | [`String!`](#string) |  |
| <a id="catalogfilterid"></a>`id` | [`ID!`](#id) |  |
| <a id="catalogfilterlocation"></a>`location` | [`Location!`](#location) |  |
| <a id="catalogfiltername"></a>`name` | [`String!`](#string) |  |
| <a id="catalogfilterowner"></a>`owner` | [`String!`](#string) |  |
| <a id="catalogfilterupdated_at"></a>`updated_at` | [`String`](#string) |  |
| <a id="catalogfiltervisibility"></a>`visibility` | [`String!`](#string) |  |

### `CatalogPattern`

#### **Fields**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="catalogpatterncatalog_data"></a>`catalog_data` | [`Map`](#map) |  |
| <a id="catalogpatterncreated_at"></a>`created_at` | [`String`](#string) |  |
| <a id="catalogpatternid"></a>`id` | [`ID!`](#id) |  |
| <a id="catalogpatternlocation"></a>`location` | [`Location!`](#location) |  |
| <a id="catalogpatternname"></a>`name` | [`String!`](#string) |  |
| <a id="catalogpatternowner"></a>`owner` | [`String!`](#string) |  |
| <a id="catalogpatternpattern_file"></a>`pattern_file` | [`String!`](#string) |  |
| <a id="catalogpatternupdated_at"></a>`updated_at` | [`String`](#string) |  |
| <a id="catalogpatternvisibility"></a>`visibility` | [`String!`](#string) |  |

### `Container`

#### **Fields**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="containercontainername"></a>`containerName` | [`String!`](#string) |  |
| <a id="containercontrolplanemembername"></a>`controlPlaneMemberName` | [`String!`](#string) |  |
| <a id="containerimage"></a>`image` | [`String!`](#string) |  |
| <a id="containerports"></a>`ports` | [`[Container_Port]`](#container_port) | args: NOT IMPLEMENTED. |
| <a id="containerresources"></a>`resources` | [`Any`](#any) | env: NOT IMPLEMENTED,. |
| <a id="containerstatus"></a>`status` | [`Container_Status`](#container_status) |  |

### `Container_Port`

#### **Fields**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="container_portcontainerport"></a>`containerPort` | [`Int!`](#int) |  |
| <a id="container_portname"></a>`name` | [`String`](#string) |  |
| <a id="container_portprotocol"></a>`protocol` | [`String!`](#string) |  |

### `Container_Status`

#### **Fields**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="container_statuscontainerid"></a>`containerID` | [`Any`](#any) |  |
| <a id="container_statuscontainerstatusname"></a>`containerStatusName` | [`String!`](#string) |  |
| <a id="container_statusimage"></a>`image` | [`String!`](#string) |  |
| <a id="container_statusimageid"></a>`imageID` | [`Any`](#any) |  |
| <a id="container_statuslaststate"></a>`lastState` | [`Any`](#any) |  |
| <a id="container_statusready"></a>`ready` | [`Boolean!`](#boolean) |  |
| <a id="container_statusrestartcount"></a>`restartCount` | [`Any`](#any) |  |
| <a id="container_statusstarted"></a>`started` | [`Boolean!`](#boolean) | image: String! imageID: String! containerID: String!. |
| <a id="container_statusstate"></a>`state` | [`Any`](#any) |  |

### `ControlPlane`

Control Plane data for a particular Mesh.

#### **Fields**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="controlplanemembers"></a>`members` | [`[ControlPlaneMember!]!`](#controlplanemember) | Members of the Mesh. |
| <a id="controlplanename"></a>`name` | [`String!`](#string) | Service Mesh Name. |

### `ControlPlaneMember`

Member Details.

#### **Fields**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="controlplanemembercomponent"></a>`component` | [`String!`](#string) | Component. |
| <a id="controlplanememberdata_planes"></a>`data_planes` | [`[Container!]`](#container) | DataPlanes. |
| <a id="controlplanemembername"></a>`name` | [`String!`](#string) | Name. |
| <a id="controlplanemembernamespace"></a>`namespace` | [`String!`](#string) | Namespace. |
| <a id="controlplanememberversion"></a>`version` | [`String!`](#string) | Version. |

### `DataPlane`

Data Plane for a particular Mesh.

#### **Fields**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="dataplanename"></a>`name` | [`String!`](#string) | Service Mesh Name. |
| <a id="dataplaneproxies"></a>`proxies` | [`[Container!]!`](#container) | Members of the Mesh. |

### `Error`

#### **Fields**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="errorcode"></a>`code` | [`String!`](#string) | Error Code. |
| <a id="errordescription"></a>`description` | [`String!`](#string) | Error Details. |

### `K8sContext`

#### **Fields**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="k8scontextconnectionid"></a>`connectionId` | [`String!`](#string) |  |
| <a id="k8scontextcreatedat"></a>`createdAt` | [`String!`](#string) |  |
| <a id="k8scontextcreatedby"></a>`createdBy` | [`ID!`](#id) |  |
| <a id="k8scontextdeploymenttype"></a>`deploymentType` | [`String!`](#string) |  |
| <a id="k8scontextid"></a>`id` | [`String!`](#string) |  |
| <a id="k8scontextkubernetesserverid"></a>`kubernetesServerId` | [`ID!`](#id) |  |
| <a id="k8scontextmesheryinstanceid"></a>`mesheryInstanceId` | [`ID!`](#id) |  |
| <a id="k8scontextname"></a>`name` | [`String!`](#string) |  |
| <a id="k8scontextowner"></a>`owner` | [`ID!`](#id) |  |
| <a id="k8scontextserver"></a>`server` | [`String!`](#string) |  |
| <a id="k8scontextupdatedat"></a>`updatedAt` | [`String!`](#string) |  |
| <a id="k8scontextversion"></a>`version` | [`String!`](#string) |  |

### `K8sContextsPage`

#### **Fields**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="k8scontextspagecontexts"></a>`contexts` | [`[K8sContext]!`](#k8scontext) |  |
| <a id="k8scontextspagetotal_count"></a>`total_count` | [`Int!`](#int) |  |

### `KctlDescribeDetails`

#### **Fields**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="kctldescribedetailsctxid"></a>`ctxid` | [`String`](#string) |  |
| <a id="kctldescribedetailsdescribe"></a>`describe` | [`String`](#string) |  |

### `Location`

#### **Fields**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="locationbranch"></a>`branch` | [`String`](#string) |  |
| <a id="locationhost"></a>`host` | [`String`](#string) |  |
| <a id="locationpath"></a>`path` | [`String`](#string) |  |
| <a id="locationtype"></a>`type` | [`String`](#string) |  |

### `MeshModelComponent`

#### **Fields**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="meshmodelcomponentcount"></a>`count` | [`Int!`](#int) |  |
| <a id="meshmodelcomponentname"></a>`name` | [`String!`](#string) |  |

### `MeshModelRelationship`

#### **Fields**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="meshmodelrelationshipcount"></a>`count` | [`Int!`](#int) |  |
| <a id="meshmodelrelationshipname"></a>`name` | [`String!`](#string) |  |

### `MeshModelSummary`

Type MeshModelComponentsSummary define the summary of a Mesh Model.

#### **Fields**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="meshmodelsummarycomponents"></a>`components` | [`[MeshModelComponent!]`](#meshmodelcomponent) |  |
| <a id="meshmodelsummaryrelationships"></a>`relationships` | [`[MeshModelRelationship!]`](#meshmodelrelationship) |  |

### `MeshSyncEvent`

#### **Fields**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="meshsynceventconnectionid"></a>`connectionID` | [`String!`](#string) |  |
| <a id="meshsynceventobject"></a>`object` | [`Any!`](#any) |  |
| <a id="meshsynceventtype"></a>`type` | [`String!`](#string) |  |

### `MesheryControllersStatusListItem`

#### **Fields**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="mesherycontrollersstatuslistitemconnectionid"></a>`connectionID` | [`String!`](#string) |  |
| <a id="mesherycontrollersstatuslistitemcontroller"></a>`controller` | [`MesheryController!`](#mesherycontroller) |  |
| <a id="mesherycontrollersstatuslistitemstatus"></a>`status` | [`MesheryControllerStatus!`](#mesherycontrollerstatus) |  |
| <a id="mesherycontrollersstatuslistitemversion"></a>`version` | [`String!`](#string) |  |

### `MesheryResult`

#### **Fields**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="mesheryresultcreated_at"></a>`created_at` | [`String`](#string) |  |
| <a id="mesheryresultmesh"></a>`mesh` | [`String`](#string) |  |
| <a id="mesheryresultmeshery_id"></a>`meshery_id` | [`String`](#string) |  |
| <a id="mesheryresultname"></a>`name` | [`String`](#string) |  |
| <a id="mesheryresultowner"></a>`owner` | [`String`](#string) |  |
| <a id="mesheryresultperformance_profile"></a>`performance_profile` | [`String`](#string) |  |
| <a id="mesheryresultrunner_results"></a>`runner_results` | [`Map`](#map) |  |
| <a id="mesheryresultserver_board_config"></a>`server_board_config` | [`String`](#string) |  |
| <a id="mesheryresultserver_metrics"></a>`server_metrics` | [`String`](#string) |  |
| <a id="mesheryresulttest_id"></a>`test_id` | [`String`](#string) |  |
| <a id="mesheryresulttest_start_time"></a>`test_start_time` | [`String`](#string) |  |
| <a id="mesheryresultupdated_at"></a>`updated_at` | [`String`](#string) |  |

### `NameSpace`

Type to define a k8s Namespace.

#### **Fields**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="namespacenamespace"></a>`namespace` | [`String!`](#string) | Namespace Name. |

### `NullString`

#### **Fields**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="nullstringstring"></a>`String` | [`String!`](#string) |  |
| <a id="nullstringvalid"></a>`Valid` | [`Boolean!`](#boolean) |  |

### `OperatorControllerStatus`

Controllers of Meshery Operator.

#### **Fields**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="operatorcontrollerstatusconnectionid"></a>`connectionID` | [`String!`](#string) |  |
| <a id="operatorcontrollerstatuserror"></a>`error` | [`Error`](#error) | Controller Error Log. |
| <a id="operatorcontrollerstatusname"></a>`name` | [`String!`](#string) | Controller Name. |
| <a id="operatorcontrollerstatusstatus"></a>`status` | [`Status!`](#status) | Controller Status. |
| <a id="operatorcontrollerstatusversion"></a>`version` | [`String!`](#string) | Controller Version. |

### `PatternPageResult`

#### **Fields**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="patternpageresultpage"></a>`page` | [`Int!`](#int) |  |
| <a id="patternpageresultpage_size"></a>`page_size` | [`Int!`](#int) |  |
| <a id="patternpageresultpatterns"></a>`patterns` | [`[PatternResult]`](#patternresult) |  |
| <a id="patternpageresulttotal_count"></a>`total_count` | [`Int!`](#int) |  |

### `PatternResult`

#### **Fields**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="patternresultcansupport"></a>`canSupport` | [`Boolean!`](#boolean) |  |
| <a id="patternresultcatalog_data"></a>`catalog_data` | [`Map`](#map) |  |
| <a id="patternresultcreated_at"></a>`created_at` | [`String`](#string) |  |
| <a id="patternresulterrmsg"></a>`errmsg` | [`String`](#string) |  |
| <a id="patternresultid"></a>`id` | [`ID!`](#id) |  |
| <a id="patternresultlocation"></a>`location` | [`Location!`](#location) |  |
| <a id="patternresultname"></a>`name` | [`String!`](#string) |  |
| <a id="patternresultowner"></a>`owner` | [`String!`](#string) |  |
| <a id="patternresultpattern_file"></a>`pattern_file` | [`String!`](#string) |  |
| <a id="patternresulttype"></a>`type` | [`NullString`](#nullstring) |  |
| <a id="patternresultupdated_at"></a>`updated_at` | [`String`](#string) |  |
| <a id="patternresultvisibility"></a>`visibility` | [`String!`](#string) |  |

### `PerfPageProfiles`

#### **Fields**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="perfpageprofilespage"></a>`page` | [`Int!`](#int) |  |
| <a id="perfpageprofilespage_size"></a>`page_size` | [`Int!`](#int) |  |
| <a id="perfpageprofilesprofiles"></a>`profiles` | [`[PerfProfile]`](#perfprofile) |  |
| <a id="perfpageprofilestotal_count"></a>`total_count` | [`Int!`](#int) |  |

### `PerfPageResult`

#### **Fields**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="perfpageresultpage"></a>`page` | [`Int!`](#int) |  |
| <a id="perfpageresultpage_size"></a>`page_size` | [`Int!`](#int) |  |
| <a id="perfpageresultresults"></a>`results` | [`[MesheryResult]`](#mesheryresult) |  |
| <a id="perfpageresulttotal_count"></a>`total_count` | [`Int!`](#int) |  |

### `PerfProfile`

#### **Fields**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="perfprofileconcurrent_request"></a>`concurrent_request` | [`Int!`](#int) |  |
| <a id="perfprofilecontent_type"></a>`content_type` | [`String`](#string) |  |
| <a id="perfprofilecreated_at"></a>`created_at` | [`String`](#string) |  |
| <a id="perfprofileduration"></a>`duration` | [`String!`](#string) |  |
| <a id="perfprofileendpoints"></a>`endpoints` | [`[String]`](#string) |  |
| <a id="perfprofileid"></a>`id` | [`String!`](#string) |  |
| <a id="perfprofilelast_run"></a>`last_run` | [`String`](#string) |  |
| <a id="perfprofileload_generators"></a>`load_generators` | [`[String]`](#string) |  |
| <a id="perfprofilemetadata"></a>`metadata` | [`Map`](#map) |  |
| <a id="perfprofilename"></a>`name` | [`String`](#string) |  |
| <a id="perfprofileowner"></a>`owner` | [`String!`](#string) |  |
| <a id="perfprofileqps"></a>`qps` | [`Int`](#int) |  |
| <a id="perfprofilerequest_body"></a>`request_body` | [`String`](#string) |  |
| <a id="perfprofilerequest_cookies"></a>`request_cookies` | [`String`](#string) |  |
| <a id="perfprofilerequest_headers"></a>`request_headers` | [`String`](#string) |  |
| <a id="perfprofileservice_mesh"></a>`service_mesh` | [`String`](#string) |  |
| <a id="perfprofiletotal_results"></a>`total_results` | [`Int`](#int) |  |
| <a id="perfprofileupdated_at"></a>`updated_at` | [`String`](#string) |  |

### `TelemetryComp`

#### **Fields**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="telemetrycompname"></a>`name` | [`String!`](#string) |  |
| <a id="telemetrycompspec"></a>`spec` | [`String!`](#string) |  |
| <a id="telemetrycompstatus"></a>`status` | [`String!`](#string) |  |

## Enumeration types

Also called _Enums_, enumeration types are a special kind of scalar that
is restricted to a particular set of allowed values.

For more information, see
[Enumeration Types](https://graphql.org/learn/schema/#enumeration-types)
on `graphql.org`.

### `MeshType`

Service Mesh Types.

| Value | Description |
| ----- | ----------- |
| <a id="meshtypeall_mesh"></a>`ALL_MESH` | All meshes that Meshery supports. |
| <a id="meshtypeapp_mesh"></a>`APP_MESH` | AWS App Mesh. |
| <a id="meshtypecilium_service_mesh"></a>`CILIUM_SERVICE_MESH` | Cilium Service Mesh. |
| <a id="meshtypecitrix_service_mesh"></a>`CITRIX_SERVICE_MESH` | Citrix Service Mesh. |
| <a id="meshtypeconsul"></a>`CONSUL` | Consul by HashiCorp. |
| <a id="meshtypeinvalid_mesh"></a>`INVALID_MESH` | Invalid Mesh. |
| <a id="meshtypeistio"></a>`ISTIO` | Istio Service Mesh. |
| <a id="meshtypekuma"></a>`KUMA` | Kuma. |
| <a id="meshtypelinkerd"></a>`LINKERD` | LinkerD Service Mesh. |
| <a id="meshtypenetwork_service_mesh"></a>`NETWORK_SERVICE_MESH` | Network Service Mesh. |
| <a id="meshtypenginx_service_mesh"></a>`NGINX_SERVICE_MESH` | NGINX Service Mesh. |
| <a id="meshtypeoctarine"></a>`OCTARINE` | Octarine Mesh. |
| <a id="meshtypeopen_service_mesh"></a>`OPEN_SERVICE_MESH` | Open Service Mesh. |
| <a id="meshtypetanzu"></a>`TANZU` | VMware Tanzu Service Mesh. |
| <a id="meshtypetraefik_mesh"></a>`TRAEFIK_MESH` | Traefik Mesh. |

### `MeshSyncEventType`

| Value | Description |
| ----- | ----------- |
| <a id="meshsynceventtypeadded"></a>`ADDED` |  |
| <a id="meshsynceventtypedeleted"></a>`DELETED` |  |
| <a id="meshsynceventtypemodified"></a>`MODIFIED` |  |

### `MesheryController`

| Value | Description |
| ----- | ----------- |
| <a id="mesherycontrollerbroker"></a>`BROKER` |  |
| <a id="mesherycontrollermeshsync"></a>`MESHSYNC` |  |
| <a id="mesherycontrolleroperator"></a>`OPERATOR` |  |

### `MesheryControllerStatus`

| Value | Description |
| ----- | ----------- |
| <a id="mesherycontrollerstatusconnected"></a>`CONNECTED` |  |
| <a id="mesherycontrollerstatusdeployed"></a>`DEPLOYED` |  |
| <a id="mesherycontrollerstatusdeploying"></a>`DEPLOYING` |  |
| <a id="mesherycontrollerstatusenabled"></a>`ENABLED` |  |
| <a id="mesherycontrollerstatusnotdeployed"></a>`NOTDEPLOYED` |  |
| <a id="mesherycontrollerstatusrunning"></a>`RUNNING` |  |
| <a id="mesherycontrollerstatusundeployed"></a>`UNDEPLOYED` |  |
| <a id="mesherycontrollerstatusunkown"></a>`UNKOWN` |  |

### `Status`

| Value | Description |
| ----- | ----------- |
| <a id="statusconnected"></a>`CONNECTED` | Connected (Applicable only for NATS status for now). |
| <a id="statusdisabled"></a>`DISABLED` | Disabled. |
| <a id="statusenabled"></a>`ENABLED` | Enabled. |
| <a id="statusprocessing"></a>`PROCESSING` | Processing. |
| <a id="statusunknown"></a>`UNKNOWN` | Unknown. |

## Scalar types

Scalar values are atomic values, and do not have fields of their own.
Basic scalars include strings, boolean values, and numbers. This schema also
defines various custom scalar values, such as types for times and dates.

This schema includes custom scalar types for identifiers, with a specific type for
each kind of object.

For more information, read about [Scalar Types](https://graphql.org/learn/schema/#scalar-types) on `graphql.org`.

### `Any`

### `Boolean`

Represents `true` or `false` values.

### `ID`

Represents a unique identifier that is Base64 obfuscated. It is often used to refetch an object or as key for a cache. The ID type appears in a JSON response as a String; however, it is not intended to be human-readable. When expected as an input type, any string (such as `"VXNlci0xMA=="`) or integer (such as `4`) input value will be accepted as an ID.

### `Int`

Represents non-fractional signed whole numeric values. Int can represent values between -(2^31) and 2^31 - 1.

### `Map`

### `String`

Represents textual data as UTF-8 character sequences. This type is most often used by GraphQL to represent free-form human-readable text.

### `Time`

## Input types

Types that may be used as arguments (all scalar types may also
be used as arguments).

Only general use input types are listed here. For mutation input types,
see the associated mutation type above.

For more information, read about [Scalar Types](https://graphql.org/learn/schema/#input-types) on `graphql.org`.

### `AddonStatusInput`

Input for changing Addon Status.

#### **Arguments**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="addonstatusinputk8scontextid"></a>`k8scontextID` | [`String!`](#string) | kubernetes context ID. |
| <a id="addonstatusinputselector"></a>`selector` | [`MeshType`](#meshtype) | Filter by Service Mesh. |
| <a id="addonstatusinputtargetstatus"></a>`targetStatus` | [`Status!`](#status) | Desired Status. |

### `CatalogSelector`

#### **Arguments**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="catalogselectorclass"></a>`class` | [`[String]`](#string) |  |
| <a id="catalogselectormetrics"></a>`metrics` | [`String`](#string) |  |
| <a id="catalogselectororder"></a>`order` | [`String!`](#string) |  |
| <a id="catalogselectororgid"></a>`orgID` | [`[String]`](#string) |  |
| <a id="catalogselectorpage"></a>`page` | [`String!`](#string) |  |
| <a id="catalogselectorpagesize"></a>`pagesize` | [`String!`](#string) |  |
| <a id="catalogselectorpatterntype"></a>`patternType` | [`[String]`](#string) |  |
| <a id="catalogselectorpopulate"></a>`populate` | [`[String]`](#string) |  |
| <a id="catalogselectorsearch"></a>`search` | [`String!`](#string) |  |
| <a id="catalogselectortechnology"></a>`technology` | [`[String]`](#string) |  |
| <a id="catalogselectoruserid"></a>`userid` | [`[String]`](#string) |  |
| <a id="catalogselectorworkspaceid"></a>`workspaceID` | [`[String]`](#string) |  |

### `MeshModelSummarySelector`

#### **Arguments**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="meshmodelsummaryselectortype"></a>`type` | [`String!`](#string) |  |

### `PageFilter`

#### **Arguments**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="pagefilterfrom"></a>`from` | [`String`](#string) |  |
| <a id="pagefiltermetrics"></a>`metrics` | [`String`](#string) |  |
| <a id="pagefilterorder"></a>`order` | [`String`](#string) |  |
| <a id="pagefilterpage"></a>`page` | [`String!`](#string) |  |
| <a id="pagefilterpagesize"></a>`pageSize` | [`String!`](#string) |  |
| <a id="pagefilterpopulate"></a>`populate` | [`[String]`](#string) |  |
| <a id="pagefiltersearch"></a>`search` | [`String`](#string) |  |
| <a id="pagefilterto"></a>`to` | [`String`](#string) |  |
| <a id="pagefilterupdated_after"></a>`updated_after` | [`String`](#string) |  |
| <a id="pagefiltervisibility"></a>`visibility` | [`[String!]`](#string) |  |

### `ReSyncActions`

Type ReSyncActions define the actions involved during resync.

#### **Arguments**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="resyncactionsresync"></a>`ReSync` | [`String!`](#string) |  |
| <a id="resyncactionscleardb"></a>`clearDB` | [`String!`](#string) |  |
| <a id="resyncactionshardreset"></a>`hardReset` | [`String!`](#string) |  |

### `ServiceMeshFilter`

Filter Control Plane Query.

#### **Arguments**

| Name | Type | Description |
| ---- | ---- | ----------- |
| <a id="servicemeshfilterk8sclusterids"></a>`k8sClusterIDs` | [`[String!]`](#string) |  |
| <a id="servicemeshfiltertype"></a>`type` | [`MeshType`](#meshtype) | Filter by Service Mesh. |
