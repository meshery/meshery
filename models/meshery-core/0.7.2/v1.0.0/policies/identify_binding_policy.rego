package relationship_evaluation_policy

import rego.v1

# This file needs to be loaded as it contains a helper function is_feasible

identify_relationship(
	design_file,
	relationship,
) := evaluation_results if {
	lower(relationship.kind) == "edge"
	lower(relationship.type) == "binding"

	some selector_set in relationship.selectors
	from_selectors := selector_set.allow.from

	to_selectors := {selectors |
		some selectors in selector_set.allow.to

		some val in selectors.match

		# why this logic, i guess to ensure conflict doesn't occur.
		# Then also add it for from, as for now "from" might not be having conflicts but can happen,
		# also add in comments about this.

		# The relationship schema, can be used to allow more than one bindings b/w the edge,
		# but currently the implementation considers only one binding component between the edge.
		val[0].kind != "self"
	}

	# contains "selectors.from" components only, eg: Role/ClusterRole(s) comps only
	from := extract_binding_components(design_file.components, from_selectors)
	to := extract_binding_components(design_file.components, to_selectors)

	# should consider model and versions (regex/operator/normal string)
	binding_comps := {type |
		some match_selector in selector_set.allow.from[_].match

		match_selector[0].kind != "self"
		type = match_selector[0].kind
	}
	deny_selectors := object.get(selector_set, "deny", [])

	# This is a set of set,
	# It contains results for a particular binding_type and each binding_type can be binded by different type of nodes.
	evaluation_results := union({result |
		some comp in binding_comps
		binding_declarations := extract_binding_components(design_file.components, [{"kind": comp}])

		count(binding_declarations) > 0
		result := evaluate_bindings(binding_declarations, relationship, from, to, from_selectors, to_selectors, deny_selectors)
	})
}

# Evaluate binding based on the feasibility
evaluate_bindings(
	binding_declarations,
	relationship,
	from, to,
	from_selectors,
	to_selectors, deny_selectors,
) := {result |
	some i, from_declaration in from
	some j, binding_declaration in binding_declarations

	from_declaration.id != binding_declaration.id

	some selector in from_selectors
	selector_names_binding_kind(selector, binding_declaration.component.kind)
	is_binding_selector_feasible(selector, from_declaration)

	is_valid_binding(from_declaration, binding_declaration, selector)

	some k, to_declaration in to
	some to_selector in to_selectors
	selector_names_binding_kind(to_selector, binding_declaration.component.kind)
	is_binding_selector_feasible(to_selector, to_declaration)

	to_declaration.id != binding_declaration.id

	not is_relationship_denied(from_declaration, to_declaration, deny_selectors)

	is_valid_binding(binding_declaration, to_declaration, to_selector)
	is_binding_model_feasible(binding_declaration, selector, to_selector)
	match_selector_for_from := json.patch(selector, [
		{
			"op": "add",
			"path": "id",
			"value": from_declaration.id,
		},
		{
			"op": "add",
			"path": "/match/from/0/id",
			"value": from_declaration.id,
		},
		{
			"op": "add",
			"path": "/match/to/0/id",
			"value": binding_declaration.id,
		},
	])

	match_selector_for_to := json.patch(to_selector, [
		{
			"op": "add",
			"path": "id",
			"value": to_declaration.id,
		},
		{
			"op": "add",
			"path": "/match/from/0/id",
			"value": binding_declaration.id,
		},
		{
			"op": "add",
			"path": "/match/to/0/id",
			"value": to_declaration.id,
		},
	])

	now := format_int(time.now_ns(), 10)

	id := uuid.rfc4122(sprintf(
		"%s%s%s%s%s",
		[from_declaration.id, binding_declaration.id, to_declaration.id, relationship.id, now],
	))
	cloned_selectors := {
		"id": id,
		"selectors": [{"allow": {
			"from": [match_selector_for_from],
			"to": [match_selector_for_to],
		}}],
	}

	result := object.union_n([relationship, cloned_selectors, {"status": "approved"}])
}

selector_names_binding_kind(selector, binding_kind) if {
	some match_selectors in selector.match
	some match_selector in match_selectors
	match_selector.kind != "self"
	match_selector.kind == binding_kind
}

is_valid_binding(resource1, resource2, selectors) if {
	match_from := extract_mutator_path(selectors.match, resource1, resource2)
	match_to := extract_tomutate_path(selectors.match, resource1, resource2)

	match_results := [result |
		some i in numbers.range(0, count(match_from))

		result := is_feasible(match_from.paths[i], match_to.paths[i], match_from.declaration, match_to.declaration, "", "")
	]
	valid_results := [i |
		some result in match_results
		result == true
		i := result
	]

	# if this count is true then only the binding is valid.
	count(match_results) == count(valid_results)
}

# If none of the match paths ("from" and "to") doesn't contain array field in between, then it is a normal lookup.
is_feasible(from, to, resource1, resource2, default_value1, default_value2) if {
	from_path := resolve_path(from, resource1)
	formatted_from_path := format_json_path(from_path)

	to_path := resolve_path(to, resource2)
	formatted_to_path := format_json_path(to_path)

	val1 := object.get(resource1, formatted_from_path, default_value1)
	val2 := object.get(resource2, formatted_to_path, default_value2)
	val1 == val2
} else := false

extract_mutator_path(match, from_declaration, to_declaration) := value if {
	has_key(match.from[0], "mutatorRef")
	value := {
		"paths": match.from[0].mutatorRef,
		"declaration": from_declaration,
	}
}

extract_mutator_path(match, from_declaration, to_declaration) := value if {
	has_key(match.to[0], "mutatorRef")
	value := {
		"paths": match.to[0].mutatorRef,
		"declaration": to_declaration,
	}
}

extract_tomutate_path(match, from_declaration, to_declaration) := value if {
	has_key(match.from[0], "mutatedRef")
	value := {
		"paths": match.from[0].mutatedRef,
		"declaration": from_declaration,
	}
}

extract_tomutate_path(match, from_declaration, to_declaration) := value if {
	has_key(match.to[0], "mutatedRef")
	value := {
		"paths": match.to[0].mutatedRef,
		"declaration": to_declaration,
	}
}
