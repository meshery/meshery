---
title: Contributing to Meshery UI
description: How to contribute to Meshery UI (web-based user interface).
categories: [contributing]
aliases: [/project/contributing/contributing-ui]
---

## <a name="contributing-ui">UI Contribution Flow</a>

Meshery UI is built on React and Next.js. In nearly all cases, while contributing to Meshery UI, you will need to build and run Meshery Server as well. Meshery Server is written in `Go` (Golang) and leverages Go Modules. To make building of each component easier a `Makefile` is included in the main repository folder. Use `make` to build any and all components.

## Architecture

The following is a list of top-level frameworks, libraries, design system used in Meshery UI.

- [NextJS](https://nextjs.org/) - Server and router
- [ReactJS](https://reactjs.org/) - User Interface library
- [Material UI](https://material-ui.com/) - Design System
- [BillboardJS](https://naver.github.io/billboard.js/) - Charting library, used for exposing Grafana and Prometheus-collected metrics
- [CytoscapeJS](https://js.cytoscape.org/) - a visualization tool for canvas-based, visual topology (networks)

### Where to find UI code

Start a feature or bug fix by finding the affected route in [`ui/pages/`](https://github.com/meshery/meshery/tree/master/ui/pages). Next.js maps these files to URLs. [`ui/pages/_app.tsx`](https://github.com/meshery/meshery/blob/master/ui/pages/_app.tsx) sets up the shared application shell and providers for those pages.

- **Page behavior and reusable components** live in [`ui/components/`](https://github.com/meshery/meshery/tree/master/ui/components). Follow the page's imports to find the component responsible for the behavior you want to change. See the [Sistent guide]({{< ref "project/contributing/ui/sistent" >}}) for shared controls and theme tokens.
- **Server data and application state** live in different parts of the UI. [`ui/rtk-query/`](https://github.com/meshery/meshery/tree/master/ui/rtk-query) defines API calls and their cached results. [`ui/store/`](https://github.com/meshery/meshery/tree/master/ui/store) configures Redux and contains slices for shared client state.
- **Tests** cover individual components and complete user flows. Look for nearby `.test.ts` or `.test.tsx` files for Vitest examples. Playwright scenarios that exercise the running application live in [`ui/tests/e2e/`](https://github.com/meshery/meshery/tree/master/ui/tests/e2e). See the [UI testing guide]({{< ref "project/contributing/ui/tests" >}}) for the Playwright setup.

### Build System

Meshery UI and Provider UI use [Next.js](https://nextjs.org/) with [SWC](https://swc.rs/) (Speedy Web Compiler) for fast builds and optimal performance.

### Catalog Content preference saves

If a Catalog Content preference save fails, the switch and catalog visibility return to the last successfully saved value. The switch is disabled while its save or a preference refetch is active, preventing overlapping choices from being rolled back out of order.

Catalog-only saves use the shared `CATALOG_CONTENT_PREFERENCE_KEY` mutation cache key. The application shell syncs changed saved catalog values through `useSyncCatalogContentPreference`, separately from asynchronous bootstrap work. It skips values received during an active save, and ending a save does not replay an older cached value over the page's optimistic choice or explicit rollback. Keep this coordination when changing either preference controls or shell initialization.

## Schema-Driven UI Development

Meshery UI uses a schema-driven approach where components and forms are generated from JSON schemas. This enables dynamic UI adaptation, consistent validation, and type-safety across the application.

**⚠️ Required Reading:** Before contributing, you must read the [Schema-Driven UI Development Guide]({{< ref "project/contributing/ui/schemas" >}}) to understand how Meshery's UI components are generated and maintained using schemas.

## Meshery Extensions

Meshery extensions are separately-published bundles that Meshery UI loads at runtime and hands a bag of injected capabilities and a shared event bus. Because there is no compile-time link across that boundary, a renamed key or event literal becomes a silent runtime no-op rather than a build failure. If your change touches `NavigatorExtension`, `mesheryEventBus`, or anything an extension reads, see the [Extension Contract and Event Bus guide]({{< ref "project/contributing/ui/extension-contract" >}}).

## Meshery Server APIs

The [API overview]({{< ref "reference/extensibility/api.md" >}}) in the Extensibility guide offers high-level insight, while each API reference (below) offers details pertaining to each API endpoints' behavior and use.

### REST API

Meshery provides a REST API available through the default port of `9081/tcp` at `<hostname>:<port>/api/`. See the [REST API Reference]({{< ref "reference/rest-apis/_index.md" >}}) for a complete list of endpoints available with short description of their purpose and example code.

### GraphQL API

Meshery provides a GraphQl API available through the default port of `9081/tcp` at `<hostname>:<port>/api/system/graphql/query`. See the [GraphQL API Reference]({{< ref "reference/graphql-apis.md" >}}) [Relay](https://relay.dev) is the client used.

## Design

Meshery UI is a significant component of the value proposition Meshery offers to individuals and organizations seeking to adopt and operate a cloud native infrastructure.

### User Flows / Wireframing / Mockups

Figma is used as the user flow and UI mockup design tool. The [Meshery UI design file](https://www.figma.com/file/SMP3zxOjZztdOLtgN4dS2W/Meshery-UI) can be viewed by using this [open invitation](https://www.figma.com/team_invite/redeem/GvB8SudhEOoq3JOvoLaoMs) for view access. Fill-in a [community member form](https://meshery.io/newcomers) to gain access to additional community resources.

### Design Goals

The designs in this specification should result in enabling:

- **User experience should be intuitive** - Meshery's UX, which includes Meshery UI as a component of the overall UX, needs to be simple, but powerful. This is achieved through intuitive layouts and predefined filters that accommodate common tasks. This is achieved through sensible defaults, consistency of user interaction paradigms and features that delight the user.

- **Extensible** - Meshery UI should be a first-class component of Meshery, but also facilitate third-party integrations.

- **Real-time** - Meshery UI should be event-driven where possible.

## Setup

{{% alert color="info" title="Windows User?" %}}
See <a href='{{< ref "project/contributing/meshery-windows/index.md" >}}'>Setting up Meshery Development Environment on Windows</a>.
{{% /alert %}}

### Required Node Version

Node 22 LTS

### Linting-UI

When contributing to Meshery UI, it is advisable to:

- Use prettier plugin for Visual Studio Code.
- Disable plugins other than `prettier` and `eslint` for formatting and linting, if any.

### Install UI dependencies

To install/update the UI dependencies:

{{< code code=`make ui-setup` >}}

### Build and export UI

To build and export the UI code:

{{< code code=`make ui-build` >}}

Using this command, changes that you make are not rebuilt automatically. You will have to run this command again to rebuild the UI and see them.

Now that the UI code is built, Meshery UI will be available at `http://localhost:9081` when Meshery Server is running (Read below).

To build and export the UI code _and_ build and run Meshery Server:

{{< code code=`make ui-server` >}}

## Run Meshery Server

To start running Meshery Server locally:

{{< code code=`make server` >}}
Now, Meshery will run on the default port `http://localhost:9081`.

**Please note**: If you see "Meshery Development Incompatible" while trying to sign into Meshery Server, then follow these steps:

<a href="images/meshery-development-incompatible-error.png">
  <img style="width: 600px;" src="images/meshery-development-incompatible-error.png" alt="Meshery Development Incompatible Error"
       alt="Meshery Development Incompatible error dialog" />
</a>

Potential Solution:

- Go to your meshery folder in your local-system where you’ve cloned it.
  Execute:

- `git remote add upstream https://github.com/meshery/meshery`
- `git fetch upstream`
- Restart the meshery server
- Additionally, before restarting the server, if you like to pull the latest changes, you can do: `git pull upstream master`

### UI Development Server

If you want to work on the UI, it will be a good idea to use the included UI development server. You can run the UI development server by running the following command:

{{< code code=`make ui` >}}

Refer to [Contributing to Meshery Server]({{< ref "project/contributing/contributing-server" >}}), if needed.

> Make sure to have Meshery Server configured, up and running on the default port `http://localhost:9081` and choose a provider to login with (visit `http://localhost:9081`) before proceeding to access and work on the UI server at `http://localhost:3000`.

Any UI changes made now will _automatically_ be rebuilt and served in your browser.

### Running end-to-end integration tests

Refer to [Meshery UI Testing]({{< ref "project/contributing/ui/tests" >}}) for details of how to contribute and benefit from Meshery UI testing.

### Static Files, Icons and Images

The Meshery UI public folder contains static files. Its folder structure looks like this:

```
meshery
└── ui
    └── public
        └── static
            ├── favicon.png
            ├── fonts
            ├── img
            └── style
```

Images and icons used in Meshery UI need to be sourced from the [public directory of images](https://github.com/meshery/meshery/tree/master/ui/public/static/img). The files written inside this directory should only end with the extensions like `.svg`, `.png`, `.jpg` or `.jpeg`. Always use vector-based graphics (`.svg`), unless your have extenuating circumstances.

##### Conventions for SVG files

1. SVGs should be optimized and compressed.
   1. Use an online, SVG optimizer, like https://www.svgviewer.dev, to compress the file(s) to smaller size.
2. All SVGs should have `height` and `width` properties set to 20px x 20px by default. Ensure that height and width attributes are always set in original SVG.
3. All SVGs should have `height` and `width` included as a style prop in their React component.
4. Always include this XML header in each SVG image:
<pre class="codeblock-pre"><div class="codeblock">
<div class="clipboardjs">&lt;?xml version="1.0" encoding="UTF-8"?&gt;&lt;!DOCTYPE svg&gt;</div></div>
</pre>
5. Svg can only fall under two categories, and this categories should be the name of folder \
   1. white: containing white or mono-colored version of that SVG
   2. color: containing colored version of that SVG.
      e.g.: the Meshery logo icon folder structure looks like this:
   ```
   └── img
       └── meshery
           ├── white
           |   └── meshery-white.svg
           └── color
               └── meshery-color.svg
   ```
6. Avoid any kind of duplicity in the versions of icons used.

For accessing the svg file as data-url, the utf8 encoding should be used in place of base64.Use [encodeURIComponent](https://developer.mozilla.org/en-US/docs/Web/JavaScript/Reference/Global_Objects/encodeURIComponent) on SVG data URIs. \

{{< code code=`let svg = 'data:image/svg+xml;utf8,' + encodeURIComponent(svgFile);` >}}

## UI Extensions (Remote Components)

Extensions are loaded as Remote Components via `@paciolan/remote-component`.

An extension bundle **must** expose `module.exports = { default: Component, __esModule: true }`. A bundle built without `output.library.type = "commonjs2"` resolves to `undefined` with no loader error at all, so `NavigatorExtension` guards for that case explicitly and reports the export shape as the cause. See `ui/components/layout/Navigator/NavigatorExtension.tsx`.

### The host and extension share one declared contract

The host to extension contract - injected capability keys, event-bus event literals, and the contract version - is declared once in `@sistent/sistent`'s `mesheryExtensionContract` module and shared by both sides.

Derive every event literal from `MESHERY_EXTENSION_EVENT`, and every injected key from that module, rather than typing strings. Hand-duplicated literals are why `OPEN_DESIGN_IN_KANVAS` → `OPEN_DESIGN_IN_EXTENSION` and `capabilitiesRegistry` → `providerCapabilities` both shipped as silent runtime no-ops.

`ui/utils/eventBus.ts` must stay typed as `EventBus<MesheryExtensionEvent>`. A bare `new EventBus()` widens `T` to its constraint and disables publish-site checking entirely.

The `NavigatorExtension` unit test asserts the built `injectProps` bag against the contract; that is the gate which catches a capability rename before merge.
