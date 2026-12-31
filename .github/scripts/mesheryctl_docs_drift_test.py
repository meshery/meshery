"""Tests for the mesheryctl docs drift check."""

import contextlib
import io
import json
import os
import tempfile
import unittest

import mesheryctl_docs_drift as drift_check


def page(command, own_flags, inherited=("--verbose",)):
    own = "\n".join(f"      {flag} string   some help" for flag in own_flags)
    parent = "\n".join(f"      {flag}   some help" for flag in inherited)
    return (
        f"---\ntitle: x\n---\n\n# mesheryctl {command}\n\nText\n\n"
        "## Options\n\n<pre class='codeblock-pre'>\n<div class='codeblock'>\n"
        f"{own}\n  -h, --help   help for x\n\n</div>\n</pre>\n\n"
        "## Options inherited from parent commands\n\n<pre class='codeblock-pre'>\n"
        f"<div class='codeblock'>\n{parent}\n\n</div>\n</pre>\n"
    )


CMDS = {
    "global": {
        "name": "mesheryctl",
        "flags": {"verbose": {"name": "--verbose, -v"}},
        "subcommands": {"version": {"name": "version"}},
    },
    "system": {
        "name": "system",
        "flags": {"context": {"name": "--context, -c"}},
        "subcommands": {
            "start": {"name": "start", "flags": {"reset": {"name": "--reset"}}},
        },
    },
    "system-token": {"name": "system token", "subcommands": {"list": {"name": "list"}}},
}


class ParseTest(unittest.TestCase):
    def test_reads_own_flags_only(self):
        command, flags = drift_check.parse_page(page("system start", ["--reset", "-p, --provider"]))
        self.assertEqual(command, "system start")
        self.assertEqual(flags, {"--reset", "--provider"})

    def test_skips_files_without_a_command_heading(self):
        self.assertIsNone(drift_check.parse_page("---\ntitle: Command Line Reference\n---\n"))

    def test_flag_names_split_on_spaces_and_commas(self):
        cmds = {"rel": {"name": "relationship", "subcommands": {"search": {"name": "search", "flags": {
            "kind": {"name": "-k --kind"},
            "page": {"name": "--page,-p"},
            "help": {"name": "--help, -h"},
        }}}}}
        self.assertEqual(drift_check.documented(cmds)["relationship search"], {"--kind", "--page"})

    def test_rejects_badly_shaped_entries(self):
        for cmds in (
            {"x": {"name": "x", "flags": ["--old"]}},
            {"x": {"name": "x", "subcommands": ["a"]}},
            ["x"],
        ):
            with self.subTest(cmds=cmds), self.assertRaises(ValueError):
                drift_check.documented(cmds)

    def test_documented_commands_and_long_flags(self):
        self.assertEqual(
            drift_check.documented(CMDS),
            {
                "version": set(),
                "system": {"--context"},
                "system start": {"--reset"},
                "system token": set(),
                "system token list": set(),
            },
        )


class DriftTest(unittest.TestCase):
    def setUp(self):
        self.docs = drift_check.documented(CMDS)
        self.pages = {
            "version": set(),
            "system": {"--context"},
            "system start": {"--reset"},
            "system token": set(),
            "system token list": set(),
        }

    def test_in_sync(self):
        self.assertEqual(drift_check.drift(self.pages, self.docs), set())

    def test_reports_each_kind(self):
        self.pages["system start"] = {"--provider"}
        self.pages["system stop"] = set()
        del self.pages["system token list"]
        self.assertEqual(
            drift_check.drift(self.pages, self.docs),
            {
                (drift_check.MISSING_FLAG, "system start", "--provider"),
                (drift_check.STALE_FLAG, "system start", "--reset"),
                (drift_check.MISSING_COMMAND, "system stop", ""),
                (drift_check.STALE_COMMAND, "system token list", ""),
            },
        )

    def test_compares_flags_of_a_missing_command(self):
        self.pages["system stop"] = {"--force"}
        items = drift_check.drift(self.pages, self.docs)
        self.assertIn((drift_check.MISSING_FLAG, "system stop", "--force"), items)
        # The flag is folded into its missing command when both are reported.
        self.assertEqual(drift_check.condense(items), [(drift_check.MISSING_COMMAND, "system stop", "")])


class SilenceTest(unittest.TestCase):
    def test_label_or_body_line(self):
        self.assertTrue(drift_check.is_silenced("true", ""))
        self.assertTrue(drift_check.is_silenced("false", "Fixes #1\n\ndocs-drift-ok: hidden flag\n"))
        self.assertFalse(drift_check.is_silenced("false", "Fixes #1"))
        self.assertFalse(drift_check.is_silenced(None, None))
        self.assertFalse(drift_check.is_silenced("false", "do not add docs-drift-ok here"))


