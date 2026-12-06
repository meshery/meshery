package models

import (
	"fmt"
	"sync"

	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	"gorm.io/gorm/schema"
)

const legacyConnectionTypeColumn = "connection_type"

// meshery/schemas v1.3.135 moved Connection.ConnectionType from the
// connection_type column to type, so the name is read from the struct tag
// rather than written into queries.
var connectionTypeColumn = sync.OnceValue(func() string {
	s, err := schema.Parse(&connections.Connection{}, &sync.Map{}, schema.NamingStrategy{})
	if err != nil {
		panic(fmt.Sprintf("parse connections.Connection: %v", err))
	}
	field := s.LookUpField("ConnectionType")
	if field == nil {
		panic("connections.Connection has no ConnectionType field")
	}
	return field.DBName
})

// migrateConnectionTypeColumn copies each connection's type into the column
// the struct now reads, for rows that only have it in the old column.
func migrateConnectionTypeColumn(db *database.Handler) error {
	return copyLegacyConnectionType(db, connectionTypeColumn())
}

// copyLegacyConnectionType fills only empty target values. Once the struct
// reads the new column, that column is authoritative and connection_type is a
// stale pre-upgrade snapshot, so overwriting differing values on every start
// would undo post-upgrade writes.
func copyLegacyConnectionType(db *database.Handler, typeColumn string) error {
	if typeColumn == legacyConnectionTypeColumn || !db.Migrator().HasColumn("connections", legacyConnectionTypeColumn) {
		return nil
	}
	err := db.Exec(fmt.Sprintf(
		"UPDATE connections SET %[1]s = %[2]s WHERE (%[1]s IS NULL OR %[1]s = '') AND %[2]s IS NOT NULL AND %[2]s <> ''",
		typeColumn, legacyConnectionTypeColumn,
	)).Error
	if err != nil {
		return ErrMigrateConnectionTypeColumn(err)
	}
	return nil
}
