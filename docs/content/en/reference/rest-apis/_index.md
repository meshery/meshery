---
title: REST API
description: Meshery REST API documentation
aliases:
- /reference/references/rest-apis/
- /reference/rest-apis/swagger
data: openapi
---

## Meshery REST API specifications

Meshery's REST API specifications are now maintained and published from the [meshery/schemas](https://github.com/meshery/schemas) repository.

- Published schemas: [schemas.meshery.io](https://schemas.meshery.io/)
- Source repository: [github.com/meshery/schemas](https://github.com/meshery/schemas)
- Contributor guide: [Schema-Driven Development](https://docs.meshery.io/project/contributing/contributing-schemas)

{{% alert color="info" title="Registry API paths" %}}Operations on Meshery's capabilities registry (models, components, relationships, categories, registrants, policies, and connection definitions) are canonically served under <code>/api/registry</code>. The legacy <code>/api/meshmodels</code> routes remain available as deprecated aliases of the same operations, and the singular <code>/api/meshmodel/components/register</code> registrant route is retained for backward compatibility, so existing clients keep working.{{% /alert %}}

Each of Meshery's APIs is subject to Meshery's authentication and authorization system. Meshery requires a valid token in order to allow clients to invoke its APIs.

<details>
  <summary>Authentication</summary>
  Requests to any of the API endpoints must be authenticated and include a valid JWT access token in the HTTP headers. The type of authentication is determined by the selected <a href='{{< ref "reference/extensibility/providers/index.md" >}}'>Providers</a>. Use of the Local Provider, "None", puts Meshery into single-user mode and uses minimal, intentionally insecure authentication.

  {{% alert color="dark" title="What are authentication tokens?" %}}Meshery authentication tokens allow users or systems to authenticate with Meshery Server via either its two clients, <a href='{{< ref "reference/mesheryctl/_index.md" >}}'>Meshery CLI</a> and <a href='{{< ref "reference/extensibility/api.md#how-to-get-your-token" >}}'>Meshery dashboard</a>, or its two APIs: <a href='{{< ref "reference/rest-apis/_index.md" >}}'>REST</a> or <a href='{{< ref "reference/graphql-apis.md" >}}'>GraphQL</a>. <p>Meshery's authentication token system provides secure access to Meshery's management features.</p>{{% /alert %}}
</details>

### How to get your token

There are two ways to get your authentication token:

<details>
  <summary>Meshery dashboard</summary>

Using the Meshery dashboard, you can get a copy of your authentication token by following these steps:
<br/>

1. Log into Meshery by selecting your identity provider of choice (typically found at <code style="
       color: inherit;
       padding: 0.2em 0.4em;
       margin: 0;
       font-size: 85%;
       word-break: normal;
       background-color: var(--color-primary-dark);
       border-radius: 0.25rem;
       ">http:\\{meshery-server}:9081/provider</code>)
   <br/>

2. Navigate to your user's avatar in the upper righthand corner and select "Get Token" from the dropdown of profile section:

<a href="images/MesheryTokenUI.png"><img class="content-image" alt="Meshery Dashboard" src="images/MesheryTokenUI.png" /></a>
<br/>

</details>

<details>
  <summary>Meshery CLI</summary>
  <br />
Using <a href='{{< ref "reference/mesheryctl/_index.md" >}}'>Meshery CLI</a>, you can get a copy of your authentication token by executing the following command:
  <br/>
  <br/>
  <pre class="codeblock-pre">
  <div class="codeblock"><div class="clipboardjs">mesheryctl system login</div></div>
  </pre>
  <br />
  <br />
  In order to use this command, you must have a web browser available on your system (this command cannot be executed on a headless system).

</details>

### How to access Meshery's REST API

<details>
  <summary>Example using curl</summary>
  <br />
Using curl, you can access Meshery's REST API by executing this command:
  <br/>
  <br/>
  <pre class="codeblock-pre">
  <div class="codeblock"><div class="clipboardjs">curl --location 'localhost:9081/api/&lt;endpoint&gt;' \
--header 'token: &lt;your-token&gt;\
--header 'Cookie: provider=Meshery; cloud.meshery.io_ref=/;token=&lt;your-token&gt;
</div>
</div>
  </pre>
  <br />
  <br />

</details>

#### Troubleshooting Authentication

If the request returns an authentication or authorization error (e.g. 401 Unauthorized or 403 Forbidden), verify that a valid Meshery token is included in both the token header and the token= value inside the Cookie header, as shown in the curl example above. See the [Meshery token documentation]({{< ref "reference/extensibility/api.md#how-to-get-your-token" >}}) for instructions on obtaining a token.
## Endpoints

See the published Meshery OpenAPI bundles in [meshery/schemas](https://github.com/meshery/schemas) for the authoritative REST API definitions.

With the Local Provider, `GET /api/system/events` returns the requested zero-based page in the response's `page` field. For example, `?page=2&pageSize=10` returns `"page": 2` and skips the first 20 matching events.

Event request bodies for `POST /api/system/events`, `PUT /api/system/events/status/{id}`, `PUT /api/system/events/status/bulk`, and `DELETE /api/system/events/bulk` are limited to 4 MiB. Larger bodies are rejected with `413 Request Entity Too Large`; other request-body read errors return `400 Bad Request`.

For `GET /api/registry/export`, `outputFormat` (legacy alias `output_format`, default `json`) accepts only `json` or `yaml`, and `fileType` (legacy alias `file_type`, default `oci`) accepts only `oci` or `tar`. If a canonical parameter is omitted or empty, a non-empty legacy alias is used; unsupported values for the selected parameter and repeated occurrences of either spelling are rejected with `400 Bad Request`.

Model import request bodies for `POST /api/registry/register` (and the deprecated `/api/meshmodels/register` alias) are limited to 4 MiB. Larger bodies are rejected with `413 Request Entity Too Large`; malformed or unreadable JSON payloads return `400 Bad Request`.

Performance load-test request bodies for `POST /api/perf/profile` and `GET /api/user/performance/profiles/{id}/run`, including SMP-compatible configurations, are limited to 4 MiB. Larger bodies are rejected with `413 Request Entity Too Large`; other request-body read errors return `400 Bad Request`.

Design clone, publish, and unpublish request bodies for `POST /api/pattern/clone/{id}`, `POST /api/pattern/catalog/publish`, and `DELETE /api/pattern/catalog/unpublish` are limited to 4 MiB. Larger bodies are rejected with `413 Request Entity Too Large`; malformed JSON or other request-body read errors return `400 Bad Request`.
