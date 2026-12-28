#!/usr/bin/env python3
"""Extract the pinned Registry snapshot for the retrieval benchmark (meshery/meshery#20995).

Reads Model, Component and Relationship definitions from a meshery/meshery checkout at the
pinned commit, picks one version per Model (config/selection.yaml), applies the exclusion
manifest (config/exclusions.yaml) and writes data/normalized/*.jsonl and data/snapshot.json,
plus the exclusion recheck details in the git-ignored data/raw/.

Usage: python3 tools/extract.py --src /path/to/meshery-checkout
Requires Python 3.9+, PyYAML and git. Makes no network calls.
"""
from __future__ import annotations

import argparse
import datetime as dt
import hashlib
import json
import os
import re
import subprocess
import sys
import unicodedata
from collections import Counter, defaultdict
from pathlib import Path, PurePosixPath

import yaml

TOOL_VERSION = "0.3.0"
ID_UNAVAILABLE = "not_available_in_source_snapshot"
REPO_URL = "https://github.com/meshery/meshery"
# SemVer 2.0.0 (semver.org) with an optional "v": no leading zeros in numbers and no empty identifiers.
_NUM = r"(?:0|[1-9][0-9]*)"
_PRE = r"(?:0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*)"
SEMVER_RE = re.compile(rf"v?({_NUM})\.({_NUM})\.({_NUM})"
                       rf"(?:-({_PRE}(?:\.{_PRE})*))?"
                       r"(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?")
BENCH_DIR = Path(__file__).resolve().parent.parent


def die(msg: str) -> None:
    print(f"ERROR: {msg}", file=sys.stderr)
    sys.exit(2)


def sha256_bytes(b: bytes) -> str:
    return hashlib.sha256(b).hexdigest()


def canon(o) -> str:
    return json.dumps(o, sort_keys=True, separators=(",", ":"), ensure_ascii=False)


