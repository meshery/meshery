package model_version_scope_test

import rego.v1

import data.relationship_evaluation_policy

design := {"components": [{
	"id": "svc-1",
	"component": {"kind": "Service"},
	"model": {"name": "kubernetes"},
}]}

registered_relationship(id, model_name, version) := {
	"id": id,
	"kind": "edge",
	"type": "non-binding",
	"subType": "network",
	"model": {"name": model_name, "model": {"version": version}},
}

registered := [
	registered_relationship("k8s-old", "kubernetes", "v1.37.0"),
	registered_relationship("k8s-new", "kubernetes", "v1.38.0-rc.1"),
	registered_relationship("k8s-older", "kubernetes", "v1.9.0"),
	registered_relationship("other", "other-model", "v9.0.0"),
]

test_only_newest_registered_model_version_is_evaluated if {
	rels := relationship_evaluation_policy.relationships_to_evaluate_against with input as design
		with data.relationships as registered

	{rel.id | some rel in rels} == {"k8s-new"}
}

test_newest_version_does_not_depend_on_registry_order if {
	rels := relationship_evaluation_policy.relationships_to_evaluate_against with input as design
		with data.relationships as array.reverse(registered)

	{rel.id | some rel in rels} == {"k8s-new"}
}

test_every_relationship_of_the_newest_version_is_evaluated if {
	second := object.union(registered_relationship("k8s-new-2", "kubernetes", "v1.38.0-rc.1"), {"subType": "alias"})
	rels := relationship_evaluation_policy.relationships_to_evaluate_against with input as design
		with data.relationships as array.concat(registered, [second])

	{rel.id | some rel in rels} == {"k8s-new", "k8s-new-2"}
}

test_relationship_without_model_version_does_not_shadow_newest if {
	unversioned := {
		"id": "k8s-unversioned",
		"kind": "edge",
		"type": "non-binding",
		"subType": "network",
		"model": {"name": "kubernetes"},
	}
	rels := relationship_evaluation_policy.relationships_to_evaluate_against with input as design
		with data.relationships as array.concat(registered, [unversioned])

	{rel.id | some rel in rels} == {"k8s-new"}
}
