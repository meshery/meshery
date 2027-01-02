package policies

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/schemas/models/v1beta1/component"
	modelv1beta1 "github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

const (
	certManagerIssuerAnnotation        = "cert-manager.io/issuer"
	certManagerClusterIssuerAnnotation = "cert-manager.io/cluster-issuer"
	ingressSiblingAnnotation           = "nginx.ingress.kubernetes.io/rewrite-target"
	ingressSiblingAnnotationValue      = "/"
)

// TestCertManagerIssuerIngressAnnotationLifecycle loads the shipped cert-manager
// Issuer/Ingress annotation relationship and drives it through GoEngine.EvaluateDesign.
// An unlinked Issuer and Ingress must stay unlinked while the annotation is
// absent. Drawing the edge must fill the matching ingress-shim annotation from
// the issuer display name, renaming the issuer must rewrite that annotation,
// and deleting the edge must remove only the annotation the relationship wrote.
func TestCertManagerIssuerIngressAnnotationLifecycle(t *testing.T) {
	versions := []string{"v1.22.0", "v1.22.0-beta.0"}
	cases := []struct {
		name          string
		issuerKind    string
		annotationKey string
		otherKey      string
	}{
		{
			name:          "Issuer writes cert-manager.io/issuer",
			issuerKind:    "Issuer",
			annotationKey: certManagerIssuerAnnotation,
			otherKey:      certManagerClusterIssuerAnnotation,
		},
		{
			name:          "ClusterIssuer writes cert-manager.io/cluster-issuer",
			issuerKind:    "ClusterIssuer",
			annotationKey: certManagerClusterIssuerAnnotation,
			otherKey:      certManagerIssuerAnnotation,
		},
	}

	for _, version := range versions {
		def := loadCertManagerIssuerIngressAnnotation(t, version)
		for _, tc := range cases {
			t.Run(version+"/"+tc.name, func(t *testing.T) {
				issuerID := uuid.Must(uuid.NewV4())
				ingressID := uuid.Must(uuid.NewV4())
				relID := uuid.Must(uuid.NewV4())

				issuer := certManagerIssuerComponent(issuerID, tc.issuerKind, "issuer-a", version)
				ingress := kubernetesIngressComponent(ingressID, map[string]interface{}{
					ingressSiblingAnnotation: ingressSiblingAnnotationValue,
				})
				rel := drawnIssuerIngressRelationship(t, def, tc.issuerKind, issuerID, ingressID, relID)

				registered := []*relationship.RelationshipDefinition{def}
				unlinked := pattern.PatternFile{
					Components: []*component.ComponentDefinition{
						certManagerIssuerComponent(issuerID, tc.issuerKind, "issuer-a", version),
						kubernetesIngressComponent(ingressID, map[string]interface{}{
							ingressSiblingAnnotation: ingressSiblingAnnotationValue,
						}),
					},
				}
				unlinkedEvaluated := evaluateCertManagerDesign(t, unlinked, registered)
				assertIngressAnnotationAbsent(t, unlinkedEvaluated, ingressID, tc.annotationKey)
				assertIngressAnnotationAbsent(t, unlinkedEvaluated, ingressID, tc.otherKey)
				assertIngressAnnotation(t, unlinkedEvaluated, ingressID, ingressSiblingAnnotation, ingressSiblingAnnotationValue)
				assertNoLiveIssuerIngressRelationship(t, unlinkedEvaluated, issuerID, ingressID)

				design := pattern.PatternFile{
					Components:    []*component.ComponentDefinition{issuer, ingress},
					Relationships: []*relationship.RelationshipDefinition{rel},
				}

				filled := evaluateCertManagerDesign(t, design, registered)
				assertIngressAnnotation(t, filled, ingressID, tc.annotationKey, "issuer-a")
				assertIngressAnnotationAbsent(t, filled, ingressID, tc.otherKey)
				assertIngressAnnotation(t, filled, ingressID, ingressSiblingAnnotation, ingressSiblingAnnotationValue)

				renamed := filled
				renameComponent(t, &renamed, issuerID, "issuer-b")
				rewritten := evaluateCertManagerDesign(t, renamed, registered)
				assertIngressAnnotation(t, rewritten, ingressID, tc.annotationKey, "issuer-b")
				assertIngressAnnotationAbsent(t, rewritten, ingressID, tc.otherKey)
				assertIngressAnnotation(t, rewritten, ingressID, ingressSiblingAnnotation, ingressSiblingAnnotationValue)

				deleted := rewritten
				markRelationshipDeleted(t, &deleted, issuerID, ingressID)
				cleaned := evaluateCertManagerDesign(t, deleted, registered)
				assertIngressAnnotationAbsent(t, cleaned, ingressID, tc.annotationKey)
				assertIngressAnnotationAbsent(t, cleaned, ingressID, tc.otherKey)
				assertIngressAnnotation(t, cleaned, ingressID, ingressSiblingAnnotation, ingressSiblingAnnotationValue)
				assertNoLiveIssuerIngressRelationship(t, cleaned, issuerID, ingressID)

				reevaluated := evaluateCertManagerDesign(t, cleaned, registered)
				assertIngressAnnotationAbsent(t, reevaluated, ingressID, tc.annotationKey)
				assertIngressAnnotationAbsent(t, reevaluated, ingressID, tc.otherKey)
				assertIngressAnnotation(t, reevaluated, ingressID, ingressSiblingAnnotation, ingressSiblingAnnotationValue)
				assertNoLiveIssuerIngressRelationship(t, reevaluated, issuerID, ingressID)
			})
		}
	}
}

