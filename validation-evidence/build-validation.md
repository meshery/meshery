# Meshery PR #24216 — BuildKit Validation

Commit: 3429fd923f215aba391182588ba62144dfe36984
Target: meshery-server
Builder: Docker Buildx / BuildKit v0.26.2

## Build 1
GIT_VERSION=cacheprobe1
Result: SUCCESS
Go build step: 119.1 seconds

## Build 2
GIT_VERSION=cacheprobe2
Result: SUCCESS
Go build step: 73.8 seconds

## Configuration
The Dockerfile uses BuildKit cache mounts:
- /go/pkg/mod
- /root/.cache/go-build

Observed Go build-step time reduction: approximately 38%.

Note: Both builds succeeded. The timing reduction is consistent
with cache reuse, but explicit cache-hit confirmation was not
captured in the build logs.
