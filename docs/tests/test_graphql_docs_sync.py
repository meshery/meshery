"""Tests for GraphQL schema vs docs/content/en/reference/graphql-apis.md parity (Issue #21171)."""

from pathlib import Path
import sys
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
from check_graphql_docs_sync import check_sync, get_repo_root  # noqa: E402


class GraphQLDocsSyncTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        root = get_repo_root()
        cls.schema_text = (
            root / "server" / "internal" / "graphql" / "schema" / "schema.graphql"
        ).read_text(encoding="utf-8")
        cls.doc_text = (
            root / "docs" / "content" / "en" / "reference" / "graphql-apis.md"
        ).read_text(encoding="utf-8")

    def test_live_schema_and_docs_are_in_sync(self) -> None:
        errors = check_sync(self.schema_text, self.doc_text)
        self.assertEqual(errors, [])

    def test_detects_missing_field(self) -> None:
        drifted_doc = self.doc_text.replace(
            '| <a id="perfprofilemetadata"></a>`metadata` | [`Map`](#map) |  |\n',
            "",
        )
        errors = check_sync(self.schema_text, drifted_doc)
        self.assertTrue(any("PerfProfile: missing field `metadata`" in e for e in errors))

    def test_detects_stale_renamed_field(self) -> None:
        drifted_doc = self.doc_text.replace(
            '| <a id="perfprofileowner"></a>`owner` | [`String!`](#string) |  |',
            '| <a id="perfprofileuser_id"></a>`user_id` | [`String!`](#string) |  |',
        )
        errors = check_sync(self.schema_text, drifted_doc)
        self.assertTrue(any("PerfProfile: missing field `owner`" in e for e in errors))
        self.assertTrue(any("PerfProfile: stale field `user_id`" in e for e in errors))

    def test_detects_field_type_mismatch(self) -> None:
        drifted_doc = self.doc_text.replace(
            '| <a id="perfprofileowner"></a>`owner` | [`String!`](#string) |  |',
            '| <a id="perfprofileowner"></a>`owner` | [`String`](#string) |  |',
        )
        errors = check_sync(self.schema_text, drifted_doc)
        self.assertTrue(
            any("PerfProfile.owner: documented type `String` != schema `String!`" in e for e in errors)
        )

    def test_detects_duplicate_fields_in_either_order(self) -> None:
        row = '| <a id="perfprofileowner"></a>`owner` | [`String!`](#string) |  |'
        stale = row.replace("String!", "String")
        self.assertIn(row, self.doc_text)
        for first, second in ((row, row), (stale, row), (row, stale)):
            with self.subTest(first=first, second=second):
                doc = self.doc_text.replace(row, f"{first}\n{second}", 1)
                errors = check_sync(self.schema_text, doc)
                expected = ["PerfProfile: duplicate row for `owner`"]
                if first == stale:
                    expected.append("PerfProfile.owner: documented type `String` != schema `String!`")
                self.assertCountEqual(errors, expected)

    def test_detects_duplicate_enum_values(self) -> None:
        row = '| <a id="meshsynceventtypedeleted"></a>`DELETED` |  |'
        self.assertIn(row, self.doc_text)
        doc = self.doc_text.replace(row, f"{row}\n{row}", 1)
        errors = check_sync(self.schema_text, doc)
        self.assertIn("Enum MeshSyncEventType: duplicate row for `DELETED`", errors)

    def test_detects_duplicate_groups_in_either_order(self) -> None:
        self._check_duplicate_sections(
            "## Object types", "\n## ", "GraphQL reference: duplicate section `Object types`"
        )

    def test_detects_duplicate_object_sections_in_either_order(self) -> None:
        self._check_duplicate_sections(
            "### `PerfProfile`", "\n### ", "Object types: duplicate section `PerfProfile`"
        )

    def _check_duplicate_sections(self, heading: str, boundary: str, duplicate: str) -> None:
        start = self.doc_text.index(heading)
        end = self.doc_text.index(boundary, start)
        section = self.doc_text[start:end]
        stale = section.replace(
            'id="perfprofileowner"></a>`owner` | [`String!`]',
            'id="perfprofileowner"></a>`owner` | [`String`]',
        )
        self.assertNotEqual(section, stale)
        for first, second in ((section, section), (stale, section), (section, stale)):
            with self.subTest(stale_first=first == stale, stale_second=second == stale):
                doc = self.doc_text.replace(section, f"{first}\n{second}", 1)
                errors = check_sync(self.schema_text, doc)
                expected = [duplicate]
                if first == stale:
                    expected.append("PerfProfile.owner: documented type `String` != schema `String!`")
                self.assertCountEqual(errors, expected)

    def test_detects_duplicate_sections_with_an_empty_first_entry(self) -> None:
        cases = {
            "Query.fetchResults": [
                "`Query` type: duplicate section `Query.fetchResults`",
                "Query.fetchResults: documented return `<missing>` != schema `PerfPageResult!`",
                "Query.fetchResults: missing field `profileID` (`String!`)",
                "Query.fetchResults: missing field `selector` (`PageFilter!`)",
            ],
            "Any": ["Scalar types: duplicate section `Any`"],
        }
        for name, expected in cases.items():
            with self.subTest(name=name):
                heading = f"### `{name}`"
                self.assertIn(heading, self.doc_text)
                doc = self.doc_text.replace(heading, f"{heading}\n\n{heading}", 1)
                errors = check_sync(self.schema_text, doc)
                self.assertCountEqual(errors, expected)

    def test_detects_stale_removed_object_type(self) -> None:
        stale_section = (
            "\n### `Resource`\n\n#### **Fields**\n\n"
            "| Name | Type | Description |\n| ---- | ---- | ----------- |\n"
            '| <a id="resourcecount"></a>`count` | [`Int!`](#int) |  |\n'
        )
        drifted_doc = self.doc_text.replace("### `TelemetryComp`", stale_section + "\n### `TelemetryComp`")
        errors = check_sync(self.schema_text, drifted_doc)
        self.assertTrue(any("Object types: stale section `Resource`" in e for e in errors))

    def test_detects_missing_enum_value(self) -> None:
        drifted_doc = self.doc_text.replace(
            '| <a id="meshsynceventtypedeleted"></a>`DELETED` |  |\n',
            "",
        )
        errors = check_sync(self.schema_text, drifted_doc)
        self.assertTrue(
            any("Enum MeshSyncEventType: missing value `DELETED`" in e for e in errors)
        )

    def test_detects_missing_query_argument(self) -> None:
        drifted_doc = self.doc_text.replace(
            '| <a id="queryfetchresultsprofileid"></a>`profileID` | [`String!`](#string) |  |\n',
            "",
        )
        errors = check_sync(self.schema_text, drifted_doc)
        self.assertTrue(
            any("Query.fetchResults: missing field `profileID`" in e for e in errors)
        )

    def test_rejects_field_with_arguments(self) -> None:
        schema_with_arguments = self.schema_text.replace(
            "  concurrent_request: Int!\n",
            "  concurrent_request(limit: Int): Int!\n",
            1,
        )
        self.assertNotEqual(schema_with_arguments, self.schema_text)
        with self.assertRaisesRegex(ValueError, "cannot parse"):
            check_sync(schema_with_arguments, self.doc_text)

    def test_rejects_unsupported_definitions(self) -> None:
        definitions = {
            "interface": "interface Node {\n  id: ID!\n}",
            "union": "union SearchResult = PerfProfile | TelemetryComp",
            "extend": "extend type PerfProfile {\n  extra: String\n}",
        }
        for keyword, definition in definitions.items():
            with self.subTest(keyword=keyword):
                with self.assertRaisesRegex(ValueError, "Unsupported GraphQL definition"):
                    check_sync(f"{self.schema_text}\n{definition}\n", self.doc_text)

    def test_accepts_float_scalar_section(self) -> None:
        doc_with_float = self.doc_text.replace(
            "### `ID`\n",
            "### `Float`\n\nSigned double-precision floating-point value.\n\n### `ID`\n",
            1,
        )
        self.assertNotEqual(doc_with_float, self.doc_text)
        self.assertEqual(check_sync(self.schema_text, doc_with_float), [])

    def test_rejects_operation_trailing_field_text(self) -> None:
        schema_with_trailing_field = self.schema_text.replace(
            "  ): Status!  @KubernetesMiddleware\n",
            "  ): Status!  @KubernetesMiddleware undocumentedQuery: Status!\n",
            1,
        )
        self.assertNotEqual(schema_with_trailing_field, self.schema_text)
        with self.assertRaisesRegex(ValueError, "cannot parse"):
            check_sync(schema_with_trailing_field, self.doc_text)

    def test_rejects_annotated_type_declaration(self) -> None:
        schema_with_annotation = (
            f"{self.schema_text}\n"
            "directive @doc on OBJECT\n"
            "type Undocumented @doc {\n  value: String\n}\n"
        )
        with self.assertRaisesRegex(ValueError, "Unsupported GraphQL type declaration"):
            check_sync(schema_with_annotation, self.doc_text)

    def test_rejects_annotated_root_types(self) -> None:
        for root in ("Query", "Mutation"):
            with self.subTest(root=root):
                schema_with_annotation = self.schema_text.replace(
                    f"type {root} {{", f"type {root} @doc {{", 1
                )
                self.assertNotEqual(schema_with_annotation, self.schema_text)
                with self.assertRaisesRegex(
                    ValueError, "Unsupported GraphQL type declaration"
                ):
                    check_sync(schema_with_annotation, self.doc_text)

    def test_rejects_field_with_adjacent_definition(self) -> None:
        schema_with_adjacent_field = self.schema_text.replace(
            "  metadata: Map\n",
            '  metadata: Map @deprecated(reason: "legacy") undocumented: String\n',
            1,
        )
        self.assertNotEqual(schema_with_adjacent_field, self.schema_text)
        with self.assertRaisesRegex(ValueError, "cannot parse"):
            check_sync(schema_with_adjacent_field, self.doc_text)

    def test_accepts_field_directives(self) -> None:
        schema_with_directive = self.schema_text.replace(
            "  metadata: Map\n",
            '  metadata: Map @deprecated(reason: "legacy")\n',
            1,
        )
        self.assertNotEqual(schema_with_directive, self.schema_text)
        self.assertEqual(check_sync(schema_with_directive, self.doc_text), [])

    def test_ignores_delimiters_in_directive_strings(self) -> None:
        for field, directive in (
            (
                "getPerfResult(id: ID!): MesheryResult",
                '@deprecated(reason: "Use fetchResults() instead")',
            ),
            ("metadata: Map", r'@deprecated(reason: "See \"details\" #1 }")'),
            ("metadata: Map", '@deprecated(reason: """See \\"""\nand } in #42""")'),
            ("scalar Time", '@specifiedBy(url: "https://example.org/Time(v2)")'),
        ):
            with self.subTest(field=field):
                schema = self.schema_text.replace(field, f"{field} {directive}", 1)
                self.assertNotEqual(schema, self.schema_text)
                self.assertEqual(check_sync(schema, self.doc_text), [])

    def test_multiline_field_description_does_not_hide_type_drift(self) -> None:
        description = '  """Example from #42:\n  { key: "value" }\n  """\n'
        schema = self.schema_text.replace(
            "  metadata: Map\n", description + "  metadata: Map\n", 1
        )
        self.assertNotEqual(schema, self.schema_text)
        self.assertEqual(check_sync(schema, self.doc_text), [])

        changed = schema.replace("  metadata: Map\n", "  metadata: Map!\n", 1)
        self.assertIn(
            "PerfProfile.metadata: documented type `Map` != schema `Map!`",
            check_sync(changed, self.doc_text),
        )

    def test_directive_string_does_not_hide_type_drift(self) -> None:
        schema = self.schema_text.replace(
            "  metadata: Map\n",
            '  metadata: Map! @deprecated(reason: "Use details()") # old API\n',
            1,
        )
        errors = check_sync(schema, self.doc_text)
        self.assertIn(
            "PerfProfile.metadata: documented type `Map` != schema `Map!`", errors
        )

    def test_rejects_argument_default(self) -> None:
        schema_with_default = self.schema_text.replace(
            "profileID: String!): PerfPageResult!",
            'profileID: String! = "default-profile"): PerfPageResult!',
            1,
        )
        self.assertNotEqual(schema_with_default, self.schema_text)
        with self.assertRaisesRegex(ValueError, "argument default"):
            check_sync(schema_with_default, self.doc_text)

    def test_rejects_definitions_after_a_closing_brace_on_the_same_line(self) -> None:
        cases = (
            ("type PerfProfile", " type Undocumented { value: String }"),
            ("input PageFilter", ", scalar Extra"),
            ("enum MeshSyncEventType", "enum Extra { HIDDEN }"),
        )
        for declaration, extra in cases:
            with self.subTest(declaration=declaration):
                start = self.schema_text.index(declaration + " {")
                end = self.schema_text.index("}", start) + 1
                schema = self.schema_text[:end] + extra + self.schema_text[end:]
                with self.assertRaisesRegex(ValueError, f"after {declaration}"):
                    check_sync(schema, self.doc_text)

    def test_allows_trailing_comment_after_a_closing_brace(self) -> None:
        schema = self.schema_text.replace(
            "}\n", "}, # type Example { value: String }\n", 1
        )
        self.assertNotEqual(schema, self.schema_text)
        self.assertEqual(check_sync(schema, self.doc_text), [])

    def test_ignores_closing_brace_in_a_field_comment(self) -> None:
        schema = self.schema_text.replace(
            "  metadata: Map\n",
            '  metadata: Map @deprecated(reason: "see #42") # } is a comment\n',
            1,
        )
        self.assertNotEqual(schema, self.schema_text)
        self.assertEqual(check_sync(schema, self.doc_text), [])

    def test_rejects_scalar_second_declaration_on_same_line(self) -> None:
        schema_with_two_scalars = self.schema_text.replace(
            "scalar Any\n", "scalar Any scalar Extra\n", 1
        )
        self.assertNotEqual(schema_with_two_scalars, self.schema_text)
        with self.assertRaisesRegex(ValueError, "scalar declaration"):
            check_sync(schema_with_two_scalars, self.doc_text)

    def test_accepts_field_name_starting_with_scalar(self) -> None:
        schema_with_scalar_field = self.schema_text.replace(
            "  metadata: Map\n", "  scalarMetadata: Map\n", 1
        )
        self.assertNotEqual(schema_with_scalar_field, self.schema_text)
        doc_with_scalar_field = self.doc_text.replace(
            '| <a id="perfprofilemetadata"></a>`metadata` | [`Map`](#map) |  |',
            '| <a id="perfprofilemetadata"></a>`scalarMetadata` | [`Map`](#map) |  |',
            1,
        )
        self.assertNotEqual(doc_with_scalar_field, self.doc_text)
        self.assertEqual(
            check_sync(schema_with_scalar_field, doc_with_scalar_field), []
        )

    def test_detects_undocumented_mutation_argument(self) -> None:
        schema_with_extra_arg = self.schema_text.replace(
            "changeAdapterStatus(input: AdapterStatusInput)",
            "changeAdapterStatus(input: AdapterStatusInput, dryRun: Boolean!)",
            1,
        )
        self.assertNotEqual(schema_with_extra_arg, self.schema_text)
        errors = check_sync(schema_with_extra_arg, self.doc_text)
        self.assertIn(
            "Mutation.changeAdapterStatus: undocumented argument `dryRun` (`Boolean!`)",
            errors,
        )

    def test_resolves_non_null_mutation_input(self) -> None:
        schema_with_non_null_input = self.schema_text.replace(
            "changeAdapterStatus(input: AdapterStatusInput): Status!",
            "changeAdapterStatus(input: AdapterStatusInput!): Status!",
            1,
        )
        self.assertNotEqual(schema_with_non_null_input, self.schema_text)
        doc_with_non_null_input = self.doc_text.replace(
            "**Input type:** `AdapterStatusInput`",
            "**Input type:** `AdapterStatusInput!`",
            1,
        )
        self.assertNotEqual(doc_with_non_null_input, self.doc_text)
        self.assertEqual(
            check_sync(schema_with_non_null_input, doc_with_non_null_input), []
        )


if __name__ == "__main__":
    unittest.main()
