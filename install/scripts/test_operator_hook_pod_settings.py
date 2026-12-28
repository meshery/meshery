"""Verify tolerations and registry credentials on the standalone operator's Helm hook Pods."""

import subprocess
import unittest
from pathlib import Path

import yaml


CHART = Path(__file__).resolve().parents[1] / "kubernetes/helm/meshery-operator"
HOOKS = {"crd-update", "cr-cleanup", "webhook-activate", "webhook-teardown"}


class OperatorHookPodSettingsTest(unittest.TestCase):
    def test_hook_pod_settings(self):
        secrets = [{"name": "registry-primary"}, {"name": "registry-secondary"}]
        tolerations = [
            {"key": "dedicated", "operator": "Equal", "value": "meshery", "effect": "NoSchedule"},
            {"key": "maintenance", "operator": "Exists", "effect": "NoExecute", "tolerationSeconds": 60},
        ]
        for override in ({}, {"imagePullSecrets": [], "tolerations": []},
                         {"imagePullSecrets": secrets, "tolerations": tolerations}):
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
                        for field in ("imagePullSecrets", "tolerations"):
                            if override.get(field):
                                self.assertEqual(pod.get(field), override[field])
                            else:
                                self.assertNotIn(field, pod)


if __name__ == "__main__":
    unittest.main()
