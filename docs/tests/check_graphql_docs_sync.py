#!/usr/bin/env python3
"""Verify parity between server/internal/graphql/schema/schema.graphql and
docs/content/en/reference/graphql-apis.md.

Closes issue #21171 by failing CI whenever a schema change leaves the GraphQL
API reference page out of date.
"""

from __future__ import annotations

from dataclasses import dataclass
from pathlib import Path
import re
import sys

BUILTIN_SCALARS = {"Boolean", "Float", "ID", "Int", "String"}


@dataclass
class GraphQLSchema:
    scalars: set[str]
    enums: dict[str, set[str]]
    objects: dict[str, dict[str, str]]
    inputs: dict[str, dict[str, str]]
    queries: dict[str, tuple[str, dict[str, str]]]
    mutations: dict[str, tuple[str, dict[str, str]]]


def _strip_directive(type_expr: str) -> str:
    return re.sub(r"\s*@[A-Za-z0-9_]+(?:\([^)]*\))?.*$", "", type_expr).strip()


def _parse_args(arg_blob: str) -> dict[str, str]:
    args: dict[str, str] = {}
    if not arg_blob:
        return args
    for raw in arg_blob.splitlines():
        line = raw.split("#", 1)[0].strip().rstrip(",")
        if not line:
            continue
        for part in re.findall(r"([A-Za-z0-9_]+)\s*:\s*([^\s,]+)", line):
            args[part[0]] = part[1]
    return args


def _parse_operations(body: str) -> dict[str, tuple[str, dict[str, str]]]:
    ops: dict[str, tuple[str, dict[str, str]]] = {}
    lines = [l.split("#", 1)[0].strip() for l in body.splitlines()]
    joined = "\n".join(l for l in lines if l)
    pattern = re.compile(
        r"([A-Za-z0-9_]+)\s*(?:\(([^)]*)\))?\s*:\s*([^\n]+)",
        re.MULTILINE,
    )
    return_pattern = re.compile(
        r"(\[?[A-Za-z0-9_]+!?\]?!?)(?:\s*@[A-Za-z0-9_]+(?:\([^)]*\))?)*"
    )
    for m in pattern.finditer(joined):
        name, arg_blob, ret_text = m.group(1), m.group(2) or "", m.group(3).strip()
        ret = return_pattern.fullmatch(ret_text)
        if not ret:
            raise ValueError(
                "Unsupported operation definition the docs parity check cannot parse: "
                f"{name!r} -> {ret_text!r}"
            )
        ops[name] = (ret.group(1), _parse_args(arg_blob))
    return ops


def _parse_fields(body: str) -> dict[str, str]:
    fields: dict[str, str] = {}
    for raw in body.splitlines():
        line = raw.split("#", 1)[0].strip().rstrip(",")
        if not line:
            continue
        m = re.match(r"^([A-Za-z0-9_]+)\s*:\s*(.+)$", line)
        if not m:
            raise ValueError(
                f"Unsupported field definition the docs parity check cannot parse: {line!r}"
            )
        fields[m.group(1)] = _strip_directive(m.group(2))
    return fields


def parse_schema(schema_text: str) -> GraphQLSchema:
    scalars: set[str] = set()
    enums: dict[str, set[str]] = {}
    objects: dict[str, dict[str, str]] = {}
    inputs: dict[str, dict[str, str]] = {}
    queries: dict[str, tuple[str, dict[str, str]]] = {}
    mutations: dict[str, tuple[str, dict[str, str]]] = {}

    uncommented = "\n".join(
        l for l in schema_text.splitlines() if not l.lstrip().startswith("#")
    )
    for sm in re.finditer(r"^\s*scalar\s+([A-Za-z0-9_]+)", uncommented, re.M):
        scalars.add(sm.group(1))

    unsupported = re.search(r"^\s*(interface|union|extend)\b", uncommented, re.M)
    if unsupported:
        raise ValueError(
            f"Unsupported GraphQL definition '{unsupported.group(1)}' - "
            "extend the docs parity check before adding it to the schema"
        )

    block_re = re.compile(
        r"^\s*(type|input|enum)\s+([A-Za-z0-9_]+)\s*\{([^}]*)\}",
        re.M | re.S,
    )
    for m in block_re.finditer(uncommented):
        kind, name, body = m.group(1), m.group(2), m.group(3)
        if kind == "enum":
            vals = set()
            for raw in body.splitlines():
                val = raw.split("#", 1)[0].strip().rstrip(",")
                if val:
                    vals.add(val)
            enums[name] = vals
        elif kind == "input":
            inputs[name] = _parse_fields(body)
        elif name == "Query":
            queries = _parse_operations(body)
        elif name == "Mutation":
            mutations = _parse_operations(body)
        else:
            objects[name] = _parse_fields(body)

    parsed_types = set(objects) | set(inputs) | set(enums) | {"Query", "Mutation"}
    declared_re = re.compile(r"^\s*(type|input|enum)\s+([A-Za-z0-9_]+)", re.M)
    for dm in declared_re.finditer(uncommented):
        if dm.group(2) not in parsed_types:
            raise ValueError(
                f"Unsupported GraphQL {dm.group(1)} declaration '{dm.group(2)}' - "
                "extend the docs parity check before adding it to the schema"
            )

    return GraphQLSchema(scalars, enums, objects, inputs, queries, mutations)


