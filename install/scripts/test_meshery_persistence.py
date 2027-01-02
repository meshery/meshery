"""Render the Meshery chart and check the optional Server database volume."""

import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

import yaml


CHART = Path(__file__).resolve().parents[1] / "kubernetes" / "helm" / "meshery"
MOUNT_PATH = "/home/appuser/.meshery/config"
APPUSER_GID = 1000  # `id` in the meshery/meshery image


def helm_template(values=None, release="meshery", chart=CHART):
    return subprocess.run(
        ["helm", "template", release, str(chart), "--namespace", "meshery-ns", "-f", "-"],
        input=yaml.safe_dump(values or {}), capture_output=True, text=True, check=False,
    )


class MesheryPersistenceTest(unittest.TestCase):
    maxDiff = None

    def render(self, values=None, **kwargs):
        result = helm_template(values, **kwargs)
        self.assertEqual(result.returncode, 0, result.stderr)
        documents = [document for document in yaml.safe_load_all(result.stdout) if document]
        claims = [document for document in documents if document["kind"] == "PersistentVolumeClaim"]
        deployment, = (document for document in documents if document["kind"] == "Deployment")
        return deployment, claims

    def assert_no_persistence(self, deployment, claims):
        pod = deployment["spec"]["template"]["spec"]
        self.assertEqual(claims, [])
        self.assertNotIn("strategy", deployment["spec"])
        self.assertNotIn("volumes", pod)
        self.assertNotIn("volumeMounts", pod["containers"][0])
        self.assertNotIn("fsGroup", pod["securityContext"] or {})
        self.assertNotIn("affinity", pod)
        self.assertEqual(
            deployment["spec"]["template"]["metadata"]["labels"], deployment["spec"]["selector"]["matchLabels"])

    def assert_uses_claim(self, deployment, claim_name, mount_path=MOUNT_PATH):
        pod = deployment["spec"]["template"]["spec"]
        volume, = pod["volumes"]
        self.assertEqual(volume["persistentVolumeClaim"], {"claimName": claim_name})
        container, = pod["containers"]
        self.assertEqual(container["volumeMounts"], [{"name": volume["name"], "mountPath": mount_path}])

    def test_off(self):
        for values in (
            {},
            {"persistence": {"enabled": False}},
            {"persistence": {"enabled": "false"}},
            {"persistence": {"enabled": None}},
            {"persistence": None},
        ):
            with self.subTest(values=values):
                self.assert_no_persistence(*self.render(values))

    def test_values_without_persistence_block(self):
        # `helm upgrade --reuse-values` renders with the previous release's
        # values, which have none of the persistence defaults.
        with tempfile.TemporaryDirectory() as directory:
            chart = Path(directory) / "meshery"
            shutil.copytree(CHART, chart)
            defaults = yaml.safe_load((chart / "values.yaml").read_text())
            defaults.pop("persistence", None)
            (chart / "values.yaml").write_text(yaml.safe_dump(defaults))

            self.assert_no_persistence(*self.render(chart=chart))

            deployment, claims = self.render({"persistence": {"enabled": True}}, chart=chart)
            claim, = claims
            self.assertEqual(claim["spec"], {
                "accessModes": ["ReadWriteOnce"],
                "resources": {"requests": {"storage": "5Gi"}},
            })
            self.assert_uses_claim(deployment, claim["metadata"]["name"])

    def test_enabled(self):
        deployment, claims = self.render({"persistence": {"enabled": True}})
        claim, = claims
        self.assertEqual(claim["apiVersion"], "v1")
        self.assertEqual(claim["metadata"]["namespace"], "meshery-ns")
        self.assertEqual(claim["metadata"]["labels"], deployment["metadata"]["labels"])
        self.assertEqual(claim["metadata"]["annotations"], {"helm.sh/resource-policy": "keep"})
        self.assertEqual(claim["spec"], {
            "accessModes": ["ReadWriteOnce"],
            "resources": {"requests": {"storage": "5Gi"}},
        })
        self.assert_uses_claim(deployment, claim["metadata"]["name"])
        self.assertEqual(deployment["spec"]["strategy"], {"type": "Recreate"})
        self.assertEqual(deployment["spec"]["template"]["spec"]["securityContext"], {"fsGroup": APPUSER_GID})

    def test_custom_claim_settings(self):
        _, claims = self.render({"persistence": {
            "enabled": True, "storageClass": "fast", "size": "20Gi",
            "accessModes": ["ReadWriteOncePod"],
        }})
        claim, = claims
        self.assertEqual(claim["spec"], {
            "accessModes": ["ReadWriteOncePod"],
            "storageClassName": "fast",
            "resources": {"requests": {"storage": "20Gi"}},
        })

    def test_claim_name_length(self):
        for release, values in (
            ("r" * 53, {}),
            ("meshery", {"fullnameOverride": "f" * 80}),
        ):
            with self.subTest(release=release, values=values):
                deployment, claims = self.render({"persistence": {"enabled": True}, **values}, release=release)
                claim, = claims
                self.assertLessEqual(len(claim["metadata"]["name"]), 63)
                self.assert_uses_claim(deployment, claim["metadata"]["name"])

    def test_generated_claims_with_a_shared_prefix(self):
        for prefix_length in (55, 56):
            names = []
            for suffix in ("a", "b"):
                fullname = "r" * prefix_length + suffix
                release = "team-" + suffix
                deployment, (claim,) = self.render({
                    "nameOverride": release, "fullnameOverride": fullname,
                    "serviceAccount": {"name": release}, "persistence": {"enabled": True},
                }, release=release)
                name = claim["metadata"]["name"]
                self.assert_uses_claim(deployment, name)
                self.assertLessEqual(len(name), 63)
                if prefix_length == 55:
                    self.assertEqual(name, fullname + "-config")
                names.append(name)
            self.assertNotEqual(*names)

    def test_offline_upgrade_can_keep_the_managed_claim(self):
        fullname = "r" * 57
        legacy = fullname[:56] + "-config"
        deployment, (claim,) = self.render({
            "fullnameOverride": fullname, "persistence": {"enabled": True, "claimName": legacy},
        })
        self.assertEqual(claim["metadata"]["name"], legacy)
        self.assert_uses_claim(deployment, legacy)

    def test_existing_claim(self):
        deployment, claims = self.render({"persistence": {"enabled": True, "existingClaim": "my-claim"}})
        self.assertEqual(claims, [])
        self.assert_uses_claim(deployment, "my-claim")
        self.assertEqual(deployment["spec"]["strategy"]["type"], "Recreate")
        self.assertEqual(deployment["spec"]["template"]["spec"]["securityContext"], {"fsGroup": APPUSER_GID})

    def test_numeric_claim_name(self):
        deployment, _ = self.render({"persistence": {"enabled": True, "existingClaim": "12345"}})
        self.assert_uses_claim(deployment, "12345")

    def test_mount_follows_user_data_folder(self):
        # Meshery Server keeps its database in USER_DATA_FOLDER.
        for env, mount_path in (
            ({}, MOUNT_PATH),
            ({"USER_DATA_FOLDER": ""}, MOUNT_PATH),
            ({"USER_DATA_FOLDER": "/data"}, "/data"),
            (None, MOUNT_PATH),
        ):
            with self.subTest(env=env):
                deployment, claims = self.render({"persistence": {"enabled": True}, "env": env})
                claim, = claims
                self.assert_uses_claim(deployment, claim["metadata"]["name"], mount_path)

    def test_pod_security_context(self):
        for configured, expected in (
            ({"runAsNonRoot": True, "runAsUser": 1000},
             {"runAsNonRoot": True, "runAsUser": 1000, "fsGroup": APPUSER_GID}),
            ({"runAsUser": 1000, "fsGroup": 2000}, {"runAsUser": 1000, "fsGroup": 2000}),
            ({"fsGroup": 0}, {"fsGroup": 0}),
        ):
            with self.subTest(configured=configured):
                deployment, _ = self.render({
                    "persistence": {"enabled": True}, "podSecurityContext": configured,
                })
                self.assertEqual(deployment["spec"]["template"]["spec"]["securityContext"], expected)

                deployment, _ = self.render({"podSecurityContext": configured})
                self.assertEqual(deployment["spec"]["template"]["spec"]["securityContext"], configured)

    def test_affinity(self):
        node_affinity = {"requiredDuringSchedulingIgnoredDuringExecution": {"nodeSelectorTerms": [
            {"matchExpressions": [{"key": "disk", "operator": "In", "values": ["ssd"]}]},
        ]}}
        preferred = [{"weight": 1, "podAffinityTerm": {"topologyKey": "zone"}}]
        required = {"topologyKey": "zone", "labelSelector": {"matchLabels": {"app": "other"}}}
        for configured in (
            {},
            {"nodeAffinity": node_affinity},
            {"podAntiAffinity": {"preferredDuringSchedulingIgnoredDuringExecution": preferred}},
            {"nodeAffinity": node_affinity, "podAntiAffinity": {
                "preferredDuringSchedulingIgnoredDuringExecution": preferred,
                "requiredDuringSchedulingIgnoredDuringExecution": [required],
            }},
        ):
            with self.subTest(configured=configured):
                deployment, _ = self.render({"persistence": {"enabled": True}, "affinity": configured})
                template = deployment["spec"]["template"]
                affinity = template["spec"]["affinity"]
                anti_affinity = affinity["podAntiAffinity"]
                *user_terms, term = anti_affinity.pop("requiredDuringSchedulingIgnoredDuringExecution")
                user_anti_affinity = dict(configured.get("podAntiAffinity", {}))
                self.assertEqual(
                    user_terms, user_anti_affinity.pop("requiredDuringSchedulingIgnoredDuringExecution", []))
                self.assertEqual(anti_affinity, user_anti_affinity)
                self.assertEqual(affinity.get("nodeAffinity"), configured.get("nodeAffinity"))

                # The term must match this pod, but not a pod of the same
                # release without the volume: that one replaces it when
                # persistence is turned off.
                self.assertEqual(term["topologyKey"], "kubernetes.io/hostname")
                match = term["labelSelector"]["matchLabels"]
                selector = deployment["spec"]["selector"]["matchLabels"]
                self.assertEqual({**match, **selector}, match)
                self.assertEqual({**template["metadata"]["labels"], **match}, template["metadata"]["labels"])
                without, _ = self.render()
                labels = without["spec"]["template"]["metadata"]["labels"]
                self.assertNotEqual({**labels, **match}, labels)

                deployment, _ = self.render({"affinity": configured})
                self.assertEqual(deployment["spec"]["template"]["spec"].get("affinity", {}), configured)

    def test_replica_guard(self):
        for persistence in ({"enabled": True}, {"enabled": True, "existingClaim": "my-claim"}):
            with self.subTest(persistence=persistence):
                result = helm_template({"replicaCount": 2, "persistence": persistence})
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("persistence.enabled requires replicaCount to be at most 1", result.stderr)

        deployment, claims = self.render({"replicaCount": 2})
        self.assertEqual(deployment["spec"]["replicas"], 2)
        self.assert_no_persistence(deployment, claims)


if __name__ == "__main__":
    unittest.main()
