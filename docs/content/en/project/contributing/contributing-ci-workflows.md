---
title: CI Workflows & Checks
description: A contributor's reference to Meshery's GitHub Actions - which checks run on a pull request, what each one is triggered by, how fork pull requests behave, and how to reproduce a check locally.
categories: [contributing]
---

Meshery's continuous integration runs as a set of [GitHub Actions](https://docs.github.com/en/actions) workflows under [`.github/workflows/`](https://github.com/meshery/meshery/tree/master/.github/workflows). Most are not documented individually, so when a check runs - or fails - it can be hard to tell why, or how to reproduce it on your own machine.

This page is a contributor-facing map of that CI: the checks you are likely to see on a pull request, what triggers each of them, how pull requests from forks are treated, and the exact command to reproduce a check locally. It is a companion to [Build &amp; Release (CI)]({{< ref "project/contributing/build-and-release.md" >}}), which covers the build and release pipeline, and to the workflow-restructure effort tracked in [meshery/meshery#18795](https://github.com/meshery/meshery/issues/18795).

{{% alert color="info" title="The workflow file is the source of truth" %}}
Triggers and path filters change over time. The tables below are a starting point; the authoritative definition is always the workflow file itself. Open any workflow under [`.github/workflows/`](https://github.com/meshery/meshery/tree/master/.github/workflows) and read its `on:` block.
{{% /alert %}}

## How CI is triggered

Meshery's CI is **event-driven**, not scheduled. A workflow declares the events it listens to in its `on:` block, and most PR-facing workflows narrow that further with a `paths:` filter so they only run when relevant files change. The events you will encounter most often are:

- `pull_request` - runs against a merge of your branch with the base branch. For pull requests opened from a fork, the job runs in the base repository's context but **without access to repository secrets**.
- `pull_request_target` - runs in the base repository's context with the base branch's workflow definition. It is used for jobs that must label or comment on a PR (including from forks). The Actions policy that governs when these start is documented in [Build &amp; Release (CI)]({{< ref "project/contributing/build-and-release.md" >}}).
- `push` - runs when commits land on a branch (typically `master`).
- `workflow_run` - runs after another workflow completes (used to comment results back onto a PR safely).
- `schedule` / `workflow_dispatch` / `workflow_call` - cron, manual, and reusable-workflow triggers; these are generally not part of your PR feedback loop.

## What gates a merge

Two checks gate a merge today:

1. **DCO** - every commit must be signed off (`git commit -s`). See [the contribution flow]({{< ref "project/contributing/_index.md" >}}) for how to sign off on commits.
2. **PR must be raised via no-mistakes** ([`no-mistakes-required.yml`](https://github.com/meshery/meshery/blob/master/.github/workflows/no-mistakes-required.yml)).

The remaining workflows below run to give you and reviewers signal and to catch regressions; branch protection is the source of truth for exactly which checks are enforced.

Once a PR is approved and its checks are green, it merges through the **GitHub merge queue** in order, so you do not need to manually rebase onto `master` to stay up to date. On a `merge_group` event the no-mistakes check reports success through a pass-through step rather than re-running the full gate: a PR can only enter the queue after that check was already green on its head.

### The no-mistakes gate and its exemptions

Every PR receives the **Require no-mistakes** check. A PR is **exempt** (the check passes automatically) only when *every* changed path is documentation, the docs website, or CI. Concretely, a path is exempt when it is:

- under `docs/`, or the root `CNAME`;
- a `.md` / `.markdown` file **outside** the product code trees `server/`, `ui/`, `provider-ui/`, `mesheryctl/`, `install/`, and `models/`;
- under `.github/workflows/`, `.github/actions/`, or `.github/scripts/`, or a `.yml` / `.yaml` file directly under `.github/`.

If any changed path falls outside those, the PR is not exempt and needs a green no-mistakes run bound to its current head. The classifier that makes this decision is [`.github/scripts/no_mistakes_exemption.py`](https://github.com/meshery/meshery/blob/master/.github/scripts/no_mistakes_exemption.py) (with its own unit tests), so a docs-only or CI-only change stays free of the gate. The gate's own workflows and classifier are never exempt, and each pull request is classified by the copy on its base branch.

## Checks you will see on a pull request

| Workflow | File | Runs when | Checks |
| --- | --- | --- | --- |
| Require no-mistakes | `no-mistakes-required.yml` | every PR; `merge_group` | PR went through the no-mistakes gate (or is exempt) |
| Golang Unit and Integration Tests | `go-testing-ci.yml` | PR touching `**.go`, `**.golden`, `go.mod`, `go.sum`, `server/tools/go.mod`, `server/tools/go.sum`, `.github/.golangci.yml`, or the workflow file itself | `go test` for the server and `mesheryctl`, plus `golangci-lint` |
| API Contract Tests | `api-contract-tests.yml` | PR touching `server/**.go`, `server/internal/apicontract/**`, `docs/data/openapi.yml`, `go.mod`, `go.sum`, or the workflow file itself | server responses match `docs/data/openapi.yml`, apart from the mismatches recorded in `server/internal/apicontract/testdata/baseline.yml` |
| Meshery Build And Test | `build-and-test.yml` | PR (skips `docs/**`, `mesheryctl/**`, `*.md`, `Makefile`, and inert `.github/` paths; changes under `.github/workflows/`, `.github/actions/`, `.github/scripts/` still build) | server and UI build |
| E2E tests for K8s components | `e2etest.yaml` | every PR (the `pull_request` trigger has no path filter; the `paths-ignore` list applies only to `push`) | end-to-end tests against Kubernetes components |
| eslint-check | `eslint-gh.yml` | PR touching `ui/**` or `provider-ui/**` | ESLint for the UI and provider UI |
| MeshKit Error Codes Utility | `error-codes-updater.yaml` | PR touching `**.go` or the workflow file itself | regenerates the error export and runs MeshKit error-code analysis |
| Go Vulnerability Check | `govulncheck.yml` | PR touching Go files, `go.mod`/`go.sum`; also scheduled | `govulncheck` against known vulnerabilities |
| Install Artifacts Drift Check | `check-install.yml` | PR touching `install/**` and related generated files | generated install artifacts match their sources |
| Release Charts | `helm-chart-releaser.yml` | PR touching `install/kubernetes/**` | Helm chart lint and tests |
| GraphQL Docs Sync Check | `graphql-docs-sync-check.yml` | PR touching the GraphQL schema or its docs | GraphQL reference docs match `schema.graphql` |
| Build Docs Preview | `build-docs-preview.yml` | PR touching `docs/**` (except `docs/meetings/**`) or `mesheryctl/doc/**` | docs site builds and passes its browser tests; preview is posted back |
| Docs clipboard / regression tests | `docs-clipboard-test.yml`, `docs-regression-tests.yml` | PR touching the relevant `docs/**` assets | docs behavior and rendering |
| Pull Request Labeler | `labeler.yml` | `pull_request_target` | applies labels from changed paths |
| Trivy Container Image Scan | `image-scan.yml` | `pull_request_target` (skips `docs/**`, `mesheryctl/**`, `*.md`, `.github/**`, `Makefile`); `push` | container image vulnerability scan |

Every test in `docs/tests/` and its subfolders must be run by a workflow. The check finds tests named `*.test.js`, `*.spec.js`, `test_*.py` or `*_test.py`, so use one of those names. When you add a test, add a step that runs it with `node --test` or `python3`, or the **Docs Regression Tests** workflow fails.

## Fork pull requests

If you contribute from a fork (the usual flow), keep these in mind:

- **Secrets are not available** to `pull_request` jobs from a fork. Workflows or steps that need a token or credential are limited or skipped on fork PRs by design.
- Several jobs are guarded with `if: github.repository == 'meshery/meshery'` so they do not run on a fork's own branch pushes; they still run for the `pull_request` event, which executes in the base-repository context.
- `pull_request_target` workflows such as **Pull Request Labeler**, **Label Commenter**, and **Trivy Container Image Scan** run so that labeling, commenting, and scanning work even for fork PRs. **Trivy** skips a PR whose changes are only under `docs/**`, `mesheryctl/**`, `*.md`, `.github/**`, or the root `Makefile`. Seeing **Pull Request Labeler** report a `startup_failure` on a fork PR is a known, non-blocking condition.

## Reproduce a check locally

Running the same command CI runs is the fastest way to turn a red check green before you push again.

**Go unit and integration tests** (the `Golang Unit and Integration Tests` workflow):

```bash
# from the repository root
go test --short -race ./server/...
go test --short -race ./mesheryctl/...
# server/tools is its own Go module, tested separately in CI
(cd server/tools && go test --short -race ./...)
```

**Go lint** - CI runs the same `golangci-lint` version and config (v2.12.2) in three modules:

```bash
# server
(cd server && golangci-lint run --config=../.github/.golangci.yml --timeout=10m)
# server/tools (its own module)
(cd server/tools && golangci-lint run --config=../../.github/.golangci.yml --timeout=10m)
# mesheryctl
(cd mesheryctl && golangci-lint run --config=../.github/.golangci.yml --timeout=10m)
```

**UI / provider-UI lint** (the `eslint-check` workflow):

```bash
(cd ui && npm ci && npm run lint)
(cd provider-ui && npm ci && npm run lint)
```

**Go vulnerability check** (the `govulncheck` workflow):

```bash
# CI pins this version and scans every Go module in the repo (each directory
# with a go.mod), running govulncheck from that directory. To reproduce a
# specific failure, run it from the module that failed.
go install golang.org/x/vuln/cmd/govulncheck@v1.1.4
govulncheck ./...                                  # e.g. the root module
# the WASM policy module only builds under js/wasm:
(cd server/policies/wasm && GOOS=js GOARCH=wasm govulncheck ./...)
```

**Error codes** (the `MeshKit Error Codes Utility` workflow) - CI builds the MeshKit `errorutil` and regenerates the error export; if your change adds or edits an error, regenerate and commit it. See [Contributing to Error Handling]({{< ref "project/contributing/contributing-error.md" >}}) for the full workflow.

**Docs links** - the `Build Docs Preview` workflow fails when the site has broken internal links and lists them in its job summary. The build artifact is still uploaded, but the preview is not deployed until the links are fixed. To run the same check:

```bash
# from the docs/ directory
make check-links
```

External links are checked once a week by the `Docs External Links` workflow, which never fails. It keeps one open `area/docs` issue, "Broken external links on docs.meshery.io", with the latest list, and closes it when none are left, so broken links are triaged like any other docs issue. Maintainers can also start it from the Actions tab.

**Docs site** (the docs build and preview workflows).

Local dev preview (starts a foreground server, so run it on its own):

```bash
# from the docs/ directory
make site
```

The production build CI runs (reproduces `build:production` failures):

```bash
# from the docs/ directory
npm ci && npm run build:production
```

**Docs regression tests** (the `Docs Regression Tests` workflow) - run the file in `docs/tests/` that covers your change. Most of them need only Node.js or Python:

```bash
# from the repository root
node --test docs/tests/terminal.test.js docs/tests/terminal-progress.test.js
python3 docs/tests/test_version_navigation.py
```

For end-to-end tests, see the [`mesheryctl` tests]({{< ref "project/contributing/cli/tests/index.md" >}}) and the Meshery Test Plan referenced in [Build &amp; Release (CI)]({{< ref "project/contributing/build-and-release.md" >}}).

## Automation and scheduled workflows

Many workflows under `.github/workflows/` are not part of a pull request's feedback loop - they build and release artifacts, deploy the CNCF playground, update generated data on a schedule, or run security baselines. They are triggered by `push` to `master`, `release`, `schedule`, `workflow_dispatch`, or `workflow_call` rather than by your PR. If you see one of these in the repository and are unsure whether it affects your change, check its `on:` block. Note that `pull_request_target` (used by the labeler) and `workflow_run` (used to post results back onto a PR) also fire in the context of a PR even though they are not the `pull_request` event.

### Pull request triage

[`pr-triage.yml`](https://github.com/meshery/meshery/blob/master/.github/workflows/pr-triage.yml) runs daily and lists open pull requests that need attention: `pr/needs-triage` for 7 days or more without a reviewer or an assignee, and `pr/stale` for 30 days or more without a person commenting, reviewing, pushing a commit, or reopening the pull request. Commit timestamps count even when a bot authored the commit. Drafts, pull requests opened by bots, and pull requests labeled `pr/hold` or `pr/do-not-merge` are left alone, and nothing is ever closed.

By default it only writes a report to the job summary. Maintainers turn on labels, or labels and reminder comments, for scheduled runs by setting the repository variable `PR_TRIAGE_MODE` to `label` or `comment`; manual runs always report only. A label is removed on the next run once it no longer applies.
