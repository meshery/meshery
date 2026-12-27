"""Verify the ServiceAccount identities in Helm's rendered Cilium manifests."""

import shutil
import subprocess
import unittest
from pathlib import Path
from tempfile import TemporaryDirectory

import yaml


CHART = Path(__file__).resolve().parents[1] / "kubernetes" / "helm" / "meshery"
CILIUM = "meshery-cilium"
NAMESPACE = "meshery-test"


def render_args(chart, *settings):
    args = ["helm", "template", "demo", str(chart), "--namespace", NAMESPACE]
    for setting in settings:
        args.extend(["--set", setting])
    return args


def render(chart, *settings, options=()):
    args = [*render_args(chart, *settings), *options]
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
            (
                ("serviceAccount.name=team-server", f"{CILIUM}.serviceAccountNameOverride=team-server"),
                "team-server",
                (),
                "team-server",
            ),
            ((f"{CILIUM}.serviceAccount.create=true",), CILIUM, (CILIUM,), "meshery-server"),
            (
                (
                    "serviceAccount.name=team-server",
                    f"{CILIUM}.serviceAccount.create=true",
                    f"{CILIUM}.serviceAccount.name=cilium-scoped",
                ),
                "cilium-scoped",
                ("cilium-scoped",),
                "team-server",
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

    def test_custom_server_account_requires_adapter_selection(self):
        for settings, account in (
            ((f"{CILIUM}.enabled=true", "serviceAccount.name=team-server"), "team-server"),
            ((f"{CILIUM}.enabled=null", "serviceAccount.name=team-server"), "team-server"),
            ((f"{CILIUM}.enabled=true", "serviceAccount.name=", "serviceAccount.create=true"), "demo-meshery"),
            # create defaults to true, so an empty name is generated, never the namespace default account.
            ((f"{CILIUM}.enabled=true", "serviceAccount.name="), "demo-meshery"),
        ):
            with self.subTest(settings=settings):
                result = subprocess.run(
                    render_args(CHART, *settings),
                    capture_output=True,
                    text=True,
                )
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(f'Meshery Server uses ServiceAccount "{account}"', result.stderr)
                self.assertIn(f"Set {CILIUM}.serviceAccountNameOverride", result.stderr)

    def test_default_deployment_path(self):
        [deployment] = render(
            CHART,
            f"{CILIUM}.enabled=true",
            options=("--show-only", f"charts/{CILIUM}/templates/deployment.yaml"),
        )
        self.assertEqual(deployment["spec"]["template"]["spec"]["serviceAccountName"], "meshery-server")

    def test_aliased_parent_account(self):
        version = yaml.safe_load((CHART / "Chart.yaml").read_text())["version"]
        with TemporaryDirectory(dir=CHART.parent) as directory:
            umbrella = Path(directory)
            (umbrella / "Chart.yaml").write_text(yaml.safe_dump({
                "apiVersion": "v2",
                "name": "umbrella",
                "version": "0.1.0",
                "dependencies": [{"name": "meshery", "alias": "platform", "version": version}],
            }))
            shutil.copytree(CHART, umbrella / "charts" / "meshery")
            manifests = render(umbrella, f"platform.{CILIUM}.enabled=true")
            self.assert_accounts(manifests, CILIUM, "meshery-server", ("meshery-server",))

    def test_independent_dependency_account(self):
        with TemporaryDirectory(dir=CHART.parent) as directory:
            parent = Path(directory)
            (parent / "Chart.yaml").write_text("apiVersion: v2\nname: meshery\nversion: 0.1.0\n")
            shutil.copytree(CHART / "charts" / CILIUM, parent / "charts" / CILIUM)
            self.assert_accounts(render(parent), "demo-meshery-cilium", "default", ())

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
        manifests = render(CHART, "serviceAccount.name=team-server")
        self.assertFalse(
            any(doc["kind"] == "Deployment" and doc["metadata"]["name"] == CILIUM for doc in manifests)
        )


if __name__ == "__main__":
    unittest.main()
