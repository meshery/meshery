"""Verify registry credentials on the standalone operator's Helm hook Pods."""

import subprocess
import unittest
from pathlib import Path

import yaml


CHART = Path(__file__).resolve().parents[1] / "kubernetes/helm/meshery-operator"
HOOKS = {"crd-update", "cr-cleanup", "webhook-activate", "webhook-teardown"}


class OperatorHookPullSecretsTest(unittest.TestCase):
    def test_hook_pod_secrets(self):
        secrets = [{"name": "registry-primary"}, {"name": "registry-secondary"}]
        for override in ({}, {"imagePullSecrets": []}, {"imagePullSecrets": secrets}):
            with self.subTest(override=override):
                values = {
                    "webhook": {"enabled": True, "certManager": {"enabled": True}},
                    "crds": {"updateJob": {"image": {"repository": "registry.example.test/mirror/k8s"}}},
                    **override,
                }
                output = subprocess.check_output(
                    ["helm", "template", "ops", str(CHART), "-n", "observability", "-f", "-"],
                    input=yaml.safe_dump(values), text=True,
                )
                jobs = [doc for doc in yaml.safe_load_all(output) if doc and doc["kind"] == "Job"]
                self.assertCountEqual([job["metadata"]["name"] for job in jobs],
                                      [f"meshery-operator-{hook}" for hook in HOOKS])
                for job in jobs:
                    with self.subTest(job=job["metadata"]["name"]):
                        pod = job["spec"]["template"]["spec"]
                        if override.get("imagePullSecrets"):
                            self.assertEqual(pod.get("imagePullSecrets"), secrets)
                        else:
                            self.assertNotIn("imagePullSecrets", pod)


if __name__ == "__main__":
    unittest.main()
