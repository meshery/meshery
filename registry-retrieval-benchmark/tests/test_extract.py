"""Tests for tools/extract.py. Run: python3 -m unittest discover -s registry-retrieval-benchmark/tests"""
import contextlib
import io
import json
import os
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parent.parent / "tools"))
import extract  # noqa: E402

MODEL = "models/demo/v1.0.0/v1.0.0"
# Variables that point git at a repository; fixture commands drop them so they can only touch the fixture.
GIT_REPO_VARS = subprocess.run(["git", "rev-parse", "--local-env-vars"], check=True, capture_output=True,
                               text=True).stdout.split()
PINNED_CHECKOUT = os.environ.get("MESHERY_PINNED_CHECKOUT")


def write(path: Path, obj) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(obj), encoding="utf-8")


def end(kind, model="demo", **patch):
    return {"kind": kind, "model": {"name": model}, "patch": patch}


def edge(frm, to):
    return {"kind": "edge", "type": "non-binding", "subType": "reference", "status": "enabled",
            "selectors": [{"allow": {"from": [frm], "to": [to]}}]}


def git(repo: Path, *args: str) -> str:
    cmd = ["git", "-C", str(repo), "-c", "user.name=t", "-c", "user.email=t@example.com",
           "-c", "commit.gpgsign=false", *args]
    env = {k: v for k, v in os.environ.items() if k not in GIT_REPO_VARS}
    return subprocess.run(cmd, check=True, capture_output=True, text=True, env=env).stdout.strip()


class VersionTests(unittest.TestCase):
    def test_parse_semver_takes_only_valid_versions(self):
        cases = {"v1.37.1": (1, 37, 1, None), "94.5.0": (94, 5, 0, None), "1.2.3+build.07": (1, 2, 3, None),
                 "v1.38.0-rc.1": (1, 38, 0, "rc.1"), "1.2.3-0a": (1, 2, 3, "0a"), "foo1.2.3bar": None,
                 "1.2": None, "": None, "01.2.3": None, "1.2.3-01": None, "1.2.3-rc..1": None,
                 "1.2.3-rc.": None, "1.2.3+": None, "\u0661.\u0662.\u0663": None,
                 "1.2.3+build+extra": None, "1.2.3\n": None}  # nothing may trail the version
        for text, want in cases.items():
            self.assertEqual(extract.parse_semver(text), want, text)

    def test_select_version_skips_prereleases_and_compares_numerically(self):
        versions = ["v1.9.0", "v1.10.0", "v1.10.1-rc.2", "v1.10.1-rc.10", "not-a-version"]
        cands = [{"version": v, "semver": extract.parse_semver(v)} for v in versions]
        best, highest = extract.select_version(cands, include_prerelease=False)
        self.assertEqual((best["version"], highest["version"]), ("v1.10.0", "v1.10.1-rc.10"))


class MatchPairTests(unittest.TestCase):
    """Binding `match` blocks are read the way the pinned engine pairs them."""

    @staticmethod
    def binding(match):
        return {"kind": "edge", "type": "binding", "selectors": [{"allow": {
            "from": [{"kind": "Service", "model": {"name": "demo"}, "match": match}],
            "to": [{"kind": "Deployment", "model": {"name": "demo"}}]}}]}

    def test_match_refs_are_compared_per_engine_pair(self):
        a, b, c = ["spec", "a"], ["spec", "b"], ["spec", "c"]
        cases = [  # (mutatorRef of each match.from item, mutatedRef of each match.to item, mismatch)
            ([[a], [a, b, c]], [[a, b], [a, b]], True),  # totals agree, but the pairs are 1:2 and 3:2
            ([[a, b]], [[a, b], [c, a]], False),  # a lone item pairs with every item opposite
            ([[a, b]], [[a, b], [c]], True),  # ... including a short one
        ]
        for mutators, mutateds, want in cases:
            match = {"from": [{"kind": "self", "mutatorRef": m} for m in mutators],
                     "to": [{"kind": "Secret", "mutatedRef": m} for m in mutateds]}
            self.assertEqual(extract.parse_relationship(self.binding(match))["ref_count_mismatch"], want, match)

    def test_match_without_usable_refs_cannot_be_paired(self):
        kinds_only = {"from": [{"kind": "self"}], "to": [{"kind": "Secret"}]}
        empty_ref = {"from": [{"kind": "self", "mutatorRef": []}], "to": [{"kind": "Secret", "mutatedRef": [["a"]]}]}
        for match in (kinds_only, empty_ref):
            parsed = extract.parse_relationship(self.binding(match))
            self.assertFalse(parsed["has_match"], match)
            self.assertTrue(extract.engine_cannot_pair(parsed), match)


