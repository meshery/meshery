# Meshery GSoC Preparation: Proposed Codebase Issues

**Status:** Draft for discussion
**Prepared:** 2026-12-15

This is a proposed backlog of 30 improvement candidates based on Meshery's codebase and product areas. These are **not copied from existing issue-tracker tickets**, and the problem statements are starting points to validate with maintainers before filing or implementing. The priority and effort labels are suggestions for GSoC preparation, not official Meshery assignments.

Affected paths are starting points based on the current repository layout. The implementation may touch additional files or a generated contract in `meshery/schemas`; confirm scope with a mentor before changing an API.

## How to read the estimates

- **Priority** is a suggested order based on user impact and reliability. It is not the priority label currently assigned by maintainers.
- **Small:** focused fix or documentation/test change, usually one area.
- **Medium:** several files or a feature crossing closely related areas.
- **Large:** multi-stage work, architectural decisions, or changes spanning server, UI, CLI, or integrations.

Effort is relative sizing, not a calendar promise. A large item should be divided into mentor-approved milestones before implementation.

| Priority | Small effort | Medium effort | Large effort |
|---|---:|---:|---:|
| High | 2 | 4 | 4 |
| Medium | 0 | 3 | 7 |
| Low | 5 | 5 | 0 |

## High priority

### 1. Reduce MeshSync discovery CPU, I/O, and memory pressure

- **Effort:** Large
- **Affected files:** `server/models/meshsync.go`, `server/models/meshsync_register_queue.go`, related MeshSync tests.
- **In simple terms:** When a cluster has many resources, Meshery can do too much repeated work and consume excessive CPU, database I/O, and memory during discovery.
- **Suggested solution:** Profile a reproducible large-cluster workload, then add bounded batching/caching where measurements support it. Keep processing resilient to individual event failures and add tests for memory bounds and throughput.

### 2. Audit connection persistence and retrieval

- **Effort:** Medium
- **Affected files:** `server/models/remote_provider.go`, `server/models/connections/connections.go`, `server/models/connection_persister.go` and their tests.
- **In simple terms:** Connection setup and credential storage span several parts of the server, so mistakes in how they refer to one another can make a connection hard to restore or use.
- **Suggested solution:** Map the connection/credential save-and-load lifecycle, identify gaps with focused tests, and make the smallest correction needed while preserving credential-secret handling rules.

### 3. Harden NATS message decoding against malformed input

- **Effort:** Large
- **Affected files:** NATS/event handling under `server/models/`, including `server/models/event_broadcast.go` and `server/models/meshsync_events.go`, plus focused tests.
- **In simple terms:** A malformed or unexpected message can crash the whole Meshery Server instead of being reported as a bad message.
- **Suggested solution:** Create a minimal test with malformed or unexpected message data, validate it before decoding, and ensure a bad message is logged and isolated without terminating the server.

### 4. Add a direct Kubernetes manifest import workflow to mesheryctl

- **Effort:** Large
- **Affected files:** `mesheryctl/internal/cli/root/design/import.go`, related design command tests, and `docs/content/en/guides/mesheryctl/`.
- **In simple terms:** Users can import Kubernetes manifests through Meshery workflows, but do not have the same direct workflow in the CLI.
- **Suggested solution:** Reuse the supported server/model-generation flow, add a CLI command that validates and submits local manifest files, and cover YAML, multi-document input, and useful error messages.

### 5. Improve throughput of independent policy evaluations

- **Effort:** Large
- **Affected files:** `server/models/pattern/planner/parallel_process.go`, its tests, and the policy evaluation code under `server/policies/`.
- **In simple terms:** Meshery evaluates policy checks one at a time in some flows, which can make large evaluations take longer than necessary.
- **Suggested solution:** Measure current evaluation time, run independent evaluations concurrently with bounded workers and cancellation, and verify that results remain deterministic and errors stay visible.

### 6. Make model import format detection reliable