// TestCertManagerIssuerIngressAnnotationNamespaceScope checks that an Issuer
// links only to an Ingress in the same namespace, while a ClusterIssuer still
// links across namespaces. cert-manager.io/issuer names an Issuer in the
// Ingress namespace; cert-manager.io/cluster-issuer names a cluster-scoped issuer.
func TestCertManagerIssuerIngressAnnotationNamespaceScope(t *testing.T) {
	versions := []string{"v1.22.0", "v1.22.0-beta.0"}
	for _, version := range versions {
		def := loadCertManagerIssuerIngressAnnotation(t, version)
		registered := []*relationship.RelationshipDefinition{def}

		t.Run(version+"/Issuer same namespace", func(t *testing.T) {
			issuerID := uuid.Must(uuid.NewV4())
			ingressID := uuid.Must(uuid.NewV4())
			issuer := certManagerIssuerComponent(issuerID, "Issuer", "issuer-a", version)
			ingress := kubernetesIngressComponent(ingressID, map[string]interface{}{
				certManagerIssuerAnnotation: "issuer-a",
				ingressSiblingAnnotation:    ingressSiblingAnnotationValue,
			})
			setComponentNamespace(issuer, "team-a")
			setComponentNamespace(ingress, "team-a")

			evaluated := evaluateCertManagerDesign(t, pattern.PatternFile{
				Components: []*component.ComponentDefinition{issuer, ingress},
			}, registered)
			assertIngressAnnotation(t, evaluated, ingressID, certManagerIssuerAnnotation, "issuer-a")
			assertIngressAnnotationAbsent(t, evaluated, ingressID, certManagerClusterIssuerAnnotation)
			assertLiveIssuerIngressRelationship(t, evaluated, issuerID, ingressID)
		})

		t.Run(version+"/Issuer different namespaces", func(t *testing.T) {
			issuerID := uuid.Must(uuid.NewV4())
			ingressID := uuid.Must(uuid.NewV4())
			issuer := certManagerIssuerComponent(issuerID, "Issuer", "issuer-a", version)
			ingress := kubernetesIngressComponent(ingressID, map[string]interface{}{
				certManagerIssuerAnnotation: "issuer-a",
				ingressSiblingAnnotation:    ingressSiblingAnnotationValue,
			})
			setComponentNamespace(issuer, "team-a")
			setComponentNamespace(ingress, "team-b")

			evaluated := evaluateCertManagerDesign(t, pattern.PatternFile{
				Components: []*component.ComponentDefinition{issuer, ingress},
			}, registered)
			assertIngressAnnotation(t, evaluated, ingressID, certManagerIssuerAnnotation, "issuer-a")
			assertIngressAnnotationAbsent(t, evaluated, ingressID, certManagerClusterIssuerAnnotation)
			assertIngressAnnotation(t, evaluated, ingressID, ingressSiblingAnnotation, ingressSiblingAnnotationValue)
			assertNoLiveIssuerIngressRelationship(t, evaluated, issuerID, ingressID)
		})

		t.Run(version+"/ClusterIssuer different namespaces", func(t *testing.T) {
			issuerID := uuid.Must(uuid.NewV4())
			ingressID := uuid.Must(uuid.NewV4())
			issuer := certManagerIssuerComponent(issuerID, "ClusterIssuer", "issuer-a", version)
			ingress := kubernetesIngressComponent(ingressID, map[string]interface{}{
				certManagerClusterIssuerAnnotation: "issuer-a",
				ingressSiblingAnnotation:           ingressSiblingAnnotationValue,
			})
			setComponentNamespace(issuer, "team-a")
			setComponentNamespace(ingress, "team-b")

			evaluated := evaluateCertManagerDesign(t, pattern.PatternFile{
				Components: []*component.ComponentDefinition{issuer, ingress},
			}, registered)
			assertIngressAnnotation(t, evaluated, ingressID, certManagerClusterIssuerAnnotation, "issuer-a")
			assertIngressAnnotationAbsent(t, evaluated, ingressID, certManagerIssuerAnnotation)
			assertLiveIssuerIngressRelationship(t, evaluated, issuerID, ingressID)
		})

		t.Run(version+"/Issuer omitted namespace", func(t *testing.T) {
			issuerID := uuid.Must(uuid.NewV4())
			ingressID := uuid.Must(uuid.NewV4())
			issuer := certManagerIssuerComponent(issuerID, "Issuer", "issuer-a", version)
			ingress := kubernetesIngressComponent(ingressID, map[string]interface{}{
				certManagerIssuerAnnotation: "issuer-a",
				ingressSiblingAnnotation:    ingressSiblingAnnotationValue,
			})
			setComponentNamespace(issuer, "team-a")

			evaluated := evaluateCertManagerDesign(t, pattern.PatternFile{
				Components: []*component.ComponentDefinition{issuer, ingress},
			}, registered)
			assertIngressAnnotation(t, evaluated, ingressID, certManagerIssuerAnnotation, "issuer-a")
			assertNoLiveIssuerIngressRelationship(t, evaluated, issuerID, ingressID)
		})
	}
}

