"""Render Meshery ports and verify probes resolve to the configured listener."""

import subprocess
import unittest
from pathlib import Path

import yaml


CHART = Path(__file__).resolve().parents[1] / "kubernetes" / "helm" / "meshery"


class MesheryProbePortTest(unittest.TestCase):
    def test_probe_destinations(self):
        for custom_port in (None, 9090, 18080):
            with self.subTest(custom_port=custom_port):
                expected_port = custom_port or 8080
                command = [
                    "helm", "template", "probe-check", str(CHART),
                    "--set", "probe.startupProbe.enabled=true",
                    "--show-only", "templates/deployment.yaml",
                    "--show-only", "templates/service.yaml",
                ]
                if custom_port:
                    command += ["--set", f"env.PORT={custom_port},service.target_port={custom_port}"]
                documents = list(yaml.safe_load_all(subprocess.check_output(command, text=True)))
                resources = {document["kind"]: document for document in documents}
                container, = resources["Deployment"]["spec"]["template"]["spec"]["containers"]
                ports = {port["name"]: port["containerPort"] for port in container["ports"]}
                self.assertEqual(ports["http"], expected_port)
                for name in ("startupProbe", "livenessProbe", "readinessProbe"):
                    probe_port = container[name]["httpGet"]["port"]
                    self.assertEqual(probe_port, "http")
                    self.assertEqual(ports[probe_port], expected_port)
                service_port, = resources["Service"]["spec"]["ports"]
                self.assertEqual(service_port["targetPort"], expected_port)
                self.assertEqual(service_port["port"], 9081)
                if custom_port:
                    env = {entry["name"]: entry["value"] for entry in container["env"]}
                    self.assertEqual(env["PORT"], str(expected_port))

    def test_mismatched_ports_fail(self):
        for overrides in (
            "env.PORT=9090,service.target_port=18080",
            "env.PORT=9090",
            "service.target_port=9090",
        ):
            with self.subTest(overrides=overrides):
                result = subprocess.run([
                    "helm", "template", "probe-check", str(CHART),
                    "--set", overrides,
                ], capture_output=True, text=True, check=False)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("env.PORT and service.target_port must be set to the same value", result.stderr)


if __name__ == "__main__":
    unittest.main()
