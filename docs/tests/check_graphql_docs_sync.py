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

_TYPE_REF = r"\[?[A-Za-z0-9_]+!?\]?!?"
_DIRECTIVES = r"(?:\s*@[A-Za-z0-9_]+(?:\([^)]*\))?)*"
_FIELD_TYPE_RE = re.compile(rf"({_TYPE_REF}){_DIRECTIVES}")
_ARG_RE = re.compile(rf"([A-Za-z0-9_]+)\s*:\s*({_TYPE_REF}){_DIRECTIVES}")
_SCALAR_DECL_RE = re.compile(r"^\s*scalar\b")
_SCALAR_LINE_RE = re.compile(rf"\s*scalar\s+([A-Za-z0-9_]+){_DIRECTIVES}\s*")


@dataclass
class GraphQLSchema:
    scalars: set[str]
    enums: dict[str, set[str]]
    objects: dict[str, dict[str, str]]
    inputs: dict[str, dict[str, str]]
    queries: dict[str, tuple[str, dict[str, str]]]
    mutations: dict[str, tuple[str, dict[str, str]]]


def _strip_directive(type_expr: str) -> str:
    m = _FIELD_TYPE_RE.fullmatch(type_expr.strip())
    if not m:
        raise ValueError(
            "Unsupported field type the docs parity check cannot parse: "
            f"{type_expr!r}"
        )
    return m.group(1)


def _parse_args(arg_blob: str) -> dict[str, str]:
    args: dict[str, str] = {}
    if not arg_blob:
        return args
    for raw in arg_blob.splitlines():
        line = raw.strip().rstrip(",")
        if not line:
            continue
        if "=" in line:
            raise ValueError(
                "Unsupported GraphQL argument default the docs parity check "
                f"cannot parse: {line!r}"
            )
        pos = 0
        while pos < len(line):
            m = _ARG_RE.match(line, pos)
            if not m:
                raise ValueError(
                    "Unsupported GraphQL argument the docs parity check cannot "
                    f"parse: {line!r}"
                )
            args[m.group(1)] = m.group(2)
            pos = m.end()
            sep = re.match(r"\s*,\s*", line[pos:])
            if sep:
                pos += sep.end()
            elif line[pos:].strip():
                raise ValueError(
                    "Unsupported GraphQL argument the docs parity check cannot "
                    f"parse: {line!r}"
                )
            else:
                break
    return args


def _parse_operations(body: str) -> dict[str, tuple[str, dict[str, str]]]:
    ops: dict[str, tuple[str, dict[str, str]]] = {}
    lines = [line.strip() for line in body.splitlines()]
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
        line = raw.strip().rstrip(",")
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

    # Match block strings before ordinary strings so delimiters and comments
    # inside either form stay hidden. Within a block, \""" is literal text.
    uncommented = re.sub(
        r'("""(?:\\"""|[\s\S])*?"""|"(?:\\.|[^"\\\n])*")|#[^\n]*',
        lambda m: '""' if m.group(1) else "",
        "\n".join(schema_text.splitlines()),
    )
    # Remove descriptions before names so the field and enum parsers don't
    # treat them as entries. Keep string markers in directives and defaults.
    uncommented = re.sub(r'""(?=\s*[_A-Za-z])', " ", uncommented)
    for line in uncommented.splitlines():
        if not _SCALAR_DECL_RE.match(line):
            continue
        sm = _SCALAR_LINE_RE.fullmatch(line)
        if not sm:
            raise ValueError(
                "Unsupported GraphQL scalar declaration the docs parity check "
                f"cannot parse: {line.strip()!r}"
            )
        scalars.add(sm.group(1))

    unsupported = re.search(r"^\s*(interface|union|extend)\b", uncommented, re.M)
    if unsupported:
        raise ValueError(
            f"Unsupported GraphQL definition '{unsupported.group(1)}' - "
            "extend the docs parity check before adding it to the schema"
        )

    block_re = re.compile(
        r"^\s*(type|input|enum)\s+([A-Za-z0-9_]+)\s*\{([^}]*)\}([^\n]*)",
        re.M,
    )
    consumed: set[str] = set()
    for m in block_re.finditer(uncommented):
        kind, name, body, tail = m.groups()
        # Declarations are matched at line starts, so a second one would be skipped.
        trailing = tail.strip(" \t,")
        if trailing:
            raise ValueError(
                f"GraphQL docs parity check cannot parse text after {kind} {name}: "
                f"{trailing!r}. Put each definition on its own line."
            )
        consumed.add(name)
        if kind == "enum":
            vals = set()
            for raw in body.splitlines():
                val = raw.strip().rstrip(",")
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

    declared_re = re.compile(r"^\s*(type|input|enum)\s+([A-Za-z0-9_]+)", re.M)
    for dm in declared_re.finditer(uncommented):
        if dm.group(2) not in consumed:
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


