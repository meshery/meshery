package designcompat

import (
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/encoding"
	design "github.com/meshery/schemas/models/v1beta3/design"
)

// Intent: reading and saving a design stored before schemas v1.3.152 must not
// drop the registrant id, owner or timestamps. The JSON below is the shape the
// v1.3.133 component wrote (snake_case model and registrant keys).
const legacyDesign = `{"id":"11111111-1111-1111-1111-111111111111","name":"old","schemaVersion":"designs.meshery.io/v1beta3","version":"0.0.1","components":[{"id":"22222222-2222-2222-2222-222222222222","displayName":"Deployment","component":{"kind":"Deployment","version":"apps/v1","schema":"{}"},"model":{"id":"33333333-3333-3333-3333-333333333333","name":"kubernetes","displayName":"Kubernetes","version":"1.30","connection_id":"44444444-4444-4444-4444-444444444444","components_count":7,"registrant":{"id":"44444444-4444-4444-4444-444444444444","name":"meshery","kind":"meshery","type":"platform","status":"registered","user_id":"55555555-5555-5555-5555-555555555555","created_at":"2025-03-04T05:06:07Z","updated_at":"2025-04-05T06:07:08Z"}}}],"relationships":[]}`

func decode(t *testing.T, raw string) design.PatternFile {
	t.Helper()
	normalized, err := NormalizeLegacyDesignKeys([]byte(raw))
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	var d design.PatternFile
	if err := encoding.Unmarshal(normalized, &d); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return d
}

func TestNormalizeLegacyDesignKeys_KeepsRegistrantOfAnOldDesign(t *testing.T) {
	m := decode(t, legacyDesign).Components[0].Model
	if want := uuid.FromStringOrNil("44444444-4444-4444-4444-444444444444"); m.RegistrantId != want || m.Registrant.ID != want {
		t.Fatalf("registrant id = %v / %v, want %v", m.RegistrantId, m.Registrant.ID, want)
	}
	if want := uuid.FromStringOrNil("55555555-5555-5555-5555-555555555555"); m.Registrant.Owner == nil || *m.Registrant.Owner != want {
		t.Fatalf("owner = %v, want %v", m.Registrant.Owner, want)
	}
	if want := time.Date(2025, 3, 4, 5, 6, 7, 0, time.UTC); !m.Registrant.CreatedAt.Equal(want) {
		t.Fatalf("createdAt = %v, want %v", m.Registrant.CreatedAt, want)
	}
	if want := time.Date(2025, 4, 5, 6, 7, 8, 0, time.UTC); !m.Registrant.UpdatedAt.Equal(want) {
		t.Fatalf("updatedAt = %v, want %v", m.Registrant.UpdatedAt, want)
	}
	if m.ComponentsCount != 7 {
		t.Fatalf("componentsCount = %d, want 7", m.ComponentsCount)
	}
}

func TestNormalizeLegacyDesignKeys_CurrentKeysWinAndCleanInputIsUntouched(t *testing.T) {
	current := `{"components":[{"model":{"registrantId":"44444444-4444-4444-4444-444444444444","connection_id":"66666666-6666-6666-6666-666666666666","registrant":{"owner":"55555555-5555-5555-5555-555555555555"}}}]}`
	if got := decode(t, current).Components[0].Model.RegistrantId; got != uuid.FromStringOrNil("44444444-4444-4444-4444-444444444444") {
		t.Fatalf("registrantId = %v, want the current key's value", got)
	}

	clean := []byte("name: x\ncomponents:\n- model:\n    registrantId: 44444444-4444-4444-4444-444444444444\n")
	out, err := NormalizeLegacyDesignKeys(clean)
	if err != nil || string(out) != string(clean) {
		t.Fatalf("clean input changed: %q, %v", out, err)
	}
}