def _split_top_sections(doc_text: str) -> dict[str, str]:
    sections: dict[str, str] = {}
    matches = list(re.finditer(r"^##\s+(.+)$", doc_text, re.M))
    for i, m in enumerate(matches):
        start = m.end()
        end = matches[i + 1].start() if i + 1 < len(matches) else len(doc_text)
        sections[m.group(1).strip()] = doc_text[start:end]
    return sections


def _split_h3_sections(section_text: str) -> dict[str, str]:
    subs: dict[str, str] = {}
    matches = list(re.finditer(r"^###\s+`([^`]+)`\s*$", section_text, re.M))
    for i, m in enumerate(matches):
        start = m.end()
        end = matches[i + 1].start() if i + 1 < len(matches) else len(section_text)
        subs[m.group(1).strip()] = section_text[start:end]
    return subs


def _parse_table_rows(text: str) -> dict[str, str | None]:
    """Parse markdown table rows of shape '| <a ...></a>`name` | [`Type`](#ref) | ... |'
    or enum rows '| <a ...></a>`VALUE` | ... |'.
    """
    rows: dict[str, str | None] = {}
    for line in text.splitlines():
        if not line.lstrip().startswith("|"):
            continue
        cols = [c.strip() for c in line.strip().strip("|").split("|")]
        if not cols:
            continue
        nm = re.search(r"`([^`]+)`", cols[0])
        if not nm:
            continue
        key = nm.group(1)
        val_type: str | None = None
        if len(cols) >= 2:
            tm = re.search(r"\[`([^`]+)`\]", cols[1])
            if tm:
                val_type = tm.group(1)
        rows[key] = val_type
    return rows


def _compare_field_map(
    label: str,
    expected: dict[str, str],
    actual: dict[str, str | None],
    errors: list[str],
) -> None:
    for fname, ftype in sorted(expected.items()):
        if fname not in actual:
            errors.append(f"{label}: missing field `{fname}` (`{ftype}`)")
        elif actual[fname] != ftype:
            errors.append(
                f"{label}.{fname}: documented type `{actual[fname]}` != schema `{ftype}`"
            )
    for extra in sorted(set(actual) - set(expected)):
        errors.append(f"{label}: stale field `{extra}` not present in schema")


