## Naming convension

Tests are instantiated in Makefile with `-run Integration` option, so new tests  must contain `Integration` in its Test function name, f.e. 
- `TestBasedOnDatabaseContentMeshSyncIntegration`
- `TestIntegrationBasedOnDatabaseContentMeshSync`
- `TestMeshSyncIntegrationBasedOnDatabaseContent`

## SQLite fixture export

The kind setup builds a test image from the local `meshery/meshery:latest`
image with the SQLite CLI. The connection setup runs `VACUUM INTO` inside the
Meshery pod to include committed WAL data in the standalone database read by
the Go integration tests. The export replaces the fixture only after a complete
snapshot succeeds, so snapshot or transfer failures leave no stale or partial
fixture.

To test the export locally with Python 3.10 or newer and the `sqlite3` CLI on
`PATH`, run from the repository root:

```sh
python3 server/integration-tests/meshsync/infrastructure/test_sqlite_snapshot.py -v
```

## Design deploy verification

After the Go integration tests run, the workflow executes
`make server-integration-tests-deploy-design`
(`server/integration-tests/meshsync/infrastructure/deploy-design.sh`), and runs
cluster cleanup with `if: always()`.

The script port-forwards `service/meshery` in `MESHERY_NAMESPACE` (default
`meshery`) to `127.0.0.1:$PORT` (default `19081`), waits for `Namespace`,
`ConfigMap`, and `Deployment` component definitions in the registry, and
verifies that namespace `design-deploy-test` does not already exist (aborting
on existing namespaces or non-`(NotFound)` lookup errors). It deploys
`server/integration-tests/meshsync/infrastructure/deploy-design.yaml` via
`POST /api/pattern/deploy?contexts=all`, requires at least one non-prerequisite
component outcome (`IsPrerequisite: false`) with none failing, polls for and
checks the ConfigMap and Deployment values in the cluster, and undeploys via
`DELETE /api/pattern/deploy?contexts=all` (treating Kubernetes API `(NotFound)`
responses as already deleted). If a failure happens after deploy starts, it
attempts best-effort deletion of `design-deploy-test` before terminating the
port-forward. Because the namespace name is fixed, do not run multiple
standalone invocations concurrently against the same cluster.

Running the script against a cluster requires `bash`, `kubectl`, `curl`, and
`jq` on `PATH`. To run its standalone unit tests locally (also executed before
the Docker build in CI) with Python 3.8 or newer, `bash`, `curl`, and `jq` on
`PATH`, run from the repository root:

```sh
python3 server/integration-tests/meshsync/infrastructure/test_deploy_design.py -v
```