// TestCertManagerIssuerIngressAnnotationDeletedEdgeStaysGone checks that deleting
// the active Issuer edge does not rediscover a different same-kind Issuer after
// reverse cleanup clears the annotation.
func TestCertManagerIssuerIngressAnnotationDeletedEdgeStaysGone(t *testing.T) {
	versions := []string{"v1.22.0", "v1.22.0-beta.0"}
	for _, version := range versions {
		t.Run(version, func(t *testing.T) {
			def := loadCertManagerIssuerIngressAnnotation(t, version)
			issuerAID := uuid.Must(uuid.NewV4())
			issuerBID := uuid.Must(uuid.NewV4())
			ingressID := uuid.Must(uuid.NewV4())
			relID := uuid.Must(uuid.NewV4())

			issuerA := certManagerIssuerComponent(issuerAID, "Issuer", "issuer-a", version)
			issuerB := certManagerIssuerComponent(issuerBID, "Issuer", "issuer-b", version)
			ingress := kubernetesIngressComponent(ingressID, map[string]interface{}{
				ingressSiblingAnnotation: ingressSiblingAnnotationValue,
			})
			setComponentNamespace(issuerA, "team-a")
			setComponentNamespace(issuerB, "team-a")
			setComponentNamespace(ingress, "team-a")
			rel := drawnIssuerIngressRelationship(t, def, "Issuer", issuerAID, ingressID, relID)

			registered := []*relationship.RelationshipDefinition{def}
			filled := evaluateCertManagerDesign(t, pattern.PatternFile{
				Components:    []*component.ComponentDefinition{issuerA, issuerB, ingress},
				Relationships: []*relationship.RelationshipDefinition{rel},
			}, registered)
			assertIngressAnnotation(t, filled, ingressID, certManagerIssuerAnnotation, "issuer-a")
			assertLiveIssuerIngressRelationship(t, filled, issuerAID, ingressID)
			assertNoLiveIssuerIngressRelationship(t, filled, issuerBID, ingressID)

			deleted := filled
			markRelationshipDeleted(t, &deleted, issuerAID, ingressID)
			cleaned := evaluateCertManagerDesign(t, deleted, registered)
			assertIngressAnnotationAbsent(t, cleaned, ingressID, certManagerIssuerAnnotation)
			assertIngressAnnotation(t, cleaned, ingressID, ingressSiblingAnnotation, ingressSiblingAnnotationValue)
			assertNoLiveIssuerIngressRelationship(t, cleaned, issuerAID, ingressID)
			assertNoLiveIssuerIngressRelationship(t, cleaned, issuerBID, ingressID)

			reevaluated := evaluateCertManagerDesign(t, cleaned, registered)
			assertIngressAnnotationAbsent(t, reevaluated, ingressID, certManagerIssuerAnnotation)
			assertIngressAnnotation(t, reevaluated, ingressID, ingressSiblingAnnotation, ingressSiblingAnnotationValue)
			assertNoLiveIssuerIngressRelationship(t, reevaluated, issuerAID, ingressID)
			assertNoLiveIssuerIngressRelationship(t, reevaluated, issuerBID, ingressID)
		})
	}
}