- **Effort:** Medium
- **Affected files:** `mesheryctl/internal/cli/root/model/import.go`, `mesheryctl/internal/cli/root/model/import_test.go`, and any shared temporary-file helper used by import.
- **In simple terms:** Import behavior can depend on the name or extension of a temporary file, which makes file formats fragile.
- **Suggested solution:** Inspect how format detection and temporary files interact, pass the format explicitly or preserve the extension, and add tests for JSON and every currently supported format.

### 7. Make the operator health check verify pod readiness

- **Effort:** Medium
- **Affected files:** `mesheryctl/internal/cli/root/system/check.go` and its system-check tests.
- **In simple terms:** A pod can exist but be unhealthy; the current check may mistake “present” for “running.”
- **Suggested solution:** Inspect Kubernetes readiness/container status, distinguish missing from unready components, return an unsuccessful result when required components are not ready, and test ready, missing, and crash-looping pods.

### 8. Report context-switch success only after persistence

- **Effort:** Small
- **Affected files:** `mesheryctl/internal/cli/root/system/context.go` and its tests.
- **In simple terms:** The CLI can announce that a context changed before it has successfully saved the configuration.
- **Suggested solution:** Move the success message after the configuration write succeeds and add a test for a read-only or failing config path.

### 9. Add a safe authentication-status command

- **Effort:** Medium
- **Affected files:** `mesheryctl/internal/cli/root/system/system.go`, login/token helpers, command tests, and generated CLI documentation.
- **In simple terms:** Users currently have no simple command to tell whether they are logged in to the Meshery server they selected.
- **Suggested solution:** Add `mesheryctl system auth status` that verifies credentials against the configured server, explains missing/invalid credentials or an unreachable server, never prints tokens, and returns a useful exit status.

### 10. Handle empty connection-count responses safely

- **Effort:** Small
- **Affected files:** `mesheryctl/internal/cli/root/connections/connection.go` and its tests.
- **In simple terms:** If the server returns an empty response, `mesheryctl connection --count` can crash instead of showing an error.
- **Suggested solution:** Check the response before reading its count, return a clear error (or a documented zero result), and add a test for a `nil` response.

## Medium priority

### 11. Support Meshery Models in OCI registries

- **Effort:** Large
- **Affected files:** `server/models/meshery_meshmodels_api_response.go`, `ui/components/registry/`, `mesheryctl/internal/cli/root/registry/`, and registry tests/docs.
- **In simple terms:** Teams need a standard way to store and share Meshery Models using the same OCI registries they already use for container artifacts.
- **Suggested solution:** Agree on an artifact format and credentials flow, implement a small push/pull round trip first, and add integration tests before expanding registry and UI support.

### 12. Export Meshery Designs as Helm charts

- **Effort:** Large
- **Affected files:** `server/models/pattern/patterns/k8s/k8s.go`, `mesheryctl/internal/cli/root/design/export.go`, and `docs/content/en/guides/infrastructure-management/deploying-a-design.md`.
- **In simple terms:** Users can export a Design in existing formats, but need a packaged Helm chart to install it with Helm.
- **Suggested solution:** Define how components, values, and optional dependent charts map to a chart, implement export, and test that the resulting archive renders and installs.

### 13. Generate MeshModel components from Helm chart custom resources

- **Effort:** Large
- **Affected files:** `server/handlers/component_generation.go`, model-generation code/tests, and `docs/content/en/guides/configuration-management/`.
- **In simple terms:** Importing a Helm chart should also help Meshery understand custom Kubernetes resource types included in that chart.
- **Suggested solution:** Detect custom resources in an imported chart, generate or resolve corresponding component definitions, and test charts with both built-in and custom resource kinds.

### 14. Add version history for Meshery Designs

- **Effort:** Large
- **Affected files:** `server/models/meshery_pattern.go`, `server/models/meshery_pattern_persister.go`, design UI flows, and design tests.
- **In simple terms:** Users need to understand and recover earlier versions of a Design instead of losing track of changes.
- **Suggested solution:** Agree on version history and restore behavior, add persistence support, expose version selection in the UI, and test create/list/restore without changing current design data unexpectedly.

