// Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package organizations

import (
	"encoding/json"
	"time"

	"github.com/gofrs/uuid"
)

// organizationID is an organization identifier exactly as the provider
// returns it. Current providers issue UUIDs, but older deployments still hold
// opaque legacy IDs (a 20 character string in issue #15302), so the CLI parses
// UUID values and keeps any other value verbatim as an opaque string.
type organizationID struct {
	uuid   uuid.UUID
	raw    string
	parsed bool
}

func parseOrganizationID(value string) organizationID {
	if parsed, err := uuid.FromString(value); err == nil {
		return organizationID{uuid: parsed, parsed: true}
	}
	return organizationID{raw: value}
}

func (id organizationID) String() string {
	if id.parsed {
		return id.uuid.String()
	}
	return id.raw
}

func (id organizationID) UUID() (uuid.UUID, bool) {
	return id.uuid, id.parsed
}

func (id *organizationID) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	*id = parseOrganizationID(value)
	return nil
}

// organizationListItem is the part of an organization that the CLI displays.
// Fields the CLI does not show (owner, metadata, ...) are deliberately left
// out: several of them are UUID-typed in the provider contract too, and
// ignoring them keeps a legacy ID in any of them from failing the listing.
type organizationListItem struct {
	ID        organizationID `json:"id"`
	Name      string         `json:"name"`
	CreatedAt time.Time      `json:"createdAt"`
}

// organizationsPage is a provider page of organizations. It mirrors
// models.OrganizationsPage but holds UUID IDs as UUIDs, legacy IDs as opaque
// strings, and accepts the same camelCase and legacy snake_case count keys.
type organizationsPage struct {
	Organizations []organizationListItem
	TotalCount    int
	Page          uint64
	PageSize      uint64
}

func (p *organizationsPage) UnmarshalJSON(data []byte) error {
	var raw struct {
		Organizations    []organizationListItem `json:"organizations"`
		TotalCount       *int                   `json:"totalCount"`
		TotalCountLegacy *int                   `json:"total_count"`
		Page             uint64                 `json:"page"`
		PageSize         *uint64                `json:"pageSize"`
		PageSizeLegacy   *uint64                `json:"page_size"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}

	p.Organizations = raw.Organizations
	p.Page = raw.Page
	// Canonical keys win when both spellings are present.
	p.TotalCount = 0
	switch {
	case raw.TotalCount != nil:
		p.TotalCount = *raw.TotalCount
	case raw.TotalCountLegacy != nil:
		p.TotalCount = *raw.TotalCountLegacy
	}
	p.PageSize = 0
	switch {
	case raw.PageSize != nil:
		p.PageSize = *raw.PageSize
	case raw.PageSizeLegacy != nil:
		p.PageSize = *raw.PageSizeLegacy
	}
	return nil
}