// TestCertManagerIssuerIngressAnnotationRestoredEndpointRediscovery checks that
// removing an Issuer and later restoring it under the same ID can rediscover
// the matching annotation edge.
func TestCertManagerIssuerIngressAnnotationRestoredEndpointRediscovery(t *testing.T) {
	version := "v1.22.0"
	def := loadCertManagerIssuerIngressAnnotation(t, version)
	issuerID := uuid.Must(uuid.NewV4())
	ingressID := uuid.Must(uuid.NewV4())
	relID := uuid.Must(uuid.NewV4())

	issuer := certManagerIssuerComponent(issuerID, "Issuer", "issuer-a", version)
	ingress := kubernetesIngressComponent(ingressID, map[string]interface{}{
		ingressSiblingAnnotation: ingressSiblingAnnotationValue,
	})
	setComponentNamespace(issuer, "team-a")
	setComponentNamespace(ingress, "team-a")
	rel := drawnIssuerIngressRelationship(t, def, "Issuer", issuerID, ingressID, relID)
	registered := []*relationship.RelationshipDefinition{def}

	filled := evaluateCertManagerDesign(t, pattern.PatternFile{
		Components:    []*component.ComponentDefinition{issuer, ingress},
		Relationships: []*relationship.RelationshipDefinition{rel},
	}, registered)
	assertIngressAnnotation(t, filled, ingressID, certManagerIssuerAnnotation, "issuer-a")

	withoutIssuer := filled
	withoutIssuer.Components = []*component.ComponentDefinition{componentByID(&withoutIssuer, ingressID)}
	omitted := evaluateCertManagerDesign(t, withoutIssuer, registered)
	assertNoLiveIssuerIngressRelationship(t, omitted, issuerID, ingressID)

	restored := omitted
	restored.Components = append(restored.Components, certManagerIssuerComponent(issuerID, "Issuer", "issuer-a", version))
	setComponentNamespace(componentByID(&restored, issuerID), "team-a")
	ingressAfter := componentByID(&restored, ingressID)
	if ingressAfter.Configuration["metadata"].(map[string]interface{})["annotations"] == nil {
		ingressAfter.Configuration["metadata"].(map[string]interface{})["annotations"] = map[string]interface{}{}
	}
	ingressAfter.Configuration["metadata"].(map[string]interface{})["annotations"].(map[string]interface{})[certManagerIssuerAnnotation] = "issuer-a"
	rediscovered := evaluateCertManagerDesign(t, restored, registered)
	assertLiveIssuerIngressRelationship(t, rediscovered, issuerID, ingressID)
	assertIngressAnnotation(t, rediscovered, ingressID, certManagerIssuerAnnotation, "issuer-a")
}

