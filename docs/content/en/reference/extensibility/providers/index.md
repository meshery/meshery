---
title: "Extensibility: Providers"
description: Meshery uses providers to enrich the level of depth by which it manages cloud native infrastructure.
aliases:
- /extensibility/providers
---

Meshery offers _Providers_ as a point of extensibility. It has a built-in Local Provider, named **"Local"** and supports _Remote Providers_ that are designed to be pluggable. _Remote Providers_ offer a point of extension to users / integrators to deliver enhanced functionality such as authentication and authorization, using Meshery as a platform.

{{% alert color="info" title="Naming change" %}}
The built-in local provider was previously named **"None"** and is now named **"Local"**. Meshery Server accepts `"None"` as a backward-compatible alias on cookies, the `PROVIDER` environment variable, and `~/.meshery/config.yaml`, so existing sessions and configurations continue to work without changes.
{{% /alert %}}

1. **Extensibility points offer clean separation of Meshery's core functionality versus plugin functionality.**
   - See a list of [Meshery's extensions](https://meshery.io/extensions).
1. **Remote Providers should be able to offer custom RBAC, custom UI components, and custom backend components**
   - Dynamically loadable frameworks need to be identified or created to serve each of these purposes.

### What functionality do Providers offer?

The functionalities offered by a _Remote Provider_ may vary broadly between providers. Meshery offers extension points that Remote Providers are able to use to inject various functionalities that are specific to that provider.
Some examples include:

- **Authentication and Authorization**
  - Examples: session management, two factor authentication, LDAP integration.
- **Identity and Organization Management**
  - Examples: multi-tenant [Organizations]({{< ref "concepts/logical/organizations.md" >}}), teams as user groups, fine-grained roles and permissions.
  - Examples: per-organization identity providers (OAuth/OIDC single sign-on), custom domains, and branding/white-labeling.
- **Long-Term Persistence**
  - Examples: Storage and retrieval of performance test results.
  - Examples: Storage and retrieval of user preferences.
- **Enhanced Visualization**
  - Examples: Creation of a visual cloud native infrastructure topology.
  - Examples: Different charts (metrics), debug (log viewer), distributed trace explorers.
- **Reporting**
  - Examples: Using Meshery's GraphQL server to compose new dashboards.
- **Server Event Management**
  - Examples: Local event storage in database
  - Examples: Remote event synchronization (Remote providers only)

<a href="./images/providers.png">
<img src="./images/providers.png" width="50%" /></a>

  <figcaption>Figure: Selecting a provider in Meshery</figcaption>

## Types of providers

There are two types of providers defined in Meshery, `local` and `remote`.

- The **Local** provider is built into Meshery.
- **Remote providers** can be implemented by anyone or an organization that wishes to integrate with Meshery. Any number of Remote providers may be available in your Meshery deployment.

### Identity and Multi-Tenancy

The provider you choose determines whether Meshery is single-user or multi-tenant:

- With the **Local** provider, Meshery is **single-user**: there is no authentication, no identity, and no multi-tenancy. There are no [Organizations]({{< ref "concepts/logical/organizations.md" >}}), teams, or shared ownership — every resource belongs to the single local user.
- With a **Remote Provider**, Meshery is **multi-user and multi-tenant**. The provider supplies identity, and [Organizations]({{< ref "concepts/logical/organizations.md" >}}) become the unit of tenancy: they group users, own all Workspaces, Environments, Designs, and Connections, and carry the roles and permissions that govern access. A Remote Provider can extend an Organization further with its own identity provider, custom domain, and branding.

This is the central reason to use a Remote Provider for any shared, ongoing, or public-facing Meshery deployment — see [Recommended Production Deployment Settings](#recommended-production-deployment-settings) below. For the tenancy model itself, see [Organizations]({{< ref "concepts/logical/organizations.md" >}}).

### Default Installation Configuration

By default, Meshery installations **do not have a provider preselected**. This is an intentional design choice: upon first launch, users are presented with the provider selection UI, allowing them to make an informed choice among all available providers.

{{% alert color="info" title="Why no default provider?" %}} 
It might be tempting to preselect the Local provider (\"Local\") as the default; however, doing so would preclude selection of any other provider by new users who are unaware of other options being available. By leaving the provider unset, all users (whether individual or team-based) are presented with the full range of available providers on first use. 
{{% /alert %}}

### Recommended Production Deployment Settings

For production deployments, consider the following security best practices regarding provider selection:

- **Do not pre-select a provider** in the default installation configuration. Allow users to choose their provider at startup.
- **Use a Remote Provider** for production deployments to enforce user authentication and authorization, especially for public-facing Meshery instances.
- **Enforce a specific provider** using the `PROVIDER` environment variable only when you have a clear operational requirement to do so, such as locking a deployment to a particular identity provider.
- **Use `mesheryctl system provider set`** to explicitly configure a provider for a given context when needed.
- **Use `mesheryctl system provider reset`** to clear an enforced provider and return to the provider selection UI.
- **Vet the provider before you allow it.** A Remote Provider's capabilities document names the extension package Meshery downloads and loads, so selecting a provider decides whose code runs in Meshery UI's browser context and, where the package carries a server-side plugin, in-process inside Meshery Server. Prefer first-party and maintained providers, and pin what you have reviewed with [`SKIP_DOWNLOAD_EXTENSIONS`](#skip_download_extensions) and [`PROVIDER_CAPABILITIES_FILEPATH`](#provider_capabilities_filepath). See [Trusting an extension]({{< ref "installation/production/security-hardening.md#trusting-an-extension" >}}) for the full production guidance.

{{% alert color="warning" title="Provider selection is a code-trust decision" %}}
Beyond identity and persistence, the provider you select supplies loadable extension code.
Treat adding an unfamiliar Remote Provider the way you would treat adding an unfamiliar
binary to a production host. See
[Trusting an extension]({{< ref "installation/production/security-hardening.md#trusting-an-extension" >}})
and
[Authentication, Authorization & Identity]({{< ref "installation/production/authentication-and-identity.md" >}}).
{{% /alert %}}

#### AI Provider Usage in Production

When integrating AI providers with Meshery, apply the following additional controls:

- **Prefer local inference for sensitive environments** — use locally hosted models to prevent sensitive workload data from leaving your network boundary.
- **Rotate API keys and restrict to minimum scopes** — issue short-lived, least-privilege credentials and rotate them on a defined schedule.
- **Limit outbound network access to known provider endpoints** — use egress policies or firewall rules to allow only the specific AI provider hostnames your deployment requires.
- **Avoid logging prompts or model responses unless required** — treat model inputs and outputs as potentially sensitive; disable verbose logging by default and apply retention limits if logging is necessary.
- **Define an incident response plan for leaked API keys** — document revocation steps, affected-system audit procedures, and communication channels before an incident occurs.

### Remote Providers

The use of a Remote Provider, puts Meshery into multi-user mode and requires user authentication. This provides security for the public-facing Meshery UI as the remote provider enforces identity with authentication and authorization. You should also use a remote provider when your use of Meshery is ongoing or used in a team environment (used by multiple people). This can be seen when using Meshery Playground, where a user is prompted to login through the _Meshery Cloud_ remote provider. Visit [Meshery Playground](https://playground.meshery.io/) to experience this.

A specific provider can be enforced in a Meshery instance by passing the name of the provider with the env variable `PROVIDER`. This applies to both remote and local providers.

Name: **"Meshery"** (default), URL: `https://cloud.meshery.io`

- Enforces user authentication.
- Long-term persistence.
- Save environment setup.
- Retrieve performance test results.
- Events are stored locally and can be published to remote provider. [Read more about server events]({{< ref "project/contributing/contributing-server-events/index.md" >}})

Name: **"Digital Ocean"**, URL: `https://meshery.digitalocean.com`

- Alternate remote provider. Digital Ocean is not enabled in the default `PROVIDER_BASE_URLS` list; add its URL when setting that variable to use it.
- Same capability surface as the Meshery remote provider; choose based on your organization's account.

#### Example remote provider

Name: **"Acme"**

- Enforces user authentication.
- Long-term persistence.
- Save environment setup.
- Retrieve performance test results.
- Events are stored locally and can be published to remote provider. [Read more about server events]({{< ref "project/contributing/contributing-server-events/index.md" >}})
- Free to use.

### Local Provider

The use of the Local Provider, **"Local"**, puts Meshery into a single-user mode and does not require authentication. Use the Local provider when your use of Meshery is intended to be short-lived.

Name: **"Local"** (legacy alias: **"None"**)

- No user authentication.
- Immediate login - users are redirected directly to the dashboard without authentication prompts.
- Performance results are stored in the container-local database, including when
  remote shipping cannot proceed; local storage is ephemeral by default. See
  [Meshery Database]({{< ref "concepts/architecture/database/index.md" >}}) for
  the deployments that keep it.
- Locally installed navigator and account extensions are restored at startup
  from the local capabilities database. Install and removal operations retry
  restoration before changing extension state and fail if persisted capabilities
  cannot be read. A system database hard reset (`DELETE /api/system/database/reset`
  or GraphQL `resyncCluster` with `clearDB` and `hardReset`), including when
  initiated from a Remote provider admin session while the Local provider is
  registered, clears the live in-memory extension list and resets restore state
  while serializing against concurrent extension restores and mutations, so
  `/api/provider/capabilities` reports empty extensions immediately and
  subsequent installs do not resurrect pre-reset extensions.
- Environment setup not saved.
- Server events are stored locally in database. [Read more about server events]({{< ref "project/contributing/contributing-server-events/index.md" >}})
- Free to use.

#### Filtering local designs by update time

Use `updated_after` to list designs updated strictly after the cutoff. For
example, a design with a stored update time of `2025-01-02 03:04+05:30` has
zero seconds. A cutoff of `2025-01-01T21:34:00Z` excludes it because both
represent the same instant. An update one nanosecond later qualifies. The
response field `totalCount` includes all matching designs before pagination.

The Local Provider treats a cutoff without a time zone as UTC. Separate the
date and time with a space or `T`. Seconds are optional and can include a
fraction. Place `Z` or the numeric offset immediately after the time, as in
`03:04:00+05:30`. A date alone means midnight UTC.

The Local Provider ignores leading and trailing whitespace around a valid
timestamp. An empty cutoff leaves the list unfiltered by time. A whitespace-only
or otherwise invalid cutoff returns an empty list with `totalCount` set to zero.

#### Filtering local workspace designs by visibility

`GET /api/workspaces/{id}/designs` accepts repeated `visibility` query
parameters (such as `?visibility=private&visibility=published`, supporting
`private`, `public`, and `published`). The Local Provider applies the
`visibility` filter before counting `totalCount` and paginating the `designs`
page. Omitting `visibility` leaves the workspace design listing unfiltered by
visibility, while unrecognized values match no designs and return an empty
`designs` list.

#### Login Behavior

When the Local Provider is selected, users are immediately redirected to the Meshery dashboard without any authentication challenges. The login flow for the **"Local"** provider:

1. User selects **"Local"** provider from the provider selection UI (or it's enforced via the `PROVIDER` environment variable; `PROVIDER=None` is still accepted as a legacy alias)
2. The provider cookie is set and user is redirected to `/user/login`
3. `InitiateLogin` immediately redirects to `/` (dashboard) or to the originally requested page if a deep-link was preserved
4. User begins working with Meshery without any authentication barriers

This streamlined flow makes the Local Provider ideal for quick evaluations, demos, and single-user scenarios where authentication overhead is unnecessary.

## Provider Login Flow

Understanding how provider selection leads to authentication and dashboard access is important for both users and integrators.

### Interactive (Browser) Flow

1. **Provider Selection**: User visits Meshery and is presented with the provider selection UI at `/provider` (unless a provider is enforced via the `PROVIDER` environment variable)
2. **Provider Activation**: User selects a provider → Meshery sets a `meshery-provider` cookie and redirects to `/user/login?provider=<name>`
3. **Login Initiation**: The `/user/login` route resolves the provider and calls the provider's `InitiateLogin` method:
   - **For "Local"**: Immediately redirects to `/` (dashboard) or to the deep-link target if one was preserved
   - **For Remote Providers**: Redirects to the remote provider's OAuth login page (e.g., GitHub, Google)
4. **Post-Authentication**: After successful authentication, user is redirected to the dashboard or originally requested page

### Anonymous-User Login

When a Remote Provider offers the `PersistAnonymousUser` capability, Meshery
builds a request to that endpoint from the configured provider base URL. The
base URL must be absolute, use the HTTP or HTTPS scheme, and include a host;
the scheme is normalized to lowercase before the request. Use HTTPS for remote
providers: plain HTTP sends the anonymous `X-API-Key` header unencrypted and is
only appropriate for local development. If the URL is invalid, Meshery logs a
generic parse error without echoing the configured URL and redirects the user
to `/error` without contacting the provider. Request-construction and connection
errors retain only the validated `scheme://host` origin (or `<redacted-url>`).

### Enforced Provider Flow

When the `PROVIDER` environment variable is set (e.g., `PROVIDER=Local` or `PROVIDER=Meshery`):

1. At **server boot**, only that provider is registered. If the value is a remote, the Local Provider is not registered at all.
2. Provider selection UI is bypassed; cookie, header, and `?provider=` cannot select a different provider.
3. User is redirected directly to `/user/login`.
4. Login flow proceeds as described above based on provider type.
5. If `PROVIDER` is set but cannot be resolved to exactly one registered provider, Meshery refuses to start. It does not fall back to the chooser, to Local or to another remote. That includes a misspelled name and a name that no remote answering at startup publishes. A name that more than one answering remote publishes resolves to none of them.
6. The pinned provider is the deployment's only identity system. If it is a remote that is unavailable when users sign in, they cannot sign in until it is back; Meshery offers no other provider in its place. `PROVIDER=Local` likewise unregisters every remote, so no Remote Provider is offered or can be selected. A base URL or host never resolves to Local, even though Local keeps the primary remote's URL to build its package paths.
7. Changing `PROVIDER` on an existing deployment requires a restart. It is not a build-time flag. Re-login is required; data does not migrate between providers.

Provider enforcement is resolved before boot-time seeding. Model seeding,
connection seeding, and key seeding are provider-independent and run before any
user request when startup reaches those stages. A valid pin seeds the same
content as an unpinned startup; an invalid pin fails before seeding begins.
System events raised while seeding (the `For registrant ... imported ...`
summaries and any registration failures) are persisted to the same `events`
table.

{{% alert color="warning" title="Contributing: do not look a provider up by name at boot" %}}
Because enforcement empties the registration map of everything but the pinned
provider, server code that runs at boot must not resolve a provider by name from
`HandlerConfig.Providers` - `Providers["Local"]` yields a nil `Provider` on a
pinned deployment. Code needing to persist an event outside a user request takes
`HandlerConfig.SystemEventPersister` instead, which is wired directly to the
database and is independent of which providers are registered. Reaching into the
registration map for a sink is what made a pinned deployment panic at boot in
[#21584](https://github.com/meshery/meshery/issues/21584). Request-path code is
unaffected: it receives its provider from the request context, which enforcement
resolves consistently.
{{% /alert %}}

{{% alert color="warning" title="Contributing: a seeding fault must not terminate the server" %}}
Every boot seeding stage runs through `models.RunSeedStage`, which recovers a
panic raised inside that stage, logs it as
[`meshery-server-1483`]({{< ref "reference/error-codes.md" >}}) with
the stage name and stack trace, and lets the remaining stages run. A Meshery
Server with an incomplete registry is still useful and its operator can read the
error; one that exits at boot leaves them a crash loop and no UI to read it in.

`recover` reaches only the goroutine that deferred it, so wrapping a stage does
not cover a goroutine that stage spawns - a fault there would still take the
process down. A stage that spawns one therefore recovers at its own spawn site
and reports through the same `ErrSeedingStagePanic`, making the failure
indistinguishable in the log from one `RunSeedStage` caught itself. `SeedKeys`
(`server/models/keys_helper.go`), which parses `keys.csv` on a spawned
goroutine, is the only seeding callee that spawns one today; give any new one
the same deferred recover rather than widening `RunSeedStage`, which cannot
reach a child goroutine. Both halves are pinned by tests in `server/models`:
`TestRunSeedStageRecoversPanic` and
`TestSeedKeysChildGoroutinePanicIsContained`.
{{% /alert %}}

### Deep-Link Preservation

Meshery preserves the originally requested in-app destination - its path and query, plus its fragment where the browser captured one - on the entry paths that capture it: an unauthenticated first visit, which is routed through provider selection (`/provider`) with the page attached, and the **Sign In** control offered during an anonymous session, which sends the page the user is standing on. A session that expires mid-use takes neither path - it is sent to `/auth/login` carrying that page's own query but not the page itself - so re-authentication lands on the default page rather than the original destination.

- Where the destination is captured, the in-app URL is base64-encoded into a `ref` query parameter
- Meshery owns that destination for the rest of the flow: `InitiateLogin` records it in a one-shot, `HttpOnly` cookie on Meshery's own domain rather than trusting the value back out of the provider's auth chain, where a custom-domain bounce can rewrite it. A login carrying no `ref` deletes any cookie an abandoned earlier attempt left behind, so a stale destination cannot outrank this login's own
- When the provider returns to `/api/user/token`, that cookie supplies the destination and is deleted. Only if it is absent or empty does Meshery fall back to the `?ref=` the provider echoed back. A deployment that offers anonymous sessions writes no cookie at all, because its exit resolves the destination from the request in hand - which is how a Sign In taken during an anonymous session keeps its query
- The same validation gate runs at every entry point: the Local Provider's login, the Remote Provider's token handler, and the anonymous-session exit
- If validation fails, or no `ref` is present at all, the user lands on the default page for that provider - the dashboard (`/`) or a [provider-defined redirect](#provider-defined-redirects) target

**Example**: A user who has not yet selected a provider visits `https://meshery.example.com/extension/meshmap?mode=design` → redirected to provider selection and on to login, with the page carried in a `ref` parameter → after login, automatically returned to the extension with `mode=design` intact.

{{% alert color="info" title="Deep-Link Security" %}}
Deep-link targets are validated to prevent open redirect vulnerabilities and post-login redirect loops:

- A relative in-app path is used as-is. An absolute URL is accepted only when its host is Meshery's own, and is then reduced to its path and query; every other host is rejected. The host compared against is taken from `MESHERY_SERVER_CALLBACK_URL` when set, falling back to the request's `Host` - so a rewritten `Host` header cannot widen the test
- Protocol-relative values (`//host`) and backslashes in the path are rejected, because a browser reads either as the start of a new authority
- Routes whose job is to *start* authentication are rejected as destinations, otherwise the browser immediately re-enters the OAuth dance and the original target is lost: `/user/login`, `/auth/login`, `/api/user/token`, `/provider`, and `/login` (the Remote Provider's own login page, which a custom-domain bounce can synthesize into the `ref` it echoes back). The check runs on the normalized target as well as the decoded one, so encoded or fragment-hidden traversal onto one of those routes is caught too
{{% /alert %}}

## Runtime Configuration Options

Meshery provides runtime configuration options to control provider behavior:

For the full server-wide reference, including provider-independent settings such as tracing, policy evaluation, and storage paths, see [Meshery Server Environment Variables]({{< ref "installation/advanced/environment-variables.md" >}}).

### PROVIDER

This environment variable hard-enforces a specific provider at server boot: only that provider is registered, the chooser is skipped, and client hints cannot override it. This is useful for:
- Dedicated deployments where only one provider should be available
- Automated environments and CI/CD pipelines
- Simplified user experience when provider choice is predetermined

Accepted values:
- `Local` - Enforces the Local Provider (no authentication). `None` is accepted as a legacy alias.
- `Meshery` - Enforces the Meshery (Meshery Cloud) Remote Provider
- Any other registered remote provider name
- A remote provider's base URL as listed in `PROVIDER_BASE_URLS`

A URL resolves without contacting the provider. A name the provider publishes, such as `Meshery`, resolves only if its capabilities load at startup, from the provider or from [`PROVIDER_CAPABILITIES_FILEPATH`](#provider_capabilities_filepath) when that is set, and the server refuses to start otherwise. Remote providers register by host by default (skipping entries without a scheme or host and normalizing default ports, query strings, fragments, and trailing slashes); when distinct listed base URLs share a host, earlier entries are re-keyed to their normalized URLs so every distinct remote remains registered (while duplicate normalized URLs are skipped), and the host key resolves to the latest distinct entry. Same-hostname remote providers use URL-scoped session and redirect cookies so their logins do not overwrite each other.

A name must identify one remote, and it is matched only among the remotes whose capabilities load when the server starts. When more than one of them publishes the name set in `PROVIDER`, the server refuses to start rather than pin one of them, and its error lists each of their base URLs. This is the case whenever [`PROVIDER_CAPABILITIES_FILEPATH`](#provider_capabilities_filepath) is set and more than one remote is registered from `PROVIDER_BASE_URLS`, because every registered remote then publishes the file's `providerName`. A listed remote that does not answer at startup, with no capabilities file set, is left out of the match: it does not stop the server, and if another listed remote publishes the name, that remote is pinned. A `PROVIDER` that is also `Local`, a listed base URL or a registered host names that one registration instead, because those take precedence over a published name.

To tie sign-in to one identity system, set `PROVIDER` to the base URL of the remote you mean, or list only that URL in `PROVIDER_BASE_URLS`. A base URL is never matched against another remote, so no other provider can be pinned in its place.

Example: `PROVIDER=Local`

When set, users are automatically directed to the specified provider's login flow upon accessing Meshery.

### PROVIDER_CAPABILITIES_FILEPATH

This environment variable allows you to specify a local file path to load provider capabilities from a static JSON file instead of fetching them from the remote provider's `/capabilities` endpoint. This is useful for:
- Offline development and testing
- Environments with restricted network access
- Ensuring consistent provider capabilities across deployments

Every remote registered from `PROVIDER_BASE_URLS` loads this one file, so each of them publishes the file's `providerName`. To pin a remote with [`PROVIDER`](#provider) while this is set, list only that remote's URL in `PROVIDER_BASE_URLS`, or set `PROVIDER` to its URL; a `PROVIDER` naming the file's `providerName` while more than one remote is registered stops the server from starting.

Example: `PROVIDER_CAPABILITIES_FILEPATH=/path/to/capabilities.json`

### SKIP_DOWNLOAD_EXTENSIONS

This boolean environment variable controls whether Meshery downloads and refreshes provider extension packages. When set to `true`, Meshery will skip downloading extension packages even when new versions are available. This is particularly useful for:
- Development environments where you want to use locally modified extensions
- Deployments where extensions are pre-packaged or managed separately
- Reducing startup time and network bandwidth usage
- Preventing automatic updates to extension packages

Default: `false` (extensions are downloaded/refreshed)

Example: `SKIP_DOWNLOAD_EXTENSIONS=true`

**Note:** Extension downloads occur during:
- User login (via the TokenHandler)
- Provider capability refresh operations
- Release channel updates

When `SKIP_DOWNLOAD_EXTENSIONS` is enabled, existing extension packages will still be loaded if present, but no new versions will be retrieved.

**Security use:** because existing packages continue to load, this variable doubles as a
pin. Setting it to `true` holds a production deployment on an extension package you have
already reviewed instead of accepting whatever the provider publishes next. Pair it with
[`PROVIDER_CAPABILITIES_FILEPATH`](#provider_capabilities_filepath) when the capability set
itself should not drift, and see
[Trusting an extension]({{< ref "installation/production/security-hardening.md#trusting-an-extension" >}}).

## Design Principles: Meshery Remote Provider Framework

Meshery's Remote Provider extensibility framework is designed to enable the following functionalities:

1. **Pluggable UI Functionality**
   - Out-of-tree custom UI components with seamless user experience.
   - A system of remote retrieval of extension packages (ReactJS components and Golang binaries).

1. **Pluggable Backend Functionality**
   - Remote Providers have any number of capabilities unbeknownst to Meshery.

1. **Pluggable AuthZ**
   - Design an extensible role based access control system such that Remote Providers can determine their own set of controls. Remote Providers to return JWTs with custom roles, permission keys and permission keychains.

## Building a Provider

Meshery interfaces with providers through a Go interface. The Provider implementations have to be placed in the code and compiled together today. A Provider instance will have to be injected into Meshery when the program starts.

Meshery keeps the implementation of Remote Providers separate so that they are brought in through a separate process and injected into Meshery at runtime (OR) change the way the code works to make the Providers invoke Meshery.

### Verifying Compatibility With Golang Version Update

When Meshery is updated to a newer version of Golang, extension providers need to ensure their integrations remain compatible with the updated version. Changes in the Golang version can lead to compatibility issues, so it’s important to update your extension to align with Meshery’s new environment. For a detailed guide on how to verify and address any compatibility issues, refer to this [guide on verifying compatibility]({{< ref "reference/extensibility/verify-compatibility.md" >}}).

### Remote Provider Extension Points

Interwoven into Meshery’s web-based user interface are a variety of extension points. Each extension point is carefully carved out to afford a seamless user experience. Each extension point is identified by a name and type. The following Meshery UI extension points are available:

|**Name**   |**Type**   | **Description**  |
|---|---|---|
|navigator |Menu Items   |This is supposed to be a full page extension which will get a dedicated endpoint in the meshery UI. And will be listed in the meshery UI’s navigator/sidebar. Menu items may refer to full page extensions.   |
|userPrefs   |Single Component   |This is supposed to be remote react components which will get placed in a pre-existing page and will not have a dedicated endpoint. As of now, the only place where this extension can be loaded is the “User Preference” section under meshery settings.   |
|account   |Full Page   |Remote Reactjs components (or other) are placed in a pre-existing page and will have dedicated endpoint: `/extension/account`.   |
|collaborator |Single Component|This is supposed to be remote react components which will get placed in a pre-existing page and will not have a dedicated endpoint. Currently, placed at the Header component of Meshery UI. Its work is to show active Meshery users under the same remote provider.|
|/extension/\<your name here>|Full Page|The Provider package is unzipped into Meshery server filesystem under `~/.meshery/provider/<provider-name>/<package-version>`.|

Remote Providers must fulfill the following endpoints:

1. `/login` - return valid token
1. `/logout` - invalidate token
1. `/capabilities` - return capabilities.json

## UI Extension Points

All UI extensions will be hosted under the endpoint `<mesheryserver:port/provider>`.

### UserPrefs

The UserPrefs extension point expects and loads a component to be displayed into `/user/preferences` page.

### Navigator

The Navigator extension point loads a set of menu items to be displayed in the menu bar on the left hand side of the Meshery UI.

## Provider-Defined Redirects

Remote Providers can define custom URL redirects through the `redirects` field in the capabilities response. This allows providers to dynamically control how certain URL paths are handled by the Meshery server, enabling seamless navigation experiences for users.

### How Redirects Work

When Meshery server receives a request for a specific URL path, it checks if the connected Remote Provider has defined a redirect for that path in its capabilities. If a matching redirect is found, the server issues an HTTP permanent redirect (308) to the target URL.

### Configuring Redirects

Redirects are defined as a key-value map in the provider's capabilities response, where:
- **Key**: The source URL path to intercept (e.g., `/`)
- **Value**: The destination URL to redirect to (e.g., `/extension/meshmap`)

Example configuration in the capabilities response:

{{< code code=`"redirects": {
  "/": "/extension/meshmap",
  "/dashboard": "/extension/meshmap/dashboard"
}` >}}

### Use Cases

1. **Default Landing Page**: Redirect users from the root path (`/`) to a custom extension page.
2. **Custom Navigation**: Guide users to specific extension pages based on their workflow.
3. **URL Aliasing**: Create shorter or more memorable URLs that redirect to extension endpoints.

{{% alert color="info" title="Note" %}}
Redirects are evaluated before serving UI content. Only exact path matches are redirected.
{{% /alert %}}

## Capabilities Endpoint Example

Meshery Server will proxy all requests to remote provider endpoints. Endpoints are dynamically determined and identified in the _**capabilities**_ section of the `/capabilities` endpoint. Providers as an object have the following attributes (this must be returned as a response to `/capabilities` endpoint):
<details>
<summary>Capabilities Endpoint Example</summary>
{{< code code=`{
  "providerType": "remote",
  "packageVersion": "v0.1.0",
  "packageURL": "https://<hostname>/meshery-extensions-packages/provider.tar.gz",
  "providerName": "Meshery",
  "providerDescription": [
    "Persistent sessions",
    "Save environment setup",
    "Retrieve performance test results",
    "Free use"
  ],
  "extensions": {
    "navigator": [
      {
        "title": "Designer",
        "href": {
          "uri": "/meshmap",
          "external": false
        },
        "component": "/provider/navigator/meshmap/index.js",
        "icon": "/provider/navigator/img/meshmap-icon.svg",
        "link": true,
        "show": true,
        "children": [
          {
            "title": "View: Single Mesh",
            "href": {
              "uri": "/meshmap/mesh/all",
              "external": false
            },
            "component": "/provider/navigator/meshmap/index.js",
            "icon": "/provider/navigator/img/singlemesh-icon.svg",
            "link": false,
            "show": true
          }
        ]
      }
    ],
    "account": [
      {
          "title": "Overview",
          "onClickCallback": 1,
          "href": {
              "uri": "/account/overview",
              "external": false
          },
          "component": "/provider/account/profile/overview.js",
          "link": true,
          "show": true,
          "type": "full_page"
      },
      {
          "title": "Profile",
          "onClickCallback": 1,
          "href": {
              "uri": "/account/profile",
              "external": false
          },
          "component": "/provider/account/profile/profile.js",
          "link": true,
          "show": true,
          "type": "full_page"
      },
      {
          "title": "API Tokens",
          "onClickCallback": 1,
          "href": {
              "uri": "/account/tokens",
              "external": false
          },
          "component": "/provider/account/profile/tokens.js",
          "link": true,
          "show": true,
          "type": "full_page"
      }
    ],
    "userPrefs": [
      {
        "component": "/provider/userprefs/meshmap-preferences.js"
      }
    ],
    "collaborator": [
      {
        "component": "/provider/collaborator/avatar.js"
      }
    ]
  },
  "redirects": {
    "/": "/extension/meshmap"
  },
  "capabilities": [
    {
        "feature": "sync-prefs",
        "endpoint": "/user/preferences"
    },
    {
        "feature": "persist-results",
        "endpoint": "/results"
    },
    {
        "feature": "persist-result",
        "endpoint": "/result"
    },
    {
        "feature": "persist-metrics",
        "endpoint": "/result/metrics"
    },
    {
        "feature": "persist-smp-test-profile",
        "endpoint": "/user/test-config"
    },
    {
        "feature": "persist-performance-profiles",
        "endpoint": "/user/performance/profiles"
    },
    {
        "feature": "persist-schedules",
        "endpoint": "/user/schedules"
    },
    {
        "feature": "persist-meshery-patterns",
        "endpoint": "/patterns"
    },
    {
        "feature": "persist-meshery-filters",
        "endpoint": "/filters"
    },
    {
        "feature": "persist-meshery-applications",
        "endpoint": "/applications"
    },
    {
        "feature": "persist-meshery-pattern-resources",
        "endpoint": "/patterns/resource"
    },
    {
        "feature": "meshery-patterns-catalog",
        "endpoint": "/patterns/catalog"
    },
    {
        "feature": "meshery-filters-catalog",
        "endpoint": "/filters/catalog"
    },
    {
        "feature": "clone-meshery-patterns",
        "endpoint": "/patterns/clone"
    },
    {
        "feature": "clone-meshery-filters",
        "endpoint": "/filters/clone"
    },
    {
        "feature": "share-designs",
        "endpoint": "/api/content/design/share"
    },
    {
        "feature": "persist-connection",
        "endpoint": "/api/connection"
    }
  ]
}` >}}
</details>

#### Meshery Server Registration

Every Meshery server is capable of registering itself with the remote provider, considering that remote provider supports this feature as a capability.
On successful authentication with the remote provider, Meshery server registers itself by sending a POST request to the remote provider through the `persist-connection` capability. The body of the request should include information so as to uniquely identify Meshery server and its status.

Example of the request body. The `id` is the zero UUID serialized for the unset connection ID; the Meshery server ID is in `metadata.serverId`:

{{< code code=`{
  "id": "00000000-0000-0000-0000-000000000000",
  "kind": "meshery",
  "subType": "management",
  "type": "platform",
  "metadata": {
    "serverId": "xxxx-xxxxx-xxxx-xxxx",
    "serverVersion": "vx.x.x",
    "serverBuildSha": "xxxx-xxxxx",
    "serverLocation": "<protocol>://<hostname>:<port>"
  },
  "status": "connected",
  "credentialSecret": {"token": null},
  "skipCredentialVerification": false
}` >}}

## Configurable OAuth Callback URL

As of the release `v0.5.39`, Meshery Server has extended its capability to configure the callback URL for connected _Remote Providers_. This is helpful when you are deploying Meshery behind an ingress gateway or reverse proxy. You can specify a custom, redirect endpoint for the connected Remote Provider.
Let's understand this through an example deployment scenario below.

### Example Deployment Scenario: Meshery Cloud, Istio, and Azure Kubernetes Service

A user has deployed Meshery behind an Istio Ingress Gateway, and Istio is also behind an Application Gateway (e.g. AKS Application Gateway). Generally, when you use a GitHub Remote Provider for authentication, it redirects the request to the Istio Ingress Gateway FQDN. In this setup, redirection won't be successful because the Ingress Gateway is behind an additional Application Gateway. In this case, you have to define where the request should be redirected once it is authenticated from GitHub.

**_SOLUTION_**

You can define a custom callback URL by setting up the `MESHERY_SERVER_CALLBACK_URL` environment variable while installing Meshery.

**Example using Helm**

First, construct the URL in the format
```https://[CUSTOM_URL]/api/user/token```

- Where `[CUSTOM_URL]` is the URL where **Meshery server** will be or is installed. For example, `https://k8s-staging.test.io/`.
- And `api/user/token` is the **Auth Endpoint** and is appended at the end of your custom URL.

So, the final URL would look similar to
```https://k8s-staging.test.io/api/user/token```

{{% alert color="info" title="Note" %}}
Callback URL is not the same as Provider URL. In scenarios where Meshery server and Provider is installed on same server, pay attention to paths or subdomains.
{{% /alert %}}

Next, set the `MESHERY_SERVER_CALLBACK_URL` variable when running the `helm install`. Below is an example:

{{< code code="helm install meshery meshery/meshery --namespace meshery --set env.MESHERY_SERVER_CALLBACK_URL=https://k8s-staging.test.io/api/user/token" >}}

**NOTE**

If Meshery server is accessible in a path of the URL such as `https://k8s-staging.test.io/meshery`, then the callback URL will be `https://k8s-staging.test.io/meshery/api/user/token`.

## Managing your Remote Provider Extension Code

Remote Provider extensions are kept out-of-tree from Meshery (server and UI). You might need to build your extensions under the same environment and set of dependencies as Meshery. The Meshery framework of extensibility has been designed such that in-tree extensions can be safely avoided while still providing a robust platform from which to extend Meshery’s functionality. Often, herein lies the delineation of open vs. closed functionality within Meshery. Remote Providers can bring (plugin) what functionality that they want behind this extensible interface (more about Meshery extensibility), at least that is up to the point that Meshery has provided a way to plug that feature in.

Offering out-of-tree support for Meshery extensions means that:

1. source code to your Meshery extensions are not required to be open source,
1. liability to Meshery’s stability is significantly reduced, avoiding potential bugs in extended components.

Through clearly defined extension points, Meshery extensions may be offered as closed source capabilities that plug into open source Meshery code. To facilitate integration of your Meshery extensions, you might automate the building and releasing of your separate, but interdependent code repositories. You will be responsible for sustaining both your ReactJS and Golang-based extensions.
