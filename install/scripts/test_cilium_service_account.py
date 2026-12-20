"""Verify the ServiceAccount identities in Helm's rendered Cilium manifests."""

import subprocess
import unittest
from pathlib import Path

import yaml


CHART = Path(__file__).resolve().parents[1] / "kubernetes" / "helm" / "meshery"
CILIUM = "meshery-cilium"
NAMESPACE = "meshery-test"


def render(chart, *settings):
    args = ["helm", "template", "demo", str(chart), "--namespace", NAMESPACE]
    for setting in settings:
        args.extend(["--set", setting])
    return [doc for doc in yaml.safe_load_all(subprocess.check_output(args, text=True)) if doc]


class CiliumServiceAccountTest(unittest.TestCase):
    def assert_accounts(self, manifests, adapter_name, pod_account, created_accounts):
        pod_specs = [
            doc["spec"]["template"]["spec"]
            for doc in manifests
            if doc["kind"] == "Deployment" and doc["metadata"]["name"] == adapter_name
        ]
        self.assertEqual([spec["serviceAccountName"] for spec in pod_specs], [pod_account])
        self.assertCountEqual(
            [
                (doc["metadata"]["name"], doc["metadata"]["namespace"])
                for doc in manifests
                if doc["kind"] == "ServiceAccount"
            ],
            [(name, NAMESPACE) for name in created_accounts],
        )

    def test_bundled_account(self):
        cases = (
            ((), "meshery-server", (), "meshery-server"),
            (("serviceAccount.name=team-server",), "team-server", (), "team-server"),
            (("serviceAccount.name=", "serviceAccount.create=true"), "demo-meshery", (), "demo-meshery"),
            (("serviceAccount.name=",), "default", (), "default"),
            ((f"{CILIUM}.serviceAccount.create=true",), CILIUM, (CILIUM,), "meshery-server"),
            (
                (f"{CILIUM}.serviceAccount.create=true", f"{CILIUM}.serviceAccount.name=cilium-scoped"),
                "cilium-scoped",
                ("cilium-scoped",),
                "meshery-server",
            ),
            ((f"{CILIUM}.serviceAccount.name=existing",), "existing", (), "meshery-server"),
            (
                (
                    f"{CILIUM}.serviceAccountNameOverride=team-adapter",
                    f"{CILIUM}.serviceAccount.create=true",
                    f"{CILIUM}.serviceAccount.name=cilium-scoped",
                ),
                "team-adapter",
                (),
                "meshery-server",
            ),
        )
        for settings, pod_account, adapter_accounts, server_account in cases:
            with self.subTest(settings=settings):
                manifests = render(CHART, f"{CILIUM}.enabled=true", *settings)
                self.assert_accounts(manifests, CILIUM, pod_account, (server_account, *adapter_accounts))
                bindings = [doc for doc in manifests if doc["kind"] == "ClusterRoleBinding"]
                self.assertEqual(
                    [subject for binding in bindings for subject in binding["subjects"]],
                    [{"kind": "ServiceAccount", "name": server_account, "namespace": NAMESPACE}],
                )

    def test_standalone_account(self):
        cases = (
            ((), "default", ()),
            (("serviceAccount.create=true",), "demo-meshery-cilium", ("demo-meshery-cilium",)),
            (("serviceAccount.name=existing",), "existing", ()),
            (("serviceAccount.create=true", "serviceAccount.name=cilium-scoped"), "cilium-scoped", ("cilium-scoped",)),
            (("serviceAccountNameOverride=team-adapter", "serviceAccount.create=true"), "team-adapter", ()),
        )
        for settings, pod_account, created_accounts in cases:
            with self.subTest(settings=settings):
                manifests = render(CHART / "charts" / CILIUM, *settings)
                self.assert_accounts(manifests, "demo-meshery-cilium", pod_account, created_accounts)

    def test_disabled_adapter(self):
        manifests = render(CHART)
        self.assertFalse(
            any(doc["kind"] == "Deployment" and doc["metadata"]["name"] == CILIUM for doc in manifests)
        )


if __name__ == "__main__":
    unittest.main()
