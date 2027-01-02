package handlers

import (
	"strings"

	"github.com/meshery/meshery/server/models"
)

// The registry filters pass OrderOn straight to gorm.Order, so only columns
// that exist in the filter's joined tables may reach them. These lists were
// taken from the live registry schema, one per filter. A column that a filter
// does not expose is dropped rather than forwarded, because SQLite rejects it
// with "no such column" and the request would fail as a server error.
var (
	componentOrderColumns = []string{
		"id", "schema_version", "version", "display_name", "description",
		"model_id", "status", "created_at", "updated_at", "name",
		"category_id", "sub_category", "connection_id", "kind", "type",
		"sub_type", "model",
	}
	modelOrderColumns = []string{
		"schema_version", "version", "display_name", "description",
		"category_id", "registrant_id", "sub_category", "connection_id",
		"kind", "sub_type", "model",
	}
	categoryOrderColumns = []string{
		"id", "name",
	}
	relationshipOrderColumns = []string{
		"display_name", "description", "model_id", "created_at", "updated_at",
		"category_id", "sub_category", "connection_id", "kind", "type",
		"sub_type",
	}
	registrantOrderColumns = []string{
		"id", "name", "kind", "type", "sub_type", "status", "created_at",
		"updated_at", "credential_id", "entity", "registrant_id",
	}
	connectionDefinitionOrderColumns = []string{
		"id", "name", "description", "url", "credential_id", "type",
		"sub_type", "kind", "status", "created_at", "updated_at",
	}
)

// sanitizeRegistryOrder folds the client-supplied order and sort parameters
// into one allow-listed column and a normalized direction. It accepts either
// "column" with a separate sort value or "column direction" in order itself.
// Anything malformed or outside allowedColumns returns empty strings, which
// makes the filter fall back to its default order.
func sanitizeRegistryOrder(order, sort string, allowedColumns []string) (string, string) {
	fields := strings.Fields(order)
	if len(fields) == 0 || len(fields) > 2 {
		return "", ""
	}

	direction := sort
	if len(fields) == 2 {
		direction = fields[1]
	}

	sanitized := models.SanitizeOrderInput(fields[0]+" "+direction, allowedColumns)
	if sanitized == "" {
		return "", ""
	}

	columnAndDirection := strings.SplitN(sanitized, " ", 2)
	return columnAndDirection[0], columnAndDirection[1]
}