class PatchPairTests(unittest.TestCase):
    """`patch` refs are paired in the one direction the pinned engine takes for each from/to pair."""

    def test_patch_refs_are_paired_in_the_engine_direction(self):
        a, b = ["spec", "a"], ["spec", "b"]
        cases = [  # (from patch, to patch, mismatch, (mutator count, mutated count), resolvable)
            ({"mutatorRef": [a]}, {"mutatorRef": [b], "mutatedRef": [a]}, False, (1, 1), True),  # from -> to first
            ({"mutatorRef": [a], "mutatedRef": [a, b]}, {"mutatedRef": [b]}, False, (1, 1), True),  # ditto
            ({"mutatorRef": [a], "mutatedRef": [a, b]}, {"mutatorRef": [b]}, True, (1, 2), True),  # else to -> from
            # from's mutatorRef is set, though empty, so the engine takes from -> to and patches nothing
            ({"mutatorRef": [], "mutatedRef": [a]}, {"mutatorRef": [a], "mutatedRef": [b]}, False, (0, 1), False),
            ({"mutatorRef": [a]}, {"mutatorRef": [b]}, False, (2, 0), False),  # neither direction: refs as found
            ({"mutatorRef": [a], "mutatedRef": [a, b]}, {}, False, (1, 2), False),  # an entry never pairs with itself
        ]
        for frm, to, mismatch, counts, resolvable in cases:
            parsed = extract.parse_relationship(edge(end("Service", **frm), end("Deployment", **to)))
            pair = parsed["selectors"][0]["pairs"][0]
            self.assertEqual((parsed["ref_count_mismatch"], (pair["mutator_count"], pair["mutated_count"]),
                              pair["resolvable"]), (mismatch, counts, resolvable), (frm, to))


class SignatureTests(unittest.TestCase):
    def test_signature_handles_missing_names_in_any_order(self):
        named, unnamed = end("Service"), {"kind": "Pod"}
        sigs = {extract.semantic_signature({"selectors": [{"allow": {"from": side, "to": [named]}}]})
                for side in ([named, unnamed], [unnamed, named])}
        self.assertEqual(len(sigs), 1)

    def test_signature_covers_deny_entries_and_binding_match_items(self):
        def binding(kind="PersistentVolumeClaim", swap=False, strategy=None, deny=None, item_id=None):
            own = {"id": item_id, "kind": "self", "mutatedRef": [["displayName"]]}
            other = {"id": item_id, "kind": kind, "mutatorRef": [["configuration", "spec", "storageClassName"]]}
            match = {"from": [other], "to": [own]} if swap else {"from": [own], "to": [other]}
            frm = dict(end("StorageClass"), patch=None, match=match, match_strategy_matrix=strategy)
            return {"kind": "edge", "type": "binding", "subType": "mount", "selectors": [
                {"allow": {"from": [frm], "to": [end("PersistentVolume")]}, "deny": deny or {"from": [], "to": []}}]}

        base = extract.semantic_signature(binding())
        variants = [binding(kind="Secret"), binding(swap=True), binding(strategy=[["equal", "not_null"]]),
                    binding(deny={"from": [end("StorageClass")], "to": [end("PersistentVolume")]})]
        self.assertEqual(len({base, *map(extract.semantic_signature, variants)}), 5)
        self.assertEqual(extract.semantic_signature(binding(item_id="00000000-0000-0000-0000-000000000001")), base)
        # Without match items, strategies or deny entries a definition keeps its extractor 0.2.0 signature.
        plain = edge(end("Service", mutatorRef=[["spec", "a"]]), end("Deployment", mutatedRef=[["spec", "a"]]))
        self.assertEqual(extract.semantic_signature(plain), "08e7a5c288a74f9a")