### 15. Strengthen multi-cluster Operator lifecycle handling

- **Effort:** Large
- **Affected files:** `server/models/operator_cluster_lifecycle.go`, `server/handlers/connections_handlers.go`, `ui/components/connections/`, and Kubernetes connection lifecycle docs/tests.
- **In simple terms:** When users register more than one cluster, Meshery should consistently deploy and report the Operator for each cluster.
- **Suggested solution:** Reproduce the multi-kubeconfig flow, define expected per-cluster state, fix lifecycle handling, and add integration tests that register and verify two distinct clusters.

### 16. Add user Helm repository connections

- **Effort:** Large
- **Affected files:** `server/models/connections/connections.go`, `ui/components/connections/ConnectionWizardModal.tsx`, connection tests, and `docs/content/en/guides/infrastructure-management/registering-a-connection.md`.
- **In simple terms:** Users should be able to add their own Helm chart repository and browse the charts it contains from Meshery.
- **Suggested solution:** Add a repository connection flow with safe credential handling, verify connectivity, list available charts, and test connection lifecycle and failure states.

### 17. Make Adapter interface terminology transport-neutral

- **Effort:** Large
- **Affected files:** `server/models/adapter.go`, `server/meshes/meshops.proto`, adapter tests, and `docs/content/en/project/contributing/contributing-adapters.md`.
- **In simple terms:** Some Adapter interface names assume one implementation language or transport, which makes the interface harder to understand for other implementations.
- **Suggested solution:** Inventory the existing interface and consumers, propose transport-neutral names, preserve compatibility where needed, and update generated code and documentation with tests.

### 18. Make environment selection states clearer

- **Effort:** Medium
- **Affected files:** `ui/components/environments/index.tsx`, environment and connection selection components, and their UI tests.
- **In simple terms:** Users need clearer feedback when a dropdown fails and a predictable way to choose the environment they intend to use.
- **Suggested solution:** Make loading, empty, and error states explicit; preserve a valid selection; and add tests for server errors, no available environments, and switching selections.

### 19. Surface UI and server version mismatches

- **Effort:** Medium
- **Affected files:** `ui/components/layout/Header/Header.tsx`, server-version lookup utilities, and corresponding UI tests.
- **In simple terms:** If the browser UI and Meshery Server are from different versions, users should be told before the mismatch causes confusing behavior.
- **Suggested solution:** Compare available version metadata, show a non-blocking accessible notice only when versions are incompatible, and test compatible, incompatible, and unavailable-version cases.

### 20. Improve Design Configurator selection behavior

- **Effort:** Medium
- **Affected files:** `ui/components/designs/ImportDesignModal.tsx`, related design selection components, and UI tests.
- **In simple terms:** Choosing options in the Design Configurator should be clear and should not unexpectedly lose or change a user's selection.
- **Suggested solution:** Reproduce the selection issues, define expected empty/loading/error behavior, and add focused tests for changing options and keeping the selected values consistent.

## Low priority

### 21. Improve Meshery Server startup troubleshooting

- **Effort:** Small
- **Affected files:** `docs/content/en/guides/troubleshooting/meshery-server.md`.
- **In simple terms:** When Meshery Server does not start, users need a short guide that helps them decide what log or setting to check first.
- **Suggested solution:** Document a few common startup symptoms, the relevant logs and safe diagnostic commands, and links to the deeper troubleshooting guides.

### 22. Verify and clarify documentation-site local setup

- **Effort:** Medium
- **Affected files:** `docs/README.md`, `docs/Makefile`, and related docs contributor instructions.
- **In simple terms:** Contributors need reliable steps to preview and validate documentation locally without guessing which tools or commands are required.
- **Suggested solution:** Test the documented setup on a clean environment, state prerequisites, provide copyable commands and common fixes, and verify each command in the guide.

