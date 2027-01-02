---
title: Command Line Reference
description: "A guide to Meshery's CLI: mesheryctl"
aliases:
- /reference/references/mesheryctl/
- /reference/mesheryctl/commands/
cascade:
  body_class: mesheryctl-reference-page
---

## Categories and Command Structure

Meshery CLI commands are categorized by function, which are:

- [`mesheryctl`](#global-commands-and-flags) - Global flags and CLI configuration
- [`mesheryctl system`](#meshery-lifecycle-management-and-troubleshooting) - Meshery Lifecycle and Troubleshooting
- [`mesheryctl adapter`](#infrastructure-lifecycle-and-configuration-management) - Lifecycle & Configuration Management: provisioning and configuration best practices
- [`mesheryctl perf`](#service-performance-management) - Performance Management: Workload and cloud native performance characterization
- [`mesheryctl design`](#infrastructure-design-configuration-and-management) - Design Patterns: Cloud native patterns and best practices
- [`mesheryctl filter`](#data-plane-intelligence) - Data Plane Intelligence: Registry and configuration of WebAssembly filters for Envoy
- [`mesheryctl model`](#meshery-models) - A unit of packaging to define managed infrastructure and their relationships, and details specifics of how to manage them.
- [`mesheryctl component`](#meshery-components) - Fundamental building block used to represent and define the infrastructure under management
- [`mesheryctl registry`](#meshery-registry-management) - Model Database: Manage the state and contents of Meshery's internal registry of capabilities.
- [`mesheryctl environment`](#meshery-environment) - Logical group of connections and their associated credentials.
- [`mesheryctl event`](#meshery-events) - View the events recorded by Meshery, as shown in the notification center.
- [`mesheryctl connection`](#meshery-connection) - Managed or unmanaged resources that either through discovery or manual entry are tracked by Meshery.
- [`mesheryctl eks`]({{< ref "installation/kubernetes/eks/index.md#local-eks-kubeconfig" >}}) - Amazon EKS authentication for Kubernetes clients.
- [`mesheryctl organization`](#meshery-organization) - Manage and interact with registered organizations.
- [`mesheryctl relationship`](#meshery-relationship) - View and manage relationships registered in Meshery.
- [`mesheryctl workspace`](#meshery-workspace) - View and manage workspaces under an organization.
- [`mesheryctl exp`](#experimental-featuresexp) - Experimental features
- [`mesheryctl dev`](#developer-workflows) - Developer workflows for contributing to Meshery

## Global Commands and Flags

{{< mesheryctl-command-table command="global" >}}

## Meshery Lifecycle Management and Troubleshooting

Installation, troubleshooting and debugging of Meshery and its adapters

{{< mesheryctl-command-table command="system" >}}

### Contexts

{{< mesheryctl-command-table command="system-context" >}}

### Release Channels

{{< mesheryctl-command-table command="system-channel" >}}

### Providers

{{< mesheryctl-command-table command="system-provider" >}}

### Tokens

{{< mesheryctl-command-table command="system-token" >}}

### Account Sign-up

{{< mesheryctl-command-table command="system-signup" >}}

## Service Performance Management

{{< mesheryctl-command-table command="perf" >}}

## Infrastructure Lifecycle and Configuration Management

{{< mesheryctl-command-table command="adapter" >}}

## Infrastructure Design Configuration and Management

{{< mesheryctl-command-table command="design" >}}

## Data Plane Intelligence

{{< mesheryctl-command-table command="filter" >}}

## Meshery Registry Management

{{< mesheryctl-command-table command="registry" >}}

## Meshery Models

{{< mesheryctl-command-table command="model" >}}

## Meshery Components

{{< mesheryctl-command-table command="component" >}}

## Meshery Environment

{{< mesheryctl-command-table command="environment" >}}

### Environment Connections

{{< mesheryctl-command-table command="environment-connection" >}}

## Meshery Events

{{< mesheryctl-command-table command="event" >}}

## Meshery Connection

{{< mesheryctl-command-table command="connection" >}}

### Connection MeshSync

{{< mesheryctl-command-table command="connection-meshsync" >}}

## Meshery Organization

{{< mesheryctl-command-table command="organization" >}}

## Meshery Relationship

{{< mesheryctl-command-table command="relationship" >}}

## Meshery Workspace

{{< mesheryctl-command-table command="workspace" >}}

### Workspace Environments

{{< mesheryctl-command-table command="workspace-environment" >}}

### Workspace Designs

{{< mesheryctl-command-table command="workspace-design" >}}

### Workspace Teams

{{< mesheryctl-command-table command="workspace-team" >}}

## Experimental Features(exp)

{{< mesheryctl-command-table command="exp" >}}

## Developer Workflows

{{< mesheryctl-command-table command="dev" >}}

## Replacing saved output

For connections, environments, and workspaces, `view --save` appends the first eight characters of the resource ID to the sanitized name, as in `connection_prod_11111111.yaml`. Resources of the same type with the same sanitized name and ID prefix still share a filename in the same format. If the sanitized name is empty, the filename uses the full ID instead. A missing or all-zero ID appears as `unknown`. Connection diagnostics use a separate filename.

When a command such as `view --save` or `relationship generate --output` saves JSON or YAML to an existing regular file, `mesheryctl` stages the new output beside the destination. It writes, syncs, and closes the staged file before replacing the original. A failure during staging leaves the existing file intact. `model build` and `model export` also stage their archives, including new archives.

An existing file must be writable, and its directory must allow staging and renaming. For a symbolic link to a regular file, `mesheryctl` follows the link and stages the replacement beside its target. An existing model archive destination must resolve to a regular file. When saving formatted JSON or YAML output, `mesheryctl` writes new files and stream destinations such as named pipes and file descriptor paths directly. A failed direct write can leave partial output.

- **Linux.** Replacement requires exactly one hard link and preserves the owner, group, mode, and extended attributes visible to the CLI. If the CLI cannot copy an attribute, including a security namespace attribute, replacement fails.
- **macOS.** Replacement requires exactly one hard link and preserves the owner, group, and POSIX mode. Builds with cgo refuse replacement if the existing file has a native access control list (ACL) or its ACL cannot be inspected. Builds without cgo refuse replacement of existing files. For new model archives, builds with cgo apply the destination directory's inherited ACL before publication. Builds without cgo create the staged archive directly in that directory so it inherits the ACL while being written.
- **FreeBSD, OpenBSD, NetBSD, DragonFly BSD, AIX, and Solaris.** Replacement of an existing file is refused because the CLI cannot guarantee preservation of native ACLs.
- **Windows.** Replacement requires exactly one hard link and an existing owner that matches the staged file's owner. Replacement preserves the destination's discretionary ACL (DACL). Audit ACL preservation is not guaranteed. While writing, staging is restricted to the current user and SYSTEM. A new model archive inherits permissions from the destination directory after publication. A crash between publication and enabling inheritance can leave the archive with restrictive permissions.

On failure, the CLI removes the staged file where possible. On Windows, if replacement fails and the CLI cannot restore the original, the error reports the retained backup's location. If replacement succeeds but backup cleanup fails, the CLI prints a warning with that location.

The CLI rechecks the destination before publishing. Avoid changing the destination, its symbolic links, or its permissions concurrently with a save, since changes can still occur between the final checks and replacement. The CLI syncs the staged file before replacement. The containing directory is not synced, so a crash may affect rename durability.

## Frequently Asked Questions for Meshery CLI

Refer to the following [frequently asked questions]({{< ref "guides/mesheryctl/working-with-mesheryctl.md" >}}) related to Meshery CLI.

## See Also
