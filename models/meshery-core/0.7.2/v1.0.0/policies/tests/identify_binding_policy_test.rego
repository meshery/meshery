package identify_binding_policy_test

import rego.v1

import data.relationship_evaluation_policy

model_reference(name) := {
	"id": "00000000-0000-0000-0000-000000000000",
	"name": name,
	"version": "v1.36.1",
	"displayName": name,
	"model": {"version": "v1.36.1"},
	"registrant": {"kind": "github"},
}

binding_relationship := {
	"id": "test-binding-relationship",
	"kind": "edge",
	"type": "binding",
	"selectors": [{
		"allow": {
			"from": [{
				"kind": "Role",
				"model": model_reference("kubernetes"),
				"match": {
					"from": [{
						"kind": "self",
						"mutatorRef": [["configuration", "name"]],
					}],
					"to": [{
						"kind": "RoleBinding",
						"mutatedRef": [["configuration", "spec", "roleRef", "name"]],
					}],
				},
			}],
			"to": [{
				"kind": "ServiceAccount",
				"model": model_reference("kubernetes"),
				"match": {
					"from": [{
						"kind": "RoleBinding",
						"mutatorRef": [["configuration", "spec", "subjects", "_", "name"]],
					}],
					"to": [{
						"kind": "self",
						"mutatedRef": [["configuration", "name"]],
					}],
				},
			}],
		},
		"deny": {"from": [], "to": []},
	}],
}

binding_design(role_model, binding_model, service_account_model) := {"components": [
	{
		"id": "role-1",
		"component": {"kind": "Role"},
		"model": model_reference(role_model),
		"configuration": {"name": "app-role"},
	},
	{
		"id": "role-binding-1",
		"component": {"kind": "RoleBinding"},
		"model": model_reference(binding_model),
		"configuration": {"spec": {
			"roleRef": {"name": "app-role"},
			"subjects": [{"name": "app-account"}],
		}},
	},
	{
		"id": "service-account-1",
		"component": {"kind": "ServiceAccount"},
		"model": model_reference(service_account_model),
		"configuration": {"name": "app-account"},
	},
]}

test_identify_binding_all_kubernetes if {
	design := binding_design("kubernetes", "kubernetes", "kubernetes")
	results := relationship_evaluation_policy.identify_relationship(design, binding_relationship)
	count(results) == 1
}

test_identify_binding_rejects_foreign_role if {
	design := binding_design("aws-iam-controller", "kubernetes", "kubernetes")
	results := relationship_evaluation_policy.identify_relationship(design, binding_relationship)
	count(results) == 0
}

test_identify_binding_rejects_foreign_role_binding if {
	design := binding_design("kubernetes", "istio", "kubernetes")
	results := relationship_evaluation_policy.identify_relationship(design, binding_relationship)
	count(results) == 0
}

test_identify_binding_rejects_foreign_service_account if {
	design := binding_design("kubernetes", "kubernetes", "istio")
	results := relationship_evaluation_policy.identify_relationship(design, binding_relationship)
	count(results) == 0
}

test_identify_binding_accepts_wildcard_models if {
	relationship := json.patch(binding_relationship, [
		{"op": "replace", "path": "/selectors/0/allow/from/0/model/name", "value": "*"},
		{"op": "replace", "path": "/selectors/0/allow/to/0/model/name", "value": "*"},
	])
	design := binding_design("aws-iam-controller", "istio", "istio")
	results := relationship_evaluation_policy.identify_relationship(design, relationship)
	count(results) == 1
}

test_identify_binding_accepts_missing_models if {
	relationship := json.patch(binding_relationship, [
		{"op": "remove", "path": "/selectors/0/allow/from/0/model"},
		{"op": "remove", "path": "/selectors/0/allow/to/0/model"},
	])
	design := binding_design("aws-iam-controller", "istio", "istio")
	results := relationship_evaluation_policy.identify_relationship(design, relationship)
	count(results) == 1
}

test_identify_binding_matches_regex_models if {
	relationship := json.patch(binding_relationship, [
		{"op": "replace", "path": "/selectors/0/allow/from/0/model/name", "value": "^kuber.*$"},
		{"op": "replace", "path": "/selectors/0/allow/to/0/model/name", "value": "^kuber.*$"},
	])
	design := binding_design("kubernetes", "kubernetes", "kubernetes")
	results := relationship_evaluation_policy.identify_relationship(design, relationship)
	count(results) == 1
}

