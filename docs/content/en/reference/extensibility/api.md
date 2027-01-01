---
title: "Extensibility: APIs"
description: Meshery architecture is extensible, offering an array of extension points and REST and GraphQL APIs.
categories: [extensibility]
aliases:
- /extensibility/api
---

## Meshery's APIs

Each of Meshery's APIs are subject to the following authentication and authorization system. The REST and GraphQL APIs are available on the same network port you use to connect to Meshery UI, which is `9081/tcp` by default. Each of the API endpoints are exposed through [server.go](https://github.com/meshery/meshery/blob/master/server/router/server.go). Endpoints are grouped by function (e.g. `/api/system/version`). Additionally, [Remote Providers]({{< ref "reference/extensibility/providers/index.md" >}}) can extend Meshery's endpoints behind the `/api/extensions/` endpoint.

### API Reference

{{< tabs id="api-reference-tabs" >}}
REST API | fa fa-cube

<p>Meshery Server's REST API is available at <code>http://[hostname]:[port]/api/</code>.</p>

{{% alert color="dark" title="Meshery's REST API Reference" %}}
See [REST API Reference]({{< ref "reference/rest-apis/_index.md" >}}) Self-generated API documentation for Meshery's REST API. Documentation is generated from Meshery's Open API schema.
{{% /alert %}}

<!-- tab -->
GraphQL API | fa fa-globe

<p>Meshery Server's GraphQL API is available at <code>http://[hostname]:[port]/api/system/graphql/query</code>. A GraphQL request can be made as a POST request to the endpoint with the query as the payload. Meshery Server's GraphQL API supports two operations:</p>

- Queries for data retrieval.
- Mutations for creating, updating, and deleting data.

GraphQL subscriptions have been retired from Meshery Server; real-time updates use Server-Sent Events (such as `GET /api/system/events/subscribe` and `GET /api/system/controllers/status/subscribe`) and other surfaces use the [REST API]({{< ref "reference/rest-apis/_index.md" >}}).

<p>Explore the Meshery GraphQL API using the interactive Playground provided with Meshery instance at http://localhost:9081/api/system/graphql/playground.</p>

{{% alert color="dark" title="Meshery's GraphQL API Reference" %}}
See [GraphQL API Reference]({{< ref "reference/graphql-apis.md" >}}) Self-generated API documentation for Meshery's GraphQL API. The API can be explored interactively using the GraphQL Playground. Documentation is generated from Meshery's GraphQL schema. Each table below documents a GraphQL type.
{{% /alert %}}
{{< /tabs >}}

### Authentication

Requests to any of the API endpoints must be authenticated and include a valid JWT access token in the HTTP headers. Type of authentication is determined by the selected [Provider]({{< ref "reference/extensibility/providers/index.md" >}}). Use of the Local Provider, "None", puts Meshery into single-user mode and does not require authentication.

{{% alert color="dark" title="What are authentication tokens?" %}}
Meshery authentication tokens allow users or systems to authenticate with Meshery Server via either its two clients, [Meshery CLI]({{< ref "reference/mesheryctl/_index.md" >}}) and [UI]({{< ref "reference/extensibility/api.md#how-to-get-your-token" >}}), or its two APIs: [REST]({{< ref "reference/rest-apis/_index.md" >}}) or [GraphQL]({{< ref "reference/graphql-apis.md" >}}). 

Meshery's authentication token system provide secure access to Meshery's powerful management features.
{{% /alert %}}

### How to get your token

There are two ways to get your authentication token:

1. Meshery UI
2. Meshery CLI

Using Meshery UI, you can get a copy of your authentication token by following these steps:

1. Log into Meshery by selecting your identity provider of choice (typically found at `http://<meshery-server>:9081/provider`)
2. Navigate to your user's avatar in the upper righthand corner and select "Get Token" from the dropdown of profile section.

Using Meshery CLI, you can get a copy of your authentication token by executing this command:

{{< code code="mesheryctl system login" >}}

With a remote provider, this command opens your web browser so that you can sign in. With the Local provider (`mesheryctl system login -p Local`), it does not need a browser. To use a remote provider on a machine that has no browser, see [Log in from a machine without a browser]({{< ref "guides/mesheryctl/authenticate-with-meshery-via-cli/index.md#log-in-from-a-machine-without-a-browser" >}}).

{{% alert color="dark" title="How to use the token for requests to Meshery Rest API using API clients" %}}
Download your token from Meshery UI and copy the token value from the downloaded file, this will be used for authentication.
{{% /alert %}}
{{< code code=`meshery-provider: Meshery
token: your token` >}}
{{% alert color="dark" %}}
Navigate to the cookies section your API testing platform, to set the appropriate name and value for the cookie, then make sure to save the configured cookies to initiate the request. 

The request will be sent to the Meshery API using the configured cookies for authentication.
{{% /alert %}}

### Endpoints

Each of the API endpoints are exposed through [server.go](https://github.com/meshery/meshery/blob/master/server/router/server.go). Endpoints are grouped by function (e.g. `/api/mesh` or `/api/perf`).

Alternatively, [Remote Providers]({{< ref "reference/extensibility/providers/index.md" >}}) can extend Meshery's endpoints behind the `/api/extensions/` endpoint.

## Authorization

While Meshery only requires a valid token in order to allow clients to invoke its APIs, Remote Providers can optionally enforce key-based permissions.
