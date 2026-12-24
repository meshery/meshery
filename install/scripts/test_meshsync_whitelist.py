"""Verify the Helm chart preserves MeshSync's string-valued JSON whitelist."""

import json
import subprocess
import unittest
from pathlib import Path

import yaml


CHART = Path(__file__).resolve().parents[1] / "kubernetes/helm/meshery-operator"
LEGACY_DEFAULT_RESOURCES = (
    "grafanas.v1beta1.grafana.integreatly.org",
    "prometheuses.v1.monitoring.coreos.com",
    "namespaces.v1.",
    "configmaps.v1.",
    "nodes.v1.",
    "secrets.v1.",
    "persistentvolumes.v1.",
    "persistentvolumeclaims.v1.",
    "replicasets.v1.apps",
    "pods.v1.",
    "services.v1.",
    "deployments.v1.apps",
    "statefulsets.v1.apps",
    "daemonsets.v1.apps",
    "ingresses.v1.networking.k8s.io",
    "endpoints.v1.",
    "endpointslices.v1.discovery.k8s.io",
    "cronjobs.v1.batch",
    "replicationcontrollers.v1.",
    "storageclasses.v1.storage.k8s.io",
    "clusterroles.v1.rbac.authorization.k8s.io",
    "volumeattachments.v1.storage.k8s.io",
    "apiservices.v1.apiregistration.k8s.io",
)


def render(value=None):
    args = ["helm", "template", "review", str(CHART)]
    values = None
    if value is not None:
        args.extend(["-f", "-"])
        values = yaml.safe_dump({"meshery-meshsync": {"watchConfig": {"whitelist": value}}})
    return subprocess.run(args, input=values, text=True, capture_output=True, check=False)


def render_whitelist(value=None):
    result = render(value)
    result.check_returncode()
    resources = [doc for doc in yaml.safe_load_all(result.stdout) if doc and doc["kind"] == "MeshSync"]
    if len(resources) != 1:
        raise AssertionError(f"Expected exactly one MeshSync resource, found {len(resources)}")
    return resources[0]["spec"]["watch-list"]["data"]["whitelist"]


class MeshSyncWhitelistTest(unittest.TestCase):
    def test_saved_default_round_trip(self):
        expected = [
            {"Resource": resource, "Events": ["ADDED", "MODIFIED", "DELETED"]}
            for resource in LEGACY_DEFAULT_RESOURCES
        ]
        default = render_whitelist()
        self.assertIsInstance(default, str)
        self.assertEqual(json.loads(default), expected)

        saved = render_whitelist(default)
        self.assertIsInstance(saved, str)
        self.assertEqual(json.loads(saved), expected)
        self.assertEqual(saved, default)

    def test_rejects_non_string_or_blank_whitelist(self):
        for value in ([], ["configmaps.v1."], False, 1, "", "  "):
            with self.subTest(value=value):
                result = render(value)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("watchConfig.whitelist must be a nonempty string", result.stderr)

    def test_rejects_strings_without_array_delimiters(self):
        for value in ('""', '"  "', "''", "'  '", "null", '"null"', "{}", '"{}"', "["):
            with self.subTest(value=value):
                result = render(value)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("watchConfig.whitelist must be a nonempty string", result.stderr)

    def test_passes_through_array_contents(self):
        value = ' [ {"Resource":"configmaps.v1.","Events":["ADDED"]}, ] '
        self.assertEqual(render_whitelist(value), value)

    def test_custom_whitelist(self):
        entries = [{"Resource": "configmaps.v1.", "Events": ["ADDED"]}]
        plain = json.dumps(entries)
        apostrophe_entries = [{"Resource": "example's.v1.", "Events": ["ADDED"]}]
        for name, value, expected in (
            ("plain", plain, entries),
            ("multiline", json.dumps(entries, indent=2), entries),
            ("legacy double quotes", json.dumps(plain), entries),
            ("legacy single quotes", "'" + plain + "'", entries),
            (
                "legacy escaped apostrophe",
                """'[{"Resource":"example''s.v1.","Events":["ADDED"]}]'""",
                apostrophe_entries,
            ),
            ("empty array", "[]", []),
            ("legacy double-quoted empty array", '"[]"', []),
            ("legacy single-quoted empty array", "'[]'", []),
        ):
            with self.subTest(name=name):
                rendered = render_whitelist(value)
                self.assertIsInstance(rendered, str)
                self.assertEqual(json.loads(rendered), expected)


if __name__ == "__main__":
    unittest.main()