def check_sync(schema_text: str, doc_text: str) -> list[str]:
    schema = parse_schema(schema_text)
    sections = _split_top_sections(doc_text)
    errors: list[str] = []

    # 1. Queries
    q_subs = _split_h3_sections(sections.get("`Query` type", ""))
    expected_queries = {f"Query.{k}": v for k, v in schema.queries.items()}
    for qname, (ret_type, args) in sorted(expected_queries.items()):
        if qname not in q_subs:
            errors.append(f"Queries: missing section `### `{qname}``")
            continue
        body = q_subs[qname]
        rm = re.search(r"\*\*Returns\*\*\s+\[`([^`]+)`\]", body)
        if not rm or rm.group(1) != ret_type:
            doc_ret = rm.group(1) if rm else "<missing>"
            errors.append(f"{qname}: documented return `{doc_ret}` != schema `{ret_type}`")
        _compare_field_map(qname, args, _parse_table_rows(body), errors)
    for extra in sorted(set(q_subs) - set(expected_queries)):
        errors.append(f"Queries: stale section `{extra}` not present in schema")

    # 2. Mutations (their arguments document their single input type inline)
    m_subs = _split_h3_sections(sections.get("`Mutation` type", ""))
    expected_mutations = {f"Mutation.{k}": v for k, v in schema.mutations.items()}
    mutation_input_types: set[str] = set()
    for mname, (ret_type, args) in sorted(expected_mutations.items()):
        if mname not in m_subs:
            errors.append(f"Mutations: missing section `### `{mname}``")
            continue
        body = m_subs[mname]
        rm = re.search(r"\*\*Returns\*\*\s+\[`([^`]+)`\]", body)
        if not rm or rm.group(1) != ret_type:
            doc_ret = rm.group(1) if rm else "<missing>"
            errors.append(f"{mname}: documented return `{doc_ret}` != schema `{ret_type}`")
        im = re.search(r"\*\*Input type:\*\*\s+`([^`]+)`", body)
        input_ref = args.get("input", "")
        if not im or im.group(1) != input_ref:
            doc_in = im.group(1) if im else "<missing>"
            errors.append(f"{mname}: documented input type `{doc_in}` != schema `{input_ref}`")
        elif input_ref.rstrip("!") in schema.inputs:
            input_type = input_ref.rstrip("!")
            mutation_input_types.add(input_type)
            _compare_field_map(
                f"{mname} ({input_type})",
                schema.inputs[input_type],
                _parse_table_rows(body),
                errors,
            )
    for extra in sorted(set(m_subs) - set(expected_mutations)):
        errors.append(f"Mutations: stale section `{extra}` not present in schema")

    # 3. Object types
    obj_subs = _split_h3_sections(sections.get("Object types", ""))
    for tname, fields in sorted(schema.objects.items()):
        if tname not in obj_subs:
            errors.append(f"Object types: missing section `### `{tname}``")
            continue
        _compare_field_map(tname, fields, _parse_table_rows(obj_subs[tname]), errors)
    for extra in sorted(set(obj_subs) - set(schema.objects)):
        errors.append(f"Object types: stale section `{extra}` not present in schema")

    # 4. Enumeration types
    enum_subs = _split_h3_sections(sections.get("Enumeration types", ""))
    for ename, vals in sorted(schema.enums.items()):
        if ename not in enum_subs:
            errors.append(f"Enumeration types: missing section `### `{ename}``")
            continue
        doc_vals = set(_parse_table_rows(enum_subs[ename]).keys())
        for missing in sorted(vals - doc_vals):
            errors.append(f"Enum {ename}: missing value `{missing}`")
        for extra in sorted(doc_vals - vals):
            errors.append(f"Enum {ename}: stale value `{extra}` not present in schema")
    for extra in sorted(set(enum_subs) - set(schema.enums)):
        errors.append(f"Enumeration types: stale section `{extra}` not present in schema")

    # 5. Scalar types (custom scalars in schema + built-in GraphQL scalars)
    scalar_subs = _split_h3_sections(sections.get("Scalar types", ""))
    for sname in sorted(schema.scalars):
        if sname not in scalar_subs:
            errors.append(f"Scalar types: missing section `### `{sname}``")
    allowed_scalars = schema.scalars | BUILTIN_SCALARS
    for extra in sorted(set(scalar_subs) - allowed_scalars):
        errors.append(f"Scalar types: stale section `{extra}` not present in schema")

    # 6. General-use Input types (mutation-only inputs are verified inline above)
    input_subs = _split_h3_sections(sections.get("Input types", ""))
    expected_inputs = {
        k: v for k, v in schema.inputs.items() if k not in mutation_input_types
    }
    for iname, fields in sorted(expected_inputs.items()):
        if iname not in input_subs:
            errors.append(f"Input types: missing section `### `{iname}``")
            continue
        _compare_field_map(iname, fields, _parse_table_rows(input_subs[iname]), errors)
    for extra in sorted(set(input_subs) - set(expected_inputs)):
        errors.append(f"Input types: stale section `{extra}` not present in schema")

    return errors


def get_repo_root() -> Path:
    cur = Path(__file__).resolve()
    while cur != cur.parent:
        if (cur / "docs").is_dir() and (cur / "server").is_dir():
            return cur
        cur = cur.parent
    raise RuntimeError("Could not locate repository root")


def main() -> int:
    root = get_repo_root()
    schema_path = root / "server" / "internal" / "graphql" / "schema" / "schema.graphql"
    doc_path = root / "docs" / "content" / "en" / "reference" / "graphql-apis.md"

    errors = check_sync(
        schema_path.read_text(encoding="utf-8"),
        doc_path.read_text(encoding="utf-8"),
    )
    if errors:
        print(
            f"GraphQL schema/docs drift detected ({len(errors)} issue(s)):\n"
            + "\n".join(f"  - {e}" for e in errors),
            file=sys.stderr,
        )
        return 1

    print(
        "OK: docs/content/en/reference/graphql-apis.md matches "
        "server/internal/graphql/schema/schema.graphql"
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
