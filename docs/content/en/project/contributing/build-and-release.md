---
title: Build & Release (CI)
description: Details of Meshery's build and release strategy.
categories: [contributing]
training-video: "https://www.youtube.com/watch?v=dlr_nzJV16Q"
---

Meshery’s build and release system incorporates many tools, organized into different workflows each triggered by different events. Meshery’s build and release system does not run on a schedule, but is event-driven. GitHub Actions are used to define Meshery’s CI workflows. New builds of Meshery and its various components are automatically generated upon push, release, and other similar events, typically in relation to their respective master branches.

{{% alert color="info" title="Meshery Test Documents" %}} The Meshery Test Strategy (<a href='https://docs.google.com/document/d/11nAxYtz2SUusCYZ0JeNRrOLIxkgmmbUVWz63MBZV2oE/edit'>1</a>,<a href='https://docs.google.com/document/d/14vbwnKafqxrr-cJOmLWEvvj75MFrxFKiUdfPwZRhg64/edit'>2</a>) is a comprehensive document that outlines the approach to testing, types of tests, frameworks used - test strategy - for each of Meshery's architectural components. The <a href='https://docs.google.com/spreadsheets/d/13Ir4gfaKoAX9r8qYjAFFl_U9ntke4X5ndREY1T7bnVs/edit'>Meshery Test Plan</a> is a tactical spreadsheet that *itemizes* specific integration and end-to-end test cases and tracks their status. It includes a list of GitHub workflows and their purpose. Join the <a href='https://docs.google.com/document/d/1GrVdGHZAYeu6wHNLLoiaKNqBtk7enXE9XeDRCvdA4bY/edit#'>Meshery CI meeting</a> and/or the <a href='https://meshery.io/subscribe'>developers mailing list</a> to get involved. {{% /alert %}}

## Artifacts

