---
title: "Extensibility: UI"
description: Meshery UI has a number of extension points that allow users to customize their experience with third-party plugins.
categories: [extensibility]
aliases:
- /extensibility/ui
---

Meshery UI has a number of extension points that allow you to greatly customize both its functional behavior and visual appearance. These extension points come in different types, and this document describes each type, its example use, best practices to consider, and caveats of which to be aware.

{{% alert color="warning" title="UI extensions share Meshery UI's origin and session" %}}
Extension components are loaded into Meshery UI's own browser origin and JavaScript
context. They share the DOM, the session cookie, and the ability to call any API the
signed-in user can call. There is no iframe or sandbox boundary between an extension
component and the rest of the UI, so an enabled UI extension is trusted code. Operators
should read
[Trusting an extension]({{< ref "installation/production/security-hardening.md#trusting-an-extension" >}});
authors should read
[Ensuring Extension Compatibility]({{< ref "reference/extensibility/verify-compatibility.md" >}}).
{{% /alert %}}

### Extensibility: Customizing Text-based Forms using RJSF Custom Component

RJSFWrapperComponent provides customizations for RJSF forms, overriding the default behavior of meshery-ui rjsf forms. The [Rjsf forms are wrapped](https://github.com/meshery/meshery/blob/0bc68d1cd0ba80a565afa68bce80899c22db9a2e/ui/components/MesheryMeshInterface/PatternService/RJSF.js#L66) in this component to receive custom props from a Meshery extension.
{{< code code=`<RJSFWrapperComponent {...props}>
  <RJSFForm
    isLoading={isLoading}
    schema={schema}
    data={data}
    onChange={(e) => {
      setData(e.formData)
    }}
    jsonSchema={jsonSchema}
  />
</RJSFWrapperComponent>` >}}
See this [RJSF Component](https://github.com/meshery/meshery/blob/0bc68d1cd0ba80a565afa68bce80899c22db9a2e/ui/components/MesheryMeshInterface/PatternService/RJSF.js#L91) as an example of how these properties are received.

### Extensibility: User Accounts

Meshery Server uses [Providers]({{< ref "reference/extensibility/providers/index.md" >}}) for identity management. Providers can implement the `account` extension to handle custom user management scenarios. The user avatar behavior, which changes based on the user's status, can be customized by extending the [User Component](https://github.com/meshery/meshery/blob/7de49ef4928f114080f923f2ad261f4433ca91d6/ui/components/User.js#L46).


###  Build-Time UI Extensibility

Meshery offers powerful customization options for its web application user interface at build time. This feature allows developers to tailor the UI to specific needs by modifying component behavior, managing routes, and applying custom themes.

##### Configuration File

The build-time UI customization is controlled through the `ui.config.js` file. This file supports various configuration options to modify the Meshery UI.

##### Current Features

*Component Management*

You can control the visibility and behavior of various UI components. For example:

```javascript
module.exports = {
  components: {
    navigator: true, // Set to false to disable the navigator component (default: true)
    // Add other components here as needed
  },
};
```

*Upcoming Features*

Meshery is continuously expanding its UI extensibility capabilities. The following features are planned for future releases:

1. **Route Management**: Ability to disable or modify specific routes.
1. **Redirect Configuration**: Set up custom redirects within the application.
1. **Custom Theming**: Apply custom themes to personalize the look and feel of the Meshery UI.

#### Usage

To customize the Meshery UI:

1. Locate the `ui.config.js` file in your Meshery project.
1. Modify the configuration options according to your requirements.
1. Rebuild the Meshery application to apply your changes.

### Loading Screen Message Persistence

Meshery UI displays a randomly selected loading message while the application initializes. Within a single browser `window` context, the selected message is cached in memory so repeated loader displays and resets reuse the same message until the page is reloaded.

#### How It Works

Loading messages are defined in `ui/public/loadingMessages.js`, which runs before React mounts and attaches the `window.Loader` controller to the global `window` object:

- On initialization (`window.Loader.initializePreReactLoader()`) or the first call to `window.Loader.PersistedRandomLoadingMessage()`, a random entry is picked from `LoadingMessages` and cached in memory (`_randomLoadingMessage`) for the lifetime of the current page context.
- Subsequent loader resets (`window.Loader.resetMessage()`, triggered after `window.Loader.hide()`) reuse that cached message rather than rolling a new one.
- Because the message is stored in memory rather than `localStorage` or `sessionStorage`, a full page refresh selects a new random message.

#### Internal Usage & Extension Scope (`window.Loader`)

`window.Loader` is **internal-only and not a supported extension API**. It is intended for Meshery UI's built-in startup loading screen (`#PRE_REACT_LOADER`) and is scoped to a single browser `window` context:

- **Same `window` context:** Code running in the same `window` shares the cached `_randomLoadingMessage` and can read or update the loader state through `window.Loader`.
- **Separate `iframe` or window:** Extensions running in a separate `iframe` or browser window may not have `window.Loader` defined unless they load `loadingMessages.js`. Even if that script is loaded, its `_randomLoadingMessage` cache is isolated from the main UI and is not guaranteed to match.

Internal-only examples (not for extension reliance):

```javascript
// Retrieve the persisted loading message for the current page session
const message = window.Loader?.PersistedRandomLoadingMessage();

// Or pick a new uncached random message
const freshMessage = window.Loader?.RandomLoadingMessage();

// Update the pre-React loader text directly (when #PRE_REACT_LOADER is present)
window.Loader?.setMessage('Initializing Meshery...');
```

#### Passing new custom prop to forms:

1.  Pass the new prop from the Meshery Extension in the RJSF Wrapper component used like this:

{{< code code=`function RJSFWrapperComponent(props) {
// Clone the child to pass in additional props
const children = React.cloneElement(props.children, {
...(props.children?.props || {}),
customComponent: YOUR_NEW_CUSTOM_COMPONENT_OR_PROP
});

return children
}` >}}
Extract the props in the [RJSFForm Component](https://github.com/meshery/meshery/blob/0bc68d1cd0ba80a565afa68bce80899c22db9a2e/ui/components/MesheryMeshInterface/PatternService/RJSF.js#L91)

_Extensibility documentation missing?_
Submit an issue to request more documentation.

### Extension Points by File

1. **/ui/components/layout/Navigator/NavigatorExtension.tsx** - add custom menu items in Meshery's main navigation menu.
1. **/ui/pages/extension/[...component].tsx** - resolves the active extension from the path, sets its title and type, and renders the matching remote or navigator component.
1. **ui/remote-component.config.js** - list of Material UI components made available to Remote Providers and their plugins.
1. **ui/components/meshery-mesh-interface/PatternServiceFormCore.tsx** - PatternServiceFormCore component which decouples the SettingsForm from its UI representation while keeping the logic coupled. This design lets the Remote Provider amend the design of the components without interfering with Meshery UI's core logic.

### Using React JSON Schema Form

Meshery exposes a custom RJSF Form component which is capable of generating "Pattern" YAMLs without being extremely opinionated about the UI. This custom component is available at `ui/components/meshery-mesh-interface/PatternServiceFormCore.tsx`. An example usage of the component which will render the `SettingsForm` in a Material UI `TabPanel`:

{{< code code=`<PatternServiceFormCore
formData={formData}
schemaSet={schemaSet}
onSubmit={onSubmit}
onDelete={onDelete}
reference={reference}
namespace={namespace}

>

    {(SettingsForm) => {
    	return (
    		<div>
    			<TabPanel value={tab} index={0} style={ { marginTop: "1.1rem" } }>
    				<SettingsForm />
    			</TabPanel>
    		</div>
    	);
    }}

</PatternServiceFormCore>` >}}

Meshery UI's RJSF form accepts two props:

- `RJSFWrapperComponent`: The wrapper component gets all of the props that are passed to the underlying form, except `onChange`, allowing you to inspect the props and change the behavior based on them.
- `RJSFFormChildComponent`: This component will customize the internals of the RJSF form.

With both of these props, Remote Providers can customize the wrapper and can also customize the body of the form. This allows full customization of the form.

from _ui/components/meshery-mesh-interface/PatternService/index.tsx_
{{< code code="function PatternService({ formData, jsonSchema, onChange, type, onSubmit, onDelete, RJSFWrapperComponent, RJSFFormChildComponent })" >}}
