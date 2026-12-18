"""Render the Meshery chart with Helm and check the gateway route (requires PyYAML)."""

from pathlib import Path
import subprocess
import unittest

import yaml


CHART = Path(__file__).resolve().parents[1] / "kubernetes" / "helm" / "meshery"


class IstioGatewayDestinationTest(unittest.TestCase):
    def test_route_matches_rendered_service(self):
        for enabled, overrides in (
            (False, []),
            (True, []),
            (True, ["nameOverride=meshery-console"]),
            (True, ["service.port=8081"]),
            (True, ["nameOverride=meshery-console", "service.port=8081"]),
        ):
            with self.subTest(enabled=enabled, overrides=overrides):
                command = ["helm", "template", "demo", str(CHART), "--set", "meshery-operator.enabled=false"]
                for value in [f"mesherygateway.enabled={str(enabled).lower()}", *overrides]:
                    command.extend(["--set", value])
                output = subprocess.check_output(command, text=True)
                services = []
                routes = []
                for document in yaml.safe_load_all(output):
                    if not document:
                        continue
                    if document["kind"] == "VirtualService":
                        routes.append(document)
                    if document["kind"] == "Service":
                        services.append(document)

                self.assertEqual(len(services), 1)
                service = services[0]
                self.assertEqual(len(routes), int(enabled))
                if enabled:
                    destination = routes[0]["spec"]["http"][0]["route"][0]["destination"]
                    self.assertEqual(destination["host"], service["metadata"]["name"])
                    self.assertEqual(
                        destination["port"]["number"], service["spec"]["ports"][0]["port"]
                    )


if __name__ == "__main__":
    unittest.main()
