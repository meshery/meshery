<p style="text-align:center;" align="center"><a href="https://meshery.io"><picture>
 <source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/meshery/meshery/master/.github/assets/images/readme/meshery-logo-light-text-side.svg">
 <source media="(prefers-color-scheme: light)" srcset="https://raw.githubusercontent.com/meshery/meshery/master/.github/assets/images/readme/meshery-logo-dark-text-side.svg">
<img src="https://raw.githubusercontent.com/meshery/meshery/master/.github/assets/images/readme/meshery-logo-dark-text-side.svg"
alt="Meshery Logo" width="70%" /></picture></a><br /><br /></p>
<p align="center">
<a href="https://hub.docker.com/r/meshery/meshery" alt="Docker pulls">
  <img src="https://img.shields.io/docker/pulls/meshery/meshery.svg" /></a>
<a href="https://github.com/search?q=is%3Aopen+is%3Aissue+archived%3Afalse+org%3Ameshery+org%3Ameshery-extensions+org%3Aservice-mesh-performance+org%3Aservice-mesh-patterns+label%3A%22help+wanted%22&type=issues" alt="GitHub issues by-label">
  <img src="https://img.shields.io/github/issues/meshery/meshery/help%20wanted.svg?color=informational" /></a>
<a href="https://github.com/meshery/meshery/blob/master/LICENSE" alt="LICENSE">
  <img src="https://img.shields.io/github/license/meshery/meshery?color=brightgreen" /></a>
<a href="https://artifacthub.io/packages/helm/meshery/meshery" alt="Artifact Hub Meshery">
  <img src="https://img.shields.io/endpoint?color=brightgreen&label=Helm%20Chart&style=plastic&url=https%3A%2F%2Fartifacthub.io%2Fbadge%2Frepository%2Fartifact-hub" /></a>  
<a href="https://github.com/meshery/meshery/actions" alt="Build Status">
  <img src="https://img.shields.io/github/actions/workflow/status/meshery/meshery/release-drafter.yml" /></a>
<a href="https://bestpractices.coreinfrastructure.org/projects/3564" alt="CLI Best Practices">
  <img src="https://bestpractices.coreinfrastructure.org/projects/3564/badge" /></a>
<a href="https://www.bestpractices.dev/projects/3564" alt="OpenSSF Best Practices Baseline"><img src="https://www.bestpractices.dev/projects/3564/baseline" alt="OpenSSF Best Practices Baseline" /></a>
<a href="https://slack.meshery.io" alt="Join Slack">
  <img src="https://img.shields.io/badge/Slack-@meshery.svg?logo=slack" /></a>
<a href="https://bsky.app/profile/mesheryio.bsky.social" alt="Bluesky Follow">
  <img src="https://img.shields.io/badge/Bluesky-@mesheryio-0285FF?logo=bluesky&logoColor=white" />
</a>
<a href="https://x.com/intent/follow?screen_name=mesheryio" alt="X Follow">
  <img src="https://img.shields.io/twitter/follow/mesheryio.svg?label=Follow+Meshery&style=social" /></a>
<a href="https://github.com/meshery/meshery/releases" alt="Meshery Downloads">
  <img src="https://img.shields.io/github/downloads/meshery/meshery/total" /></a>
<a href="https://scorecard.dev/viewer/?uri=github.com/meshery/meshery" alt="OpenSSF Scorecard">
  <img src="https://api.scorecard.dev/projects/github.com/meshery/meshery/badge" /></a> 
<br />
<a href="https://trendshift.io/repositories/888" target="_blank"><img src="https://trendshift.io/api/badge/repositories/888" alt="meshery%2Fmeshery | Trendshift" style="width: 150px;" width="150px" /></a>
</p>

<h5 align="center"><i>If you like Meshery, please <a href="https://github.com/meshery/meshery/stargazers">★</a> this repository to show your support! 🤩</i></h5>
<p align="center">
MESHERY IS A CLOUD NATIVE COMPUTING FOUNDATION PROJECT
</p>

<div align="center" width="100%">
<img src=".github/assets/images/readme/cncf-white.svg#gh-dark-mode-only" width="30%" align="center" />
<img src=".github/assets/images/readme/cncf-black.svg#gh-light-mode-only" width="30%" align="center" />
</div>
<br />

