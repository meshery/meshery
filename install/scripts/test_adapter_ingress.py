"""Check each bundled adapter's Ingress against its rendered Service."""

import subprocess
import unittest
from pathlib import Path

import yaml


CHART = Path(__file__).resolve().parents[1] / "kubernetes" / "helm" / "meshery"
ADAPTERS = ("cilium", "consul", "istio", "kuma", "linkerd", "nsm", "traefik-mesh")


class AdapterIngressTest(unittest.TestCase):
    def test_path_backend(self):
        for version, api in (("1.19.0", "v1"), ("1.18.20", "v1beta1")):
            args = ["helm", "template", "demo", str(CHART), "--kube-version", version]
            for adapter in ADAPTERS:
                chart = f"meshery-{adapter}"
                args.extend([
                    "--set", f"{chart}.enabled=true,{chart}.fullnameOverride=custom-{adapter}",
                    "--set", f"{chart}.service.port=9091,{chart}.ingress.enabled=true",
                    "--set", f"{chart}.ingress.hosts[0].host={adapter}.example.test",
                    "--set", f"{chart}.ingress.hosts[0].paths[0]=/metrics",
                ])
            manifests = {
                (doc["kind"], doc["metadata"]["name"]): doc
                for doc in yaml.safe_load_all(subprocess.check_output(args, text=True))
                if doc
            }
            for adapter in ADAPTERS:
                with self.subTest(adapter=adapter, version=version):
                    name = f"custom-{adapter}"
                    service = manifests["Service", name]
                    port = service["spec"]["ports"][0]["port"]
                    self.assertEqual(port, 9091)
                    ingress = manifests["Ingress", name]
                    self.assertEqual(ingress["apiVersion"], f"networking.k8s.io/{api}")
                    rule, = ingress["spec"]["rules"]
                    path, = rule["http"]["paths"]
                    if api == "v1":
                        self.assertEqual(path, {
                            "path": "/metrics", "pathType": "ImplementationSpecific",
                            "backend": {"service": {"name": name, "port": {"number": port}}},
                        })
                    else:
                        self.assertEqual(path, {
                            "path": "/metrics",
                            "backend": {"serviceName": name, "servicePort": port},
                        })


if __name__ == "__main__":
    unittest.main()
