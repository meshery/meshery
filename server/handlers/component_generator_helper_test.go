package handlers

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestAppendStringField(t *testing.T) {
	t.Run("appends to existing []string", func(t *testing.T) {
		m := map[string]interface{}{"name": []string{"a.yaml"}}
		appendStringField(m, "name", "b.yaml")
		assert.Equal(t, []string{"a.yaml", "b.yaml"}, m["name"])
	})

	t.Run("promotes existing string to []string", func(t *testing.T) {
		m := map[string]interface{}{"name": "a.yaml"}
		appendStringField(m, "name", "b.yaml")
		assert.Equal(t, []string{"a.yaml", "b.yaml"}, m["name"])
	})

	t.Run("handles nil or unexpected type without panicking", func(t *testing.T) {
		m := map[string]interface{}{"name": nil, "entityType": 123}
		assert.NotPanics(t, func() {
			appendStringField(m, "name", "b.yaml")
			appendStringField(m, "entityType", "Component")
			appendStringField(m, "missing", "c.yaml")
		})
		assert.Equal(t, []string{"b.yaml"}, m["name"])
		assert.Equal(t, []string{"Component"}, m["entityType"])
		assert.Equal(t, []string{"c.yaml"}, m["missing"])
	})
}