class MainTest(unittest.TestCase):
    def side(self, root, pages, cmds):
        pages_dir = os.path.join(root, "pages")
        os.makedirs(pages_dir)
        for index, (command, flags) in enumerate(pages.items()):
            with open(os.path.join(pages_dir, f"{index}.md"), "w", encoding="utf-8") as out:
                out.write(page(command, sorted(flags)))
        cmds_path = os.path.join(root, "cmds.json")
        with open(cmds_path, "w", encoding="utf-8") as out:
            json.dump(cmds, out)
        return pages_dir, cmds_path

    def run_main(self, base_pages, head_pages, env=None, base_cmds=CMDS, head_cmds=CMDS, summary_is_dir=False):
        with tempfile.TemporaryDirectory() as tmp:
            base = self.side(os.path.join(tmp, "base"), base_pages, base_cmds)
            head = self.side(os.path.join(tmp, "head"), head_pages, head_cmds)
            summary = os.path.join(tmp, "summary.md")
            if summary_is_dir:
                os.mkdir(summary)
            out = io.StringIO()
            with contextlib.redirect_stdout(out):
                code = drift_check.main(["x", *base, *head], {"GITHUB_STEP_SUMMARY": summary, **(env or {})})
            written = ""
            if os.path.isfile(summary):
                with open(summary, encoding="utf-8") as source:
                    written = source.read()
            return code, out.getvalue(), written

    def test_reports_only_drift_the_pull_request_adds(self):
        # The base already misses --provider; the head adds a new flag.
        base = {"system": {"--context"}, "system start": {"--reset", "--provider"}}
        head = {"system": {"--context"}, "system start": {"--reset", "--provider", "--skip-browser"}}
        code, out, summary = self.run_main(base, head)
        self.assertEqual(code, 0)
        warnings = [line for line in out.splitlines() if line.startswith("::warning")]
        self.assertEqual(len(warnings), 1)
        self.assertIn("mesheryctl system start --skip-browser", warnings[0])
        self.assertIn("file=docs/data/mesheryctlcommands/cmds.yml", warnings[0])
        self.assertIn("1 item(s) out of sync", summary)

    def test_counts_fixed_drift(self):
        base = {"system": {"--context"}, "system start": {"--reset", "--provider"}}
        head = {"system": {"--context"}, "system start": {"--reset"}}
        code, out, summary = self.run_main(base, head)
        self.assertEqual(code, 0)
        self.assertNotIn("::warning", out)
        self.assertIn("adds no drift", summary)
        self.assertIn("fixes 1 item(s)", summary)

    def test_silenced(self):
        code, out, _ = self.run_main({"system": set()}, {"system": {"--new"}}, {"PR_BODY": "docs-drift-ok"})
        self.assertEqual(code, 0)
        self.assertNotIn("::warning file=", out)
        self.assertIn("Silenced", out)

    def test_never_fails_when_pages_are_missing(self):
        code, out, _ = self.run_main({}, {"system": set()})
        self.assertEqual(code, 0)
        self.assertIn("Check skipped", out)

    def test_flag_added_to_an_undocumented_command(self):
        base = {"system": {"--context"}, "system stop": set()}
        head = {"system": {"--context"}, "system stop": {"--force"}}
        _, out, _ = self.run_main(base, head)
        self.assertIn("mesheryctl system stop --force", out)

    def test_documenting_a_command_without_its_old_flag_is_not_new_drift(self):
        pages = {"system": {"--context"}, "system stop": {"--old"}}
        head_cmds = json.loads(json.dumps(CMDS))
        head_cmds["system"]["subcommands"]["stop"] = {"name": "stop"}
        _, out, summary = self.run_main(pages, pages, head_cmds=head_cmds)
        self.assertNotIn("::warning", out)
        self.assertIn("fixes 1 item(s)", summary)

    def test_new_command_is_one_warning(self):
        _, out, _ = self.run_main({"system": {"--context"}}, {"system": {"--context"}, "system stop": {"--force", "--yes"}})
        warnings = [line for line in out.splitlines() if line.startswith("::warning")]
        self.assertEqual(len(warnings), 1, out)
        self.assertIn("`mesheryctl system stop` is not in", warnings[0])

    def test_always_exits_zero(self):
        bad_cmds = {"x": {"name": "x", "flags": ["--old"]}}
        for name, kwargs in (
            ("bad cmds.yml shape", {"head_cmds": bad_cmds}),
            ("summary not writable", {"summary_is_dir": True}),
        ):
            with self.subTest(name):
                code, out, _ = self.run_main({"system": set()}, {"system": {"--new"}}, **kwargs)
                self.assertEqual(code, 0)
                self.assertIn("Check skipped", out)
        with contextlib.redirect_stdout(io.StringIO()) as out:
            self.assertEqual(drift_check.main(["x"], {}), 0)
        self.assertIn("Check skipped", out.getvalue())

    def test_escapes_annotation_text(self):
        line = drift_check.annotate((drift_check.MISSING_FLAG, "a\nb", "--x%"))
        self.assertNotIn("\n", line)
        self.assertIn("%25", line)


if __name__ == "__main__":
    unittest.main()
