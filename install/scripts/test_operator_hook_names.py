"""Render hook Jobs at the Kubernetes job-name label length boundary."""

import subprocess
import unittest
from pathlib import Path

import yaml


CHART = Path(__file__).resolve().parents[1] / "kubernetes" / "helm" / "meshery-operator"


def job_names(fullname):
    manifest = subprocess.check_output([
        "helm", "template", "example", str(CHART),
        "--set-string", f"fullnameOverride={fullname}",
        "--set", "webhook.enabled=true,webhook.certManager.enabled=true",
    ], text=True)
    return {obj["spec"]["template"]["metadata"]["labels"]["app.kubernetes.io/component"]:
            obj["metadata"]["name"] for obj in yaml.safe_load_all(manifest)
            if obj and obj["kind"] == "Job"}


class OperatorHookNamesTest(unittest.TestCase):
    def test_hook_job_names(self):
        hooks = {"crd-update", "cr-cleanup", "webhook-teardown", "webhook-activate"}
        for size in (len("meshery-operator"), 46, 47, 52, 53, 63):
            fullname = "meshery-operator" if size == len("meshery-operator") else "a" * size
            names = job_names(fullname)
            self.assertEqual(set(names), hooks)
            for hook, name in names.items():
                with self.subTest(size=size, hook=hook):
                    self.assertLessEqual(len(name), 63)
                    self.assertTrue(name.endswith("-" + hook))
                    if len(fullname) + 1 + len(hook) <= 63:
                        self.assertEqual(name, f"{fullname}-{hook}")

    def test_long_names_with_shared_prefix(self):
        a = job_names("a" * 62 + "x")
        b = job_names("a" * 62 + "y")
        for hook in a:
            self.assertNotEqual(a[hook], b[hook])

    def test_separators_at_overflow_cutoff(self):
        hooks_by_cutoff = {
            37: ("webhook-teardown",),
            43: ("crd-update", "cr-cleanup"),
        }
        dns_label = r"[a-z0-9](?:[-a-z0-9]*[a-z0-9])?"
        dns_subdomain = rf"\A{dns_label}(?:\.{dns_label})*\Z"
        for cutoff, hooks in hooks_by_cutoff.items():
            for ending in (".", "--"):
                prefix = "a" * (cutoff - len(ending))
                fullname = prefix + ending + "production-long"
                names = job_names(fullname)
                for hook in hooks:
                    with self.subTest(cutoff=cutoff, ending=ending, hook=hook):
                        self.assertLessEqual(len(names[hook]), 63)
                        self.assertRegex(names[hook], dns_subdomain)
                        self.assertRegex(names[hook], rf"\A{prefix}-[a-z0-9]")


if __name__ == "__main__":
    unittest.main()
