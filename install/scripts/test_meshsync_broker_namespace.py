"""Verify which Broker a standalone operator installation asks MeshSync to use."""

import subprocess
import unittest
from pathlib import Path

import yaml


CHART = Path(__file__).resolve().parents[1] / "kubernetes/helm/meshery-operator"


class MeshSyncBrokerNamespaceTest(unittest.TestCase):
    def test_native_broker_reference(self):
        for release_ns, override, expected_namespace, external_namespace in (
            ("meshery", None, "meshery", None),
            ("observability", None, "observability", None),
            ("observability", "", "observability", None),
            ("observability", "meshery", "meshery", None),
            ("observability", "shared-brokers", "shared-brokers", "shared-brokers"),
        ):
            with self.subTest(release_ns=release_ns, override=override):
                args = ["helm", "template", "review", str(CHART), "--namespace", release_ns]
                if override is not None:
                    args.extend([
                        "--set-string", f"meshery-meshsync.broker.namespace={override}",
                    ])
                if external_namespace is not None:
                    args.extend(["--set", "meshery-broker.enabled=false"])
                documents = list(yaml.safe_load_all(subprocess.check_output(args, text=True)))
                if external_namespace is not None:
                    external_broker = subprocess.check_output([
                        "helm", "template", "external-broker",
                        str(CHART / "charts/meshery-broker"), "--namespace", external_namespace,
                    ], text=True)
                    documents.extend(yaml.safe_load_all(external_broker))
                brokers = [doc for doc in documents if doc and doc["kind"] == "Broker"]
                meshsyncs = [doc for doc in documents if doc and doc["kind"] == "MeshSync"]
                self.assertEqual(len(brokers), 1)
                self.assertEqual(len(meshsyncs), 1)
                expected_broker = {"name": "meshery-broker", "namespace": expected_namespace}
                self.assertEqual(brokers[0]["metadata"]["name"], expected_broker["name"])
                self.assertEqual(brokers[0]["metadata"]["namespace"], external_namespace or release_ns)
                self.assertEqual(meshsyncs[0]["metadata"]["namespace"], release_ns)
                self.assertEqual(meshsyncs[0]["spec"]["broker"]["native"], expected_broker)


if __name__ == "__main__":
    unittest.main()
