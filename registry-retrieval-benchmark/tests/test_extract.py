"""Tests for tools/extract.py. Run: python3 -m unittest discover -s registry-retrieval-benchmark/tests"""
import contextlib
import io
import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent.parent / "tools"))
import extract  # noqa: E402

MODEL = "models/demo/v1.0.0/v1.0.0"


def write(path: Path, obj) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(obj), encoding="utf-8")


def end(kind, model="demo", **patch):
    return {"kind": kind, "model": {"name": model}, "patch": patch}


def edge(frm, to):
    return {"kind": "edge", "type": "non-binding", "subType": "reference", "status": "enabled",
            "selectors": [{"allow": {"from": [frm], "to": [to]}}]}


def git(repo: Path, *args: str) -> str:
    cmd = ["git", "-C", str(repo), "-c", "user.name=t", "-c", "user.email=t@example.com", *args]
    return subprocess.run(cmd, check=True, capture_output=True, text=True).stdout.strip()


def quiet(fn, *args, **kwargs):
    with contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
        return fn(*args, **kwargs)


class VersionTests(unittest.TestCase):
    def test_parse_semver_needs_the_whole_value(self):
        cases = {"v1.37.1": (1, 37, 1, None), "94.5.0": (94, 5, 0, None), "1.2.3+build.7": (1, 2, 3, None),
                 "v1.38.0-rc.1": (1, 38, 0, "rc.1"), "foo1.2.3bar": None, "1.2": None, "": None}
        for text, want in cases.items():
            self.assertEqual(extract.parse_semver(text), want, text)

    def test_select_version_skips_prereleases_and_compares_numerically(self):
        versions = ["v1.9.0", "v1.10.0", "v1.10.1-rc.2", "v1.10.1-rc.10", "not-a-version"]
        cands = [{"version": v, "semver": extract.parse_semver(v)} for v in versions]
        best, highest = extract.select_version(cands, include_prerelease=False)
        self.assertEqual((best["version"], highest["version"]), ("v1.10.0", "v1.10.1-rc.10"))


class ExtractTests(unittest.TestCase):
    """Extraction from a small git repository: one Model, one Relationship per eligibility outcome."""

    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.src, self.out = Path(tmp.name) / "meshery", Path(tmp.name) / "bench"
        write(self.src / MODEL / "model.json", {"model": {"version": "v1.0.0"}, "displayName": "Demo"})
        write(self.src / "models/demo/v1.1.0-rc.1/v1.0.0/model.json", {"model": {"version": "v1.1.0-rc.1"}})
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
        }
        for name, doc in rels.items():
            write(self.src / MODEL / f"relationships/{name}", doc)
        git(self.src, "init", "-q")
        git(self.src, "add", "-A")
        git(self.src, "commit", "-qm", "fixture")
        write(self.out / "config/selection.yaml",
              {"version_policy": {"rule": "highest-semver", "include_prerelease": False}, "models": ["demo"]})
        write(self.out / "config/exclusions.yaml", {"entries": [{
            "id": "excl-001", "model": "demo", "relationship_name": "Service -> Deployment",
            "from_kind": "Service", "to_kind": "Deployment", "files": ["known-broken.json"], "match": "file",
            "issue_ref": "https://example.com/issue", "reason": "2 mutatorRef vs 1 mutatedRef", "status": "active"}, {
            "id": "excl-002", "model": "demo", "relationship_name": "Deployment -> Deployment",
            "from_kind": "Deployment", "to_kind": "Deployment", "files": [], "match": "file_or_kind_pair",
            "issue_ref": "https://example.com/issue", "reason": "matched by kind pair", "status": "active"}]})

    def run_extract(self, expect_commit=None):
        return quiet(extract.extract, self.src, self.out, self.out / "config/selection.yaml",
                     self.out / "config/exclusions.yaml", expect_commit)

    def rows(self):
        lines = (self.out / "data/normalized/relationships.jsonl").read_text(encoding="utf-8").splitlines()
        return {r["file"]: r for r in map(json.loads, lines)}

    def test_eligibility_reasons(self):
        snap = self.run_extract()
        reasons = {f: r["ineligible_reasons"] for f, r in self.rows().items()}
        self.assertEqual(reasons, {
            "good.json": [], "known-broken.json": ["excluded_known_broken:excl-001"],
            "mismatch.json": ["ref_count_mismatch_not_in_manifest"],
            "elsewhere.json": ["endpoint_model_dir_missing_in_snapshot:ghost"],
            "wrong-kind.json": ["endpoint_kind_not_in_model:demo.Ingress"], "inert.json": ["no_mutator_mutated_pair"],
            "self-ref.json": ["excluded_known_broken:excl-002"]})
        self.assertEqual(self.rows()["self-ref.json"]["exclusion"]["matched_by"], "kind_pair")
        self.assertEqual(snap["counts"]["relationships_eligible"], 1)
        self.assertEqual(snap["exclusion_entries_matched"], ["excl-001", "excl-002"])
        self.assertEqual(snap["selected_models"]["demo"]["version"], "v1.0.0")
        model = json.loads((self.out / "data/normalized/models.jsonl").read_text(encoding="utf-8"))
        self.assertEqual(model["version_selection"]["highest_including_prerelease"], "v1.1.0-rc.1")

    def test_rerun_keeps_snapshot_identity_and_output(self):
        first = self.run_extract()
        before = (self.out / "data/normalized/relationships.jsonl").read_bytes()
        second = self.run_extract()
        self.assertEqual((first["snapshot_id"], first["extracted_at"]), (second["snapshot_id"], second["extracted_at"]))
        self.assertEqual(before, (self.out / "data/normalized/relationships.jsonl").read_bytes())

    def test_repin_needs_expect_commit(self):
        first = self.run_extract()
        write(self.src / "README.json", {})
        git(self.src, "add", "-A")
        git(self.src, "commit", "-qm", "next")
        with self.assertRaises(SystemExit):
            self.run_extract()
        repinned = self.run_extract(git(self.src, "rev-parse", "HEAD")[:10])
        self.assertNotEqual(repinned["git_commit"], first["git_commit"])
        self.assertNotEqual(repinned["snapshot_id"], first["snapshot_id"])

    def test_expect_commit_must_be_a_hex_prefix(self):
        for bad in ("", "HEAD", "abc12"):
            with self.assertRaises(SystemExit, msg=bad):
                self.run_extract(bad)

    def test_dirty_models_directory_is_refused(self):
        write(self.src / MODEL / "relationships/untracked.json", {})
        with self.assertRaises(SystemExit):
            self.run_extract()


if __name__ == "__main__":
    unittest.main()