### 23. Improve the Meshery Operator contributor guide

- **Effort:** Medium
- **Affected files:** `docs/content/en/project/contributing/contributing-operator.md` and related Operator architecture/contributor docs.
- **In simple terms:** New contributors need a practical explanation of how the Operator is built, tested, and changed.
- **Suggested solution:** Add a contributor-oriented workflow with local prerequisites, code/test locations, safe development steps, and links to authoritative architecture and release guidance.

### 24. Run MeshKit error consistency checks in CI

- **Effort:** Medium
- **Affected files:** relevant `.github/workflows/*.yml` files and the existing Makefile targets that validate MeshKit errors.
- **In simple terms:** Go changes should automatically catch missing or inconsistent MeshKit error definitions before they reach a pull request.
- **Suggested solution:** Identify the canonical validator command, add it to the appropriate Go CI workflows, and verify both a passing workflow and a controlled failing case.

### 25. Audit and improve mesheryctl contributor instructions

- **Effort:** Small
- **Affected files:** `docs/content/en/project/contributing/cli/cli.md` and any linked source documentation identified by the issue.
- **In simple terms:** Typos in the CLI contribution guide make instructions harder to trust and follow.
- **Suggested solution:** Correct confirmed spelling errors only, check links and terminology against the current CLI, and avoid changing generated documentation by hand.

### 26. Document how to contribute to Meshery Policies

- **Effort:** Small
- **Affected files:** `docs/content/en/project/contributing/contributing-policies.md` and policy documentation under `docs/content/en/concepts/logical/policies/`.
- **In simple terms:** Contributors need a clear guide to add, test, and review policy changes.
- **Suggested solution:** Explain the policy file structure, local validation steps, test expectations, and how policy results appear in Meshery.

### 27. Improve repository onboarding for new contributors

- **Effort:** Small
- **Affected files:** `README.md` and, if needed, `CONTRIBUTING.md`.
- **In simple terms:** The first page a contributor sees should point them to accurate setup, contribution, and project overview information.
- **Suggested solution:** Review the current README against repository structure and contributor onboarding, remove stale directions, and add links to maintained docs rather than duplicating them.

### 28. Document importing Kustomize packages

- **Effort:** Small
- **Affected files:** `docs/content/en/guides/configuration-management/import-export-designs.md`.
- **In simple terms:** Users need to know how to bring a Kustomize package into Meshery and what file must be at its root.
- **Suggested solution:** Add a concise example with the required Kustomization file, supported import steps, and expected result; verify the instructions against current behavior.

### 29. Review and improve Nighthawk Adapter CLI support

- **Effort:** Medium
- **Affected files:** `mesheryctl/internal/cli/root/adapter/adapter.go`, adapter command tests, and adapter installation documentation.
- **In simple terms:** Users should be able to install and manage the Nighthawk Adapter using the same documented CLI path as supported Adapters.
- **Suggested solution:** Confirm the Adapter's current compatibility and image/version source, add it through the existing Adapter command pattern, and test install, status, and removal behavior.

### 30. Document Meshery deployment without the Operator

- **Effort:** Medium
- **Affected files:** `docs/content/en/guides/troubleshooting/installation/index.md`, `docs/content/en/guides/infrastructure-management/configuring-operator-meshsync-broker.md`, and installation examples.
- **In simple terms:** Some users need to understand which Meshery functions work if they choose not to install the Operator.
- **Suggested solution:** Document supported and unsupported workflows, the relevant configuration choices, and a tested installation example without the Operator.

## Validation before implementation

- These are project-level improvement proposals, not verified or filed tickets. Confirm that each behavior still applies to the current code before treating it as a bug.
- Check for overlapping ongoing work, agree on a concrete acceptance criterion with a maintainer, and split large items into mentor-approved milestones.
- For a GSoC application, select a focused candidate that matches your strengths, demonstrate the problem or opportunity, and discuss scope with Meshery mentors before implementation.