def utc_now() -> str:
    return dt.datetime.now(dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def load_yaml(p: Path):
    """The parsed file and the sha256 of the bytes that were parsed."""
    raw = p.read_bytes()
    return yaml.safe_load(raw), sha256_bytes(raw)


def json_text(obj) -> str:
    return json.dumps(obj, indent=2, sort_keys=True, ensure_ascii=False) + "\n"


def jsonl_text(rows) -> str:
    return "".join(json.dumps(r, sort_keys=True, ensure_ascii=False) + "\n" for r in rows)


def publish(files: list) -> None:
    """Write every (path, text) to a temporary file of this run next to its path, then move them into place in
    order, so a failed write leaves the existing outputs untouched. Callers put snapshot.json last. Each move
    is a rename within the output's own directory; the moves together are not one transaction."""
    staged = []
    try:
        for path, text in files:
            path.parent.mkdir(parents=True, exist_ok=True)
            staged.append((path.with_name(f".{path.name}.{os.getpid()}.{os.urandom(4).hex()}.tmp"), path))
            staged[-1][0].write_text(text, encoding="utf-8")
        for tmp, path in staged:
            os.replace(tmp, path)
    finally:
        for tmp, _ in staged:
            tmp.unlink(missing_ok=True)


def git_env() -> dict:
    """The environment without the variables that point git at a repository (`git rev-parse --local-env-vars`).
    A hook or a parent git process sets them, and left in they make `git -C src` read another checkout."""
    local = subprocess.run(["git", "rev-parse", "--local-env-vars"], check=True, capture_output=True,
                           text=True).stdout.split()
    return {k: v for k, v in os.environ.items() if k not in local}


def git(src: Path, *args: str) -> str:
    try:  # paths are bytes to git; surrogateescape keeps any that are not UTF-8 usable as file names
        return subprocess.run(["git", "-C", str(src), *args], check=True, capture_output=True, encoding="utf-8",
                              errors="surrogateescape", env=git_env()).stdout
    except (subprocess.CalledProcessError, FileNotFoundError) as e:
        die(f"git {' '.join(args)} failed in {src}: {getattr(e, 'stderr', e)}")


def local_changes(src: Path) -> list:
    """`git status` lines for models/. It is read from disk, so untracked and ignored files count too."""
    return git(src, "status", "--porcelain", "--untracked-files=all", "--ignored", "--", "models/").splitlines()


class Checkout:
    """models/ of the checkout at its commit. The files to read come from the commit's tree, and each file's
    bytes must hash to the commit's object for that path when they are read: a file that differs at that
    moment stops the run, even if the checkout is back to the commit by the end."""

    def __init__(self, src: Path, commit: str):
        self.src, self.commit, self.blobs, self.model_dirs = src, commit, {}, set()
        self.algo = "sha1" if len(commit) == 40 else "sha256"  # the repository's object format
        self.children, self.model_jsons = defaultdict(list), defaultdict(list)
        for item in git(src, "ls-tree", "-r", "-z", commit, "--", "models/").split("\0"):
            if not item:
                continue
            meta, path = item.split("\t", 1)
            self.blobs[path] = meta.split()[2]
            parent, _, name = path.rpartition("/")
            self.children[parent].append(name)
            parts = path.split("/")
            if len(parts) > 2:
                self.model_dirs.add(parts[1])
            if len(parts) == 5 and parts[4] == "model.json":  # models/<model>/<version>/<source>/model.json
                self.model_jsons[parts[1]].append(path)

    def files(self, d: str, suffix: str = "") -> list:
        """The files directly in directory d whose names end with suffix, as paths relative to the checkout."""
        return [PurePosixPath(d, n) for n in sorted(self.children.get(d, [])) if n.endswith(suffix)]

    def read(self, path) -> bytes:
        try:
            raw = (self.src / path).read_bytes()
            same = hashlib.new(self.algo, b"blob %d\0" % len(raw) + raw).hexdigest() == self.blobs.get(str(path))
        except OSError:
            same = False
        if not same:
            die(f"{path} in {self.src} does not match commit {self.commit[:10]} (missing, changed while being "
                "read, or converted on checkout, e.g. line endings); nothing was written")
        return raw


# ---------------------------------------------------------------------------- versions
def parse_semver(text):
    """The whole value must be a valid version (optional "v", pre-release and build metadata), not just contain
    one. Build metadata does not count for precedence."""
    m = SEMVER_RE.fullmatch(text or "")
    return (int(m[1]), int(m[2]), int(m[3]), m[4]) if m else None


def version_key(sv):
    """Semver precedence: a release outranks its pre-releases; numeric identifiers sort as numbers."""
    pre = (1,) if sv[3] is None else (
        0, tuple((0, int(p), "") if p.isdigit() else (1, 0, p) for p in sv[3].split(".")))
    return (sv[0], sv[1], sv[2], pre)


def discover_versions(co: Checkout, model: str) -> list:
    """Every (model.version, directory) of a Model. The version comes from model.json; directory names are
    not trusted, and some Models name them after source files."""
    out = []
    for path in sorted(co.model_jsons.get(model, []), key=lambda p: p.split("/")):
        try:
            ver = (json.loads(co.read(path)).get("model") or {}).get("version", "")
        except json.JSONDecodeError:
            ver = ""
        out.append({"version": ver, "dir": path.rsplit("/", 1)[0], "semver": parse_semver(ver)})
    return out


def select_version(cands: list, include_prerelease: bool):
    parsed = [c for c in cands if c["semver"]]
    if not parsed:
        return None, None
    pool = [c for c in parsed if include_prerelease or not c["semver"][3]]
    best = max(pool, key=lambda c: (version_key(c["semver"]), c["version"])) if pool else None
    highest = max(parsed, key=lambda c: (version_key(c["semver"]), c["version"]))
    return best, highest


def list_defs(co: Checkout, d: str) -> list:
    """Every file in a definitions directory as (path, clean); clean = *.json with no control characters."""
    return [(f, f.name.endswith(".json") and not any(unicodedata.category(c).startswith("C") for c in f.name))
            for f in co.files(d)]


def read_def(co: Checkout, f: PurePosixPath, skipped: list):
    raw = co.read(f)
    try:
        return raw, json.loads(raw)
    except json.JSONDecodeError:
        skipped.append({"path": str(f), "reason": "not valid JSON"})
        return raw, None


# ---------------------------------------------------------------------------- relationships
def ep(e: dict) -> dict:
    return {"model": (e.get("model") or {}).get("name"), "kind": e.get("kind")}


def _ref_paths(value) -> list:
    return [ref for ref in (value or []) if isinstance(ref, list)]


def patch_refs(e: dict) -> tuple:
    """(mutatorRef, mutatedRef) in an entry's `patch`. Registry files put the mutator on either side."""
    p = e.get("patch") or {}
    return _ref_paths(p.get("mutatorRef")), _ref_paths(p.get("mutatedRef"))


def match_refs(e: dict) -> tuple:
    """(mutatorRef, mutatedRef) in an entry's binding `match` blocks (label-only `refs` carry neither)."""
    mu, md = [], []
    for block in (e.get("match") or {}).values():
        for item in block if isinstance(block, list) else [block]:
            if isinstance(item, dict):
                mu += _ref_paths(item.get("mutatorRef"))
                md += _ref_paths(item.get("mutatedRef"))
    return mu, md


def engine_match_pairs(e: dict) -> list:
    """The pairs the pinned engine forms inside one entry's binding `match` block
    (patchBindingMatchFieldsForSelector): items on one side pair with items on the other by index, a lone
    item pairs with every item opposite, and two longer lists stop at the shorter. Only an item with a
    mutatorRef pairs with one that has a mutatedRef."""
    m = e.get("match") or {}
    frm, to = m.get("from") or [], m.get("to") or []
    pairs = []
    for mine, other in ((frm, to), (to, frm)):
        if not mine or not other:
            continue
        n = min(len(mine), len(other)) if len(mine) > 1 and len(other) > 1 else max(len(mine), len(other))
        for i in range(n):
            a, b = mine[i if i < len(mine) else 0], other[i if i < len(other) else 0]
            if not isinstance(a, dict) or not isinstance(b, dict) or a.get("mutatorRef") is None \
                    or b.get("mutatedRef") is None:
                continue
            mu, md = len(_ref_paths(a["mutatorRef"])), len(_ref_paths(b["mutatedRef"]))
            pairs.append({"mismatch": bool(mu) and bool(md) and mu != md, "mutator_count": mu,
                          "mutated_count": md, "resolvable": bool(mu) and bool(md)})
    return pairs


def engine_patch_pair(fe: dict, te: dict) -> dict:
    """A from/to entry pair as the pinned engine reads its `patch` refs (resolveMutatorMutatedRefs): from's
    mutatorRef with to's mutatedRef when both are set, otherwise to's mutatorRef with from's mutatedRef.
    Counts and mismatch come from that one direction. A pair with neither direction reports all its refs and
    is not a mismatch."""
    fp, tp, refs = fe.get("patch"), te.get("patch"), None
    if isinstance(fp, dict) and isinstance(tp, dict):
        if fp.get("mutatorRef") is not None and tp.get("mutatedRef") is not None:
            refs = fp["mutatorRef"], tp["mutatedRef"]
        elif tp.get("mutatorRef") is not None and fp.get("mutatedRef") is not None:
            refs = tp["mutatorRef"], fp["mutatedRef"]
    if refs is None:
        (fmu, fmd), (tmu, tmd) = patch_refs(fe), patch_refs(te)
        return {"mismatch": False, "mutator_count": len(fmu + tmu), "mutated_count": len(fmd + tmd),
                "resolvable": False}
    mu, md = len(_ref_paths(refs[0])), len(_ref_paths(refs[1]))
    return {"mismatch": bool(mu) and bool(md) and mu != md, "mutator_count": mu, "mutated_count": md,
            "resolvable": bool(mu) and bool(md)}


def parse_relationship(r: dict) -> dict:
    """The parts of a Relationship the benchmark needs. The engine pairs mutatorRef[i] with mutatedRef[i]
    and drops extras (#24616), so counts are compared per from/to pair for `patch`, in the direction the
    engine takes, and per engine pair inside `match` blocks; one-sided patches are not mismatches."""
    selectors, mismatch = [], False
    for s in r.get("selectors") or []:
        allow = s.get("allow") or {}
        frm, to = allow.get("from") or [], allow.get("to") or []
        pairs = [engine_patch_pair(fe, te) for fe in frm for te in to]
        match_pairs = [p for e in frm + to for p in engine_match_pairs(e)]
        mismatch = mismatch or any(p["mismatch"] for p in pairs + match_pairs)
        selectors.append({
            "from": [ep(e) for e in frm],
            "to": [ep(e) for e in to],
            "mutator_refs": [".".join(map(str, x)) for e in frm + to
                             for x in patch_refs(e)[0] + match_refs(e)[0]],
            "mutated_refs": [".".join(map(str, x)) for e in frm + to
                             for x in patch_refs(e)[1] + match_refs(e)[1]],
            "pairs": pairs,
            "match_pairs": match_pairs,
        })
    return {
        "kind": r.get("kind"), "type": r.get("type"), "sub_type": r.get("subType"),
        "status": r.get("status"), "schema_version": r.get("schemaVersion"),
        "declared_model_version": ((r.get("model") or {}).get("model") or {}).get("version"),
        "selectors": selectors, "ref_count_mismatch": mismatch,
        "has_resolvable_pair": any(p["resolvable"] for s in selectors for p in s["pairs"]),
        "has_match": any(p["resolvable"] for s in selectors for p in s["match_pairs"]),
    }


def engine_cannot_pair(parsed: dict) -> bool:
    """True when the engine policy for this type (server/policies at the pinned commit) can never patch it.
    Edge non-binding and hierarchical parent/inventory need a `patch` mutatorRef on one side and a mutatedRef
    on the other; edge binding needs that or a `match` block in which an item with a mutatorRef pairs with
    one on the other side that has a mutatedRef. The engine can still identify a binding whose `match` refs
    all sit on one side, but it never patches one."""
    k, t, sub = ((parsed.get(x) or "").lower() for x in ("kind", "type", "sub_type"))
    if (k, t) == ("edge", "non-binding") or (k, t, sub) == ("hierarchical", "parent", "inventory"):
        return not parsed["has_resolvable_pair"]
    if (k, t) == ("edge", "binding"):
        return not parsed["has_resolvable_pair"] and not parsed["has_match"]
    return False


def match_fields(e: dict) -> dict:
    """An entry's `match` block without item IDs: the items of each side in order, with their kind and refs,
    and the label `refs`."""
    m = e.get("match") or {}

    def items(block):
        return [[it.get("kind"), _ref_paths(it.get("mutatorRef")), _ref_paths(it.get("mutatedRef"))]
                for it in (block if isinstance(block, list) else [block]) if isinstance(it, dict)]

    return {"from": items(m.get("from") or []), "to": items(m.get("to") or []), "refs": _ref_paths(m.get("refs"))}


def semantic_signature(rel: dict) -> str:
    """Fingerprint of the semantic fields, so one definition matches in a repo file and a server response: the
    host model, kind, type and subType, and for every allow and deny entry its model name, kind, refs, `match`
    block (each side's items with their kind and refs, and label refs) and match strategies. IDs, other model
    metadata and patchStrategy (which server/policies does not read) stay out. Match blocks, match strategies
    and deny entries count only when there are some, so a definition without them keeps its extractor 0.2.0
    signature."""
    def side(lst):
        rows = []
        for e in lst or []:
            row = ((e.get("model") or {}).get("name"), e.get("kind"),
                   canon(list(patch_refs(e))), canon(list(match_refs(e))))
            extra, match = {}, match_fields(e)
            if any(match.values()):
                extra["match"] = match
            if e.get("match_strategy_matrix"):
                extra["match_strategy_matrix"] = e["match_strategy_matrix"]
            rows.append(row + (canon(extra),) if extra else row)
        return sorted(rows, key=lambda t: tuple("" if v is None else v for v in t))  # a missing name sorts as ""

    sels = []
    for s in rel.get("selectors") or []:
        allow, deny = s.get("allow") or {}, s.get("deny") or {}
        sel = [side(allow.get("from")), side(allow.get("to"))]
        if deny.get("from") or deny.get("to"):  # an empty deny block denies nothing
            sel.append({"deny": [side(deny.get("from")), side(deny.get("to"))]})
        sels.append(sel)
    payload = {"host": (rel.get("model") or {}).get("name"), "kind": rel.get("kind"),
               "type": rel.get("type"), "subType": rel.get("subType"), "selectors": sorted(sels, key=canon)}
    return sha256_bytes(canon(payload).encode())[:16]


# ---------------------------------------------------------------------------- eligibility
def entry_match(e: dict, file: str, parsed: dict):
    """How a manifest entry matches a Relationship file: "file", "kind_pair" or None."""
    if file in (e.get("files") or []):
        return "file"
    if e.get("match") == "file_or_kind_pair" and any(
            f["kind"] == e["from_kind"] and t["kind"] == e["to_kind"]
            for s in parsed["selectors"] for f in s["from"] for t in s["to"]):
        return "kind_pair"
    return None


def match_exclusion(manifest: dict, host_model: str, file: str, parsed: dict):
    for e in manifest.get("entries", []):
        how = e.get("status", "active") == "active" and e["model"] == host_model and entry_match(e, file, parsed)
        if how:
            return {"id": e["id"], "matched_by": how, "issue_ref": e["issue_ref"],
                    "reason": " ".join(e["reason"].split()), "status": e["status"]}
    return None


def relationship_reasons(host, fname, clean, parsed, manifest, model_dirs, selected):
    """Why a Relationship cannot be an expected answer. Returns (exclusion or None, sorted reasons)."""
    reasons = [] if clean else [f"nonstandard_file_name:{fname!r}"]
    excl = match_exclusion(manifest, host, fname, parsed)
    if excl:
        reasons.append(f"excluded_known_broken:{excl['id']}")
    elif parsed["ref_count_mismatch"]:
        reasons.append("ref_count_mismatch_not_in_manifest")
    if (parsed["status"] or "enabled") != "enabled":
        reasons.append(f"status_not_enabled:{parsed['status']}")
    for s in parsed["selectors"]:
        for e in s["from"] + s["to"]:
            if e["kind"] in (None, "*") or e["model"] in (None, "*"):
                reasons.append("endpoint_wildcard")
            elif e["model"] not in model_dirs:
                reasons.append(f"endpoint_model_dir_missing_in_snapshot:{e['model']}")
            elif e["model"] not in selected:
                reasons.append(f"endpoint_model_not_extracted:{e['model']}")
    return excl, sorted(set(reasons))


def kind_reasons(selectors: list, kinds_by_model: dict, extracted: set) -> list:
    """An endpoint names an extracted Model but a kind that Model does not define (a Model with no
    components defines none)."""
    return sorted({f"endpoint_kind_not_in_model:{e['model']}.{e['kind']}"
                   for s in selectors for e in s["from"] + s["to"]
                   if e["model"] in extracted and e["kind"] not in (None, "*")
                   and e["kind"] not in kinds_by_model.get(e["model"], set())})


def recheck_exclusions(co: Checkout, manifest: dict) -> list:
    """Look at every manifest entry again, in every version in the checkout. Reports only: a person
    changes an entry's `status`, never this tool."""
    results = []
    for e in manifest.get("entries", []):
        found = []
        for c in discover_versions(co, e["model"]):
            for f in co.files(f"{c['dir']}/relationships", ".json"):
                _, doc = read_def(co, f, [])
                parsed = parse_relationship(doc) if doc is not None else None
                how = parsed and entry_match(e, f.name, parsed)
                if how:
                    counts = [(p["mutator_count"], p["mutated_count"])
                              for s in parsed["selectors"] for p in s["pairs"] + s["match_pairs"]]
                    found.append({"path": str(f), "matched_by": how,
                                  "ref_count_mismatch": parsed["ref_count_mismatch"],
                                  "ref_counts_mutator_mutated": counts})
        if e["model"] not in co.model_dirs:
            observed = "not_checked_model_not_in_checkout"
        elif not found:
            observed = "not_found_in_snapshot"
        else:
            observed = "still_mismatched" if any(x["ref_count_mismatch"] for x in found) else "counts_balanced"
        results.append({"id": e["id"], "model": e["model"], "relationship": e["relationship_name"],
                        "manifest_status": e["status"], "observed": observed, "found": found})
    return results


# ---------------------------------------------------------------------------- extract
def extract(src: Path, out: Path, config: Path, exclusions: Path, expect_commit=None) -> dict:
    (cfg, selection_sha), (manifest, manifest_sha) = load_yaml(config), load_yaml(exclusions)
    if not (src / "models").is_dir():
        die(f"{src}/models not found")
    commit = git(src, "rev-parse", "HEAD").strip()
    snap_path = out / "data/snapshot.json"
    prev = json.loads(snap_path.read_text(encoding="utf-8")) if snap_path.exists() else {}
    if expect_commit is not None and not re.fullmatch(r"[0-9a-f]{7,40}", expect_commit.lower()):
        die("--expect-commit needs 7 to 40 hex characters of the commit")
    if expect_commit and not commit.startswith(expect_commit.lower()):
        die(f"checkout is at {commit[:10]}, expected {expect_commit}")
    if expect_commit is None and prev.get("git_commit", commit) != commit:
        die(f"checkout is at {commit[:10]} but data/snapshot.json is pinned to {prev['git_commit'][:10]}; "
            f"re-pinning must be explicit: pass --expect-commit {commit[:10]}")
    status = local_changes(src)
    if status:
        die(f"{src} has local changes under models/ (e.g. {status[0][3:]}); "
            "extract from a clean checkout of the commit")
    # Parsed from %ci, whose format is stable; %cI prints UTC as "Z" in newer git and "+00:00" in older.
    commit_date = dt.datetime.strptime(git(src, "log", "-1", "--format=%ci", commit).strip(),
                                       "%Y-%m-%d %H:%M:%S %z").isoformat()
    co = Checkout(src, commit)
    model_dirs = co.model_dirs
    policy, selected = cfg["version_policy"], cfg["models"]
    now = utc_now()
    # Re-extracting the same pinned source with the same selection keeps the snapshot's identity. A new ID
    # carries the selection too, so two selections extracted at the same commit and second never share one.
    if prev.get("git_commit") == commit and prev.get("selection_config_sha256") == selection_sha:
        snapshot_id, extracted_at = prev["snapshot_id"], prev["extracted_at"]
    else:
        stamp = now.replace("-", "").replace(":", "")
        snapshot_id, extracted_at = f"meshery-{commit[:7]}-{selection_sha[:8]}-{stamp}", now

    chosen, model_rows, comp_rows, rel_rows, skipped, parsed_by_key = {}, [], [], [], [], {}
    for name in selected:
        cands = discover_versions(co, name)
        best, highest = select_version(cands, policy["include_prerelease"])
        if not best:
            die(f"no version of {name!r} under {src}/models fits the version policy")
        d = best["dir"]
        mj_bytes = co.read(f"{d}/model.json")
        m = json.loads(mj_bytes)
        chosen[name] = {"version": best["version"], "source_dir": best["dir"]}
        model_rows.append({
            "entity_type": "model", "entity_key": f"model:{name}@{best['version']}", "name": name,
            "display_name": m.get("displayName"), "model_version": best["version"],
            "category": (m.get("category") or {}).get("name"), "sub_category": m.get("subCategory"),
            "status": m.get("status"), "schema_version": m.get("schemaVersion"),
            "definition_version": m.get("version"), "source_dir": best["dir"],
            "source_path": f"{best['dir']}/model.json", "sha256": sha256_bytes(mj_bytes),
            "source_id": m.get("id"), "registry_id": None, "registry_id_status": ID_UNAVAILABLE,
            "version_selection": {
                "rule": policy["rule"], "include_prerelease": policy["include_prerelease"],
                "chosen": best["version"], "highest_including_prerelease": highest["version"],
                "differs_from_highest_including_prerelease": highest["version"] != best["version"],
                "versions_considered": sorted((c["version"] for c in cands), key=lambda v: (
                    version_key(parse_semver(v)) if parse_semver(v) else (-1,), v))},
        })

        for f, clean in list_defs(co, f"{d}/components"):
            raw, c = read_def(co, f, skipped)
            if c is None:
                continue
            comp = c.get("component") or {}
            schema = comp.get("schema")
            sch = schema if isinstance(schema, str) else canon(schema)
            kind, apiv = comp.get("kind"), comp.get("version")
            comp_rows.append({
                "entity_type": "component", "entity_key": f"component:{name}@{best['version']}:{apiv}/{kind}",
                "model": name, "model_version": best["version"], "kind": kind, "api_version": apiv,
                "display_name": c.get("displayName"), "description": c.get("description", ""),
                "schema_version": c.get("schemaVersion"), "definition_version": c.get("version"),
                "file": f.name, "file_name_clean": clean, "source_path": str(f),
                "sha256": sha256_bytes(raw),
                "schema_sha256": sha256_bytes(sch.encode()) if schema is not None else None,
                "schema_bytes": len(sch.encode()) if schema is not None else 0,
                "source_id": c.get("id"), "registry_id": None, "registry_id_status": ID_UNAVAILABLE})

        for f, clean in list_defs(co, f"{d}/relationships"):
            raw, r = read_def(co, f, skipped)
            if r is None:
                continue
            p = parse_relationship(r)
            key = f"relationship:{name}@{best['version']}:{f.stem}"
            parsed_by_key[key] = p
            excl, reasons = relationship_reasons(name, f.name, clean, p, manifest, model_dirs, selected)
            rel_rows.append({
                "entity_type": "relationship", "entity_key": key,
                "host_model": name, "model_version": best["version"], "kind": p["kind"], "type": p["type"],
                "sub_type": p["sub_type"], "status": p["status"], "schema_version": p["schema_version"],
                "declared_model_version": p["declared_model_version"], "file": f.name,
                "source_path": str(f), "sha256": sha256_bytes(raw),
                "file_name_clean": clean, "semantic_signature": semantic_signature(r),
                "selectors": [{k: s[k] for k in ("from", "to", "mutator_refs", "mutated_refs")}
                              for s in p["selectors"]],
                "ref_count_mismatch": p["ref_count_mismatch"], "exclusion": excl,
                "ineligible_reasons": reasons, "eligible_for_expected": not reasons,
                "source_id": r.get("id"), "registry_id": None, "registry_id_status": ID_UNAVAILABLE})

    kinds_by_model, extracted = defaultdict(set), set(selected)
    for c in comp_rows:
        kinds_by_model[c["model"]].add(c["kind"])
    for r in rel_rows:
        extra = kind_reasons(r["selectors"], kinds_by_model, extracted)
        if extra:
            r["ineligible_reasons"] = sorted(set(r["ineligible_reasons"] + extra))
            r["eligible_for_expected"] = False
    # Last, and only for definitions that pass every check above: the engine can never patch it.
    for r in rel_rows:
        if not r["ineligible_reasons"] and engine_cannot_pair(parsed_by_key[r["entity_key"]]):
            r["ineligible_reasons"] = ["no_mutator_mutated_pair"]
            r["eligible_for_expected"] = False
    for mrow in model_rows:
        mrow["counts"] = {"components": sum(1 for c in comp_rows if c["model"] == mrow["name"]),
                          "relationships": sum(1 for r in rel_rows if r["host_model"] == mrow["name"])}

    recheck = recheck_exclusions(co, manifest)
    # Each file was checked against the commit as it was read; the checkout must also still be at that commit,
    # with nothing new in models/.
    if git(src, "rev-parse", "HEAD").strip() != commit or local_changes(src):
        die(f"{src} changed while it was being read; nothing was written, run the extraction again")
    ineligible = [r for r in rel_rows if not r["eligible_for_expected"]]
    snapshot = {
        "snapshot_id": snapshot_id, "source": "meshery/meshery working tree, models/ directory",
        "repo": REPO_URL, "git_commit": commit, "commit_date": commit_date, "extracted_at": extracted_at,
        "exclusion_recheck_at": now, "tool_version": TOOL_VERSION, "version_policy": policy,
        "selected_models": chosen, "selection_config_sha256": selection_sha,
        "exclusion_manifest_sha256": manifest_sha,
        "exclusion_entries_matched": sorted({r["exclusion"]["id"] for r in rel_rows if r["exclusion"]}),
        "registry_ids": "Definition files carry the placeholder UUID 00000000-0000-0000-0000-000000000000; "
                        "real IDs exist only in a running Meshery server and are recorded separately by the "
                        "later live cross-check.",
        "counts": {"models": len(model_rows), "components": len(comp_rows), "relationships": len(rel_rows),
                   "relationships_eligible": len(rel_rows) - len(ineligible),
                   "relationships_excluded_by_manifest": sum(1 for r in rel_rows if r["exclusion"]),
                   "relationships_ineligible_by_reason": dict(sorted(Counter(
                       p for r in ineligible for p in {x.split(":")[0] for x in r["ineligible_reasons"]}).items()))},
        "model_directories_in_source_snapshot": len(model_dirs),
        "skipped_files": skipped,
        "nonstandard_file_names": [r["source_path"] for r in rel_rows + comp_rows if not r["file_name_clean"]],
    }
    publish([(out / "data/raw/exclusion_recheck.json", json_text(
                 {"checked_at": now, "git_commit": commit, "tool_version": TOOL_VERSION, "entries": recheck})),
             (out / "data/normalized/models.jsonl", jsonl_text(model_rows)),
             (out / "data/normalized/components.jsonl", jsonl_text(comp_rows)),
             (out / "data/normalized/relationships.jsonl", jsonl_text(rel_rows)),
             (snap_path, json_text(snapshot))])

    print(f"snapshot {snapshot_id}, commit {commit[:10]} ({commit_date})")
    for m in model_rows:
        print(f"  {m['name']:24s} {m['model_version']:10s} {m['counts']['components']:4d} components "
              f"{m['counts']['relationships']:4d} relationships")
    for e in recheck:
        print(f"  {e['id']} {e['model']:18s} {e['relationship']:28s} {e['observed']}")
    print(f"eligible relationships: {snapshot['counts']['relationships_eligible']}/{len(rel_rows)}")
    return snapshot


def main() -> None:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--src", required=True, help="meshery/meshery checkout at the pinned commit")
    ap.add_argument("--out", default=str(BENCH_DIR), help="benchmark directory (default: this one)")
    ap.add_argument("--config", help="selection config (default: <out>/config/selection.yaml)")
    ap.add_argument("--exclusions", help="exclusion manifest (default: <out>/config/exclusions.yaml)")
    ap.add_argument("--expect-commit", help="the checkout's commit, 7 to 40 hex characters; required to re-pin")
    a = ap.parse_args()
    out = Path(a.out).resolve()
    extract(Path(a.src).resolve(), out, Path(a.config or out / "config/selection.yaml"),
            Path(a.exclusions or out / "config/exclusions.yaml"), a.expect_commit)


if __name__ == "__main__":
    main()
