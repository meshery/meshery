---
title: Designs
description: Meshery Designs are descriptive, declarative characterizations of how your Kubernetes infrastructure should be configured.
aliases:
- /concepts/designs/
---

Like a Google Doc, Designs are your primary tool for collaborative authorship of your infrastructure and services. A Design describes all the resources and their properties that you want for a single deployment based on Meshery’s declarative syntax (see [Meshery Schemas repo](https://github.com/meshery/schemas)). By default, Designs are stored in your user account, but can be manually exported, programmatically snapshotted, or automatically synchronized to any OCI-compatible registry (e.g. Docker Hub, AWS ECR, and so on), or Git-based repositories (coming in v0.8). You can share designs and collaborate in real-time on their creation. Designs can be imported, exported, versioned, forked, merged, snapshotted, published, shared, embedded, templatized, and more.

A Design consists of [Components]({{< ref "concepts/logical/components.md" >}}) and [Relationships]({{< ref "concepts/logical/relationships/index.md" >}}). What you add determines how you can use the design.

| Design content | Use | Example |
| --- | --- | --- |
| Annotation-only | Document an architecture or illustrate traffic flow using text, shapes, icons, and visual relationships. | A diagram showing how requests pass from an API gateway to a backend. |
| Deployable components | Describe infrastructure to configure and deploy. You can include annotations to explain it. | A Kubernetes Deployment and a Service whose selector matches the workload's labels. |

Meshery's [Deployment Engine]({{< ref "concepts/architecture/deployment-engine/index.md" >}}) sets aside visual annotations when deploying. Both kinds of design can be saved, shared, exported as Meshery YAML or OCI images, and submitted to the Catalog.

See [Creating a Meshery Design]({{< ref "guides/configuration-management/creating-a-meshery-design/index.md" >}}) for both workflows.

### Constraints on Designs

- Designs belong to only one Workspace at any given time. Designs can be transferred between Workspaces.
- Designs can be shared with other users or teams.
- The user who creates a Design is the Design **Owner**. The Design Owner can grant other users *read* or *write* access to the Design and can *delete* the Design.
  
### Features of Designs

- Designs can be **cloned**. Cloning a Design creates a new Design that is a copy of the original Design. The new Design is owned by the user who cloned it.
- Designs can be **merged**. Merging a Design combines two Designs into a single Design. 
  <!-- - Designs can be forked. Forking a Design creates a new Design that is a copy of the original Design. The new Design is owned by the user who forked it. -->
- Designs can be exported as Meshery YAML files or OCI images. Designs containing Kubernetes resources can also be exported as Kubernetes manifests or Helm charts from Meshery UI.
- [Designs can be listed in Artifact Hub](https://artifacthub.io/packages/search?kind=24&sort=relevance&page=1) repos.
- Designs can be imported:
  - as Kubernetes Manifests, Docker Compose, Helm Charts, or Meshery Designs.
  - from individual YAML files, remote HTTP location, local filesystem, or OCI images.
- Designs can be exported or embedded.
  - Designs can be embedded in web pages either as a bundle of HTML or as a React component using the [meshery-design-embed](https://www.npmjs.com/package/@meshery/meshery-design-embed) NPM package.
- Designs can be snapshotted. Snapshots are immutable. Snapshots can be compared for differences between Design versions.
- Designs can be published or unpublished. Published Designs are available to all users of any Meshery instance through the [Catalog]({{< ref "concepts/architecture/catalog/index.md" >}}). Unpublished Designs can still be available to other users if that Design is made public.
- Designs are versioned. A new Design keeps the version its file carries
  (`0.0.1` when the file has none; a supplied version must be valid SemVer, or
  the save is rejected). Each save of an existing Design bumps the patch number
  of the file's version.
  <!-- - You can revert to any previous version of a Design. -->
- Designs with deployable components can be deployed to one or more Environments. By default, any user of a Workspace can deploy a Design. Meshery resolves how to fulfill each component separately - see [Deployment Engine]({{< ref "concepts/architecture/deployment-engine/index.md" >}}).
- Designs can be deleted.
  - Designs can be archived and restored (depending upon Remote Provider)
- Designs can be compared.
- Designs can be validated. Validation involves checking the syntax of the Design and ensuring that all the components and patterns referenced in the Design are available.
- Designs can be dry-run deployed. Use dry-runs (or practice run) to ensure that your design works correctly and will not result in undesired changes.
- Designs can be audited. Auditing a Design involves checking the Design for security vulnerabilities, compliance with best practices, and adherence to the organization's policies.
- Designs can be searched.
- Designs can be filtered and viewed as a live-running deployment in your Environments.
- Designs can be sorted by name, date created, date modified, or by the visibility level (public or private) or Catalog published status.
- Designs can be grouped into Workspaces and shared among teams and deployed to Environment(s).
- Designs can be tagged by Technology and/or by Type (e.g. Deployment, Security, Resiliency, Observability, etc.)
<!-- - While there cannot be two components with the same name within a Design, however, there can be two components with the same name in different Designs. -->
- _(Coming in v0.9)_ Designs can be converted into reusable Patterns. Creating a Pattern involves replacing the values of the variables in the design with the values provided by another user. Patterns can be shared with other users or teams.

### Controlling Access to Designs

When creating a new design by default it's visibility level will be set to **public**. On the [Local Provider]({{< ref "reference/extensibility/providers/index.md#local-provider" >}}), user saves accept **private** and **public** (case and surrounding whitespace are normalized); **published** is reserved for seeded catalog designs and is rejected with `meshery-server-1534`. [Remote Providers]({{< ref "reference/extensibility/providers/index.md" >}}) have the option of offering additional visibility levels like **private** and **published**.

### Unsaved Changes Warning

When editing a design in the Design Configurator, in-app navigation with unsaved changes (including edits to the design name, component settings, or YAML editor text) opens a prompt where you can continue editing, discard changes, or save and continue navigating. Closing or reloading the tab instead uses the browser's native confirmation prompt, which lets you stay or leave without saving.

Invalid YAML cannot be saved or used for navigation after selecting **Save Changes**. Correct the YAML before saving; invalid text remains in the editor until it is corrected or discarded.

## Meshery Designs and Models Explained

[Models]({{< ref "concepts/logical/models/index.md" >}}) package component definitions. Designs describe instances of those components and how they relate. During deployment, Meshery fulfills the deployable components in the design.

### Meshery Models

Meshery Models represent the fundamental building blocks of your infrastructure. Think of them as blueprints or templates that define the structure, components, and configurations of your deployments. These models encapsulate everything from network configurations to service definitions, making them essential for consistent and scalable deployments across environments.

### Meshery Designs

On the other hand, Meshery Designs are the practical implementations based on Meshery Models. They represent declarations of your infrastructure deployments, customized according to specific use cases, environments, and requirements. Meshery Designs allow you to create, manage, and deploy complex architectures seamlessly, leveraging the power and flexibility of Meshery Models as their foundation.

Designs are the blueprints for your deployments, while Meshery Models are the internal components that provide the building blocks and knowledge to fulfill those blueprints.

Because every Component in a Design comes from a Model, and every Model records the registrant that registered it, Meshery decides how to fulfill a Design one Component at a time. A Design whose Components come from different registrants is fulfilled along more than one path in a single deployment. See [Deployment Engine]({{< ref "concepts/architecture/deployment-engine/index.md" >}}).

### Using Designs

See the following tutorials on how to use Meshery Designs for collaboratively managing infrastructure.

<details>
  <summary>
      <a href="{{< ref "guides/tutorials/_index.md" >}}" class="text-black">🧑‍🔬 Tutorials</a>
  </summary>
  <ul class="section-title">
    {{< section-pages section="guides/tutorials" >}}
  </ul>
</details>

Try the [Meshery Playground]({{< ref "installation/playground.md" >}}) for a hands-on experience with Meshery Designs.
