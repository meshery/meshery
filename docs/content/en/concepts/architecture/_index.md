---
title: Architecture
description: Overview of different individual components of Meshery architecture and how they interact as a system.
aliases:
- /architecture/
---

## Components, their Purpose, and Languages

Meshery and its components are written using the following languages and technologies.

| Components                                                           | Languages and Technologies                                                        |
| :------------------------------------------------------------------- | :-------------------------------------------------------------------------------- |
| Meshery Server                                                       | Golang, gRPC, GraphQL, [SMP](https://smp-spec.io)                                 |
|   [Meshery Database]({{< ref "concepts/architecture/database/index.md" >}})                | Golang, SQLite                                                                   |
| Meshery UI                                                           | ReactJS, NextJS, BillboardJS                                                      |
| Meshery Provider UI                                                  | ReactJS, NextJS                                                                   |
| [Meshery Operator]({{< ref "concepts/architecture/operator/index.md" >}})                  | Golang                                                                            |
|   [MeshSync]({{< ref "concepts/architecture/meshsync.md" >}})                        | Golang                                                                            |
|   [Broker]({{< ref "concepts/architecture/broker/index.md" >}})                            | Golang, NATS                                                                      |
| [Meshery CLI](#meshery-cli)                                          | Golang                                                                            |
| --- [Extensions]({{< ref "extensions/_index.md" >}}) ---                                    |                                                                                   |
| [Meshery Adapters]({{< ref "concepts/architecture/adapters.md" >}})                  | Golang, gRPC, [CloudEvents](https://cloudevents.io/)                              |
| [Meshery Remote Providers]({{< ref "reference/extensibility/providers/index.md" >}})                 | _any_ - must adhere to Meshery [Extension Points]({{< ref "reference/extensibility/_index.md" >}}) |
| [Envoy WASM Filters](https://github.com/layer5io/wasm-filters)     | Rust and C++                                                                      |

For an overview of how Meshery records, streams, and presents events, see the [Messaging Framework]({{< ref "concepts/architecture/messaging-framework/index.md" >}}). This page also describes the proposed alignment with CloudEvents and distinguishes design goals from implemented behavior.

## Deployments

Meshery deploys as a set of containers. Meshery's containers can be deployed to either Docker or Kubernetes. Meshery components connect to one another via gRPC requests. Meshery Server stores the location of the other components and connects with those components as needed. Typically, a connection from Meshery Server to Meshery Adapters is initiated from a client request (usually either `mesheryctl` or Meshery UI) to gather information from the Adapter or invoke an Adapter's operation.

Deploying a [Design]({{< ref "concepts/logical/designs.md" >}}) is one such request. Meshery Server resolves each component of the Design to the registrant of its model and, on that basis, either applies the component itself or delegates it to an Adapter - so a single deployment can involve both. See [**Deployment Engine**]({{< ref "concepts/architecture/deployment-engine/index.md" >}}).

### Adapters

In Meshery v0.6.0, Adapters will register with Meshery Server over HTTP POST. If Meshery Server is not available, Meshery Adapters will backoff and retry to connect to Meshery Server perpetually.

<a href="{{< static "images/meshery-architecture.webp" >}}" class="lightbox-image">
<img src="{{< static "images/meshery-architecture.webp" >}}" alt="Meshery core architecture showing Meshery Server and Adapters deployed in Docker or Kubernetes connecting to MeshSync, Meshery Broker, and Meshery Operator" width="50%" /></a>

_Figure: Meshery deploys inside or outside of a Kubernetes cluster_

#### Adapters and Capabilities Registry

Each Meshery Adapter delivers its own unique specific functionality. As such, at time of deployment, the Meshery Adapter will register its cloud native infrastructure-specific capabilities (its operations) with Meshery Server's capability registry.

<a href="images/meshery-adapter-operation-registration.svg" class="lightbox-image">
<img src="images/meshery-adapter-operation-registration.svg" alt="Meshery Adapter registering cloud native infrastructure operations with Meshery Server's capability registry" width="50%" /></a>

_Figure: Meshery Adapter Operation Registration_

### Clients

Meshery's REST API may be consumed by any number of clients. Clients need to present valid JWT token.

<a href="images/Meshery-client-architecture.webp" class="lightbox-image">
<img src="images/Meshery-client-architecture.webp" alt="Meshery clients (Meshery UI, mesheryctl, and scripts) interacting with Meshery Server over its API" width="50%" /></a>

_Figure: Clients use Meshery's [REST API]({{< ref "reference/rest-apis/_index.md" >}}), [GraphQL API]({{< ref "reference/graphql-apis.md" >}}), or a combination of both._

### Providers

As a point of extensibility, Meshery supports two types of [providers]({{< ref "reference/extensibility/providers/index.md" >}}): _Local_ and _Remote_.

<a href="images/Meshery-provider-architecture.webp" class="lightbox-image">
<img src="images/Meshery-provider-architecture.webp" alt="Meshery Provider architecture showing Local and Remote Providers integrating with Meshery Server" width="50%" /></a>
<figure>
  <figcaption>Figure: Meshery Provider architecture</figcaption>
</figure>

## Object Model

This diagram outlines logical constructs within Meshery and their relationships.

<a href="images/meshery_extension_points.svg" class="lightbox-image">
<img src="images/meshery_extension_points.svg" alt="Meshery Object Model illustrating logical constructs and extension points" width="50%" /></a>
<figure>
  <figcaption>Figure: Meshery Object Model</figcaption>
</figure>

## Meshery Operator and MeshSync

Meshery Operator is the multi-cluster Kubernetes operator that manages MeshSync and Meshery Broker.

<a href="images/meshery-operator-and-meshsync.svg" class="lightbox-image">
<img src="images/meshery-operator-and-meshsync.svg" alt="Meshery Operator managing MeshSync and Meshery Broker inside a Kubernetes cluster" width="50%" /></a>
<figure>
  <figcaption>Figure: Meshery Operator and MeshSync</figcaption>
</figure>

See the [**Operator**]({{< ref "concepts/architecture/operator/index.md" >}}) section for more information on the function of an operator and [**MeshSync**]({{< ref "concepts/architecture/meshsync.md" >}}) section for more information on the function of meshsync.

## Database

Meshery Server's database is responsible for collecting and centralizing the state of all elements under management, including infrastructure, application, and Meshery's own components. Meshery's database, while persisted to file, is treated as a cache.

<a href="images/meshery-database.webp" class="lightbox-image">
<img src="images/meshery-database.webp" alt="Meshery data persistence physical view showing Meshery Server SQLite, go map, and Remote Provider" width="50%" /></a>
<figure>
  <figcaption>Figure: Meshery Database</figcaption>
</figure>

_See the [**Database**]({{< ref "concepts/architecture/database/index.md" >}}) section for more information on the function of the database._

## Meshery Docker Extension

Meshery's Docker extension provides a simple and flexible way to design and operate cloud native infrastructure on top of Kubernetes using Docker containers. The architecture of this extension is designed to be modular and extensible, with each component serving a specific purpose within the overall deployment process.

<a href="images/meshery-docker-extension.svg" class="lightbox-image">
<img src="images/meshery-docker-extension.svg" alt="Extension UI and mesheryctl connecting to Extension VM, Meshery Server, and Meshery Adapters inside Docker Desktop VM, interacting with Meshery Operator and MeshSync in Kubernetes" width="50%" /></a>
<figure>
  <figcaption>Figure: Meshery Docker Extension</figcaption>
</figure>

## Meshery CLI

The Command Line Interface ( also known as [mesheryctl]({{< ref "guides/mesheryctl/working-with-mesheryctl.md" >}}) ) that is used to manage Meshery. Use `mesheryctl` to both manage the lifecycle of Meshery itself and to access and invoke any of Meshery's application and cloud native management functions.

### **Statefulness in Meshery components**

Some components within Meshery's architecture are concerned with persisting data while others are only
concerned with a long-lived configuration, while others have no state at all.

| Components        | Persistence  | Description                                                           |
| :---------------- | :----------- | :-------------------------------------------------------------------- |
| [mesheryctl]({{< ref "guides/mesheryctl/working-with-mesheryctl.md" >}})        | stateless    | command line interface that has a configuration file                  |
| [Meshery Adapters]({{< ref "concepts/architecture/adapters.md" >}})  | stateless    | interface with cloud native infrastructure on a transactional basis                |
| Meshery Server    | caches state | application cache is stored in `$HOME/.meshery/` folder               |
| [Meshery Providers]({{< ref "reference/extensibility/providers/index.md" >}}) | stateful     | location of persistent user preferences, environment, tests and so on |
| [Meshery Operator]({{< ref "concepts/architecture/operator/index.md" >}})  | stateless    | operator of Meshery custom controllers, notably MeshSync              |
| [MeshSync]({{< ref "concepts/architecture/meshsync.md" >}})          | stateless    | Kubernetes custom controller, continuously running discovery          |

### **Network Ports**

Meshery uses the following list of network ports to interface with its various components:

{{< network-ports >}}

See the [**Adapters**]({{< ref "concepts/architecture/adapters.md" >}}) section for more information on the function of an adapter.

### **Meshery Connections and their Actions**

| Connection Type | **Connect mesheryctl** | **Connect Meshery UI** | **Disconnect** | **Ad hoc Connectivity Test** | **Ongoing Connectivity Test** | **Synthetic Check** | **Deploy mesheryctl** | **Undeploy mesheryctl** | **Deploy Meshery UI** | **Undeploy Meshery UI** |
|---|---|---|---|---|---|---|---|---|---|---|
| Kubernetes clusters | `system start` | Upload kubeconfig | Click "X" on chip | On click of connection chip | Yes, via MeshSync | No | No | No | No | No |
| Grafana Servers | No | Enter IP/hostname into Meshery UI | Click "X" on chip | On click of connection chip | No | No | No | No | No | No |
| Prometheus Servers | No | Enter IP/hostname into Meshery UI | Click "X" on chip | On click of connection chip | Yes, when metrics are configured in a dashboard | Yes | No | No | No | No |
| [Meshery Adapters]({{< ref "concepts/architecture/adapters.md" >}}) | `system check` | Server to Adapter on every UI refresh | Click "X on" chip | Server to Adapter every click on adapter chip in UI | Server to Adapter every 10 seconds | - | Yes, as listed in meshconfig contexts | Yes, as listed in meshconfig contexts | Toggle switch needed | Toggle switch needed |
| [Meshery Operator]({{< ref "concepts/architecture/operator/index.md" >}}) | `system check` | Upon upload of kubeconfig | No | On click of connection chip in UI to Server to Kubernetes to Meshery Operator | No | - | `system start` | `system stop` | Upon upload of kubeconfig & Toggle of switch | Toggle of switch |
| [MeshSync]({{< ref "concepts/architecture/meshsync.md" >}}) | `system check` | follows the lifecycle of Meshery Operator | No | On click of connection chip in UI to Server to Kubernetes to Meshery Operator to MeshSync | Managed by Meshery Operator | On click of connection chip | follows the lifecycle of Meshery Operator | follows the lifecycle of Meshery Operator | follows the lifecycle of Meshery Operator | follows the lifecycle of Meshery Operator |
| [Broker]({{< ref "concepts/architecture/broker/index.md" >}}) | `system check` | follows the lifecycle of Meshery Operator | No | On click of connection chip in UI to Server to Brokers exposed service port | NATS Topic Subscription | On click of connection chip | follows the lifecycle of Meshery Operator | follows the lifecycle of Meshery Operator | follows the lifecycle of Meshery Operator | follows the lifecycle of Meshery Operator |

<br>

Please also see the [Troubleshooting Toolkit](https://docs.google.com/document/d/1q-aayRqx3QKIk2soTaTTTH-jmHcVXHwNYFsYkFawaME/edit#heading=h.ngupcd4j1pfm) and the [Meshery v0.7.0: Connection States (Kubernetes) Design Review](https://discuss.meshery.io/t/meshery-v0-7-0-connection-states-kubernetes-design-review/958)

## Architectural Concepts
