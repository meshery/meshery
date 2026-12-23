"""Verify which Broker a standalone operator installation asks MeshSync to use."""

import subprocess
import unittest
from pathlib import Path

import yaml


CHART = Path(__file__).resolve().parents[1] / "kubernetes/helm/meshery-operator"


class MeshSyncBrokerNamespaceTest(unittest.TestCase):
    def test_native_broker_reference(self):
        for release_ns, override in (
            ("meshery", None),
            ("observability", None),
            ("observability", "shared-brokers"),
        ):
            with self.subTest(release_ns=release_ns, override=override):
                args = ["helm", "template", "review", str(CHART), "--namespace", release_ns]
                if override:
                    args.extend(["--set-string", f"meshery-meshsync.broker.namespace={override}"])
                documents = list(yaml.safe_load_all(subprocess.check_output(args, text=True)))
                brokers = [doc for doc in documents if doc and doc["kind"] == "Broker"]
                meshsyncs = [doc for doc in documents if doc and doc["kind"] == "MeshSync"]
                self.assertEqual(len(brokers), 1)
                self.assertEqual(len(meshsyncs), 1)
                broker = brokers[0]["metadata"]
                self.assertEqual(broker["namespace"], release_ns)
                self.assertEqual(meshsyncs[0]["spec"]["broker"]["native"], {
                    "name": broker["name"],
                    "namespace": override or release_ns,
                })


if __name__ == "__main__":
    unittest.main()
