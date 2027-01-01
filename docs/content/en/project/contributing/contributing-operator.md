---
title: Contributing to Meshery Operator
description: How to build, test, and deploy Meshery Operator from source
categories: [contributing]
---

[Meshery Operator]({{< ref "concepts/architecture/operator/index.md" >}}) is a
Kubernetes operator that manages the lifecycle of
[MeshSync]({{< ref "concepts/architecture/meshsync.md" >}}) and the
[Meshery Broker]({{< ref "concepts/architecture/broker/index.md" >}}). It is built with
[Kubebuilder](https://book.kubebuilder.io/) and the Operator SDK, and follows the standard
Kubebuilder `go/v4` project layout - the manager entrypoint lives at `cmd/main.go`.

Development follows the usual fork-and-pull-request workflow. Every commit must be signed
off; see the [Contributing Overview]({{< ref "project/contributing/_index.md" >}}) and the
[Git workflow guide]({{< ref "project/contributing/contributing-gitflow.md" >}}).

## Prerequisites

Install Go and Make to build and test the operator, and Docker to build its images.
The `Makefile` downloads tools such as kustomize, controller-gen, and setup-envtest
into `bin/` on demand.

To deploy, install `kubectl` and select a running Kubernetes cluster. To create a local
cluster, run `make kind` from the operator checkout to download kind, then run
`./bin/kind create cluster`. The default deployment uses
[cert-manager](https://cert-manager.io/docs/installation/) for its webhook certificate.
Install it in the target cluster before deploying the operator.

## Building and testing

Clone your fork of [meshery/meshery-operator](https://github.com/meshery/meshery-operator)
and run the following commands from the root of that checkout.

Generate manifests and deepcopy code, then build the manager binary:

{{< code code=`make build` >}}

Run the controller against the cluster in your current `~/.kube/config`:

{{< code code=`make run` >}}

Run the unit and envtest suites. `make test` provisions an envtest control plane
automatically, so no cluster is required:

{{< code code=`make test` >}}

Lint the codebase (and auto-fix where possible with `make lint-fix`):

{{< code code=`make lint` >}}

## Building the container image

Replace `ghcr.io/your-namespace` with a registry namespace you can push to.
Run the deployment and bundle examples in the same shell so they use this image.
Use a fresh tag for each build so the Deployment rolls out new pods and the nodes
pull the new image instead of reusing a cached one.

{{< code code=`REGISTRY=ghcr.io/your-namespace
TAG="dev-$(date -u +%Y%m%d%H%M%S)"
IMG="$REGISTRY/meshery-operator:$TAG"
make docker-build docker-push IMG="$IMG"` >}}

## Deploying to a cluster

Make sure the cluster can pull the image. New personal GHCR packages are private
by default. Use a public package or configure an image pull secret. For the local
kind cluster above, you can load the image directly with
`./bin/kind load docker-image "$IMG"`.

Create the `meshery` namespace if needed, install the CRDs, and deploy the operator
into your current kube context:

{{< code code=`kubectl create namespace meshery --dry-run=client -o yaml | kubectl apply -f - &&
make install &&
make deploy IMG="$IMG"` >}}

To remove it:

{{< code code=`make undeploy
make uninstall` >}}

## Building the OLM bundle

Install the [Operator SDK CLI](https://sdk.operatorframework.io/docs/installation/)
and make sure `operator-sdk` is on your `PATH`. The `IMG` variable selects the
operator image referenced by the bundle. `BUNDLE_IMG` names the bundle image itself.

{{< code code=`make bundle IMG="$IMG" &&
make bundle-build bundle-push BUNDLE_IMG="$REGISTRY/meshery-operator-bundle:$TAG"` >}}

## Error handling

New errors returned from a controller or package must be declared as MeshKit structured
errors so they carry a stable code, severity, probable cause, and suggested remediation.
Follow the conventions in
[How to write MeshKit compatible errors]({{< ref "project/contributing/contributing-error.md" >}}) -
declare the code constant and factory function in an `error.go` file, and use
`errors.New(...)` from MeshKit rather than `fmt.Errorf` or the standard-library `errors`
package. Error names and codes must be unique across the whole component, so give each
constructor a distinct name (for example `ErrGettingBrokerResource` and
`ErrGettingMeshsyncResource`).

After adding or changing an error, run `make error` to validate that codes and names are
unique and to regenerate the error reference; `make error-util` assigns codes to new
placeholder constants and bumps `next_error_code` in `helpers/component_info.json`.
