"""Exercise the MeshSync export with real SQLite and a local kubectl stand-in."""

import os
from pathlib import Path
import sqlite3
import subprocess
import tempfile
import unittest


EXPORT = Path(__file__).with_name("copy-file-from-deployment.sh").resolve()
QUERY = "SELECT kind FROM kubernetes_resources ORDER BY kind"
COMMITTED = [("Broker",), ("MeshSync",)]


class SQLiteSnapshotTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        work = Path(directory.name)
        self.source = work / "live's database.sql"
        self.fixture = work / "snapshot file.sql"
        kubectl = work / "kubectl"
        kubectl.write_text(
            """#!/bin/sh
set -eu
case "$1" in
    get)
        test "$1 $2 $3 $4 $5 $6 $7" = 'get pods -n test -l app.kubernetes.io/name=meshery -o'
        case "$8" in
            'jsonpath={.items[0].metadata.name}') printf '%s' fixture-pod ;;
            'jsonpath={.items[*].metadata.name}')
                if [ "${NO_PODS:-0}" != 1 ]; then
                    printf '%s' 'fixture-pod second-pod'
                fi
                ;;
            *) exit 2 ;;
        esac
        ;;
    cp)
        test "$2" = "test/fixture-pod:$REMOTE_PATH"
        cp "$REMOTE_PATH" "$3"
        ;;
    exec)
        shift
        test "$1 $2 $3 $4 $5 $6 $7" = '-n test fixture-pod -c meshery -i --'
        shift 7
        if [ "${FAIL_TRANSFER:-0}" = 1 ]; then
            printf 'partial download'
            exit 42
        fi
        exec "$@"
        ;;
    *) exit 2 ;;
esac
"""
        )
        kubectl.chmod(0o755)
        self.env = dict(
            os.environ,
            PATH=f"{work}:{os.environ['PATH']}",
            NAMESPACE="test",
            DEPLOYMENT="meshery",
            REMOTE_PATH=str(self.source),
            LOCAL_PATH=str(self.fixture),
        )

        self.live = sqlite3.connect(self.source)
        self.addCleanup(self.live.close)
        self.assertEqual(self.live.execute("PRAGMA journal_mode=WAL").fetchone(), ("wal",))
        self.live.execute("PRAGMA wal_autocheckpoint=0")
        self.live.execute("CREATE TABLE kubernetes_resources (kind TEXT NOT NULL)")
        self.live.execute("INSERT INTO kubernetes_resources VALUES ('MeshSync')")
        self.live.commit()
        self.assertEqual(self.live.execute("PRAGMA wal_checkpoint(TRUNCATE)").fetchone(), (0, 0, 0))

    def export(self, **overrides):
        return subprocess.run(
            [EXPORT],
            env={**self.env, **overrides},
            capture_output=True,
            text=True,
        )

    def test_committed_wal_rows_are_exported_without_uncommitted_rows(self):
        self.live.execute("INSERT INTO kubernetes_resources VALUES ('Broker')")
        self.live.commit()
        self.assertGreater(self.source.with_name(self.source.name + "-wal").stat().st_size, 0)
        self.assertEqual(self.live.execute(QUERY).fetchall(), COMMITTED)

        writer = sqlite3.connect(self.source)
        self.addCleanup(writer.close)
        writer.execute("BEGIN")
        writer.execute("INSERT INTO kubernetes_resources VALUES ('Uncommitted')")
        self.assertEqual(writer.execute(QUERY).fetchall(), COMMITTED + [("Uncommitted",)])

        # Replace an existing fixture and verify the export can be read on its own.
        self.fixture.write_bytes(b"old fixture")
        result = self.export()
        self.assertEqual(result.returncode, 0, result.stderr)
        snapshot = sqlite3.connect(f"{self.fixture.as_uri()}?mode=ro&immutable=1", uri=True)
        self.addCleanup(snapshot.close)
        self.assertEqual(snapshot.execute(QUERY).fetchall(), COMMITTED)
        self.assertEqual(snapshot.execute("PRAGMA quick_check").fetchall(), [("ok",)])

    def test_missing_pod_discards_previous_fixture(self):
        self.fixture.write_bytes(b"old fixture")
        result = self.export(NO_PODS="1")
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertIn("No pod found for deployment meshery in namespace test", result.stderr)
        self.assertFalse(self.fixture.exists())

    def test_snapshot_failure_discards_previous_fixture(self):
        self.fixture.write_bytes(b"old fixture")
        result = self.export(REMOTE_PATH=str(self.source.with_name("missing.sql")))
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(self.fixture.exists())
        self.assertEqual(list(self.fixture.parent.glob(f"{self.fixture.name}.*")), [])

    def test_transfer_failure_discards_partial_output(self):
        self.fixture.write_bytes(b"old fixture")
        result = self.export(FAIL_TRANSFER="1")
        self.assertEqual(result.returncode, 42, result.stderr)
        self.assertFalse(self.fixture.exists())
        self.assertEqual(list(self.fixture.parent.glob(f"{self.fixture.name}.*")), [])


if __name__ == "__main__":
    unittest.main()
