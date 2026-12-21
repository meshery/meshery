"""Unit tests for install/scripts/sync-provider-urls.py.

The script's file name contains hyphens, so it is loaded with importlib rather
than a normal import. Every test works on in-memory text or a temporary
providers.env, so the repository's install artifacts are never modified.
"""

import importlib.util
import tempfile
import unittest
from pathlib import Path
from unittest import mock

SCRIPT = Path(__file__).resolve().parent / "sync-provider-urls.py"
_spec = importlib.util.spec_from_file_location("sync_provider_urls", SCRIPT)
sync = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(sync)

DUMMY = Path("dummy")


class LoadActiveTest(unittest.TestCase):
    def load(self, text):
        with tempfile.TemporaryDirectory() as tmp:
            env = Path(tmp) / "providers.env"
            env.write_text(text)
            with mock.patch.object(sync, "PROVIDERS_ENV", env):
                return sync.load_active()

    def test_reads_active_lines_in_order_and_skips_comments(self):
        pairs = self.load(
            "# a comment\n"
            "\n"
            '"Meshery"=https://cloud.meshery.io\n'
            "#inactive Example=https://example.com\n"
            '"TCS Labs"="https://tcs.example.com"\n'
        )
        self.assertEqual(
            pairs,
            [("Meshery", "https://cloud.meshery.io"), ("TCS Labs", "https://tcs.example.com")],
        )

    def test_rejects_malformed_or_empty_input(self):
        for text in ("Meshery https://cloud.meshery.io\n", "Meshery=\n", "# only comments\n"):
            with self.subTest(text=text), self.assertRaises(SystemExit):
                self.load(text)


class ReplacerTest(unittest.TestCase):
    def test_replace_kv_keeps_prefix_and_closing_quote(self):
        cases = {
            '      - "PROVIDER_BASE_URLS=https://old"\n': '      - "PROVIDER_BASE_URLS=https://new"\n',
            "      - PROVIDER_BASE_URLS=https://old\n": "      - PROVIDER_BASE_URLS=https://new\n",
        }
        for text, expected in cases.items():
            with self.subTest(text=text):
                out = sync.replace_kv(text, "PROVIDER_BASE_URLS", "https://new", DUMMY)
                self.assertEqual(out, expected)

    def test_replace_k8s_updates_the_following_value_line(self):
        text = "        - name: PROVIDER_BASE_URLS\n          value: https://old\n"
        out = sync.replace_k8s(text, "PROVIDER_BASE_URLS", "https://new", DUMMY)
        self.assertEqual(out, "        - name: PROVIDER_BASE_URLS\n          value: https://new\n")

    def test_replace_helm_updates_the_quoted_scalar(self):
        text = '  PROVIDER_BASE_URLS: "https://old"\n'
        out = sync.replace_helm(text, "PROVIDER_BASE_URLS", "https://new", DUMMY)
        self.assertEqual(out, '  PROVIDER_BASE_URLS: "https://new"\n')

    def test_replace_js_updates_the_string_and_adds_the_marker(self):
        text = "export const PROVIDER_URL = \"https://old\";\n"
        out = sync.replace_js(text, "export const PROVIDER_URL = ", '"', "https://new", DUMMY)
        self.assertEqual(out, f'export const PROVIDER_URL = "https://new"; {sync.MARKER}\n')

    def test_replacers_refuse_a_missing_or_repeated_managed_line(self):
        cases = {
            "missing": "OTHER=https://old\n",
            "repeated": "PROVIDER_BASE_URLS=https://a\nPROVIDER_BASE_URLS=https://b\n",
        }
        for name, text in cases.items():
            with self.subTest(case=name), self.assertRaises(SystemExit):
                sync.replace_kv(text, "PROVIDER_BASE_URLS", "https://new", DUMMY)

    def test_replace_chooser_lists_every_active_provider(self):
        text = "const a = 1;\nexport const REMOTE_PROVIDERS = [\n    { name: \"Old\" },\n];\n"
        out = sync.replace_chooser(text, [("Meshery", "https://m"), ("Layer5", "https://l")], DUMMY)
        self.assertTrue(out.startswith("const a = 1;\n"))
        self.assertIn('name: "Meshery",\n        url: "https://m",', out)
        self.assertIn('name: "Layer5",\n        url: "https://l",', out)
        self.assertNotIn('"Old"', out)


class RepositoryStateTest(unittest.TestCase):
    def test_artifacts_match_providers_env(self):
        desired = sync.desired_contents()
        drifted = [rel for rel, content in desired.items()
                   if (sync.ROOT / rel).read_text() != content]
        self.assertEqual(drifted, [], "run `make providers-propagate`")

    def test_each_managed_path_appears_once_in_the_plan(self):
        original = Path.read_text
        reads = []

        def counting_read_text(path, *args, **kwargs):
            reads.append(path)
            return original(path, *args, **kwargs)

        with mock.patch.object(Path, "read_text", counting_read_text):
            sync.desired_contents()
        managed = [p for p in reads if p != sync.PROVIDERS_ENV]
        repeated = sorted({str(p.relative_to(sync.ROOT)) for p in managed if managed.count(p) > 1})
        self.assertEqual(repeated, [], "managed file listed more than once in the plan")

    def test_check_mode_passes_when_in_sync(self):
        with mock.patch("sys.argv", ["sync-provider-urls.py", "--check"]):
            self.assertEqual(sync.main(), 0)


if __name__ == "__main__":
    unittest.main()
