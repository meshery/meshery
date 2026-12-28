"""Verify release namespaces survive YAML decoding in the standalone operator chart."""

import shlex
import subprocess
import unittest
from pathlib import Path

import yaml


CHART = Path(__file__).resolve().parents[1] / "kubernetes/helm/meshery-operator"


class OperatorNamespaceTest(unittest.TestCase):
    def test_release_namespace_is_a_string(self):
        for namespace in ("observability", "2026", "true", "null"):
            with self.subTest(namespace=namespace):
                output = subprocess.check_output([
                    "helm", "template", "demo", str(CHART), "--namespace", namespace,
                    "--set", "webhook.enabled=true,webhook.certManager.enabled=true",
                    "--set", "ingress.enabled=true,meshsync.serviceAccount.dedicated=true",
                ], text=True)
                docs = [doc for doc in yaml.safe_load_all(output) if doc]
                for doc in docs:
                    meta = doc["metadata"]
                    if doc["kind"] in {"ClusterRole", "ClusterRoleBinding"}:
                        self.assertNotIn("namespace", meta, meta["name"])
                    else:
                        self.assertEqual(meta.get("namespace"), namespace,
                                         f'{doc["kind"]}/{meta["name"]}')
                    for subject in doc.get("subjects", []):
                        if subject["kind"] == "ServiceAccount":
                            self.assertEqual(subject["namespace"], namespace, meta["name"])

                # The activation Job passes embedded YAML through a shell to kubectl.
                job, = [doc for doc in docs if doc["kind"] == "Job"
                        and doc["metadata"]["name"].endswith("-webhook-activate")]
                script = job["spec"]["template"]["spec"]["containers"][0]["command"][-1]
                args = shlex.split(script)
                patch = yaml.safe_load(args[args.index("--patch") + 1])
                service = patch["spec"]["conversion"]["webhook"]["clientConfig"]["service"]
                self.assertEqual(service["namespace"], namespace)


if __name__ == "__main__":
    unittest.main()
