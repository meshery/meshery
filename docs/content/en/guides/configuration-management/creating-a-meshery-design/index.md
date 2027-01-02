---
title: Creating a Meshery Design
description: Learn how to create a Meshery Design using the built-in Design Configurator in Meshery UI or the mesheryctl CLI.
categories: [configuration]
aliases:
  - /guides/configuration-management/working-with-designs
  - /guides/configuration-management/pattern-management
  - /tasks/patterns
  - /tasks/pattern-management/
---

A Meshery Design is the primary unit of configuration management in Meshery. It is a declarative document that describes the desired state of your infrastructure and applications: the components you want, their configuration, and their relationships. You can share, version, export, and import designs, and deploy designs that contain deployable components.

See [Meshery Designs]({{< ref "concepts/logical/designs.md" >}}) for a full description of design capabilities.

To follow the Kanvas examples without installing Meshery, sign in to the [Meshery Playground]({{< ref "installation/playground.md" >}}). If you prefer to run your own instance, [install Meshery]({{< ref "installation/_index.md" >}}) and start it before continuing.

Use Kanvas Designer for a visual canvas, or use the built-in Design Configurator to fill in component forms and edit YAML.

## Create an annotation-only diagram in Kanvas

Kanvas Designer is available in the [Meshery Playground]({{< ref "installation/playground.md" >}}) and on instances with the extension enabled.

1. Select **Kanvas** in the left navigation menu to open Kanvas in Designer mode, and rename **Untitled Design**, for example to `Request flow`.
2. Open the **Shapes** picker in the dock and drag two shapes onto the canvas. Double-click each shape to label it, for example *API gateway* and *Backend*.
3. Drag an arrow from the **Arrows** library in the Shapes picker to show the direction of requests. Use the **Textbox** tool to add a label such as *HTTPS*.
4. Wait for the cloud with a check mark beside the design name. It indicates that Kanvas saved your changes.

