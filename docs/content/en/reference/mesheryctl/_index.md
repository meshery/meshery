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

## Meshery Organization

{{< mesheryctl-command-table command="organization" >}}

## Meshery Relationship

{{< mesheryctl-command-table command="relationship" >}}

## Meshery Workspace

{{< mesheryctl-command-table command="workspace" >}}

### Workspace Environments

{{< mesheryctl-command-table command="workspace-environment" >}}

## Experimental Features(exp)

{{< mesheryctl-command-table command="exp" >}}

## Developer Workflows

{{< mesheryctl-command-table command="dev" >}}

## Frequently Asked Questions for Meshery CLI

Refer to the following [frequently asked questions]({{< ref "guides/mesheryctl/working-with-mesheryctl.md" >}}) related to Meshery CLI.

## See Also
