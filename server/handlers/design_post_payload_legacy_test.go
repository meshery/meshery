package handlers

import (
	"encoding/json"
	"testing"

	"github.com/gofrs/uuid"
)

// A client still holding a design in the pre-v1.3.152 wire shape (snake_case
// model and registrant keys) must not lose the registrant when it saves.
func TestDesignPostPayload_UnmarshalKeepsLegacyRegistrant(t *testing.T) {
	const legacy = `{"components":[{"model":{"connection_id":"44444444-4444-4444-4444-444444444444","registrant":{"id":"44444444-4444-4444-4444-444444444444","user_id":"55555555-5555-5555-5555-555555555555"}}}]}`
	for _, key := range []string{"designFile", "patternFile", "design_file", "pattern_file"} {
		var p DesignPostPayload
		if err := json.Unmarshal([]byte(`{"`+key+`":`+legacy+`}`), &p); err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		if len(p.DesignFile.Components) != 1 {
			t.Fatalf("%s: components = %d", key, len(p.DesignFile.Components))
		}
		m := p.DesignFile.Components[0].Model
		if m.RegistrantId != uuid.FromStringOrNil("44444444-4444-4444-4444-444444444444") {
			t.Fatalf("%s: registrantId = %v", key, m.RegistrantId)
		}
		if m.Registrant.Owner == nil || *m.Registrant.Owner != uuid.FromStringOrNil("55555555-5555-5555-5555-555555555555") {
			t.Fatalf("%s: owner = %v", key, m.Registrant.Owner)
		}
	}
}
