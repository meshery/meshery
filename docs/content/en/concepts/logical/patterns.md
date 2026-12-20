---
title: Patterns
description: Meshery Patterns are descriptive, declarative characterizations of how your Kubernetes infrastructure should be configured.
aliases:
- /concepts/patterns/
---

A Pattern is a templated design. Patterns promote reuse. Patterns are higher level abstractions of designs, in which a complex design is represented as a single component, promoting consistent infrastructure management practices as it hides the complexity of its underlying design. Patterns enable you to establish best practices and propagate the use of these practices in a simple consumable single component. Once created, a pattern becomes available for use alongside other components.

## Patterns, Applications, and Designs

Meshery has used three names for the same underlying construct. Today only **Design** is a distinct object; the other two are names you may still encounter:

| Name | Where you still see it | What it refers to |
| --- | --- | --- |
| **Design** | Meshery UI (**Configuration > Designs**), `mesheryctl design`, and current documentation | The deployable unit: a set of [Components]({{< ref "concepts/logical/components.md" >}}) and the [Relationships]({{< ref "concepts/logical/relationships/index.md" >}}) between them. |
| **Application** | Older documentation, URLs, and legacy records from before the rename | An earlier name for a Design, usually one onboarded from a Kubernetes manifest. |
| **Pattern** | The server API (`/api/pattern`), the stored design file (a pattern file), the Catalog, and this page | The name the API and file format use for a saved Design. In the reusable sense, a Pattern is a Design kept as a template. |

The names do not describe three file formats. Meshery Server serves saved Designs from `/api/pattern`; there is no separate `/api/application` endpoint (see [GraphQL APIs]({{< ref "reference/graphql-apis.md" >}}) for the retired GraphQL operations and their REST replacements). Legacy application records from before the rename may still exist in storage, but the API does not expose them; there is no `/api/application` endpoint. The file Meshery stores for a Design is still called a pattern file.

### Why the same YAML can be both

`emojivoto.yaml` describes the emojivoto sample application. Meshery treats it as source material, not as a type of object, whether you have the upstream Kubernetes manifest or a Meshery design made from it. Importing it through **Import Design** makes Meshery turn the file's contents into Components and Relationships and save the result as a Design. Meshery detects the format itself: a Kubernetes manifest is matched resource by resource, while a file that is already a Meshery design is read as one. If a manifest contains kinds that are not registered in the Registry, the converter skips those unmatched resources and saves only the matches; the source file is retained, so check the imported Design before deploying it. The file is converted; the label on the import button does not change what is stored.

The same saved Design can then be used as a Pattern, because a Pattern is not a different document: it is a Design kept for reuse. The [Catalog]({{< ref "concepts/architecture/catalog/index.md" >}}) is exactly that - a collection of design templates - which is why a sample application such as emojivoto can appear among patterns while also being importable as an application.

In practice:

- Say **Design** for the saved object you edit, deploy, export, or share.
- Say **Application** only when you are following older material or an import flow that still uses that name.
- Say **Pattern** when you mean the reusable form, a Catalog entry, or the `/api/pattern` API and file format.

{{% alert color="warning" title="Future Feature" %}}
Patterns as parameterized templates - a Design whose variable values are replaced by another user - are a roadmap item. The terminology above describes the names in use today.
{{% /alert %}}

## Related reading

- [Designs]({{< ref "concepts/logical/designs.md" >}}) - the deployable unit
- [Importing and Exporting Designs]({{< ref "guides/configuration-management/import-export-designs.md" >}}) - bringing an existing file such as `emojivoto.yaml` into Meshery
- [Catalog]({{< ref "concepts/architecture/catalog/index.md" >}}) - sharing and reusing designs