class ExtractTests(unittest.TestCase):
    """Extraction from a small git repository with one Relationship per eligibility outcome."""

    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.src, self.out = Path(tmp.name) / "meshery", Path(tmp.name) / "bench"
        write(self.src / MODEL / "model.json", {"model": {"version": "v1.0.0"}, "displayName": "Demo"})
        write(self.src / "models/demo/v1.1.0-rc.1/v1.0.0/model.json", {"model": {"version": "v1.1.0-rc.1"}})
        write(self.src / "models/bare/v1.0.0/v1.0.0/model.json", {"model": {"version": "v1.0.0"}})  # no components
        for kind in ("Service", "Deployment"):
            write(self.src / MODEL / f"components/{kind}.json",
                  {"component": {"kind": kind, "version": "v1", "schema": "{}"}, "displayName": kind})
        two, one = [["displayName"], ["configuration", "a"]], [["configuration", "spec", "b"]]
        rels = {
            "good.json": edge(end("Service", mutatorRef=one), end("Deployment", mutatedRef=one)),
            "known-broken.json": edge(end("Service", mutatorRef=two), end("Deployment", mutatedRef=one)),
            "mismatch.json": edge(end("Deployment", mutatorRef=two), end("Service", mutatedRef=one)),
            "elsewhere.json": edge(end("Service", mutatorRef=one), end("Pod", "ghost", mutatedRef=one)),
            "wrong-kind.json": edge(end("Service", mutatorRef=one), end("Ingress", mutatedRef=one)),
            "inert.json": edge(end("Service", mutatorRef=one), end("Deployment", mutatorRef=one)),
            "self-ref.json": edge(end("Deployment", mutatorRef=one), end("Deployment", mutatedRef=one)),
            "bare-kind.json": edge(end("Service", mutatorRef=one), end("Thing", "bare", mutatedRef=one)),
        }
        for name, doc in rels.items():
            write(self.src / MODEL / f"relationships/{name}", doc)
        git(self.src, "init", "-q")
        git(self.src, "add", "-A")
        git(self.src, "commit", "-qm", "fixture")
        self.selection = {"version_policy": {"rule": "highest-semver", "include_prerelease": False},
                          "models": ["demo", "bare"]}
        write(self.out / "config/selection.yaml", self.selection)
        write(self.out / "config/exclusions.yaml", {"entries": [{
            "id": "excl-001", "model": "demo", "relationship_name": "Service -> Deployment",
            "from_kind": "Service", "to_kind": "Deployment", "files": ["known-broken.json"], "match": "file",
            "issue_ref": "https://example.com/issue", "reason": "2 mutatorRef vs 1 mutatedRef", "status": "active"}, {
            "id": "excl-002", "model": "demo", "relationship_name": "Deployment -> Deployment",
            "from_kind": "Deployment", "to_kind": "Deployment", "files": [], "match": "file_or_kind_pair",
            "issue_ref": "https://example.com/issue", "reason": "matched by kind pair", "status": "active"}]})

    def run_extract(self, expect_commit=None):
        self.err = io.StringIO()
        with contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(self.err):
            return extract.extract(self.src, self.out, self.out / "config/selection.yaml",
                                   self.out / "config/exclusions.yaml", expect_commit)

    def assert_refused(self, message, expect_commit=None):
        with self.assertRaises(SystemExit):
            self.run_extract(expect_commit)
        self.assertIn(message, self.err.getvalue())

    def jsonl(self, name):
        lines = (self.out / "data/normalized" / name).read_text(encoding="utf-8").splitlines()
        return list(map(json.loads, lines))

    def rows(self):
        return {r["file"]: r for r in self.jsonl("relationships.jsonl")}

    def test_eligibility_reasons(self):
        snap = self.run_extract()
        reasons = {f: r["ineligible_reasons"] for f, r in self.rows().items()}
        self.assertEqual(reasons, {
            "good.json": [], "known-broken.json": ["excluded_known_broken:excl-001"],
            "mismatch.json": ["ref_count_mismatch_not_in_manifest"],
            "elsewhere.json": ["endpoint_model_dir_missing_in_snapshot:ghost"],
            "wrong-kind.json": ["endpoint_kind_not_in_model:demo.Ingress"], "inert.json": ["no_mutator_mutated_pair"],
            "self-ref.json": ["excluded_known_broken:excl-002"],
            "bare-kind.json": ["endpoint_kind_not_in_model:bare.Thing"]})
        self.assertEqual(self.rows()["self-ref.json"]["exclusion"]["matched_by"], "kind_pair")
        self.assertEqual(snap["counts"]["relationships_eligible"], 1)
        self.assertEqual(snap["exclusion_entries_matched"], ["excl-001", "excl-002"])
        self.assertEqual(snap["selected_models"]["demo"]["version"], "v1.0.0")
        models = {m["name"]: m for m in self.jsonl("models.jsonl")}
        self.assertEqual(models["demo"]["version_selection"]["highest_including_prerelease"], "v1.1.0-rc.1")

    def normalized(self):
        return {p.name: p.read_bytes() for p in sorted((self.out / "data/normalized").iterdir())}

    def test_rerun_keeps_snapshot_identity_and_output(self):
        with mock.patch.object(extract, "utc_now", side_effect=["2026-01-01T00:00:00Z", "2026-01-02T00:00:00Z"]):
            first = self.run_extract()
            before = self.normalized()
            second = self.run_extract()
        self.assertEqual(sorted(before), ["components.jsonl", "models.jsonl", "relationships.jsonl"])
        self.assertEqual(before, self.normalized())  # every normalized file, byte for byte
        self.assertEqual(second["exclusion_recheck_at"], "2026-01-02T00:00:00Z")
        del first["exclusion_recheck_at"], second["exclusion_recheck_at"]
        self.assertEqual(first, second)  # the rest of the snapshot, ID and extracted_at included

    def test_snapshot_id_changes_with_the_selection(self):
        with mock.patch.object(extract, "utc_now", return_value="2026-01-01T00:00:00Z"):
            first = self.run_extract()
            write(self.out / "config/selection.yaml", dict(self.selection, models=["demo"]))
            second = self.run_extract()
            again = self.run_extract()
        self.assertEqual(first["extracted_at"], second["extracted_at"])  # same commit, same second
        self.assertNotEqual(first["snapshot_id"], second["snapshot_id"])
        self.assertIn(f"-{second['selection_config_sha256'][:8]}-", second["snapshot_id"])
        self.assertEqual(again["snapshot_id"], second["snapshot_id"])  # unchanged selection keeps its ID

    def test_repin_needs_expect_commit(self):
        first = self.run_extract()
        write(self.src / "README.json", {})
        git(self.src, "add", "-A")
        git(self.src, "commit", "-qm", "next")
        self.assert_refused("re-pinning must be explicit")
        repinned = self.run_extract(git(self.src, "rev-parse", "HEAD")[:10])
        self.assertNotEqual(repinned["git_commit"], first["git_commit"])
        self.assertNotEqual(repinned["snapshot_id"], first["snapshot_id"])

    def test_expect_commit_must_be_a_hex_prefix(self):
        for bad in ("", "HEAD", "abc12"):
            self.assert_refused("--expect-commit needs 7 to 40 hex characters", bad)

    def test_dirty_models_directory_is_refused(self):
        git(self.src, "config", "status.showUntrackedFiles", "no")  # untracked files must count anyway
        (self.src / ".git/info").mkdir(exist_ok=True)
        (self.src / ".git/info/exclude").write_text("*.bak\n", encoding="utf-8")
        rels = self.src / MODEL / "relationships"
        good = (rels / "good.json").read_text(encoding="utf-8")
        for name, text in (("untracked.json", good), ("good.json.bak", good), ("good.json", good + "\n")):
            (rels / name).write_text(text, encoding="utf-8")
            self.assert_refused(f"(e.g. {MODEL}/relationships/{name})")
            git(self.src, "checkout", "--", ".")
            git(self.src, "clean", "-fdxq")
        self.run_extract()

    def test_failed_write_leaves_the_previous_outputs(self):
        with mock.patch.object(extract, "utc_now", side_effect=["2026-01-01T00:00:00Z", "2026-01-02T00:00:00Z"]):
            self.run_extract()
            before = {p: p.read_bytes() for p in (self.out / "data").rglob("*") if p.is_file()}
            write_text = Path.write_text

            def full_disk_at_relationships(path, *args, **kwargs):
                if "relationships.jsonl" in path.name:
                    raise OSError("No space left on device")
                return write_text(path, *args, **kwargs)

            with mock.patch.object(Path, "write_text", full_disk_at_relationships), self.assertRaises(OSError):
                self.run_extract()
        self.assertEqual(before, {p: p.read_bytes() for p in (self.out / "data").rglob("*") if p.is_file()})

    def test_each_run_stages_under_its_own_names(self):
        names, replace = [], os.replace

        def record(tmp, dst):
            names.append(Path(tmp).name)
            return replace(tmp, dst)

        with mock.patch.object(extract.os, "replace", record):
            self.run_extract()
            self.run_extract()
        self.assertEqual(len(set(names)), 10)  # five outputs per run, no name shared within or across runs

    def test_inherited_git_variables_are_ignored(self):
        other = self.src.parent / "other"  # a checkout the caller's environment points at, as in a git hook
        write(other / "keep.json", {})
        git(other, "init", "-q")
        git(other, "add", "-A")
        git(other, "commit", "-qm", "other")
        write(other / "uncommitted.json", {})
        before = git(other, "rev-parse", "HEAD"), git(other, "status", "--porcelain")
        env = {"GIT_DIR": str(other / ".git"), "GIT_WORK_TREE": str(other), "GIT_INDEX_FILE": str(other / ".git/index")}
        with mock.patch.dict(os.environ, env):
            git(self.src, "commit", "-qm", "second", "--allow-empty")
            snap = self.run_extract()
        self.assertEqual(snap["git_commit"], git(self.src, "rev-parse", "HEAD"))
        self.assertEqual((git(other, "rev-parse", "HEAD"), git(other, "status", "--porcelain")), before)

    def assert_refused_mid_run(self, change):
        """Apply `change` to the checkout while the extractor is reading it: the run must stop before writing."""
        recheck = extract.recheck_exclusions

        def change_then_recheck(co, manifest):
            change()
            return recheck(co, manifest)

        with mock.patch.object(extract, "recheck_exclusions", change_then_recheck):
            self.assert_refused("changed while it was being read")
        self.assertFalse((self.out / "data").exists())

    def assert_refused_when_read(self, change):
        """Apply `change` to relationships/good.json as the extractor reads it and undo it right after, so the
        checkout is back to the commit by the end: the run must still stop before writing."""
        good = self.src / MODEL / "relationships/good.json"
        original, read_def = good.read_bytes(), extract.read_def

        def change_while_read(co, f, skipped):
            if f.name != good.name:
                return read_def(co, f, skipped)
            change(good)
            try:
                return read_def(co, f, skipped)
            finally:
                good.write_bytes(original)

        with mock.patch.object(extract, "read_def", change_while_read):
            self.assert_refused(f"{MODEL}/relationships/good.json in {self.src} does not match commit")
        self.assertFalse((self.out / "data").exists())

    def test_file_edited_and_restored_during_extraction_is_refused(self):
        self.assert_refused_when_read(lambda f: f.write_bytes(f.read_bytes().replace(b"Deployment", b"Service")))

    def test_file_removed_and_restored_during_extraction_is_refused(self):
        self.assert_refused_when_read(Path.unlink)

    def test_new_file_during_extraction_is_refused(self):
        self.assert_refused_mid_run(lambda: write(self.src / MODEL / "relationships/late.json", {}))

    def test_head_moving_during_extraction_is_refused(self):
        def commit_more():  # the checkout ends up clean, but on another commit
            write(self.src / MODEL / "relationships/late.json", {})
            git(self.src, "add", "-A")
            git(self.src, "commit", "-qm", "moved on")

        self.assert_refused_mid_run(commit_more)


