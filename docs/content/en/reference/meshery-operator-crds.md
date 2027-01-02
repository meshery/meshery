---
title: Meshery Operator CRDs
description: Details of the Custom Resource Definitions included in Meshery Operator and used by its custom controllers.
aliases:
- /reference/references/meshery-operator-crds/
---

Included in [Meshery Operator]({{< ref "concepts/architecture/operator/index.md" >}}) are a couple of Kubernetes Custom Resource Definitions (CRDs) and a ConfigMap.

## Broker CRD

The CRD is used to configure [Broker]({{< ref "concepts/architecture/broker/index.md" >}}) instances in a cluster.

The full CRD definition is [`meshery.io_brokers.yaml`](https://github.com/meshery/meshery-operator/blob/master/config/crd/bases/meshery.io_brokers.yaml) in the Meshery Operator repository.

## YAML synopsis

The following section shows a summary of the structure of the Custom Resource and the required fields.

```yaml
apiVersion: meshery.io/v1alpha1
kind: Broker
metadata:
  name:
  namespace:
  labels:
    app:
    component:
    version:
  annotations:
    meshery/component-type:
spec:
  size:
```

### Broker CRD Properties

The following section outlines the fields and their descriptions

- **apiVersion** – API version being used. Must be **v1alpha1** as it's the only version supported at the moment.
- **kind** – Resource type. Must be set to **Broker**, also helps in querying for custom resources in the cluster using its plural form **brokers**
- **metadata** - The metadata section allows us to pass data that uniquely identifies a specific custom resource. For Broker, the following metadata is required
  - **name** : The name of this custom resource
  - **namespace**: The namespace that this custom resource will live in, usually **meshery** namespace
  - **labels**: labels are used to organize kubernetes objects and can be used to filter for objects either by kubectl or the Kubernetes API
    - **app**: The name of the application, in this case **meshery**
    - **component**: In the architecture diagram of meshery, the section that this application belongs to, for this case the **controller**
    - **version**: The current version of the meshery application as from its release
  - **annotations**: Annotations are used to provide non-identifying attributes of a resource i.e cannot be used in filtration, but are informational attributes of an object
    - **meshery/component-type**: The component type of this custom resource with respect to meshery design, for this case **management-plane**
- **spec**
  The specification section defines the desired state of our custom resource that Kubernetes can then use to take corrective measures to bring the cluster to.
  - **size**: The size is an integer value denoting the number of Broker instances that should be in one cluster, currently it is advised to have one Broker instance in a cluster but that can be scaled vertically up or down depending on load.

### Usage

The following section defines the usage for this Custom Resource.

### Example Use

```yaml
apiVersion: meshery.io/v1alpha1
kind: Broker
metadata:
  name: meshery-broker
  namespace: meshery
  labels:
    app: meshery
    component: controller
    version: v0.1.15
  annotations:
    meshery/component-type: management-plane
spec:
  size: 1
```
## MeshSync CRD

The MeshSync CRD is used as a configuration tool the [MeshSync]({{< ref "concepts/architecture/meshsync.md" >}}). The CRD is used to control the replica count for MeshSync instances, [Broker]({{< ref "concepts/architecture/broker/index.md" >}}) configuration and the resources that MeshSync watches and listens to in a cluster.

The full CRD definition is [`meshery.io_meshsyncs.yaml`](https://github.com/meshery/meshery-operator/blob/master/config/crd/bases/meshery.io_meshsyncs.yaml) in the Meshery Operator repository.

### YAML Synopsis

The following section shows a summary of the structure of the Custom Resource and the required fields.

```yaml
apiVersion: meshery.io/v1alpha1
kind: MeshSync
metadata:
  name:
  namespace:
  labels:
    app:
    component:
    version:
  annotations:
    meshery/component-type:
spec:
  size: 1
  broker:
    native:
      name:
      namespace:
  watch-list:
    apiVersion:
    data:
      blacklist:
      whitelist:
```

### MeshSync CRD Properties

The following section outlines the fields and their descriptions

- **apiVersion** – API version being used. Must be **v1alpha1** as it's the only version supported at the moment.

- **kind** – Resource type. Must be set to **MeshSync**, also helps in querying for custom resources in the cluster using its plural form **meshsyncs**

- **metadata** - The metadata section allows us to pass data that uniquely identifies a specific custom resource. For MeshSync, the following metadata is required

  - **name** : The name of this custom resource

  - **namespace**: The namespace that this custom resource will live in, usually **meshery** namespace
  - **labels**: labels are used to organize kubernetes objects and can be used to filter for objects either by kubectl or the Kubernetes API
    - **app**: The name of the application, in this case **meshery**
    - **component**: In the architecture diagram of meshery, the section that this application belongs to, for this case the **controller**
    - **version**: The current version of the meshery application as from its release
  - **annotations**: Annotations are used to provide non-identifying attributes of a resource i.e cannot be used in filtration, but are informational attributes of an object
    - **meshery/component-type**: The component type of this custom resource with respect to meshery design, for this case **management-plane**

- **spec**
  The specification section defines the desired state of our custom resource that Kubernetes can then use to take corrective measures to bring the cluster to.
  - **size**: The size is an integer value denoting the number of MeshSync instances that should be in one cluster, currently only one instance of MeshSync is supported.
  - **broker**:
    This section contains the configuration for [Broker](https://docs.meshery.io/concepts/architecture/broker)
    - **native**:
      Configuration instruction for a broker instance in the cluster.
      - **name**:
        The name of the broker application to be deployed.
      - **namespace**:
        The namespace that the broker would run in.
    - **custom**:
      Alternatively, one can supply the url to an already running instance of the broker. \* **url**: The URL to the external broker instance.
  - **watch-list**:
    The watch-list configures the resource types and events that MeshSync tracks or ignores in the Kubernetes cluster.
    - **whitelist**: `spec.watch-list.data.whitelist` is a string containing a JSON array. Each entry has a `Resource` in `<plural>.<version>.<group>` format (for example, `replicasets.v1.apps`) and an `Events` array containing the events to track (`ADDED`, `MODIFIED`, or `DELETED`).

      To set the whitelist rendered by the standalone `meshery-operator` Helm chart, set `meshery-meshsync.watchConfig.whitelist` in your values file to a YAML string containing the JSON array. For this override to take effect, the release must render it on the [MeshSync resource read by the agent at startup]({{< relref "guides/infrastructure-management/configuring-operator-meshsync-broker.md#scoping-discovery-with-the-watch-list" >}}).

      ```yaml
      meshery-meshsync:
        watchConfig:
          whitelist: '[{"Resource":"configmaps.v1.","Events":["ADDED"]}]'
      ```

      The chart renders the array as a string in the MeshSync resource. You can reuse a whitelist string saved from a rendered resource. Legacy array strings with an extra layer of single or double quotes, including the chart default, are also accepted.

      During rendering, the chart rejects non-string values, blank strings, and strings that lack the surrounding array brackets after unwrapping any legacy quotes. The bracket check leaves JSON parsing to MeshSync. To render an empty array, set `whitelist: '[]'`. MeshSync treats an empty array with no blacklist as a configuration error, so an empty whitelist alone does not configure discovery. Helm 3.6 can replace an explicit YAML `null` with the chart default before the subchart renders.
    - **blacklist**:
      Alternatively one can use the blacklist field to define resources that should be ignored by MeshSync. The resources and their respective events will not be tracked.
      The blacklist is an array of resources of the format **_resource.version.group_** format
      ```yaml
      '["namespaces.v1.","configmaps.v1."]'
      ```
    - **tier-config**: `spec.watch-list.data.tier-config` is an optional string containing a JSON object. Its `depth` field makes MeshSync fetch only the metadata of selected resource types. See [Choosing discovery depth]({{< relref "guides/infrastructure-management/configuring-operator-meshsync-broker.md#choosing-discovery-depth" >}}) for the format, the types it supports, and the MeshSync version it requires.

### Usage

The following section defines the usage for this Custom Resource

The Custom Resource is used to configure the [Broker]({{< ref "concepts/architecture/broker/index.md" >}}) and Events to be tracked by [MeshSync]({{< ref "concepts/architecture/meshsync.md" >}})

#### Example Use

```yaml
apiVersion: meshery.io/v1alpha1
kind: MeshSync
metadata:
  name: meshery-MeshSync
  namespace: meshery
  labels:
    app: meshery
    component: controller
    version: v0.1.15
  annotations:
    meshery/component-type: management-plane
spec:
  size: 1
  broker:
    native:
      name: meshery-broker
      namespace: meshery
  watch-list:
    apiVersion: v1
    data:
      whitelist: '[{"Resource":"namespaces.v1.","Events":["ADDED","MODIFIED","DELETED"]}]'
```

