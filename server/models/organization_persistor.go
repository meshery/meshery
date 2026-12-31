package models

import (
	"encoding/json"
	"strings"

	"github.com/meshery/schemas/models/core"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/schemas/models/v1beta2/organization"
)

// OrganizationPersister is the persister for persisting
// organizations on the database
type OrganizationPersister struct {
	DB *database.Handler
}

// GetOrganizations returns one page of organizations, or every matching
// organization when all is set, in which case pageSize is ignored and the
// response reports the number of organizations returned. It returns
// ErrDBConnection when the persister or database handle is nil and propagates
// count and organization query errors.
func (op *OrganizationPersister) GetOrganizations(search, order string, page, pageSize uint64, all bool, updatedAfter string) ([]byte, error) {
	if op == nil || op.DB == nil || op.DB.DB == nil {
		return nil, ErrDBConnection
	}

	order = SanitizeOrderInput(order, []string{"created_at", "updated_at", "name"})

	if order == "" {
		order = defaultOrderUpdatedAtDesc
	}

	count := int64(0)
	organizations := []*organization.Organization{}

	query := op.DB.Where("updated_at > ?", updatedAfter).Order(order)

	if search != "" {
		like := "%" + strings.ToLower(search) + "%"
		query = query.Where("(lower(organizations.name) like ?)", like)
	}

	if err := query.Table("organizations").Count(&count).Error; err != nil {
		return nil, err
	}

	if all {
		if err := query.Find(&organizations).Error; err != nil {
			return nil, err
		}
		pageSize = uint64(len(organizations))
	} else {
		if err := Paginate(uint(page), uint(pageSize))(query).Find(&organizations).Error; err != nil {
			return nil, err
		}
	}

	organizationsPage := &OrganizationsPage{
		Page:          page,
		PageSize:      pageSize,
		TotalCount:    int(count),
		Organizations: organizations,
	}

	return marshalOrganizationsPage(organizationsPage), nil
}

func (op *OrganizationPersister) SaveOrganization(org *organization.Organization) ([]byte, error) {
	if org.ID == uuid.Nil {
		id, err := uuid.NewV4()
		if err != nil {
			return nil, ErrGenerateUUID(err)
		}

		org.ID = id
	}

	return marshalOrganizations([]organization.Organization{*org}), op.DB.Save(org).Error
}

func (op *OrganizationPersister) GetOrganzation(id core.Uuid) ([]byte, error) {
	var organization organization.Organization
	err := op.DB.First(&organization, id).Error
	return marshalOrganization(&organization), err
}

func (op *OrganizationPersister) GetOrganizationsCount() (int64, error) {
	var count int64
	if err := op.DB.Model(&organization.Organization{}).Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

func marshalOrganization(org *organization.Organization) []byte {
	res, _ := json.Marshal(org)

	return res
}

func marshalOrganizations(orgs []organization.Organization) []byte {
	res, _ := json.Marshal(orgs)

	return res
}

func marshalOrganizationsPage(orgsPage *OrganizationsPage) []byte {
	res, _ := json.Marshal(orgsPage)

	return res
}