// TestCertManagerIssuerIngressAnnotationRelinkKeepsAnnotation checks that a new
// live edge for the same Issuer and Ingress is not undone by the previous
// deleted edge.
func TestCertManagerIssuerIngressAnnotationRelinkKeepsAnnotation(t *testing.T) {
	version := "v1.22.0"
	def := loadCertManagerIssuerIngressAnnotation(t, version)
	issuerID := uuid.Must(uuid.NewV4())
	ingressID := uuid.Must(uuid.NewV4())
	relID := uuid.Must(uuid.NewV4())

	issuer := certManagerIssuerComponent(issuerID, "Issuer", "issuer-a", version)
	ingress := kubernetesIngressComponent(ingressID, map[string]interface{}{
		ingressSiblingAnnotation: ingressSiblingAnnotationValue,
	})
	setComponentNamespace(issuer, "team-a")
	setComponentNamespace(ingress, "team-a")
	rel := drawnIssuerIngressRelationship(t, def, "Issuer", issuerID, ingressID, relID)
	registered := []*relationship.RelationshipDefinition{def}

	filled := evaluateCertManagerDesign(t, pattern.PatternFile{
		Components:    []*component.ComponentDefinition{issuer, ingress},
		Relationships: []*relationship.RelationshipDefinition{rel},
	}, registered)

	deleted := filled
	markRelationshipDeleted(t, &deleted, issuerID, ingressID)
	cleaned := evaluateCertManagerDesign(t, deleted, registered)
	assertIngressAnnotationAbsent(t, cleaned, ingressID, certManagerIssuerAnnotation)

	relinked := cleaned
	newRel := drawnIssuerIngressRelationship(t, def, "Issuer", issuerID, ingressID, uuid.Must(uuid.NewV4()))
	relinked.Relationships = append(relinked.Relationships, newRel)
	first := evaluateCertManagerDesign(t, relinked, registered)
	assertIngressAnnotation(t, first, ingressID, certManagerIssuerAnnotation, "issuer-a")
	assertLiveIssuerIngressRelationship(t, first, issuerID, ingressID)

	second := evaluateCertManagerDesign(t, first, registered)
	assertIngressAnnotation(t, second, ingressID, certManagerIssuerAnnotation, "issuer-a")
	assertLiveIssuerIngressRelationship(t, second, issuerID, ingressID)
}

func loadCertManagerIssuerIngressAnnotation(t *testing.T, version string) *relationship.RelationshipDefinition {
	t.Helper()
	path := filepath.Join(repoRoot(t), "models", "cert-manager", version, "v1.0.0", "relationships", "edge-non-binding-reference-issuer-ingress-annotation.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var def relationship.RelationshipDefinition
	if err := json.Unmarshal(raw, &def); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return &def
}

func certManagerIssuerComponent(id uuid.UUID, kind, name, version string) *component.ComponentDefinition {
	comp := &component.ComponentDefinition{
		DisplayName: name,
		Component:   component.Component{Kind: kind, Version: version},
		ModelReference: modelv1beta1.ModelReference{
			Name:  "cert-manager",
			Model: modelv1beta1.Model{Version: version},
		},
		Configuration: map[string]interface{}{
			"metadata": map[string]interface{}{"name": name},
		},
	}
	comp.ID = id
	return comp
}

func setComponentNamespace(comp *component.ComponentDefinition, namespace string) {
	comp.Configuration["metadata"].(map[string]interface{})["namespace"] = namespace
}

func kubernetesIngressComponent(id uuid.UUID, annotations map[string]interface{}) *component.ComponentDefinition {
	comp := &component.ComponentDefinition{
		DisplayName: "web",
		Component:   component.Component{Kind: "Ingress", Version: "v1"},
		ModelReference: modelv1beta1.ModelReference{
			Name:  "kubernetes",
			Model: modelv1beta1.Model{Version: "v1.38.0"},
		},
		Configuration: map[string]interface{}{
			"metadata": map[string]interface{}{
				"name":        "web",
				"annotations": annotations,
			},
		},
	}
	comp.ID = id
	return comp
}

func drawnIssuerIngressRelationship(
	t *testing.T,
	def *relationship.RelationshipDefinition,
	issuerKind string,
	fromID, toID, relID uuid.UUID,
) *relationship.RelationshipDefinition {
	t.Helper()
	raw, err := json.Marshal(def)
	if err != nil {
		t.Fatalf("copy relationship definition: %v", err)
	}
	var rel relationship.RelationshipDefinition
	if err := json.Unmarshal(raw, &rel); err != nil {
		t.Fatalf("copy relationship definition: %v", err)
	}
	if rel.Selectors == nil {
		t.Fatal("relationship definition has no selectors")
	}

	var matched relationship.SelectorSet
	for _, item := range *rel.Selectors {
		if len(item.Allow.From) == 0 || item.Allow.From[0].Kind == nil {
			continue
		}
		if *item.Allow.From[0].Kind != issuerKind {
			continue
		}
		from := item.Allow.From[0]
		to := item.Allow.To[0]
		from.ID = &fromID
		to.ID = &toID
		item.Allow.From = []relationship.SelectorItem{from}
		item.Allow.To = []relationship.SelectorItem{to}
		matched = append(matched, item)
	}
	if len(matched) != 1 {
		t.Fatalf("expected one %s selector in shipped definition, got %d", issuerKind, len(matched))
	}

	status := relationship.RelationshipDefinitionStatus(StatusApproved)
	rel.ID = relID
	rel.Selectors = &matched
	rel.Status = &status
	return &rel
}

func evaluateCertManagerDesign(
	t *testing.T,
	design pattern.PatternFile,
	registered []*relationship.RelationshipDefinition,
) pattern.PatternFile {
	t.Helper()
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}
	resp, err := NewGoEngine(log).EvaluateDesign(context.Background(), design, registered)
	if err != nil {
		t.Fatalf("EvaluateDesign failed: %v", err)
	}
	return resp.Design
}

