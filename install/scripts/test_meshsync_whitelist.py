"""Verify the Helm chart preserves MeshSync's string-valued JSON whitelist."""

import json
import subprocess
import unittest
from pathlib import Path

import yaml


CHART = Path(__file__).resolve().parents[1] / "kubernetes/helm/meshery-operator"


def render_whitelist(value=None):
    args = ["helm", "template", "review", str(CHART)]
    values = None
    if value is not None:
        args.extend(["-f", "-"])
        values = yaml.safe_dump({"meshery-meshsync": {"watchConfig": {"whitelist": value}}})
    output = subprocess.check_output(args, input=values, text=True)
    resource, = (doc for doc in yaml.safe_load_all(output) if doc and doc["kind"] == "MeshSync")
    return resource["spec"]["watch-list"]["data"]["whitelist"]


class MeshSyncWhitelistTest(unittest.TestCase):
    def test_saved_default_round_trip(self):
        default = render_whitelist()
        self.assertIsInstance(default, str)
        self.assertTrue(json.loads(default))
        self.assertEqual(render_whitelist(default), default)

    def test_custom_whitelist(self):
        entries = [{"Resource": "configmaps.v1.", "Events": ["ADDED"]}]
        plain = json.dumps(entries)
        for name, value in (("plain", plain), ("multiline", json.dumps(entries, indent=2)),
                            ("legacy", json.dumps(plain)), ("empty array", "[]")):
            with self.subTest(name=name):
                rendered = render_whitelist(value)
                self.assertIsInstance(rendered, str)
                self.assertEqual(json.loads(rendered), [] if name == "empty array" else entries)


if __name__ == "__main__":
    unittest.main()
