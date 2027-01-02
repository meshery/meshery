"""Render operator Ingress paths with Helm and check the Kubernetes backend contract."""

import subprocess
import unittest
from pathlib import Path

import yaml


CHART = Path(__file__).resolve().parents[1] / "kubernetes" / "helm" / "meshery-operator"


class OperatorIngressTest(unittest.TestCase):
    def test_enabled_with_default_values(self):
        for version, backend in (
            ("1.34.0", {"service": {"name": "meshery-operator", "port": {"number": 8443}}}),
            ("1.18.20", {"serviceName": "meshery-operator", "servicePort": 8443}),
        ):
            with self.subTest(version=version):
                output = subprocess.check_output([
                    "helm", "template", "demo", str(CHART), "--kube-version", version,
                    "--set", "ingress.enabled=true", "--show-only", "templates/ingress.yaml",
                ], text=True)
                rule, = yaml.safe_load(output)["spec"]["rules"]
                self.assertEqual(rule["host"], "chart-example.local")
                self.assertEqual(rule["http"]["paths"], [{
                    "path": "/metrics", "pathType": "ImplementationSpecific", "backend": backend,
                }])

    def test_path_backend(self):
        for version, api, path_type in (
            ("1.34.0", "v1", "Prefix"),
            ("1.18.20", "v1beta1", "Prefix"),
            ("1.17.17", "v1beta1", None),
        ):
            with self.subTest(version=version):
                output = subprocess.check_output([
                    "helm", "template", "demo", str(CHART), "--kube-version", version,
                    "--set", "ingress.enabled=true,ingress.pathType=Prefix",
                    "--set", "ingress.hosts[0].host=metrics.example.test,ingress.hosts[0].paths[0]=/metrics",
                    "--set", "fullnameOverride=custom-operator,service.port=9444",
                    "--show-only", "templates/ingress.yaml",
                ], text=True)
                ingress = yaml.safe_load(output)
                self.assertEqual(ingress["apiVersion"], f"networking.k8s.io/{api}")
                rule, = ingress["spec"]["rules"]
                path, = rule["http"]["paths"]
                backend = (
                    {"service": {"name": "custom-operator", "port": {"number": 9444}}}
                    if api == "v1" else {"serviceName": "custom-operator", "servicePort": 9444}
                )
                expected = {"path": "/metrics", "backend": backend}
                if path_type:
                    expected["pathType"] = path_type
                self.assertEqual(path, expected)


if __name__ == "__main__":
    unittest.main()