<p align="center">
<a href="https://meshery.io">Meshery</a> is the open source, cloud native manager for Kubernetes and the rest of your cloud native infrastructure. It is a self-service engineering platform: one place to design, deploy, discover, operate, and characterize infrastructure across many clusters and clouds.
</p>

<p align="center">
<a href="https://docs.meshery.io">Docs</a> ·
<a href="https://meshery.io/integrations">Integrations</a> ·
<a href="https://meshery.io/catalog">Catalog</a> ·
<a href="https://play.meshery.io">Playground</a> ·
<a href="https://meshery.io/extensions">Extensions</a>
</p>

## Table of contents

- [Why Meshery](#why-meshery)
- [Capabilities](#capabilities)
- [Get started](#get-started)
- [Documentation and learning](#documentation-and-learning)
- [Join the Meshery community](#join-the-meshery-community)
- [Contributing](#contributing)
- [Stargazers](#stargazers)
- [License](#license)

## Why Meshery

Kubernetes and the cloud native ecosystem give you powerful building blocks, but each one speaks its own dialect. Meshery is the management plane in front of that heterogeneity: it keeps a semantic model of what you run, lets teams design and review changes together, and delegates execution to the orchestrator underneath.

- **One control point** for many clusters and multiple clouds.
- **Visual and collaborative GitOps**, so infrastructure changes are reviewed like a shared document instead of a wall of YAML.
- **A model-driven core** that understands components, relationships, and policies instead of treating everything as opaque manifests.
- **Day 2 focus**: discovery of what already exists, ongoing configuration management, drift awareness, and performance characterization across releases.

## Capabilities

### Design, deploy, and operate infrastructure

Meshery spans the infrastructure lifecycle: discover or import what already runs, design what should run, validate and dry-run the change, deploy it, and keep operating it afterward.

- **Designs** are the deployable unit: [components](https://docs.meshery.io/concepts/logical/components) plus their [relationships](https://docs.meshery.io/concepts/logical/relationships). [Import them](https://docs.meshery.io/guides/configuration-management/import-export-designs) from Kubernetes manifests, Helm charts, Docker Compose, or OCI images; [version, merge, snapshot, share, publish, embed, and export](https://docs.meshery.io/concepts/logical/designs) them as JSON or OCI images.
- **Visual and code-based GitOps.** Build infrastructure in the design configurator or keep it in Git. Meshery can [render snapshots of your infrastructure on pull requests](https://docs.meshery.io/guides/infrastructure-management/gitops-with-meshery), so reviewers see a change before it merges.
- **Multi-cluster, multi-cloud.** Connect any number of Kubernetes clusters and operate them from a single place, with dry runs that validate a design against each target cluster's API server before anything is applied.
- **One consistent model** across hundreds of integrations. Meshery's [300+ integrations](https://meshery.io/integrations) cover cloud and cloud native technologies, and each is managed the same way.

<a href="https://meshery.io/integrations"><img alt="Meshery integrations across cloud native projects and public cloud services" src=".github/assets/images/readme/cloud-native-integrations.png" width="100%" /></a>

Start from a curated template in the [Meshery Catalog](https://meshery.io/catalog) when you do not want to design from scratch.

### A model-driven core

Meshery maintains a [Registry](https://docs.meshery.io/concepts/logical/registry) of [Models](https://docs.meshery.io/concepts/logical/models), [Components](https://docs.meshery.io/concepts/logical/components), [Relationships](https://docs.meshery.io/concepts/logical/relationships), and [Policies](https://docs.meshery.io/concepts/logical/policies). That registry gives Meshery a semantic understanding of your infrastructure: how components relate, which configurations are valid, and which policies apply in a given context.

When you deploy a design, the [Deployment Engine](https://docs.meshery.io/concepts/architecture/deployment-engine) resolves each component to the registrant of its model and either applies it directly or delegates to an adapter. The policy engine evaluates the design's relationships each time the design changes.

<p align="center"><img src=".github/assets/images/readme/edge_mount_relationship_pod_persistent_volume.svg" width="50%" alt="Diagram showing a Pod and PersistentVolume relationship with a mount edge connection" loading="lazy" /></p>

### Collaborate and govern

- [Workspaces](https://docs.meshery.io/concepts/logical/workspaces) are the team's collaboration point and the access-control boundary for the designs and environments they share.
- [Environments](https://docs.meshery.io/concepts/logical/environments) group related [Connections](https://docs.meshery.io/concepts/logical/connections) and [Credentials](https://docs.meshery.io/concepts/logical/credentials) so teams work with a collection of resources, not one resource at a time.
- [Organizations](https://docs.meshery.io/concepts/logical/organizations) are the unit of tenancy. With a Remote Provider such as [Meshery Cloud](https://cloud.meshery.io), organizations, teams, and role-based access control let you run Meshery as a multi-tenant platform.

### Performance management

- Run HTTP load tests with [Fortio](https://github.com/fortio/fortio) through a [pluggable load generator interface](https://docs.meshery.io/reference/extensibility/load-generators).
- Save test configuration as [performance profiles](https://docs.meshery.io/guides/performance-management/managing-performance) and rerun them for consistent comparisons.
- Compare latency and throughput across independent tests, releases, and infrastructure deployments.
- View Prometheus and Grafana data alongside test results by registering them as Connections and opening **Telemetry**.
- Capture results in the [Cloud Native Performance](https://smp-spec.io) (SMP) format for a vendor-neutral performance index.

### Extend Meshery

Meshery is built to be extended. Its [extension points](https://docs.meshery.io/reference/extensibility) include [adapters](https://docs.meshery.io/extensions/adapters), [providers](https://docs.meshery.io/reference/extensibility/providers), UI extensions, load generators, models and integrations, and REST and GraphQL APIs. That makes Meshery a foundation for an internal developer platform as much as a product you run as-is. Browse the available [extensions](https://meshery.io/extensions).

### Learn Meshery

[Meshery Academies](https://docs.meshery.io/extensions/academies) turn Meshery into a hands-on learning platform with learning paths, scenario-based challenges, and certifications such as the [Certified Meshery Contributor](https://meshery.io/community/certifications) (CMC).

<a name="running"></a>

## Get started

### Try Meshery in your browser

No installation is required: open the [Cloud Native Playground](https://play.meshery.io).

### Install Meshery

[`mesheryctl`](https://docs.meshery.io/installation/mesheryctl) is Meshery's command line client and the recommended way to install and run Meshery. The install script installs `mesheryctl` and starts Meshery:

```bash
curl -L https://meshery.io/install | bash -
```

Choose a platform explicitly by setting `PLATFORM` to `kubernetes` or `docker`:

```bash
curl -L https://meshery.io/install | PLATFORM=kubernetes bash -
```

If `mesheryctl` is already installed, start Meshery with:

```bash
mesheryctl system start
```

On Windows, install `mesheryctl` with [Scoop](https://scoop.sh):

```powershell
scoop bucket add mesheryctl https://github.com/meshery/scoop-bucket.git
scoop install mesheryctl
mesheryctl system start
```

Then follow the [Quick Start](https://docs.meshery.io/installation/quick-start) guide to connect your clusters and design your first infrastructure.

### Supported platforms

Meshery runs as a set of containers on a Docker host or in a Kubernetes cluster. For production deployments, see [Production Deployment](https://docs.meshery.io/installation/production).

| Platform | Installation guide |
| :--- | :--- |
| Docker host (Docker Desktop, Docker Extension) | [Install on Docker](https://docs.meshery.io/installation/docker) |
| Kubernetes (AKS, DigitalOcean, EKS, GKE, kind, KubeSphere, Minikube) | [Install on Kubernetes](https://docs.meshery.io/installation/kubernetes) |
| Helm | [Install with Helm](https://docs.meshery.io/installation/kubernetes/helm) |
| Linux and macOS (Bash, Homebrew) | [Install mesheryctl](https://docs.meshery.io/installation/mesheryctl/linux-mac) |
| Windows (Scoop, WSL2) | [Install mesheryctl](https://docs.meshery.io/installation/mesheryctl/windows) |

The [installation overview](https://docs.meshery.io/installation) lists every supported platform, and the [compatibility matrix](https://docs.meshery.io/project/compatibility-matrix) maps integrations to the Meshery releases that support them.

## Documentation and learning

| Resource | Where |
| :--- | :--- |
| Full documentation | <https://docs.meshery.io> |
| Installation | <https://docs.meshery.io/installation> |
| Concepts (logical and architectural) | <https://docs.meshery.io/concepts/logical> |
| Guides and tutorials | <https://docs.meshery.io/guides> |
| Cloud native integrations | <https://meshery.io/integrations> |
| Design catalog | <https://meshery.io/catalog> |
| Extensions | <https://meshery.io/extensions> |
| Academies | <https://docs.meshery.io/extensions/academies> |
| Compatibility matrix | <https://docs.meshery.io/project/compatibility-matrix> |
| FAQ | <https://docs.meshery.io/project/faq> |
| Contributor guides | <https://docs.meshery.io/project/contributing> |

## Join the Meshery community

<a name="contributing"></a><a name="community"></a>
Our projects are community-built and welcome collaboration. 👍 Be sure to see the [Contributor Journey Map](https://meshery.io/community) and [Community Handbook](https://meshery.io/community#handbook) for a tour of resources available to you. Jump into the community [Slack](https://slack.meshery.io) or the [discussion forum](https://discuss.meshery.io) to participate.

### Find your MeshMate

MeshMates are experienced Meshery community members who help you learn your way around, discover live projects, and expand your community network. Connect with a MeshMate today; learn more about the [MeshMates program](https://meshery.io/community#meshmates).

✔️ **Join** any or all of the weekly meetings on the [community calendar](https://meshery.io/calendar).<br />
✔️ **Watch** [community meeting recordings](https://www.youtube.com/@mesheryio?sub_confirmation=1).<br />
✔️ **Fill in** the [member form](https://meshery.io/newcomers) and gain access to community resources.<br />
✔️ **Discuss** in the [community forum](https://discuss.meshery.io).<br />
✔️ **Explore more** in the [community handbook](https://meshery.io/community#handbook).

<i>Not sure where to start?</i> Grab an open issue with the [help-wanted label](https://github.com/search?q=is%3Aopen+is%3Aissue+archived%3Afalse+org%3Ameshery+org%3Ameshery-extensions+org%3Aservice-mesh-performance+org%3Aservice-mesh-patterns+label%3A%22help+wanted%22&type=issues).

## Contributing

Please do! We're a warm and welcoming community of open source contributors. All types of contributions are welcome. Read the [Contributor Guides](https://docs.meshery.io/project/contributing) for a tour of resources and how to get started.

**Naming conventions.** This repository adheres to the canonical camelCase-wire identifier-naming contract shared across the Meshery ecosystem. See the [identifier-naming contributor guide](https://github.com/meshery/schemas/blob/master/docs/identifier-naming-contributor-guide.md) in `meshery/schemas` for the full reader-friendly directory (26-row naming table with before/after and do/don't examples). Repo-specific mandates live in [`AGENTS.md § Identifier Naming Conventions`](./AGENTS.md).

### Cloning this repository (sparse clone recommended)

This repository is large - a full clone is tens of gigabytes and grows over time, mostly from the generated model registry (`models/`, 400+ models) and archived documentation snapshots (`docs/static/v*/`). Unless you specifically need those, **clone sparsely** to get a working tree a fraction of the size while keeping the full commit history:

```bash
# Blobless partial clone, then check out everything EXCEPT the bulky generated dirs
git clone --no-checkout --filter=blob:none https://github.com/meshery/meshery.git
cd meshery
git sparse-checkout set --no-cone \
  '/*' \
  '!/models/*' '/models/meshery-core/' '/models/kubernetes/' \
  '!/docs/static/v0.8/'
git checkout master
```

This keeps only the `meshery-core` and `kubernetes` models and the latest docs snapshot (`docs/static/v0.9`). Git fetches any excluded file on demand, so nothing is permanently lost. See the [Contributing guide](https://docs.meshery.io/project/contributing/#cloning-the-repository) for how to re-include a directory later.

## Stargazers

<p align="center">
  <i>If you like Meshery, please <a href="https://github.com/meshery/meshery/stargazers">★</a> star this repository to show your support! 🤩</i>
 <br />
<a href="https://github.com/meshery/meshery/stargazers">
 <img align="center" src="https://api.star-history.com/svg?repos=meshery/meshery&type=Date" />
</a></p>

## License

This repository is available as open source under the terms of the [Apache 2.0 License](https://opensource.org/licenses/Apache-2.0).

### Software Bill of Materials (SBOM)

Meshery's [Software Bill of Materials](https://github.com/meshery/meshery/actions/workflows/bom.yaml) (SBOM) is available as a build artifact.
