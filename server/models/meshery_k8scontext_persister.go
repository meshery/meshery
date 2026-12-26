package models

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// MesheryK8sContextPersister is the persister for persisting
// applications on the database
type MesheryK8sContextPersister struct {
	DB *database.Handler
}

func (mkcp *MesheryK8sContextPersister) hasDB() bool {
	return mkcp != nil && mkcp.DB != nil && mkcp.DB.DB != nil
}

// MesheryK8sContextPage represents a page of contexts
type MesheryK8sContextPage struct {
	Page       uint64        `json:"page"`
	PageSize   uint64        `json:"pageSize"`
	TotalCount int           `json:"totalCount"`
	Contexts   []*K8sContext `json:"contexts"`
}

// GetMesheryK8sContexts returns all of the contexts
func (mkcp *MesheryK8sContextPersister) GetMesheryK8sContexts(search, order string, page, pageSize uint64) ([]byte, error) {
	return mkcp.GetMesheryK8sContextsWithStatus(search, order, page, pageSize, "")
}

// GetMesheryK8sContextsWithStatus returns contexts filtered optionally by their connection status.
// When status is empty, no connection status filter is applied. Before SanitizeOrderInput runs,
// single-token order values default to ascending and two-token values normalize internal whitespace
// to a single space. A nil receiver, DB handler, or underlying DB returns ErrDBConnection.
func (mkcp *MesheryK8sContextPersister) GetMesheryK8sContextsWithStatus(search, order string, page, pageSize uint64, status string) ([]byte, error) {
	if !mkcp.hasDB() {
		return nil, ErrDBConnection
	}

	if fields := strings.Fields(order); len(fields) == 1 {
		order = fields[0] + " asc"
	} else if len(fields) == 2 {
		order = strings.Join(fields, " ")
	}
	order = SanitizeOrderInput(order, []string{"created_at", "updated_at", "name"})

	orderCol := clause.OrderByColumn{
		Column: clause.Column{
			Table: "k8s_contexts",
			Name:  "updated_at",
		},
		Desc: true,
	}

	if order != "" {
		parts := strings.Split(order, " ")
		if len(parts) == 2 {
			orderCol.Column.Name = parts[0]
			orderCol.Desc = strings.ToLower(parts[1]) == "desc"
		}
	}

	count := int64(0)
	contexts := []*K8sContext{}

	query := mkcp.DB.Order(orderCol)

	if search != "" {
		like := "%" + strings.ToLower(search) + "%"
		query = query.Where("(lower(k8s_contexts.name) like ?)", like)
	}

	if status != "" && mkcp.DB.Migrator().HasTable(&connections.Connection{}) {
		query = query.Joins("JOIN connections ON connections.id = k8s_contexts.connection_id").Where("connections.status = ?", status)
	}

	if err := query.Model(K8sContext{}).Count(&count).Error; err != nil {
		return nil, ErrDBRead(err)
	}

	if err := Paginate(uint(page), uint(pageSize))(query).Find(&contexts).Error; err != nil {
		return nil, ErrDBRead(err)
	}

	mesheryK8sContextPage := MesheryK8sContextPage{
		Page:       page,
		PageSize:   pageSize,
		TotalCount: int(count),
		Contexts:   contexts,
	}

	resp, err := json.Marshal(mesheryK8sContextPage)
	if err != nil {
		return nil, ErrMarshal(err, "k8s context page")
	}
	return resp, nil
}

// SaveMesheryK8sContext persists the context, deriving its ID when unset. It returns
// ErrDBConnection when the receiver, DB handler, or underlying DB is nil,
// ErrContextAlreadyPersisted when a context with that ID already exists, and ErrDBRead on other lookup errors.
func (mkcp *MesheryK8sContextPersister) SaveMesheryK8sContext(mkc K8sContext) (connections.Connection, error) {
	conn := connections.Connection{}
	if !mkcp.hasDB() {
		return conn, ErrDBConnection
	}
	if mkc.ID == "" {
		id, err := K8sContextGenerateID(mkc)
		if err != nil {
			return conn, ErrContextID
		}

		mkc.ID = id
	}

	// Perform the operation in a transaction
	err := mkcp.DB.Transaction(func(tx *gorm.DB) error {
		var mesheryK8sContext K8sContext

		// Check if there is already an entry for this context
		err := tx.First(&mesheryK8sContext, "id = ?", mkc.ID).Error
		if err == nil {
			return ErrContextAlreadyPersisted
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrDBRead(err)
		}

		return tx.Save(&mkc).Error
	})

	return conn, err
}

// GetMesheryK8sContext returns the context matching the given ID, falling back to
// matching ConnectionID only when no direct ID match is found. It returns
// ErrDBConnection when the receiver, DB handler, or underlying DB is nil, ErrResultNotFound
// when neither ID nor ConnectionID matches a record, and ErrDBRead for other lookup errors.
func (mkcp *MesheryK8sContextPersister) GetMesheryK8sContext(id string) (K8sContext, error) {
	var mesheryK8sContext K8sContext
	if !mkcp.hasDB() {
		return mesheryK8sContext, ErrDBConnection
	}

	err := mkcp.DB.Where("id = ?", id).First(&mesheryK8sContext).Error
	if err == nil {
		return mesheryK8sContext, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return mesheryK8sContext, ErrDBRead(err)
	}
	err = mkcp.DB.Where("connection_id = ?", id).First(&mesheryK8sContext).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return mesheryK8sContext, ErrResultNotFound(err)
		}
		return mesheryK8sContext, ErrDBRead(err)
	}
	return mesheryK8sContext, nil
}
