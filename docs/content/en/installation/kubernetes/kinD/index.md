---
title: KinD
categories: [kubernetes]
aliases:
- /installation/platforms/kind
display_title: false
image: installation/kubernetes/kinD/images/kind.png
description: Install Meshery on KinD. Deploy Meshery in KinD in-cluster or outside of KinD out-of-cluster.
---

<h1>Quick Start with KinD <img src="images/kind.png" alt="" style="width:35px;height:35px;" /></h1>

Manage your KinD clusters with Meshery. Deploy Meshery in your [KinD cluster](#in-cluster-installation).

<div class="prereqs"><h4>Prerequisites</h4>
<ol>
<li>Install the Meshery command line client, <a href="{{< ref "installation/mesheryctl/_index.md" >}}" class="meshery-light">mesheryctl</a>.</li>
<li>Install <a href="https://kubernetes.io/docs/tasks/tools/">kubectl</a> on your local machine.</li>
<li>Install <a href="https://kind.sigs.k8s.io/docs/user/quick-start/#installation">KinD</a> on your local machine.</li>
</ol>
</div>

Also see: [Install Meshery on Kubernetes]({{< ref "installation/kubernetes/_index.md" >}})

## Available Deployment Methods

- [In-cluster Installation](#in-cluster-installation)
  - [Preflight Checks](#preflight-checks)
    - [Preflight: Cluster Connectivity](#preflight-cluster-connectivity)
  - [Installation: Using `mesheryctl`](#installation-using-mesheryctl)
  - [Alternative Installation: Using Helm](#alternative-installation-using-helm)
  - [Post-Installation Steps](#post-installation-steps)

## In-cluster Installation

Follow the steps below to install Meshery in your KinD cluster.

### Preflight Checks

Before you deploy Meshery on KinD, check the following.

#### Preflight: Cluster Connectivity

If you don't have a KinD cluster yet, create one:

{{< code code="kind create cluster" >}}

List your KinD clusters:

{{< code code="kind get clusters" >}}

Verify your kubeconfig's current context.

{{< code code="kubectl config current-context" >}}

### Installation: Using `mesheryctl`

<details>
<summary>Verify your Meshery context</summary>
<p>
Verify that your current Meshery context is set for an in-cluster deployment (<code>platform: kubernetes</code>) by executing:
</p>

{{< code code="mesheryctl system context view" >}}

<p>
If the platform is not <code>kubernetes</code>, create a new context with Kubernetes as the platform:
</p>

{{< code code="mesheryctl system context create context-name --platform kubernetes --url http://localhost:9081 --set --yes" >}}

</details>

With your KinD cluster as your current context, start Meshery:

{{< code code="mesheryctl system start -p kubernetes" >}}

### Alternative Installation: Using Helm

See [Helm Installation]({{< ref "installation/kubernetes/helm.md" >}}) guide.

### Post-Installation Steps

Meshery creates its service as type `LoadBalancer` by default, and KinD does not assign external addresses to `LoadBalancer` services on its own. The simplest option is `mesheryctl system dashboard --port-forward`. A KinD-specific option is [Cloud Provider KIND](https://kind.sigs.k8s.io/docs/user/loadbalancer/), a standalone binary that runs on your host, connects to your KinD cluster, and provisions load balancer containers for your services.

<details>
<summary>Use Cloud Provider KIND to give Meshery an external address</summary>

<p>Install Cloud Provider KIND (requires Go). <code>go install</code> puts the binary in <code>$(go env GOBIN)</code> if that is set, and otherwise in the <code>bin</code> folder of your first <code>GOPATH</code> entry. The commands below assume that folder is on your <code>PATH</code>:</p>

{{< code code="go install sigs.k8s.io/cloud-provider-kind@latest" >}}

<p>In a separate terminal, run it and leave it running. It needs permission to add IP addresses and listen on privileged ports. On Linux, macOS and WSL2, run it with <code>sudo</code>:</p>

{{< code code=`sudo "$(command -v cloud-provider-kind)"` >}}

<p>On Windows, open PowerShell with <i>Run as administrator</i> and run:</p>

{{< code code="& (Get-Command cloud-provider-kind).Source" >}}

<p>Check that the <code>meshery</code> service now has an external IP:</p>

{{< code code="kubectl get svc meshery --namespace meshery" >}}

<p>On Linux and WSL2, open Meshery UI at <code>http://&lt;EXTERNAL-IP&gt;:9081</code>.</p>

<p>On macOS and Windows, the KinD nodes run inside a VM, so the external IP is not reachable from your host. Cloud Provider KIND instead maps the service to a port on <code>localhost</code> through a container whose name starts with <code>kindccm-</code>. Find the container for the <code>meshery</code> service and its port with:</p>

{{< code code="docker ps --filter label=io.x-k8s.cloud-provider-kind.loadbalancer.name=kind/meshery/meshery" >}}

<p>If your KinD cluster is not named <code>kind</code>, replace the first part of the label value with your cluster name.</p>

<p>The <code>PORTS</code> column shows a mapping such as <code>0.0.0.0:54321-&gt;9081/tcp</code>. Open Meshery UI at <code>http://localhost:&lt;that port&gt;</code>. See the <a href="https://github.com/kubernetes-sigs/cloud-provider-kind">Cloud Provider KIND README</a> for other install options and for rootless setups.</p>

</details>

{{% mesheryctl/system-dashboard %}}

Optionally, verify the health of your Meshery deployment with <a href='{{< ref "reference/mesheryctl/system/check.md" >}}'>mesheryctl system check</a>.

You're ready to use Meshery. Open Meshery UI in your browser.

{{< installation/accessing-meshery-ui >}}

{{< related-discussions tag="meshery" >}}