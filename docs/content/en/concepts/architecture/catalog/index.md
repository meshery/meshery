---
title: Catalog
description: Browsing and using cloud native patterns
aliases:
- /catalog/
- /concepts/catalog/
---

[Meshery Catalog](https://meshery.io/catalog) functions much like a cloud marketplace, providing a user-friendly interface for browsing, discovering, and sharing configurations and patterns for cloud native infrastructure. With Meshery Catalog, you can easily find and deploy Kubernetes-based infrastructure and tools, making it easy to streamline your cloud native development and operations processes. The Catalog uses the [Catalog Schema](https://github.com/meshery/schemas/blob/98560345814e4be036d9f0020759faf3202ec2e4/schemas/constructs/v1alpha1/catalog_data.json) with defined attributes.

## A collection of design templates

Meshery Catalog supports a collaborative environment, where DevOps engineers can share their experiences, feedback, and best practices with others in the community. Import cloud native patterns published by others into your Meshery Server. Benefit from and build upon each pattern by incorporating your own tips and tricks, then publish and share with the community at-large. This facilitates knowledge-sharing and helps to build a strong ecosystem of cloud native infrastructure experts.

## Publish a design to the Meshery Catalog

Sign in to Meshery with the Meshery Cloud provider. Save or import a design you own and make sure you have the **Publish Design** permission. You submit the saved design directly from Meshery UI.
If you are using Meshery Playground, you can reopen a saved design from **My Recent Designs** on the Dashboard. If a design is not visible in your Layer5 Cloud profile, check the selected organization and the workspace where the design was saved. Design counts can vary depending on the selected organization.

1. Go to **Configuration** > **Designs**. If your design includes deployable components, use **Validate Design** in its action menu and resolve any reported issues.
2. Open **Design Information** from the design's action menu in table view or from its info icon in grid view. If your design is already open in Kanvas, open the File menu and select **Details** instead.
3. In either dialog, fill in **Type**, **Technology**, **Description**, and **Caveats And Considerations**. Select at least one technology, describe what the design shows or deploys, and note any setup the reader needs.
4. Click **Publish To Catalog**.

For a hands-on example using Kanvas, follow Path A in the [KubeCon workshop]({{< ref "/guides/tutorials/playground/kubecon-build-your-own-model-and-design/index.md" >}}).

<a href="./images/publish-to-catalog-screenshot.png" class="lightbox-image">
<img src="./images/publish-to-catalog-screenshot.png" alt="Meshery Design Information form with the Publish to Catalog button" width="70%" /></a>
<figure>
  <figcaption>Submitting a design for publication</figcaption>
</figure>

### Review and publication

If your provider grants you administrative publishing rights, the design can be published immediately. Otherwise, Meshery queues your request for approval and notifies the maintainers. While it is pending, edits to the saved design also update the submission. If a reviewer rejects it, address the feedback before you submit it again.

When a design is published, it appears in the public [Meshery Catalog](https://meshery.io/catalog). To revise a published design, clone it and submit the updated copy.

To verify publication status in Kanvas, reopen the design's **Details** dialog and check for the **Published** status. You can also search for your design by name in the public Meshery Catalog.

<a href="./images/Catalog-Publishing-Workflow.svg" class="lightbox-image">
<img src="./images/Catalog-Publishing-Workflow.svg" alt="Review and approval workflow for a request to publish a design" width="70%" /></a>
<figure>
  <figcaption>Catalog review and publication workflow</figcaption>
</figure>

### FAQ
<details>
    <summary>
<h6>Question: Why are images invisible for some designs in the Meshery Catalog?</h6>
</summary>
<p><strong>Answer:</strong> In certain instances, the images of published designs in <a href="https://meshery.io/catalog">Meshery Catalog</a> may not be visible due to bandwidth issues. This can occur when there are network constraints affecting the retrieval of image data. However, rest assured that the design information and other relevant details are still accessible.</p>
</details>

{{% alert color="info" title="Help with Meshery Catalog" %}}
If you have any questions or need assistance, reach out on the [discussion forum](https://discuss.meshery.io/).
{{% /alert %}}