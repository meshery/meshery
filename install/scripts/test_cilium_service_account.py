"""Verify the Cilium adapter's account when installed through the parent chart."""

import subprocess
import unittest
from pathlib import Path

import yaml


CHART = Path(__file__).resolve().parents[1] / "kubernetes" / "helm" / "meshery"


class CiliumServiceAccountTest(unittest.TestCase):
    def test_rendered_account(self):
        for override, expected in ((None, "meshery-server"), ("team-adapter", "team-adapter")):
            with self.subTest(override=override):
                args = [
                    "helm", "template", "demo", str(CHART),
                    "--set", "meshery-cilium.enabled=true",
                    "--show-only", "charts/meshery-cilium/templates/deployment.yaml",
                ]
                if override:
                    args.extend(["--set", f"meshery-cilium.serviceAccountNameOverride={override}"])
                deployment = yaml.safe_load(subprocess.check_output(args, text=True))
                self.assertEqual(deployment["spec"]["template"]["spec"]["serviceAccountName"], expected)


if __name__ == "__main__":
    unittest.main()
