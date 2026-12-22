"""Check that the Meshery chart renders the same hostname for routing and TLS."""

import subprocess
import unittest
from pathlib import Path

import yaml


CHART = Path(__file__).resolve().parents[1] / "kubernetes" / "helm" / "meshery"


class MesheryIngressTest(unittest.TestCase):
    def test_tls_hosts(self):
        hosts = ["{{ .Release.Name }}.example.com", "static.example.com", "*.apps.example.com", 123]
        values = {"ingress": {
            "enabled": True,
            "hosts": [{"host": str(host), "paths": [{"path": "/"}]} for host in hosts],
            "tls": [{"secretName": "meshery-cert", "hosts": hosts}],
        }}
        result = subprocess.run(
            ["helm", "template", "staging", str(CHART), "-f", "-", "-s", "templates/ingress.yaml"],
            input=yaml.safe_dump(values), text=True, capture_output=True, check=True,
        )
        spec = yaml.safe_load(result.stdout)["spec"]
        expected = ["staging.example.com", "static.example.com", "*.apps.example.com", "123"]
        self.assertEqual([rule["host"] for rule in spec["rules"]], expected)
        self.assertEqual(spec["tls"][0]["hosts"], expected)


if __name__ == "__main__":
    unittest.main()