# A soft line break may continue a code span or inline comment, but a new
# Markdown block may not. Block comments, in contrast, can run through EOF.
_INLINE_CHAR = r"""
    (?: [^\n] | \n (?!
        [ \t]*\n
        | [ ]{0,3}(?:<!--|`{3,}|~{3,}|>|[#]{1,6}(?:[ \t]|$)|(?:[-+*]|1[.)])[ \t])
    ))
"""
_CODE_OR_COMMENT = re.compile(
    r"""
    ^(?P<quotes>[ ]{0,3}>(?:[ ]{0,4}>)*[ \t]?)?
    (?P<indent>[ \t]*(?:(?:[-+*]|[0-9]{1,9}[.)])[ \t]+)?)
    (?P<fence>`{3,}(?=[^`\n]*$)|~{3,})[^\n]*(?:\n|$)
    |
    # Indented code and quoted HTML attributes can contain literal comments.
    ^(?:[ ]{4}|[ ]{0,3}\t)[^\n]*
    |
    <[A-Za-z][A-Za-z0-9-]*(?=[\s/>])(?:[^<>"']|"[^"]*"|'[^']*')*>
    |
    # Preserve escape pairs and consume unmatched backtick runs whole.
    \\[\\<`]
    |
    (?P<ticks>`+)(?!`) INLINE_CHAR*? (?<!`)(?P=ticks)(?!`)
    |
    `+
    |
    # An HTML block includes the rest of the line containing its terminator.
    ^[ ]{0,3}(?P<block><!--.*?(?:-->[^\n]*|\Z))
    |
    (?P<inline><!-- INLINE_CHAR*? -->)
    """.replace("INLINE_CHAR", _INLINE_CHAR),
    re.MULTILINE | re.DOTALL | re.VERBOSE,
)


def _fence_end(text: str, opener: re.Match[str]) -> int:
    """Skip the example until its closing fence or the end of its container."""
    fence = opener["fence"]
    depth = (opener["quotes"] or "").count(">")
    # Match quote depth, not the exact spacing of markers such as >> and > >.
    prefix = re.compile(
        r"[ ]{0,3}>" + r"[ ]{0,4}>" * (depth - 1) + r"[ \t]?" if depth else ""
    )
    closing = re.compile(rf"{fence}{fence[0]}*[ \t]*")
    indent = opener["indent"].expandtabs(4)
    # Up to three spaces may belong to the fence itself inside a list.
    required = len(indent) if indent.strip() else max(0, len(indent) - 3)
    max_indent = len(indent) + 3 if required else 3
    pos = opener.end()
    while pos < len(text):
        quote = prefix.match(text, pos)
        if not quote:
            break
        end = text.find("\n", quote.end())
        end = end if end != -1 else len(text)
        line = text[quote.end():end].expandtabs(4)
        content = line.lstrip(" ")
        spaces = len(line) - len(content)
        if content and spaces < required:
            break
        if spaces <= max_indent and closing.fullmatch(content):
            return end
        pos = end + 1
    return min(pos, len(text))


def _strip_html_comments(text: str) -> str:
    """Keep literal comment markers inside Markdown code examples."""
    parts = []
    start = pos = 0
    while match := _CODE_OR_COMMENT.search(text, pos):
        pos = match.end()
        if match["fence"]:
            pos = _fence_end(text, match)
        elif match["block"] or match["inline"]:
            parts.append(text[start:match.start()])
            start = pos
    parts.append(text[start:])
    return "".join(parts)


def _parse_table_rows(
    text: str, label: str, errors: list[str]
) -> dict[str, str | None]:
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
        if key in rows:
            errors.append(f"{label}: duplicate row for `{key}`")
            continue
        val_type: str | None = None
        if len(cols) >= 2:
            tm = re.search(r"\[`([^`]+)`\]", cols[1])
            if tm:
                val_type = tm.group(1)
        rows[key] = val_type
    return rows


def _compare_field_table(
    label: str,
    expected: dict[str, str],
    body: str,
    errors: list[str],
) -> None:
    actual = _parse_table_rows(body, label, errors)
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
    doc_text = _strip_html_comments(doc_text)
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
        _compare_field_table(qname, args, body, errors)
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
        # The inline table documents fields of `input`, not sibling arguments.
        for arg in sorted(args.keys() - {"input"}):
            errors.append(f"{mname}: undocumented argument `{arg}` (`{args[arg]}`)")
        input_ref = args.get("input", "")
        if not im or im.group(1) != input_ref:
            doc_in = im.group(1) if im else "<missing>"
            errors.append(f"{mname}: documented input type `{doc_in}` != schema `{input_ref}`")
        elif input_ref.rstrip("!") in schema.inputs:
            input_type = input_ref.rstrip("!")
            mutation_input_types.add(input_type)
            _compare_field_table(
                f"{mname} ({input_type})",
                schema.inputs[input_type],
                body,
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
        _compare_field_table(tname, fields, obj_subs[tname], errors)
    for extra in sorted(set(obj_subs) - set(schema.objects)):
        errors.append(f"Object types: stale section `{extra}` not present in schema")

    # 4. Enumeration types
    enum_subs = _split_h3_sections(sections.get("Enumeration types", ""))
    for ename, vals in sorted(schema.enums.items()):
        if ename not in enum_subs:
            errors.append(f"Enumeration types: missing section `### `{ename}``")
            continue
        doc_vals = set(_parse_table_rows(enum_subs[ename], f"Enum {ename}", errors))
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
        _compare_field_table(iname, fields, input_subs[iname], errors)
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
