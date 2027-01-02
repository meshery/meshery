package models

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/meshery/meshery/server/helpers/utils"
	"github.com/meshery/meshery/server/internal/sql"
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
// When status is empty, no connection status filter is applied.
func (mkcp *MesheryK8sContextPersister) GetMesheryK8sContextsWithStatus(search, order string, page, pageSize uint64, status string) ([]byte, error) {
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

	for _, ctx := range contexts {
		if err := decryptK8sContext(ctx); err != nil {
			return nil, ErrDBRead(err)
		}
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
// ErrContextAlreadyPersisted when a context with that ID already exists.
func (mkcp *MesheryK8sContextPersister) SaveMesheryK8sContext(mkc K8sContext) (connections.Connection, error) {
	conn := connections.Connection{}
	if mkc.ID == "" {
		id, err := K8sContextGenerateID(mkc)
		if err != nil {
			return conn, ErrContextID
		}

		mkc.ID = id
	}

	if err := encryptK8sContext(&mkc); err != nil {
		return conn, err
	}

	// Perform the operation in a transaction
	err := mkcp.DB.Transaction(func(tx *gorm.DB) error {
		var mesheryK8sContext K8sContext

		// Check if there is already an entry for this context
		if err := tx.First(&mesheryK8sContext, "id = ?", mkc.ID).Error; err == nil {
			return ErrContextAlreadyPersisted
		}

		return tx.Save(&mkc).Error
	})

	return conn, err
}

// GetMesheryK8sContext returns the context matching the given ID, or falling back
// to matching ConnectionID if no direct ID match is found.
func (mkcp *MesheryK8sContextPersister) GetMesheryK8sContext(id string) (K8sContext, error) {
	var mesheryK8sContext K8sContext

	err := mkcp.DB.Where("id = ?", id).First(&mesheryK8sContext).Error
	if err == nil {
		return mesheryK8sContext, decryptK8sContext(&mesheryK8sContext)
	}
	err = mkcp.DB.Where("connection_id = ?", id).First(&mesheryK8sContext).Error
	if err != nil {
		return mesheryK8sContext, err
	}
	return mesheryK8sContext, decryptK8sContext(&mesheryK8sContext)
}

func encryptK8sContext(ctx *K8sContext) error {
	if ctx.Auth != nil {
		encrypted, err := utils.EncryptMapAtRest(map[string]interface{}(ctx.Auth))
		if err != nil {
			return fmt.Errorf("encrypt Kubernetes context auth: %w", err)
		}
		ctx.Auth = sql.Map(encrypted)
	}
	if ctx.Cluster != nil {
		encrypted, err := utils.EncryptMapAtRest(map[string]interface{}(ctx.Cluster))
		if err != nil {
			return fmt.Errorf("encrypt Kubernetes context cluster: %w", err)
		}
		ctx.Cluster = sql.Map(encrypted)
	}
	return nil
}

func decryptK8sContext(ctx *K8sContext) error {
	if ctx.Auth != nil {
		decrypted, err := utils.DecryptMapAtRest(map[string]interface{}(ctx.Auth))
		if err != nil {
			return fmt.Errorf("decrypt Kubernetes context %s auth: %w", ctx.ID, err)
		}
		ctx.Auth = sql.Map(decrypted)
	}
	if ctx.Cluster != nil {
		decrypted, err := utils.DecryptMapAtRest(map[string]interface{}(ctx.Cluster))
		if err != nil {
			return fmt.Errorf("decrypt Kubernetes context %s cluster: %w", ctx.ID, err)
		}
		ctx.Cluster = sql.Map(decrypted)
	}
	return nil
}