func renameComponent(t *testing.T, design *pattern.PatternFile, id uuid.UUID, name string) {
	t.Helper()
	comp := componentByID(design, id)
	if comp == nil {
		t.Fatalf("component %s missing after evaluation", id)
	}
	comp.DisplayName = name
}

func markRelationshipDeleted(t *testing.T, design *pattern.PatternFile, fromID, toID uuid.UUID) {
	t.Helper()
	marked := 0
	for _, rel := range design.Relationships {
		if fromComponentID(rel) == fromID.String() && toComponentID(rel) == toID.String() {
			setRelStatus(rel, StatusDeleted)
			marked++
		}
	}
	if marked == 0 {
		t.Fatalf("no Issuer/Ingress relationship found for %s -> %s", fromID, toID)
	}
}

func assertLiveIssuerIngressRelationship(t *testing.T, design pattern.PatternFile, fromID, toID uuid.UUID) {
	t.Helper()
	for _, rel := range design.Relationships {
		if getRelStatus(rel) == StatusDeleted {
			continue
		}
		if fromComponentID(rel) == fromID.String() && toComponentID(rel) == toID.String() {
			return
		}
	}
	t.Fatalf("expected live Issuer/Ingress relationship for %s -> %s", fromID, toID)
}

func assertNoLiveIssuerIngressRelationship(t *testing.T, design pattern.PatternFile, fromID, toID uuid.UUID) {
	t.Helper()
	for _, rel := range design.Relationships {
		if getRelStatus(rel) == StatusDeleted {
			continue
		}
		if fromComponentID(rel) == fromID.String() && toComponentID(rel) == toID.String() {
			t.Fatalf("expected deleted issuer edge to stay gone, found relationship %s with status %s", rel.ID, getRelStatus(rel))
		}
	}
}

func ingressAnnotations(t *testing.T, design pattern.PatternFile, ingressID uuid.UUID) map[string]interface{} {
	t.Helper()
	comp := componentByID(&design, ingressID)
	if comp == nil {
		t.Fatal("Ingress missing after evaluation")
	}
	meta, ok := comp.Configuration["metadata"].(map[string]interface{})
	if !ok {
		t.Fatal("Ingress metadata missing after evaluation")
	}
	annotations, ok := meta["annotations"].(map[string]interface{})
	if !ok {
		return map[string]interface{}{}
	}
	return annotations
}

func assertIngressAnnotation(t *testing.T, design pattern.PatternFile, ingressID uuid.UUID, key, want string) {
	t.Helper()
	got, present := ingressAnnotations(t, design, ingressID)[key]
	if !present {
		t.Fatalf("expected annotation %q to be %q, but it was absent", key, want)
	}
	if got != want {
		t.Fatalf("annotation %q = %v, want %q", key, got, want)
	}
}

func assertIngressAnnotationAbsent(t *testing.T, design pattern.PatternFile, ingressID uuid.UUID, key string) {
	t.Helper()
	if got, present := ingressAnnotations(t, design, ingressID)[key]; present {
		t.Fatalf("expected annotation %q to be absent, still holds %v", key, got)
	}
}
