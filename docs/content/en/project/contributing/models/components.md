---
title: Contributing to Components
description: How to contribute to Meshery Model Components
categories: [contributing]
aliases: [/project/contributing/contributing-components]
weight: 10
---
**Components are defined by schemas.** Each component's structure, capabilities, and metadata follow the [Component schema](https://github.com/meshery/schemas/tree/master/schemas/constructs/v1beta1/component) in `meshery/schemas`. When creating or modifying components, ensure they conform to the schema specification. See [Contributing to Schemas]({{< ref "project/contributing/contributing-schemas.md" >}}) for details.

In Meshery, a [Component]({{< ref "concepts/logical/components.md" >}}) is a fundamental building block used to represent and define the infrastructure under management. Each component provides granular and specific support for your infrastructure and applications. Once registered with Meshery Server (in the [Registry]({{< ref "concepts/logical/registry.md" >}})), components are available for inclusion in [Designs]({{< ref "concepts/logical/designs.md" >}}) that you create. Components can be created and published by anyone, allowing you to share your custom extensions with the community.

## Overview of Steps to Create Components

**Prework:**

<!-- 1. [Component Identification](#component-identification) -->
1. [Component Classification](#component-classification)

**Development:**
1. [Component Definition](#component-definitions)
2. [Component Customization](#component-customization)

**Postwork:**
1. [Component Testing](#component-testing)
2. [Component Contribution](#component-contribution)

## Prework

<a id="component-classification"></a>

### 1. Understand Model Generation and Packaging

{{% alert color="warning" title="Prerequisite Reading" %}}Components are defined and packaged in context of a Model. Be sure to first read and understand <a href='{{< ref "project/contributing/models/models/index.md" >}}' >how models are created and packaged</a> before attempting to create a new component. Without a model defined first, the component will be homeless.{{% /alert %}}

<a id="component-customization"></a>

### 2. Customize Component Form-based Representation

Each component has any number of customizable properties in the form of metadata. The metadata provides additional details about the component, enhancing its capabilities. Metadata can be attached to components to customize their behavior. The metadata can be used to define the component's behavior, appearance, and interactions with other components.

#### Customize Component Form-based Representation

Components optionally have a UI schema, which is a JSON object that describes how a form should be rendered. It can be passed to JSON forms and is categorized into controls or layouts. The UI schema object follows the form field hierarchy's tree structure and defines how each property should be rendered. For example, it can specify the order of controls, their visibility, and the layout.

Some UI schema elements have an options property that allows for further configuration of the rendering result. These configuration options are often renderer specific and need to be looked up. Some commonly used options include:

`ui:order`: An array of field names in the order in which they should appear
`ui:widget`: The name of an alternative widget to use for the field
`ui:field`: The name of a custom field
`classNames`: The class names to put on the component

Meshery UI uses the `react-jsonschema-form` library to render forms. See the [RJSF documentation](https://rjsf-team.github.io/react-jsonschema-form/docs/) for more information.

#### Customize Component Visual Representation

Meshery contributors who want to customize the visual representation of a Meshery component can do so by configuring the component's `styles` object (and `metadata.isAnnotation`). The `styles` object specifies the component's SVGs (`svgColor`, `svgWhite`, and optionally `svgComplete`), colors, and shape:

* **SVG (`styles.svgColor`, `styles.svgWhite`, `styles.svgComplete`)**: The SVG markup used to generate the component icons during registration.
* **Primary Color**: The primary color used for the component in hex format.
* **Secondary Color**: The secondary color used for the component in hex format.
* **Shape**: The basic shape of the component, such as a circle or square.
* **isAnnotation (`metadata.isAnnotation`)**: A boolean value that indicates whether the component is an annotation or is [semantically meaningful]({{< ref "concepts/logical/components.md" >}}).

<details>
<summary>Example Component Styles (<code>v1beta1</code>)</summary>
<pre><code class="highlight-json">
"styles": {
   "background-opacity": 0.5,
   "border-width": 2,
   "primaryColor": "#326CE5",
   "secondaryColor": "#7aa1f0",
   "shape": "round-rectangle",
   "svgColor": "\u003csvg width=\"90\" height=\"90\" viewBox=\"0 0 90 90\" fill=\"none\" xmlns=\"http://www.w3.org/2000/svg\"\u003e...\u003c/svg\u003e",
   "svgComplete": "",
   "svgWhite": "\u003csvg width=\"90\" height=\"90\" viewBox=\"0 0 90 90\" fill=\"none\" xmlns=\"http://www.w3.org/2000/svg\"\u003e...\u003c/svg\u003e"
}
</code></pre>
</details>

Contributors can also override these settings for individual components if needed. For example, if a component has a different SVG color than its model, you can specify a custom `styles.svgColor` (and `styles.svgWhite`) for that component.

When `styles.svgColor`, `styles.svgWhite`, or `styles.svgComplete` are set on a component, registration writes component icons to `ui/public/static/img/meshmodels/<model-name>/<color|white|complete>/<component>-<color|white|complete>.svg` (served by Meshery Server from `/ui/public/static/img/meshmodels/`), where `<component>` is the lowercased component `kind` (for example, `Pod` writes `pod-color.svg`).

## Development

<a id="component-definitions"></a>

### 3. Create a Component Definition as a JSON file

Create a component definition as a JSON file, placing this new definition file into its respective model folder (for example, `models/<model-name>/<model-version>/<def-version>/components/<Kind>.json`; see [Contributing to Models]({{< ref "project/contributing/models/models/index.md" >}})). Note that Meshery Server seeds components only from each model's newest `<model-version>` directory and the selected (most recently modified) `<def-version>` subdirectory, so place definitions intended for seeding in the newest model version and active definition version rather than an older version. Component definition files are commonly named after the component kind as a convention, however, this name is not required. A model may include any number of component definitions. Include the key attributes defined by the `v1beta1` Component schema in your component definition:

- `schemaVersion`: Schema version of the component definition (e.g., `components.meshery.io/v1beta1`).
- `version`: The version of the component definition (e.g., `v1.0.0`).
- `displayName`: Human-readable component name shown in the UI (e.g., `Pod`).
- `description`: A characterization of the component, its purpose and behavior.
- `model`: The model object to which the component belongs (e.g., `name: "kubernetes"`).
- `component`: Component specification containing `kind` (e.g., `Pod`), `version` (e.g., `v1`), and `schema` (the JSON-encoded resource schema).

{{% alert color="info" title="Use Existing Components as Examples" %}}Browse the <a href='https://github.com/meshery/meshery/tree/master/models'>existing components in the Meshery repository</a> to find examples of existing components, using them as a template.{{% /alert %}}

## Postwork

<a id="component-testing"></a>

#### 4. Component Authoring Best Practices and Considerations

##### General

1. Use camelCasing as the formatting convention.
2. Increment the component definition using the `version` property with each change published.

<a class="anchorjs-link" id="component-contribution"></a>

#### 5. Contribute your component to the Meshery project

Submit a pull request to the Meshery repository with your new component definition, so that all users can benefit from the component(s) you have defined.

Keeping your component definition in a separate file allows for easier management and review of the component(s) you have defined.

{{% alert color="info" title="Keeping your custom Components private" %}}Alternatively, if you would like to keep the component definition private, you can bundle your component(s) in a custom model, import the custom model into your Meshery deployment. Your private component definition(s) will be registered in your Meshery Server's <a href='{{< ref "concepts/logical/registry.md" >}}'>registry</a> and available for use within your Meshery deployment.{{% /alert %}}
