package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	qri "github.com/qri-io/jsonschema"
)

// Control: qri-io without server/models/pattern/jsonschema's global mutex.
// Run with QRI_CONTROL=1; expected to report a data race.
func TestQriConcurrentTwoSchemasNoLock(t *testing.T) {
	if os.Getenv("QRI_CONTROL") == "" {
		t.Skip("set QRI_CONTROL=1 to run the race control")
	}
	// Pre-#24533 shape: one shared schema instance (GlobalJSONSchema), filled
	// by json.Unmarshal on every call, with a lock only around ValidateBytes.
	shared := &qri.Schema{}
	checkConcurrent(t, func(schema []byte, cfg map[string]interface{}) error {
		s := shared
		if err := json.Unmarshal(schema, s); err != nil {
			return err
		}
		b, _ := json.Marshal(cfg)
		errs, err := s.ValidateBytes(context.Background(), b)
		if err != nil {
			return err
		}
		if len(errs) > 0 {
			return fmt.Errorf("%v", errs)
		}
		return nil
	})
}
