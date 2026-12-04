---
title: Importing Models
description: Import an existing Meshery Model into Meshery's registry from a file, a directory, a URL, or CSV files.
categories: [configuration]
---

Import an existing [Model]({{< ref "concepts/logical/models/index.md" >}}) to register its components and relationships with your Meshery Server - for example, a model [exported]({{< ref "guides/configuration-management/exporting-models/index.md" >}}) from another Meshery Server, downloaded from the [Meshery Catalog](https://meshery.io/catalog/models), or built with `mesheryctl model build`.

{{% alert color="info" title="Import existing models only" %}}
**Import** only registers existing, already-packaged Meshery models (OCI images, archives, model directories, or Meshery CSV definitions). It is **not** used to create a new model from raw CRDs or from scratch - use [Create Models]({{< ref "guides/configuration-management/creating-models/index.md" >}}) instead when authoring a new model.
{{% /alert %}}

A model imports only if it contains at least one valid [Component]({{< ref "concepts/logical/components.md" >}}) or [Relationship]({{< ref "concepts/logical/relationships/index.md" >}}).

## Find an existing model to import

You can browse published Meshery Models in the [Meshery Models Catalog](https://meshery.io/catalog/models) (such as the Kubernetes, Istio, or Prometheus models). Download a model package locally or copy its direct download URL, then import it using either `mesheryctl` or the Meshery UI below.

For example, after downloading an existing model archive (such as `kubernetes.tar`) from the [Meshery Catalog](https://meshery.io/catalog/models), register it in your server with:

```shell
mesheryctl model import -f kubernetes.tar
```

## Import a model with Meshery CLI

{{% alert color="warning" title="Limitation on importing connections" %}}
`mesheryctl model import` imports Models that contain Components, Relationships, and Policies. It does not import `Connection` definitions yet.
{{% /alert %}}

You need [`mesheryctl` installed]({{< ref "installation/mesheryctl/_index.md" >}}) and logged in to your Meshery Server.

Run `mesheryctl model import -f` with any of these sources:

Provide exactly one source: either with `-f` or as a single positional
argument. The CLI trims surrounding whitespace and rejects blank values,
multiple positional arguments, or both source forms.

| Source | Example |
| --- | --- |
| OCI image from `model export` or `model build` | `mesheryctl model import -f istio-base.tar` |
| Compressed archive | `mesheryctl model import -f istio-base.tar.gz` |
| Model directory | `mesheryctl model import -f ./istio-base` |
| Directory of model CSV files | `mesheryctl model import -f ./csv-dir` |
| Direct URL to a model file | `mesheryctl model import -f "https://github.com/<owner>/<repo>/raw/refs/heads/main/istio-base.tar"` |

A URL must point at the file itself, not at a web page that shows it.

## Import a model with Meshery UI

1. Open the Registry. Click your avatar in the top right and choose **Registry**, or go to **Settings** > **Registry**.

    <a href="../images/Registry.png"><img alt="Registry-Navigator" style="width:500px;height:auto;" src="../images/Registry.png" /></a>

2. On the **Models** tab, click **Import Model**.
3. Choose how to provide the model:
    - **File Import**: pick a model file from your computer.
    - **URL Import**: enter a direct URL to a model file.
    - **CSV Import**: step through uploading the model, component, and relationship CSV files. Each step offers a template to download.
4. Click **Import**. The model appears in the **Models** list.

<a href="./images/ImportModel.gif"><img alt="Import-Model" style="width:100%;max-width:600px;height:auto;" src="./images/ImportModel.gif" /></a>