@unittest.skipUnless(PINNED_CHECKOUT, "set MESHERY_PINNED_CHECKOUT to a clean meshery checkout at the pinned commit")
class PinnedCheckoutTests(unittest.TestCase):
    """The committed data, rebuilt from the pinned checkout: normalized files byte for byte, the snapshot apart
    from its recheck time."""

    def test_reproduces_the_committed_data(self):
        bench = extract.BENCH_DIR
        with tempfile.TemporaryDirectory() as tmp:
            out = Path(tmp)
            shutil.copytree(bench / "config", out / "config")
            (out / "data").mkdir()
            shutil.copy(bench / "data/snapshot.json", out / "data/snapshot.json")
            with contextlib.redirect_stdout(io.StringIO()):
                extract.extract(Path(PINNED_CHECKOUT), out, out / "config/selection.yaml",
                                out / "config/exclusions.yaml")
            for name in ("models.jsonl", "components.jsonl", "relationships.jsonl"):
                self.assertEqual((out / "data/normalized" / name).read_bytes(),
                                 (bench / "data/normalized" / name).read_bytes(), name)
            new, old = (json.loads((d / "data/snapshot.json").read_text(encoding="utf-8")) for d in (out, bench))
        del new["exclusion_recheck_at"], old["exclusion_recheck_at"]
        self.assertEqual(new, old)


if __name__ == "__main__":
    unittest.main()