These elements are visual annotations. See [Canvas Objects](https://docs.layer5.io/kanvas/reference/canvas-objects/) for more diagramming tools. To learn how to register your own visual component and place it on the canvas, follow [Lab 2 of the model and design tutorial]({{< ref "guides/tutorials/playground/kubecon-build-your-own-model-and-design/index.md#lab-2-create-a-custom-model-and-add-it-to-your-design" >}}).

## Add Kubernetes components in Kanvas

1. Select **Kanvas** in the left navigation menu to open Kanvas in Designer mode.
2. Click the Kubernetes icon in the dock.
3. Drag a **Deployment** and a **Service** onto the canvas.
4. Wait for the cloud with a check mark beside the design name. It indicates that Kanvas saved your changes.

Shapes are visual annotations only, while components hold configuration.

## Create a design with deployable components

{{< tabs id="creating-a-meshery-design-tabs" >}}
Meshery UI | fa fa-desktop

## Using the Design Configurator in Meshery UI

The Design Configurator is built into Meshery UI. It lists the components of a model, gives each one a form generated from its schema, and shows the resulting design as YAML next to the forms, so you don't have to write YAML by hand.

### Step 1: Open the Design Configurator

1. In Meshery UI, go to **Configuration** > **Designs**.
2. Click **Create Design**. To edit an existing design instead, open it from the list.

The configurator opens with a YAML editor. You need **View Designs** to open it and **Create New Design** to save a new design. Saving changes to an existing design requires **Edit Design**. See [Extensibility: Authorization]({{< ref "reference/extensibility/authorization/index.md" >}}).

### Step 2: Name your design

Enter a name in the **Design Name** field in the toolbar. Meshery uses this name when you save, share, or deploy the design.

### Step 3: Choose a model

1. In the **Select Category** dropdown, choose a category, for example _Orchestration & Management_.
2. In the **Select Model** dropdown, choose a model in that category, for example _Kubernetes_.

The configurator lists a form for each component of the model, such as _Deployment_, _Service_, and _ConfigMap_, next to the YAML editor.

### Step 4: Configure components

Expand a component to see the API version Meshery uses for its schema and saves in the design. When available, choose **Why this version?** to compare versions returned for the same model, model version, registrant, API group, and kind. If the registry data cannot explain the selection, Meshery says so. This read-only list may be partial and does not indicate which versions your cluster supports.

Expand a component's form and fill in its fields. Each form is generated from the component's schema, so it marks required fields and shows nested properties you can expand. As you fill in a form, the configurator adds the component to the design and updates the YAML.

The component's Name field is written to both `displayName` and `configuration.metadata.name` in the generated YAML. Renaming a component updates both values. If the Name field is empty, an existing nested `metadata.name` is preserved. When the schema provides a nested `metadata.namespace`, that namespace takes precedence over the top-level namespace field.

Labels and annotations from the form and nested metadata are merged without losing unrelated keys. If both contain the same key, the nested metadata value takes precedence.

Use these values to build the same workload as the downloaded manifest in the **mesheryctl** tab:

| Component | Fields to set |
| --- | --- |
| Deployment | Set the **Name** field to `kubecon-demo` and `spec.replicas` to `1`. Set both `spec.selector.matchLabels` and `spec.template.metadata.labels` to `app: kubecon-demo`. In the pod template, add a container named `meshery-milestone` with image `meshery/meshery-milestone:latest` and container port `80`. |
| Service | Set the **Name** field to `kubecon-demo`, `spec.type` to `ClusterIP`, and `spec.selector` to `app: kubecon-demo`. Add a port with `port: 80` and numeric `targetPort: 80`. |

Use the same namespace for both components if you set one. The Service selects the Deployment's pods by their matching label.

Choose another category or model at any time to add components from it to the same design. Changing the category clears the selected model and collapses its component forms; choose a model in the new category to show its forms again.

### Step 5: Save the design

- For a new design, click the **Save Design as New File** icon.
- For a design you opened from the list, click the **Update Design** icon to save your changes, or **Save Design as New File** to save a copy.

Return to **Configuration** > **Designs** and find the saved design. In table view, open its row action menu. In grid view, use the card's **Action** control. Choose **Validate Design**. This requires the **Validate Design** permission and checks component configuration against available schemas. You can save and validate without a connected Kubernetes cluster.

## Editing a design from its card

In grid view you can edit a design's YAML on its card. An edit you have not saved stays with the card while you search, change pages or switch to table view, and it is there again when the card is shown. Save it before you leave the Designs page or reload it, because unsaved edits are not kept after that. If the design was changed by someone else after you started editing, Meshery does not save over it.

## Editing YAML directly

The YAML editor sits next to the component forms. To write or paste a design by hand, edit the YAML in that editor. It must follow the design schema in [Meshery Schemas](https://github.com/meshery/schemas). Your edits update the design, and changes from the forms appear in the editor.

## Starting from an existing design

Instead of starting from nothing, import a design from the [Meshery Catalog](https://meshery.io/catalog), from a URL, or from a Kubernetes manifest, Helm chart, or Docker Compose file. See [Importing and Exporting Designs]({{< ref "guides/configuration-management/import-export-designs.md" >}}).

<img src="images/pattern-import.png" width="60%" alt="Importing a design in Meshery UI" />

<!-- tab -->

mesheryctl | fa fa-terminal

## Using mesheryctl

Install [`mesheryctl`]({{< ref "installation/mesheryctl/_index.md" >}}), select the context for the Meshery Server you want to use, and authenticate if that server requires it. Run `mesheryctl system context view` to confirm the server URL before importing. If you use the Playground, follow the [CLI setup in Lab 1]({{< ref "guides/tutorials/playground/kubecon-build-your-own-model-and-design/index.md#lab-1-create-and-publish-your-design" >}}). Your account needs permission to import and view designs.

### Import a design from a file

```bash
mesheryctl design import -f your-design.yaml -n "My Design"
```

`-f` accepts a local path or a direct URL. The file can be a Meshery design, a Kubernetes manifest, a Helm chart, or a Docker Compose file.

Download [`kubecon-design.yaml`]({{< ref "guides/tutorials/playground/kubecon-build-your-own-model-and-design/index.md" >}}kubecon-design.yaml) from the KubeCon tutorial. Run these commands from the download directory and replace `web-stack-your-handle` with a unique design name:

```bash
mesheryctl design import -f ./kubecon-design.yaml -n web-stack-your-handle
mesheryctl design view web-stack-your-handle
```

Meshery converts the manifest and saves the design without deploying it. The view command prints Meshery Design YAML. Confirm it includes a Deployment and a Service, then open the saved design in **Configuration** > **Designs** and run **Validate Design** if your account has that permission.

### Optional: Deploy the saved design

Before deploying, connect a Kubernetes cluster to Meshery, confirm the target context and namespace, and make sure you have permission to deploy there. Use the saved design name from the import step:

```bash
mesheryctl design deploy web-stack-your-handle
```

### List saved designs

```bash
mesheryctl design list
```

See the [`mesheryctl design` reference]({{< ref "reference/mesheryctl/design/_index.md" >}}) for the full subcommand reference.
{{< /tabs >}}

## Export or publish your saved design

- [Importing and Exporting Designs]({{< ref "guides/configuration-management/import-export-designs.md" >}}) covers downloading Meshery YAML, OCI images, Kubernetes manifests, and Helm charts.
- [Publish a design to the Meshery Catalog]({{< ref "concepts/architecture/catalog/index.md#publish-a-design-to-the-meshery-catalog" >}}) to share it with the community.