Today, Meshery and Meshery adapters are released as Docker container images, available on Docker Hub. Meshery adapters are out-of-process adapters (meaning not compiled into the main Meshery binary), and as such, are independent build artifacts and Helm charts. The Docker images are created and tagged with the git commit SHA, then pushed to Docker Hub automatically using GitHub Actions. Subsequently, when contributions containing content for the Helm charts of Meshery and Meshery Adapter are linted and merged, they will be pushed and released to [meshery.io](https://github.com/meshery/meshery.io) Github page by GitHub Action automatically.

All repositories under the `github.com/meshery` and `github.com/meshery-extensions` organizations use immutable releases.
<img class="content-image" alt="GitHub Immutable Releases Setting" src="https://github.com/user-attachments/assets/4435086f-db09-449e-a154-70979b8b01d1" />


### Artifact Repositories

Artifacts produced in the build processes are published and persisted in different public repositories and in different formats.

| Location   | Project                                         | Repository                                                                                                           |
| ---------- | ----------------------------------------------- | -------------------------------------------------------------------------------------------------------------------- |
| Docker Hub | Meshery                                         | [https://hub.docker.com/r/meshery/meshery](https://hub.docker.com/r/meshery/meshery)                                   |
| GitHub     | mesheryctl                                      | [https://github.com/meshery/meshery/releases](https://github.com/meshery/meshery/releases)                         |
| Docker Hub | Meshery Adapter for \<adapter-name\>            | https://hub.docker.com/r/meshery/meshery-\<adapter-name\>                                                             |
| Docs       | Meshery Documentation                           | [https://docs.meshery.io](https://docs.meshery.io)                                                                   |
| GitHub     | [Cloud Native Performance](https://smp-spec.io) | [https://github.com/service-mesh-performance/service-mesh-performance](https://github.com/service-mesh-performance/service-mesh-performance)         |
| Github     | Helm charts                                     | [https://github.com/meshery/meshery.io/tree/master/charts](https://github.com/meshery/meshery.io/tree/master/charts) |

## Secrets

Some portions of the workflow require secrets to accomplish their tasks. These secrets are defined within the respective repositories and accessible to workflows during runtime. Currently defined secrets include:

- `DOCKER_USERNAME`: Username of the Docker Hub user with the right privileges to push images
- `DOCKER_PASSWORD`: Password for the Docker Hub user
- `IMAGE_NAME`: appropriate image name for each of the Docker container images. All are under the `meshery` org.
- `SLACK_BOT_TOKEN`: Used for notification of new GitHub stars given to the Meshery repo.
- `GLOBAL_TOKEN`: Used for securely transmitting performance test results for the None Provider.
- `COMMUNITY_MANAGER_TOKEN`: GitHub token for the meeting workflows. It commits meeting minutes (`meeting-minutes-update.yml`) and newcomers meeting directories (`auto-newcomers-meet-dir.yml`), and approves and enables queued auto-merge for meeting minutes pull requests (`auto-merge-meeting-minutes.yml`).
- `COPILOT_GITHUB_TOKEN`: Authenticates GitHub Copilot, which runs the pull request reviewer (`pull-request-reviewer.lock.yml`).
- `DISCOURSE_URL`: Address of the Discourse forum that meeting minutes are fetched from (`meeting-minutes-update.yml`). Defaults to `https://discuss.meshery.io` when it is not set.
- `GH_ACCESS_TOKEN`: GitHub access token for various operations
- `GH_AW_GITHUB_MCP_SERVER_TOKEN`: Optional token for the GitHub tools of the pull request reviewer (`pull-request-reviewer.lock.yml`). Falls back to `GH_AW_GITHUB_TOKEN`, then `GITHUB_TOKEN`.
- `GH_AW_GITHUB_TOKEN`: Optional token that the pull request reviewer posts its comments with. Falls back to `GITHUB_TOKEN`.
- `INTEGRATION_SPREADSHEET_CRED`: Credentials for integration spreadsheet access
- `MAIL_PASSWORD`: Password for email notifications
- `MAIL_USERNAME`: Username for email notifications
- `MESHERY_CI`: GitHub token for CI automation. It updates the mesheryctl Homebrew formula in a manual release (`build-and-release-ctl.yml`), pushes refreshed discussion feeds (`discussions-data-files-update.yml`) and downloads the E2E test report (`comment-e2e-test.yml`).
- `METAL_AUTH_TOKEN`: Authentication token for metal provider
- `OCI_BASTION_HOST`: Address of the bastion host that the playground workflows connect to over SSH (`cncf-playground-deploy-meshery.yaml`, `cncf-staging-playground-deploy-meshery.yaml`, `cncf-playground-reset.yaml`).
- `OCI_BASTION_USERNAME`: SSH username for the bastion host.
- `OCI_BASTION_KEY`: SSH private key for the bastion host.
- `OCI_BASTION_FINGERPRINT`: Fingerprint of the bastion host's SSH key, checked by `cncf-playground-reset.yaml`.
- `PROVIDER_TOKEN`: Legacy static remote-provider token, last refreshed 2024-03-08 and expired. Do not use it to authenticate against a remote provider - use `REMOTE_PROVIDER_TEST_USER_TOKEN`. Still referenced by the adapter workflows (`e2etest.yaml`, `mesheryctl-e2e.yaml`).
- `RELEASE_NOTES_PAT`: Personal access token that GoReleaser uses to build and publish mesheryctl (`build-and-release-stable.yml`, `build-and-release-ctl.yml`, `goreleaser-test.yml`).
- `REMOTE_PROVIDER_TEST_USER_TOKEN`: Maintained session token for the purpose-built remote-provider CI test user. This is the token the E2E workflow (`test-e2e.yml`, as `PROVIDER_TOKEN`) and the mesheryctl BATS suite (`mesheryctl-e2e.yaml`, as `MESHERY_PROVIDER_TOKEN`) authenticate with.
- `REMOTE_PROVIDER_USER_EMAIL`: Email used for authentication in Playwright tests
- `REMOTE_PROVIDER_USER_PASS`: Password used for authentication in Playwright tests. Note that `ui/tests/e2e/env.ts` reads `REMOTE_PROVIDER_USER_PASSWORD`, so this secret's name does not match the variable it would have to fill; the email/password path is consequently not wired into CI, which authenticates by token instead.

The Docker Hub user, `mesheryci`, belongs to the "ciusers" team in Docker Hub and acts as the service account under which these automated builds are being pushed. Every time a new Docker Hub repository is created we have to grant “Admin” (in order to update the README in the Docker Hub repository) permissions to the ciusers team.

## Workflows Triggered by `pull_request_target`

GitHub blocks the `pull_request_target` event in public repositories unless a repository, organization or enterprise Actions policy allows it. GitHub began enforcing this default in December 2026. A blocked run ends in `startup_failure` with no jobs, and its only annotation reads "GitHub restricts `pull_request_target` on public repositories by default."

In `meshery/meshery`, the repository Actions policy **Allow pull_request_target for triage workflows** (Settings, Actions, Policies) allows the `pull_request_target`, `issues` and `workflow_dispatch` events for these workflows only:

| Workflow | Why it needs `pull_request_target` |
| -------- | ---------------------------------- |
| `labeler.yml` | Adds area labels to pull requests from forks |
| `welcome-first-time-contributors.yml` | Comments on a contributor's first pull request |
| `label-commenter.yml` | Comments when a label is added to a pull request |
| `auto-merge-meeting-minutes.yml` | Approves and enables queued auto-merge for pull requests targeting `master` that change only `docs/meetings/` |

None of the four checks out, builds or runs pull request code. `labeler.yml` and `welcome-first-time-contributors.yml` check out nothing. `label-commenter.yml` checks out only `.github/label-commenter-config.yml` from `master`. On `pull_request_target`, `auto-merge-meeting-minutes.yml` checks out the default branch and runs its own `.github/scripts/validate-meeting-minutes.js`, which reads the pull request's changed file list through the API and refuses to approve or enable auto-merge if any file lies outside `docs/meetings/`. It has no `workflow_dispatch` trigger, so only the workflow definition from `master` can run the token-using steps.

The policy is a repository setting, not a file, so a pull request cannot change it, and only a repository administrator can edit it. A workflow outside the list keeps GitHub's default and cannot use `pull_request_target`. To add a workflow that uses `pull_request_target`, or another event to one listed above:

1. Ask a repository administrator in the pull request that adds the workflow to add its path (or the event) to the policy. Use `pull_request` instead wherever the workflow needs neither a write token nor any secret on fork pull requests: a `pull_request` run from a fork gets a read-only token and no secrets, read-only ones included.
2. The administrator updates the policy before the workflow merges, or right after it.
3. After merge, the author opens or updates a test pull request and confirms the workflow's run starts and completes instead of ending in `startup_failure`.

If a meeting-minutes auto-merge run fails transiently, a maintainer can retry it by reopening the PR or pushing an empty commit or a meeting-minutes change to re-trigger `pull_request_target` for `synchronize` or `reopened`.

A `pull_request_target` workflow runs with the base repository's token and secrets, so it must never check out, build or run code from the pull request. Read [Securely using `pull_request_target`](https://docs.github.com/en/actions/reference/security/securely-using-pull_request_target) before adding one.

## Checks and Tests

Meshery’s CI workflow incorporates several checks (partial list below) during merges and/or commits to any branches and pull requests to master branch to prevent broken code from being merged into master.

Collectively, Meshery repositories will generally have CI workflow for commits and pull requests that consist of the following actions:

- Lint check (golint)
- Static analysis check (staticcheck)
- Vet (govet)
- Security checks (gosec)
- Unit tests (go tests)
- Build (go build)
- Release binaries through GoReleaser (only for mesheryctl in the Meshery repository)
- Docker build, tag and push
- Helm charts lint (helm)
- Helm charts release, tag and push(stefanprodan/helm-gh-pages@master)

### Supply-chain guard

`.github/workflows/supply-chain-guard.yml` runs on every pull request into `master` and fails when the change carries the file patterns of repo-hijacking malware such as PolinRider / EtherHiding ([meshery/meshery#24312](https://github.com/meshery/meshery/issues/24312)). That malware infects a contributor's machine and then pushes a loader into every repository it can reach with the contributor's own credentials. The guard fails a pull request that:

- adds or changes a `.vscode` entry or any file under a `.vscode/` directory, including a `.vscode` symlink (editor tasks can run code when a folder is opened, and `.vscode/` is gitignored here);
- adds a root `init` file, any `conftest.py`, `utils/session.py`, or `temp_auto_push.bat`;
- adds a `.ttf`, `.otf`, `.woff`, `.woff2` or `.eot` file that does not start with that font's signature, an `.lkf` file, or any file in a `fonts/` or `webfonts/` directory that is neither a font, a stylesheet, an SVG, nor a license or readme with no extension or a `.txt` or `.md` one;
- adds a line with 60 or more leading tabs or spaces followed by any non-blank content, outside YAML, JSON, SVG, XML, HTML, Markdown, CSV, golden and binary asset files (the diff is read as text, so `.gitattributes` cannot hide lines);
- adds or changes an npm lifecycle hook (`preinstall`, `install`, `postinstall`, `prepublish`, `preprepare`, `prepare`, `postprepare`, `prepublishOnly`, `prepack`, `postpack`, `dependencies`) in any `package.json`;
- adds, changes or deletes one of the guard's own files: `.github/scripts/supply_chain_guard.py`, `.github/scripts/supply_chain_guard_test.py` or `.github/workflows/supply-chain-guard.yml`.

Path checks ignore case, because on case-insensitive filesystems (the default on macOS and Windows) `.VSCODE/tasks.json` or `Conftest.py` land in the same place as their lowercase forms.

The guard script, `.github/scripts/supply_chain_guard.py`, and its tests run from the base branch, so a pull request cannot weaken the script that checks it. The one exception is a run whose base branch has no guard yet, such as the pull request that first adds it: that run uses the pull request's copy of the script and tests. Apart from that, the guard reads git objects only and never runs or installs anything from the pull request. A pull request can still change `.github/workflows/supply-chain-guard.yml` itself, so reviewers must treat changes to that workflow as security-sensitive. On `merge_group` events the guard scans the combined tree the merge queue built against the queue's base, so pull requests that each pass alone cannot combine into a tree that would fail. A pull request that changes an install hook or the guard itself on purpose fails the check; a maintainer reviews the change and merges it over the failure. The only run that does not flag changes to the guard's own files is the bootstrap run, where the base branch has no guard yet. Do not check out or open a pull request that fails this check in an editor: review it in the GitHub web view.

### No-mistakes merge gate

`.github/workflows/no-mistakes-required.yml` runs on every pull request into `master`. The job name, which is the status check context, is `PR must be raised via no-mistakes`.

A pull request whose every changed path is documentation, the docs website, or CI succeeds without a pipeline run. Those paths are:

| Kind | Paths |
| --- | --- |
| Documentation and the docs website (`docs.meshery.io`) | `docs/**` |
| Docs website hostname | root `CNAME` |
| Markdown documentation outside product code trees | `*.md` / `*.markdown` not under `server/`, `ui/`, `provider-ui/`, `mesheryctl/`, `install/`, or `models/` (for example root `README.md`, `CONTRIBUTING.md`, `AGENTS.md`) |
| CI | `.github/workflows/**`, `.github/actions/**`, `.github/scripts/**`, and CI config files directly under `.github/` (for example `dependabot.yml`, `.golangci.yml`, `.goreleaser.yml`, `labeler.yml`), except the gate's own files listed below |

`docs/**` is both the documentation tree and the Hugo site this repository publishes. The product website, `meshery.io`, lives in `meshery/meshery.io`, not here. A pull request is exempt only when every changed path matches the table. A rename counts both the old path and the new path, so moving a code file into `docs/` still requires the gate. Markdown under the product code trees, install manifests, `.github/samples/**`, `.github/assets/**`, and other paths outside the table still require the gate. Markdown outside the product code trees includes contributor and agent markdown such as root `AGENTS.md`, `.github/agents/`, `.agents/**/*.md`, and `.claude/**/*.md`. GitHub's files API returns at most 3000 files; a pull request at or above that limit fails closed, because a truncated list could hide a code change.

The gate's own files are never exempt: `.github/workflows/no-mistakes-required.yml`, `.github/workflows/no-mistakes-failure-help.yml`, `.github/scripts/no_mistakes_exemption.py`, and its test. The classifier that judges a pull request is the copy on the base branch, so an edit to it takes effect only after it merges; the pull request's own copy is only unit-tested, after the verdict. GitHub still loads the workflow file itself from the pull request revision, so a pull request that edits it can change what the check does. Reviewers must treat changes to these files, and any new workflow job named `PR must be raised via no-mistakes`, as security-sensitive. The `require-no-mistakes` action's README records that the attestation is the pipeline's published declaration, not a cryptographic signature.

Any other pull request must show a green no-mistakes run for the current head. The check calls the pinned [`require-no-mistakes`](https://github.com/kunchenguid/no-mistakes/tree/v1.106.1/.github/actions/require-no-mistakes) action, which passes only when the pull request body has the no-mistakes signature and a v1 pipeline attestation whose `head_sha` is the current head and whose `review`, `test`, and `document` steps are each `completed`. A skipped step, a failed step, or an attestation for an older commit fails the check. A test step approved over a failing configured test passes only when that attestation also carries `allow_test_command_override`. The action's README records that this is a contributor guardrail: the attestation is the pipeline's published declaration, not a cryptographic signature.

The workflow always reports the check, including on exempt pull requests, so branch protection can require it. Requiring a check that does not run blocks the pull request. `master` branch protection today requires `DCO`. After this workflow is on `master`, add `PR must be raised via no-mistakes` beside it. Adding that context before the workflow is on `master` leaves every open pull request without a reported check.

When the check fails on a pull request, `.github/workflows/no-mistakes-failure-help.yml` posts one comment on it with fix-it instructions for the common causes and a link to the contributor guide. It updates that comment on later failures and removes it once the check passes. It runs on `workflow_run`, so it can comment on pull requests from forks, and it never checks out pull request code: it only comments on the open pull request whose current head is the commit the failed run checked.

Agents drive the pipeline with `.agents/skills/no-mistakes/SKILL.md`. A clone without a `no-mistakes` remote needs `no-mistakes init` once, then `no-mistakes axi run --intent "<goal>"`.

Human contributors should follow the step-by-step setup and daily usage guide under [Running the pre-landing Quality Gate (No-Mistakes)]({{< ref "project/contributing/_index.md#no-mistakes-quality-gate" >}}). Contributors without a paid agent plan can use one of the [free agent options]({{< ref "project/contributing/_index.md#no-mistakes-free-agents" >}}).

### Test result reporting (QA dashboard)

Test results from across the Meshery ecosystem are published as [Allure](https://allurereport.org/) reports on the QA dashboard at [qa.meshery.io](https://qa.meshery.io). CI in each repository converts its test output to Allure results and commits them to the [`meshery/qa`](https://github.com/meshery/qa) repository, which regenerates and deploys the dashboard via GitHub Pages. Each report on the dashboard (Meshery, Mesheryctl, Kubernetes Connections, and extension reports) is a filtered view over one shared pool of results, selected by the **labels** on each result.

To find end-to-end results from `master`, open the report for the client you tested:

| Client | Where to find results |
| --- | --- |
| Meshery UI (Playwright) | Expand `meshery-ui` under **Results** in the [Meshery report](https://qa.meshery.io/meshery/). |
| mesheryctl (BATS) | Open the [mesheryctl BATS report](https://qa.meshery.io/mesheryctl-bats/) for end-to-end tests only. |

Result labels are injected at each test source:

- **UI (Playwright):** global labels via `ALLURE_LABEL_<name>=<value>` (see `ui/package.json`), Playwright `@tag`s (surfaced as `tag` labels), and per-test `allure.label()` from `allure-playwright`'s runtime API.
- **CLI / server (Go, BATS):** the `ALLURE_LABELS="key=value,..."` env var consumed by `mesheryctl/bats-to-allure.js` and `server/gotest-to-allure.js`.

#### Test Group tagging contract (Connection Lifecycle)

Reports on the QA dashboard are **keyed on the Test Plan Test Group** (the [Meshery Test Plan](https://docs.google.com/spreadsheets/d/13Ir4gfaKoAX9r8qYjAFFl_U9ntke4X5ndREY1T7bnVs/edit) "Latest" tab, **column B**), emitted as the `testGroup` label. Any Test Group can drive its own filtered `meshery/qa` report; the **Connection Lifecycle** report is the first consumer, aggregating connection tests from both the UI and the CLI.

The "Latest" tab columns are: **A = Test #, B = Test Group, C = Client, D = Component Under Test.** A connection test MUST carry these labels (the shared, cross-client contract - use these exact names so both clients group together and the report filter matches):

| Label | Source (Test Plan) | Values | Purpose |
| --- | --- | --- | --- |
| `testGroup` | column B ("Test Group") | e.g. `Connection Lifecycle` | Report filter key |
| `testId` | column A ("Test #") | `TC-<n>` | Stable per-behavior id |
| `client` | column C ("Client") | `UI` or `CLI` | Groups results by which client exercised the behavior |
| `componentUnderTest` | column D ("Component Under Test") | e.g. `Kubernetes Connection` | Component grouping |
| `epic` | - | `Kubernetes Connections` (constant) | Legacy/transitional filter key (see below) |

The report keys on `testGroup`, so tagged tests still appear in their `project` report (Meshery or Mesheryctl); the Connection Lifecycle report is an additional lens, not a relocation. **Transitional:** results carrying no `testGroup` label are still matched via the legacy `epic` (with a `componentUnderTest` fallback) selector, so results predating the `testGroup` label remain visible; this fallback drops once every connection result carries `testGroup`. The full token-to-label mapping lives in the [`mesheryctl/bats-to-allure.js`](https://github.com/meshery/meshery/blob/master/mesheryctl/bats-to-allure.js) header (CLI `[tg=...]`/`[cut=...]` tokens) and `ui/tests/e2e/connections.testmap.ts` (UI).

**Row deep-link.** Each connection result also carries an Allure `tms` **link** ("Test Plan TC-\<n\>") that opens that test's exact row on the "Latest" tab, so a reviewer can click from a report test back to its source case. Both lanes derive the row from the Test # by the same fixed offset (`ROW = TestNum - 778`) encoding the *current* tab layout; the offset lives - with a prominent regenerate-if-re-sorted caveat - in `mesheryctl/bats-to-allure.js` (CLI) and `ui/tests/e2e/connections.testmap.ts` (UI), and the two MUST stay in lockstep.

**Failure evidence.** A failed test carries its captured run output in the report, not just the assertion line. The CLI lane runs BATS with `--print-output-on-failure` and the converter attaches the captured `mesheryctl` transcript (`statusDetails` message + trace, plus a "CLI output (bats)" text attachment); the UI lane runs Playwright with `trace`, `screenshot`, and `video` all `retain-on-failure`, which the `allure-playwright` reporter attaches to each failed result alongside the error and stack. When Go emits a package-level failure without a named test failure, the converter creates a broken `(package failure)` result with package output and any build diagnostics linked through `FailedBuild`.

> The `mesheryctl` BATS e2e results and Go unit results are committed to separate directories (`mesheryctl-bats-results/` and `mesheryctl-unit-results/`) in `meshery/qa` and merged at report-build time, so the two feeders no longer overwrite each other.

### UI Build System

Meshery UI (`/ui`) and Provider UI (`/provider-ui`) are built using [Next.js](https://nextjs.org/) with [SWC](https://swc.rs/) (Speedy Web Compiler) as the default compiler.

**Build Commands**:
- `make ui-build` - Builds both Meshery UI and Provider UI
- `make ui-provider-build` - Builds Provider UI only

After building Provider UI, run `cd provider-ui && npm start` to serve the static export at `http://localhost:3000/provider/`. Set `PORT` to change the listening port and `MESHERY_SERVER_URL` to change the Meshery server backend; the backend defaults to `http://localhost:9081`. The static server owns `/provider` and forwards every other route, including `/error`, to the Meshery server. Exported page URLs resolve with or without a trailing slash.

## Tests for adapters

All Meshery adapters use a central workflow that is referenced in each of their test workflows which get triggered every time a pull request is made. These
tests in adapters are end-to-end tests and use patternfile. The reusable workflow is `.github/workflows/test_adaptersv2.yaml` in the Meshery repository (workflow name "Adapter Integration - Core v2"). Adapters call it with `uses: meshery/meshery/.github/workflows/test_adaptersv2.yaml@master`.

### Pre-requisite for referencing this workflow

1. A patternfile has to be uploaded as an artifact named "patternfile" with `actions/upload-artifact@v4` or later. The workflow downloads it with a current `actions/download-artifact`, which cannot read artifacts uploaded by v3 or earlier, and GitHub fails any job that still uses v1–v3 of either action.
   The patternfile must also be in a format that Meshery's design import accepts: a design with `schemaVersion: designs.meshery.io/v1beta3`, or a plain Kubernetes manifest. The older `name:`/`services:` patternfile format is rejected on import ("The `schemaVersion` key is either empty or has an incorrect value"), and the workflow then fails at the `Pattern apply` step.
2. The name of the uploaded patternfile should be passed in

---

      ...
      with:
          patternfile_name: < name of the patternfile which is uploaded >

3. Note: This Job is pre-run to the actual test. This is done in order to create patternfiles dynamically and use them. Therefore name of this jobs has to be passed as

---

      ...
      needs:
         < Name of the pre-requisite job >

4. A provider token has to be passed in as the `token` secret. It is used only when the `provider` input is `Meshery`; otherwise the Local provider is used.

---

      ...
      secrets:
        token: ${{ secrets.PROVIDER_TOKEN }}

#### Two traps when calling a Meshery reusable workflow

Both of these fail silently - the workflow runs and reports success while doing nothing you
expected - so they are worth checking before you debug anything else:

1. **A `with:` value is not evaluated by a shell.** Only `${{ ... }}` expressions are evaluated; shell-style expansions such as `${GITHUB_SHA}` or `${GITHUB_REF/refs\/tags\//}` in a `with:` value are
   forwarded to the workflow verbatim, because nothing ever evaluates them. Use
   `${{ github.sha }}` or `${{ github.ref_name }}` instead. The same expansion inside a `run:`
   step is correct, because a shell evaluates it there.
2. **A job guarded by `if: github.repository == 'meshery/meshery'` never runs for you.** In a
   reusable workflow the `github` context belongs to the *caller*, so that condition is false
   from any other repository. The adapter workflows described above carry no such guard, so
   this does not affect them; it is a caveat for the other reusable workflows in
   `meshery/meshery`, notably the CNCF Playground deployments.

Contributors changing a shared workflow should also read the "Reusable Workflows Consumed by
Other Repos" section of [`AGENTS.md`](https://github.com/meshery/meshery/blob/master/AGENTS.md)
in the repository root.

### Functionality of Central Workflow

1. Checks out the code of the repository(on the ref of latest commit of branch which made the PR) in which it is referenced.
2. Starts a minikube cluster, once for each Kubernetes version in the workflow's test matrix (currently `v1.31.4` and `v1.32.0`). The `k8s_version` input is declared but not read by the workflow, so passing it does not pin the cluster version.
3. Builds a docker image of the adapter and sets minikube to use docker's registry.
4. Starts Meshery Server with the Meshery install script, and starts the adapter from its deployment and service YAML (the `deployment_url` and `service_url` inputs). Both URLs are required whenever `adapter_name` is not `meshery`: the step downloads `deployment_url` with `curl` and applies `service_url` with `kubectl apply -f`, so an empty value fails the step.
   NOTE: The adapter name has to passed in:

---

      ...
      with:
         adapter_name: < NAME OF THE ADAPTER >

5. The uploaded patternfile is applied with `mesheryctl design apply`, twice (applying a design is idempotent).
6. Workflow sleeps for some time.
7. Then the assertion is made that the resources passed in, of the kinds passed in, have started-

---

      ...
      with:
         expected_resources: < resource1,resource2,resource3 >  # comma-separated names of resources expected after the patternfile is deployed
         expected_resources_types: < pod,pod,service >  # comma-separated kind of each resource, in the same order

8. And these resources are present in their respective namespaces passed in-

---

      ...
      with:
         expected_resources_namespaces: < ns1,ns2,ns3 >

### Expected inputs of this workflow

These are the inputs declared in `test_adaptersv2.yaml`; check that file for the current list.

---

    inputs:
      expected_resources:
        required: true
        type: string
      expected_resources_types:
        required: true
        type: string
      expected_resources_namespaces:
        required: true
        type: string
      service_url:
        required: false
        type: string
      deployment_url:
        required: false
        type: string
      adapter_name:
        required: false
        type: string
        default: meshery
      patternfile_name:
        required: true
        type: string
      k8s_cni:
        required: false
        type: string
        default: "bridge"
      k8s_version:
        required: false
        type: string
      sm_version:
        required: false
        type: string
      output_filename:
        required: true
        type: string
      adapter_version:
        required: false
        type: string
      provider:
        required: false
        type: string
      job_type:
        required: false
        type: string
        default: ""
    secrets:
      token:
        required: true

### Expected outputs of this workflow

Each resource passed in `expected_resources` must have started in the matching namespace from `expected_resources_namespaces`: a `pod` must be `Running`, and a resource of any other kind must exist. If not, the workflow fails. The type must be the literal `pod` for the `Running` check; any other value, including `pods`, only gets the existence check.

The results are always written as JSON to `data.json`, but the upload steps read `./<output_filename>`, so pass `output_filename: data.json`. With any other name the upload finds no file (it only warns) and no results artifact is produced.

The file is uploaded twice for each Kubernetes version: as `<output_filename>-<Kubernetes version>` and as `<output_filename>` (both prefixed with `<job_type>-` when `job_type` is set). Both matrix legs upload the unversioned `<output_filename>` artifact under the same name with `overwrite: true`, so it only keeps the results of whichever Kubernetes version finished last. Adapters that publish compatibility results should download the versioned `<output_filename>-<Kubernetes version>` artifacts instead. If a workflow calls this reusable workflow more than once in the same run, give each call a distinct `job_type` so their artifacts do not overwrite each other.

## Automated Builds

All Meshery GitHub repositories are configured with GitHub Actions. Every time a pull request is submitted against the master branch of any repository, that repository’s GitHub Actions will be invoked (whether the PR is merged or not). Workflows defined in Meshery repository will generally (but not always) perform the following actions:

1. trigger a Docker build to build a Docker container image
1. generate two Docker tags:
   1. a tag containing the git merge SHA
   1. a tag containing that particular release’s git tag (if one is present)
1. assign each of these two tags to the new container image as well as the latest tag.
1. push the new Docker tags and image to Docker Hub.

### `mesheryctl`

As a special case, the `meshery` repository contains an additional artifact produced during each build. This artifact is `mesheryctl`, which is built as an executable binary. In order to make the job of building `mesheryctl` easier for a combination of different platform architectures and operating systems, we are using [GoReleaser](https://goreleaser.com). Irrespective of branch, for every git commit and git push to the `meshery` repository, GoReleaser will execute and generate the OS and arch-specific binaries (but will NOT persist these artifacts in GitHub). Even though mesheryctl binaries are built each time a pull request is merged to master, only stable channel artifacts are published (persisted).

#### Releasing `mesheryctl` to GitHub

Only when a git tag containing a semantic version number is present (is a commit in the master branch) will GoReleaser execute, generate the archives, and also publish the archives to [Meshery’s GitHub releases](https://github.com/meshery/meshery/releases) automatically. GoReleaser is configured to generate artifacts for the following OS, ARCH combination:

- Darwin - i386, x86_64
- Linux - i386, x86_64
- Windows - i386, x86_64
- FreeBSD - i386, x86_64

The artifacts will be made available as a tar.gz archive for all the operating systems. mesheryctl is bundled into packages for commonly used package managers: homebrew and scoop.

##### Homebrew

GoReleaser facilitates the creation of a brew formula for mesheryctl. The [homebrew-tap](https://github.com/meshery/homebrew-tap) repository is the location for `mesheryctl`'s brew formulas. Releases of mesheryctl are  published in the official homebrew-core tap at https://github.com/Homebrew/homebrew-core/pkgs/container/core%2Fmesheryctl.

##### Scoop

GoReleaser facilitates the creation of a Scoop app for mesheryctl. The [scoop-bucket](https://github.com/meshery/scoop-bucket) repository is the location of Meshery’s Scoop bucket.

## Helm Charts Lint Check, Build, and Release

The charts lint check, charts build, and charts release workflows are all triggered by GitHub events. Sometimes this event is the opening, updating, or merging of a branch, or sometimes a manual invocation, or a GitHub release event.

### Check Helm Charts

Every PR which includes changes to the files under `install/kubernetes/` directory in the `meshery/meshery` will trigger a Github Action to check for any mistakes in Helm charts using the `helm lint` command.

The same job additionally runs `install/scripts/check-operator-chart-appversions.sh`, which fails the PR when the `meshery-operator` chart and its `meshery-broker` and `meshery-meshsync` subcharts advertise different `appVersion` values. `helm lint` does not compare a parent chart's `appVersion` with its subcharts', so a subchart left behind on an older operator release passes lint while advertising an application it was never published alongside. Run the same check locally with `make helm-operator-lint`; the script's header explains what it accepts and why.

The job also checks operator Ingress routing for both supported Ingress API
versions. To run that check locally, use
`python3 install/scripts/test_operator_ingress.py` with Helm on your path and
PyYAML installed.

### Release Helm Charts to Github and Artifact Hub

New Meshery Helm charts are published upon trigger of a release event in the `meshery/meshery` repo. New versions of Meshery's Helm charts are published to [Meshery's Helm charts release page](https://github.com/meshery/meshery.io/tree/master/charts). [Artifact Hub](https://artifacthub.io/packages/helm/meshery/meshery) syncs with these updated Meshery Helm charts.

## Release Versioning

Meshery and its components follow the commonly used, semantic versioning for its release numbering scheme. Given a version number MAJOR.MINOR.PATCH.BUILD, increment the:

- MAJOR version - major changes with rare potential for incompatible API changes.
- MINOR version - add functionality in a backwards-compatible manner.
- PATCH version - mostly for bug and security fixes.
- AlPHA/BETA/RC - used to facilitate early testing of an upcoming release.

### Component Versioning

Meshery comprises a number of components including a server, adapters, UI, and CLI. As an application, Meshery is a composition of these different functional components. While all of Meshery’s components generally deploy as a collective unit (together), each component is versioned independently, so as to allow them to be loosely coupled and iterate on functionality independently. Some of the components must be upgraded simultaneously, while others may be upgraded independently. See [Upgrading Meshery]({{< ref "installation/upgrades/index.md" >}}) for more information.

GitHub release tags will contain a semantic version number. Semantic version numbers will have to be managed manually by tagging a relevant commit in the master branch with a semantic version number (example: v1.2.3).

## Release Process

Documentation of Meshery releases contains a table of releases and release notes and should be updated with each release.

# Meshery Release Documents and Release Lead Responsibilities

## Meshery Release Documents

Meshery uses several types of release documents to standardize the purpose, style, and structure of release information. These documents are crucial for maintaining clear communication about changes, updates, and new features in Meshery releases.

### Types of Release Documents

- **Changelogs**
  - Comprehensive list of all changes since the prior release
  - Generated automatically by tools like ReleaseDrafter
  - Contains detailed, technical information

- **Release Notes**
  - Curated, bulleted list of highlights
  - Summarized and categorized in human-readable format
  - Includes some engineering terminology and issue references
  - Based on ReleaseDrafter output, but human-summarized and refined

- **Release Announcement**
  - Human-written summary highlighting significant items
  - Includes caveats (e.g., incompatibility on upgrade)
  - Provides links to other information sources (upgrade guide, feature blogs, full bug fix list)
  - Contains graphics and links to in-depth documentation
  - Distributed via #announcements Slack channel and public mailing list (for stable releases)

- **User and Upgrade Docs**
  - How-to guides for new features
  - Updates to user-facing documentation
  - Includes Upgrade Guide updates for version-to-version considerations

- **Feature-functionality Blogs**
  - In-depth reviews of new or significantly augmented functionality
  - Explains the what, why, and how of new features

## Meshery Release Lead Responsibilities

The Meshery Release Lead plays a crucial role in coordinating and executing the release process. Their responsibilities span approximately 5 months per release cycle.

### Pre-Release Phase (1 month)

- **Release Planning**
  - Schedule and organize release planning meetings
  - Define and communicate release timelines
  - Coordinate with development, testing, and documentation teams

- **Feature Management**
  - Oversee feature implementation and prioritization
  - Ensure all planned features are completed or properly deferred

- **Quality Assurance**
  - Coordinate with QA team to ensure thorough testing
  - Address and prioritize bug fixes

- **Documentation Preparation**
  - Ensure all new features and changes are properly documented
  - Oversee the creation and updating of release notes

- **Release Build Preparation**
  - Manage the creation of release branches
  - Oversee the release build process
  - Coordinate with DevOps for deployment preparations

### Active Maintenance Phase (6 months)

- **Ongoing Releases**
  - Manage minor releases every 3 weeks
  - Coordinate vulnerability fix integrations
  - Oversee cherry-pick decisions for backports

- **Monitoring and Issue Resolution**
  - Monitor for release blockers
  - Coordinate resolution of critical issues

- **Communication**
  - Lead weekly Meshery build and release meetings
  - Provide regular status updates to the community

- **Documentation Updates**
  - Ensure documentation remains current throughout the maintenance phase
  - Oversee updates to user guides and upgrade instructions

- **End-of-Life Procedures**
  - Manage the process for deprecating the release
  - Ensure proper handover to the next release cycle

### Release Manager Qualifications and Selection

- Must be an active community member for at least 3 months
- Approved by majority vote of current maintainers
- At least one release manager must meet requirements for vulnerability-related access

To volunteer as a Meshery Release Lead, interested individuals should contact a current maintainer or self-nominate.

This structured approach to release documentation and management ensures consistency, clarity, and efficiency in Meshery's release process, facilitating better communication with users and smoother project development.

### Automated Releases

Releases are manually triggered by a member of the release team publishing a release. Release names and release tags need to be assigned by the publishing team member. GitHub Action workflows will trigger and take care of running the required steps and publishing all artifacts (e.g., binary and docker images).

### Workflow Triggers

The following events will trigger one or more workflows:

1. Tagged Release
1. Commit pushed to the master branch
1. PR opened or commit pushed to PR branch
1. PR merged to the master branch

### Release Notes

While use of GitHub Actions facilitates automated builds, ReleaseDrafter is helping with facilitating automated release notes and versioning.

### Generating Release Notes

ReleaseDrafter generates a GitHub tag and release draft. ReleaseDrafter action will trigger and will automatically draft release notes according to the configuration set-up. ReleaseDrafter drafts releases as soon as a commit is made into master after the previous release. The GitHub Action, ReleaseDrafter, is compatible with semantic releases and is used to auto-increment the semantic version number by looking at the previous release version.

#### Automated Release Notes Publishing

The publishing of release notes to Meshery Docs is automated. Triggered by a release event, a workflow will checkout the Meshery repo, copy the auto-drafted release notes into a Jekyll collection in Meshery Docs, and generate a pull request.

#### Automated Release Notes Sending

The sending of release notes is now automated as a step in the stable release channel workflow. The release notes are automatically sent to the [developers@meshery.io mailing list](https://groups.google.com/a/meshery.io/g/developers).

#### Automated Pull Request Labeler

A GitHub Issue labeler bot is configured to automatically assign labels to issues based on which files have changed in which directories. For example, a pull request with changes to files in the “/docs/\*\*” folder will receive the “area/docs” label. Presence of the “area/docs” label is used to trigger documentation builds and Netlify builds of the Meshery Docs. Similar labels are assigned and used to trigger workflows or used as conditional flags in workflows to determine which workflows or which steps in a workflows to run.

The labeler runs on `pull_request_target`, which GitHub allows here only through a repository Actions policy. See [Workflows Triggered by `pull_request_target`](#workflows-triggered-by-pull_request_target).

## Release Channels

Artifacts of the builds for Meshery and its components are published under two different release channels, so that improved controls may be provided to both Meshery users and Meshery developers. The two release channels are _edge_ and _stable_ release channels.

Relative to stable releases, edge releases occur much more frequently. Edge releases are made with each merge to master, unless that merge to master is for a stable release. Stable releases are made with each merge to master when a GitHub release tag is also present in the workflow.

### Stable Channel

The following is an example of the release channels and the docker tags used to differentiate them. The latest tag will be applied only to images in the stable release channel. Here are two releases with two different images.

**Latest Stable Image**

- meshery/meshery:stable-latest
- meshery/meshery:stable-v0.4.1
- meshery/meshery:stable-324vdgb (sha)

**Older Stable Image**

- meshery/meshery:stable-v0.4.0
- meshery/meshery:stable-289d02 (sha)

Every docker image built receives either the edge tags or the stable tags. Which set of image tags assigned is determined by whether a release tag is present or not. In other words, stable channel docker images get the “stable” tags only in the presence of a release tag (e.g. v0.4.1).

### Edge Channel

The Edge release channel provides early access to the latest features, allowing experimentation and feedback. Recent updates introduce dynamic versioning for Edge releases and improve compatibility with remote providers, ensuring a seamless experience. This makes the Edge channel valuable for users seeking cutting-edge features while contributing to the Meshery project. Docker image tags remain consistent for differentiation.

Stable and edge releases are both published to the same Docker Hub repository. Docker Hub repositories differentiate release channels by image tag. The following Docker images tagging convention is followed:

**Latest Edge Image**

- meshery/meshery:edge-latest
- meshery/meshery:edge-289d02 (sha)

**Older Edge Image**

- meshery/meshery:edge-324vdgb (sha)

### Switching Between Meshery Release Channels

Users are empowered to switch between release channels at their leisure.

#### Switching Release Channels Using mesheryctl

Users can use mesheryctl to switch between release channels, e.g. `mesheryctl system channel [stable|edge]`. Alternatively, users can manually switch between channels by updating the docker image tags in their meshery.yaml / Kubernetes manifest files. This command generates a meshery.yml (a docker-compose file) with release channel-appropriate tags for the different Docker container images.

#### Viewing Release Channel and Version Information in Meshery UI

Users are shown their Meshery deployment’s release channel subscription setting in the Preferences area of the Meshery UI, so that people can alternatively use the UI to switch between channels if they like. Version numbers for Meshery adapters are also shown in the UI.

## Release Cadence

Minor releases of the Meshery project are released frequently (on a monthly basis on average) with patch releases made on demand in between those times. The project does not have long-term releases that are sustained with bug fixes, yet. Bug fixes and patches will be released as needed on the latest release version.

### Release Support

General community support is available. Separately, third parties and partners may offer longer-term support solutions.

#### Pre v1.0

Project focuses on functionality, quality and adoption, while retaining the flexibility for shifts in architecture.

#### Post v1.0

Once a 1.0 release has been made, around once a month or so, the project maintainers will take one of these daily builds and run it through a number of additional qualification tests and tag the build as a Stable release. Around once a quarter or so, the project maintainers take one of these Stable releases, run through a bunch more tests and tag the build as a Long Term Support (LTS) release. Finally, if we find something wrong with an LTS release, we issue patches.

The different types (Daily, Stable, LTS) represent different product quality levels and different levels of support from the Meshery team. In this context, support means that we will produce patch releases for critical issues and offer technical assistance.

## Publishing Meshery Docs

[docs.meshery.io](https://docs.meshery.io) and the pull request previews of it are published by three workflows, onto two separate GitHub Pages sites.

| What | Workflow | Published to |
|---|---|---|
| Production docs, on every push to `master` except one confined to `.github/` (other than `hugo.yml` itself) or `archive/` | `.github/workflows/hugo.yml` | A GitHub Actions Pages artifact for `meshery/meshery` (Pages source: **GitHub Actions**), served at docs.meshery.io |
| A preview build for each pull request that touches `docs/` or `mesheryctl/doc/` (or either preview workflow) | `.github/workflows/build-docs-preview.yml` | A workflow artifact, with base URL `/docs-preview/pr-preview/pr-<number>/` |
| Publishing, pruning and removing previews | `.github/workflows/deploy-docs-preview.yml` | `pr-preview/pr-<number>/` on the `gh-pages` branch of [`meshery/docs-preview`](https://github.com/meshery/docs-preview), served at `https://meshery.github.io/docs-preview/pr-preview/pr-<number>/` |

Constraints to keep in mind when changing any of these:

- **Every GitHub Pages site is capped at 1 GB.** One copy of the docs is about 250 MB, and the archived `v0.8` and `v0.9` snapshots add about 650 MB. `hugo.yml` drops the archives, oldest first, if the site passes 900 MB, and flags that in the run summary. A drop means those URLs 404, so treat the warning as a bug to fix, not a steady state.
- **The custom domain is set in the repository Pages settings, not by a file in the artifact.** Production deploys no longer copy `docs/CNAME` into the Pages artifact. After switching the Pages source to GitHub Actions, confirm that docs.meshery.io is still the custom domain on the repository's Pages settings so the first Actions deploy does not drop the domain.
- **Previews never share the production site.** They used to live on `meshery/meshery`'s own `gh-pages` branch. A few full copies of the site there exceeded the cap, and every preview push started a Pages build that failed and cancelled the production one, so docs.meshery.io went unpublished for a week ([#23221](https://github.com/meshery/meshery/issues/23221)).
- **Previews are capped by count.** `PREVIEW_RETENTION_LIMIT` in `deploy-docs-preview.yml` keeps the most recently updated previews (3, so that 3 x 250 MB fits under 1 GB), and the prune job comments on every pull request whose preview it removes. Closing a pull request removes its preview.
- **Writes to `meshery/docs-preview` use the `GH_ACCESS_TOKEN` secret.** `GITHUB_TOKEN` cannot push to another repository. The workflow fails up front if the secret is empty.
- **Per-page size is what multiplies.** The site has about 4,600 HTML pages, so anything rendered into every page is paid for 4,600 times. The docs sidebar tree (about 250 KB) is therefore published once, as a fingerprinted `sidebar/nav-*.html` file that `layouts/partials/sidebar.html` fetches and mounts. Before that change it made up 85% of every page, and one copy of the site was 570 MB. Don't inline large, page-independent markup into `baseof.html` or a partial on every page.

## Versioning Documentation

The Meshery documentation site is built with [Hugo](https://gohugo.io/) using the [Docsy](https://www.docsy.dev/) theme. Hugo content lives under `docs/content/en/`, and the rendered site is published from the `master` branch via the docs site workflow. There is no longer a Jekyll/Bundler step or per-version `_site` checkout - Hugo serves the live docs directly from the content tree on `master`, and historical versions are accessible via the GitHub repository's release tags. The release process produces no new static-HTML snapshots; the only ones published are the archived `v0.8` and `v0.9` sites under `docs/static/`. See [Publishing Meshery Docs](#publishing-meshery-docs) for how the site is deployed.

### For a new major release

When a new major version is cut:

1. Update the version metadata in `docs/hugo.toml` (or the corresponding Hugo `params` block) so the site footer and version selector reflect the new release line.
1. Add or update the release notes file at `docs/content/en/project/releases/<version>.md` (one file per release; the [release-flow workflow](https://github.com/meshery/meshery/actions) drafts these for maintainer review).
1. If deprecating a docs section, mark the affected page with `aliases:` / `expiryDate:` in its front matter so Hugo emits redirects rather than 404s.
1. To preview locally, install Hugo (extended) and run `make docs` from the repo root — the Makefile target wraps `hugo server` with the project's content path.

### For an older release

To browse the docs as they existed at a previous release tag, navigate to the `meshery/meshery` repository on GitHub, switch to the desired release tag (e.g. `v1.0.14`), and view `docs/content/en/` directly. The site does not host per-tag static archives; the GitHub source tree at the tagged commit is the canonical historical view.

## Bi-Weekly Meetings

If you are passionate about CI/CD pipelines, DevOps, automated testing, managing deployments, or if you want to learn how to use Meshery and its features, you are invited to join the bi-weekly Build and Release meetings. Find meeting details and agenda in the [community calendar](https://meshery.io/calendar) and the [meeting minutes document](https://docs.google.com/document/d/1GrVdGHZAYeu6wHNLLoiaKNqBtk7enXE9XeDRCvdA4bY/edit#). The meetings are open to everyone and recorded for later viewing. We hope to see you there!

Note: This biweekly meeting series is currently on hiatus. We'll share an update when it resumes. Thank you for your patience!
  

{{< youtube id="dlr_nzJV16Q" class="yt-embed-container training-video" >}}

## Cutting a release

Meshery has **no automatic release cadence**. Release Drafter keeps exactly one draft release current on every push to `master`. Publishing that draft creates the `v*` tag, and that tag is what fires `build-and-release-stable.yml` and its fan-out.

Follow `.agents/skills/cut-release/SKILL.md`. Never hand-author a tag or release notes - the version tag is already set by Release Drafter and auto-increments after each release.

### Publication is not proven by a zero exit code

`gh release edit --draft=false` can exit 0 and leave the release a draft; this was observed while cutting v1.0.65. Publication is proven only by:

1. Re-reading the release and seeing `draft: false` **and** a non-null `published_at`.
2. The release-triggered workflow runs actually appearing.