test_identify_binding_keeps_same_kind_model_selectors_distinct if {
	kubernetes_from := binding_relationship.selectors[0].allow.from[0]
	aws_from := json.patch(kubernetes_from, [{"op": "replace", "path": "/model", "value": model_reference("aws-iam-controller")}])
	kubernetes_to := binding_relationship.selectors[0].allow.to[0]
	aws_to := json.patch(kubernetes_to, [{"op": "replace", "path": "/model", "value": model_reference("aws-iam-controller")}])
	relationship := json.patch(binding_relationship, [
		{"op": "add", "path": "/selectors/0/allow/from/-", "value": aws_from},
		{"op": "add", "path": "/selectors/0/allow/to/-", "value": aws_to},
	])
	design := {"components": [
		{
			"id": "role-kubernetes",
			"component": {"kind": "Role"},
			"model": model_reference("kubernetes"),
			"configuration": {"name": "kubernetes-role"},
		},
		{
			"id": "role-aws",
			"component": {"kind": "Role"},
			"model": model_reference("aws-iam-controller"),
			"configuration": {"name": "aws-role"},
		},
		{
			"id": "role-binding-kubernetes",
			"component": {"kind": "RoleBinding"},
			"model": model_reference("kubernetes"),
			"configuration": {"spec": {
				"roleRef": {"name": "kubernetes-role"},
				"subjects": [{"name": "kubernetes-account"}],
			}},
		},
		{
			"id": "role-binding-aws",
			"component": {"kind": "RoleBinding"},
			"model": model_reference("aws-iam-controller"),
			"configuration": {"spec": {
				"roleRef": {"name": "aws-role"},
				"subjects": [{"name": "aws-account"}],
			}},
		},
		{
			"id": "service-account-kubernetes",
			"component": {"kind": "ServiceAccount"},
			"model": model_reference("kubernetes"),
			"configuration": {"name": "kubernetes-account"},
		},
		{
			"id": "service-account-aws",
			"component": {"kind": "ServiceAccount"},
			"model": model_reference("aws-iam-controller"),
			"configuration": {"name": "aws-account"},
		},
	]}
	results := relationship_evaluation_policy.identify_relationship(design, relationship)
	triples := {sprintf("%s->%s->%s", [from_id, binding_id, to_id]) |
		some result in results
		from_id := result.selectors[0].allow.from[0].id
		binding_id := result.selectors[0].allow.from[0].match.to[0].id
		to_id := result.selectors[0].allow.to[0].id
	}
	triples == {
		"role-kubernetes->role-binding-kubernetes->service-account-kubernetes",
		"role-aws->role-binding-aws->service-account-aws",
	}
}

test_identify_binding_respects_deny_selectors if {
	artifact_hub_model := json.patch(model_reference("kubernetes"), [{"op": "replace", "path": "/registrant/kind", "value": "artifacthub"}])
	design := {"components": [
		{
			"id": "role-1",
			"component": {"kind": "Role"},
			"model": model_reference("kubernetes"),
			"configuration": {"name": "app-role"},
		},
		{
			"id": "role-binding-denied",
			"component": {"kind": "RoleBinding"},
			"model": model_reference("kubernetes"),
			"configuration": {"spec": {
				"roleRef": {"name": "app-role"},
				"subjects": [{"name": "denied-account"}],
			}},
		},
		{
			"id": "role-binding-allowed",
			"component": {"kind": "RoleBinding"},
			"model": model_reference("kubernetes"),
			"configuration": {"spec": {
				"roleRef": {"name": "app-role"},
				"subjects": [{"name": "allowed-account"}],
			}},
		},
		{
			"id": "service-account-denied",
			"component": {"kind": "ServiceAccount"},
			"model": model_reference("kubernetes"),
			"configuration": {"name": "denied-account"},
		},
		{
			"id": "service-account-allowed",
			"component": {"kind": "ServiceAccount"},
			"model": artifact_hub_model,
			"configuration": {"name": "allowed-account"},
		},
	]}
	allowed_results := relationship_evaluation_policy.identify_relationship(design, binding_relationship)
	count(allowed_results) == 2

	relationship := json.patch(binding_relationship, [
		{"op": "replace", "path": "/selectors/0/deny/from", "value": [{"kind": "Role", "model": model_reference("kubernetes")}]},
		{"op": "replace", "path": "/selectors/0/deny/to", "value": [{"kind": "ServiceAccount", "model": model_reference("kubernetes")}]},
	])
	results := relationship_evaluation_policy.identify_relationship(design, relationship)
	to_ids := {result.selectors[0].allow.to[0].id | some result in results}
	to_ids == {"service-account-allowed"}
}

test_identify_binding_accepts_binding_from_either_endpoint_model if {
	relationship := json.patch(binding_relationship, [
		{"op": "replace", "path": "/selectors/0/allow/from/0/model", "value": model_reference("kubernetes")},
		{"op": "replace", "path": "/selectors/0/allow/to/0/model", "value": model_reference("istio")},
	])

	binding_from_model := binding_design("kubernetes", "kubernetes", "istio")
	from_model_results := relationship_evaluation_policy.identify_relationship(binding_from_model, relationship)
	count(from_model_results) == 1

	binding_to_model := binding_design("kubernetes", "istio", "istio")
	to_model_results := relationship_evaluation_policy.identify_relationship(binding_to_model, relationship)
	count(to_model_results) == 1
}

test_identify_binding_missing_from_model_is_unrestricted if {
	relationship := json.patch(binding_relationship, [
		{"op": "remove", "path": "/selectors/0/allow/from/0/model"},
		{"op": "replace", "path": "/selectors/0/allow/to/0/model", "value": model_reference("kubernetes")},
	])
	design := binding_design("istio", "istio", "kubernetes")
	results := relationship_evaluation_policy.identify_relationship(design, relationship)
	count(results) == 1
}

test_identify_binding_rejects_binding_from_unrelated_model if {
	relationship := json.patch(binding_relationship, [
		{"op": "replace", "path": "/selectors/0/allow/from/0/model", "value": model_reference("kubernetes")},
		{"op": "replace", "path": "/selectors/0/allow/to/0/model", "value": model_reference("istio")},
	])
	design := binding_design("kubernetes", "aws-iam-controller", "istio")
	results := relationship_evaluation_policy.identify_relationship(design, relationship)
	count(results) == 0
}
