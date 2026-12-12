package feasibility_evaluation_utils_test

import rego.v1

import data.feasibility_evaluation_utils.is_relationship_feasible

api_mapping := {"component": {"kind": "APIMapping"}, "model": {"name": "aws-apigatewayv2-controller"}}

# Model names still support patterns, independently of kind matching.
selector(kind) := {"kind": kind, "model": {"name": "apigatewayv2-controller$"}}

test_exact_kind_and_wildcard_are_feasible if {
	is_relationship_feasible(selector("APIMapping"), api_mapping)
	is_relationship_feasible(selector("*"), api_mapping)
}

test_prefix_is_not_feasible if {
	not is_relationship_feasible(selector("API"), api_mapping)
}

test_kind_is_literal if {
	not is_relationship_feasible(selector("API.*"), api_mapping)
	not is_relationship_feasible(selector("apimapping"), api_mapping)
}

test_missing_kind_is_not_a_wildcard if {
	not is_relationship_feasible(selector(null), api_mapping)
	not is_relationship_feasible(selector(null), {"component": {"kind": null}, "model": api_mapping.model})
	not is_relationship_feasible(selector(""), {"component": {"kind": ""}, "model": api_mapping.model})
	not is_relationship_feasible({"model": api_mapping.model}, api_mapping)
}

test_wildcard_requires_declared_kind if {
	not is_relationship_feasible(selector("*"), {"component": {}, "model": api_mapping.model})
	not is_relationship_feasible(selector("*"), {"model": api_mapping.model})
}
