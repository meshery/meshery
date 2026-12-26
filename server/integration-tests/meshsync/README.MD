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
