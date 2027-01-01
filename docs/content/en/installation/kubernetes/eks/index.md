---
title: EKS
categories: [kubernetes]
aliases:
- /installation/platforms/eks
display_title: false
image: installation/kubernetes/eks/images/eks.png
description: Install Meshery on Elastic Kubernetes Service. Deploy Meshery in EKS in-cluster or outside of EKS out-of-cluster.
---

<h1>Quick Start with EKS <img src="images/eks.png" alt="" style="width:35px;height:35px;" /></h1>

Manage your EKS clusters with Meshery. Deploy Meshery inside your EKS cluster ([in-cluster](#in-cluster-installation)) or outside of it ([out-of-cluster](#out-of-cluster-installation)). **_Note: We recommend installing Meshery in your EKS clusters._**

<div class="prereqs"><h4>Prerequisites</h4>
  <ol>
    <li>Install the Meshery command line client, <a href="{{< ref "installation/mesheryctl/_index.md" >}}" class="meshery-light">mesheryctl</a>.</li>
    <li>Install <a href="https://kubernetes.io/docs/tasks/tools/">kubectl</a> on your local machine.</li>
    <li>Install <a href="https://docs.aws.amazon.com/eks/latest/userguide/getting-started.html">AWS CLI</a> if you use <code>aws eks update-kubeconfig</code> or choose legacy AWS CLI authentication.</li>
    <li>Access to an active EKS cluster in an AWS account.</li>
  </ol>
</div>

Also see: [Install Meshery on Kubernetes]({{< ref "installation/kubernetes/_index.md" >}})

## Available Deployment Methods

- [In-cluster Installation](#in-cluster-installation)
  - [Installation: Using `mesheryctl`](#installation-using-mesheryctl)
  - [Installation: Using Helm](#installation-using-helm)
  - [Post-Installation Steps](#post-installation-steps)
- [Out-of-cluster Installation](#out-of-cluster-installation)
  - [Install Meshery on Docker](#install-meshery-on-docker)

# In-cluster Installation

Follow the steps below to install Meshery in your EKS cluster.

**Prerequisites: Cluster Connectivity**

Use the AWS CLI to connect `kubectl` to your Elastic Kubernetes Service (EKS) cluster.

1. Sign in to your AWS account with [aws configure](https://docs.aws.amazon.com/cli/latest/userguide/cli-authentication-user.html). If you authenticate to AWS another way, see the AWS documentation.
2. Add the cluster to your kubeconfig and make it your current context:

{{< code code="aws eks update-kubeconfig --name [YOUR_CLUSTER_NAME] --region [YOUR_REGION]" >}}
3. _Optional:_ If you use `eksctl`, follow the [AWS documentation](https://docs.aws.amazon.com/eks/latest/userguide/getting-started-eksctl.html).
4. Verify your kubeconfig's current context:

{{< code code="kubectl config current-context" >}}

## Installation: Using `mesheryctl`

Run <a href='{{< ref "reference/mesheryctl/system/start.md" >}}'>mesheryctl system start</a> to deploy Meshery to your EKS cluster:

{{< code code="mesheryctl system start -p kubernetes" >}}

## Installation: Using Helm

To install Meshery with Helm 3, see the [Helm Installation]({{< ref "installation/kubernetes/helm.md" >}}) guide.

## Post-Installation Steps

Optionally, verify the health of your Meshery deployment with <a href='{{< ref "reference/mesheryctl/system/check.md" >}}'>mesheryctl system check</a>.

You're ready to use Meshery. Open Meshery UI in your browser.

{{< installation/accessing-meshery-ui >}}

# Out-of-cluster Installation

{{% alert title="Out-of-cluster EKS deployments not currently supported" color="warning" %}}
Out-of-cluster support for EKS is still beta and on the [roadmap](https://github.com/meshery/meshery/blob/master/ROADMAP.md).
{{% /alert %}}

You can use the [local EKS kubeconfig](#local-eks-kubeconfig) with `kubectl`. Meshery Server cannot [register the generated context through the CLI]({{< ref "guides/infrastructure-management/registering-a-connection.md#registering-connections-from-the-cli" >}}).

## Install Meshery on Docker

{{< code code="mesheryctl system start -p docker" >}}

## Local EKS kubeconfig

After signing in, run `mesheryctl connection create --type eks` and enter the region and cluster name. Your AWS identity needs `eks:DescribeCluster` for setup and permission to access the cluster. The command updates `.meshery/kubeconfig.yaml` in your OS account's home directory, which may differ from `$HOME`. It replaces entries matching the cluster ARN, preserves unrelated entries, and selects the new context.

You can use the saved kubeconfig even after the registration error. To check local access, run `kubectl --kubeconfig "<path>" cluster-info` with the full path to the file. In native mode, the error message includes this path and confirms that the CLI skipped the upload.

`MESHERYCTL_EKS_AUTH_MODE` selects the exec plugin when you create the entry. To switch modes, rerun the command for the same cluster.

- **Native** (default, unset or `native`). Kubernetes clients run `mesheryctl eks get-token` to obtain short-lived credentials. Keep `mesheryctl` on their `PATH`. The client supplies cluster information in `KUBERNETES_EXEC_INFO`, so running the token command by itself fails. If the cluster endpoint or certificate authority changes, recreate the entry to update its fingerprint.
- **AWS CLI** (`aws`). Set `MESHERYCTL_EKS_AUTH_MODE=aws` to generate a legacy `aws eks get-token` entry. Keep `aws` on `PATH` during setup and when accessing the cluster. **Legacy mode uploads a [filtered copy of the kubeconfig]({{< ref "guides/infrastructure-management/registering-a-connection.md#registering-connections-from-the-cli" >}}) that may include unrelated credentials.**

For a local EKS cluster on AWS Outposts, enter the regional cluster name. Meshery uses the cluster's local Outposts ID in the generated kubeconfig.

Both modes use the AWS SDK for discovery. If you select a profile (`AWS_PROFILE` takes precedence over `AWS_DEFAULT_PROFILE`), mesheryctl passes it to the token command with `--profile`. Native exec entries preserve both profile variables as they were during discovery, including an unselected fallback profile and which variables were unset, so a `credential_process` helper sees the same profile settings. This keeps the SDK default credential chain available without picking up a profile selected later in your shell. Recreate the entry to switch profiles.

To keep discovery and authentication consistent, setup in both modes and the native token command reject complete environment key pairs, including aliases (`AWS_ACCESS_KEY`, `AWS_SECRET_KEY`) and mixed pairs. Unset these keys to use a profile. Without a selected profile, an incomplete `AWS_ACCESS_KEY_ID` or `AWS_SECRET_ACCESS_KEY` pair is also rejected. In legacy mode the AWS CLI resolves credentials itself at token time. Renew SSO sessions separately and use a pre-authenticated session when MFA input is unavailable.

**Use only trusted AWS configurations.** Profiles with `credential_process` run an external program to obtain credentials.

The deprecated `mesheryctl system config eks` command uses the same authentication settings.

Meshery UI is available on your local machine at [`http://localhost:9081`](http://localhost:9081).

{{< related-discussions tag="meshery" >}}
