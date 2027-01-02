package organizations

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

func TestListOrganizations(t *testing.T) {
	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currentDirectory := filepath.Dir(filename)

	// test scenarios for fetching data
	tests := []utils.MesheryListCommandTest{
		{
			Name:             "List organizations without providing organization ID",
			Args:             []string{"list"},
			URL:              fmt.Sprintf("/%s?page=0&pagesize=10", organizationsApiPath),
			Fixture:          "list.organization.response.golden",
			ExpectedResponse: "list.organization.golden",
			ExpectError:      false,
		},
		{
			Name:             "given --search when organization list then the search is sent trimmed",
			Args:             []string{"list", "--search", " lay "},
			URL:              fmt.Sprintf("/%s?page=0&pagesize=10&search=lay", organizationsApiPath),
			Fixture:          "list.organization.search.response.golden",
			ExpectedResponse: "list.organization.search.golden",
		},
		{
			Name:             "given --count and --search when organization list then only the matching organizations are counted",
			Args:             []string{"list", "--count", "--search", "lay"},
			URL:              fmt.Sprintf("/%s?page=0&pagesize=10&search=lay", organizationsApiPath),
			Fixture:          "list.organization.search.count.response.golden",
			ExpectedResponse: "list.organization.search.count.golden",
		},
		{
			Name:             "given extra positional arguments when organization list then throw error",
			Args:             []string{"list", "extra-arg"},
			URL:              "",
			Fixture:          "list.organization.response.golden",
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", listUsageMsg)),
		},
		{
			Name:             "given --page 0 when organization list then throw invalid flag error",
			Args:             []string{"list", "--page", "0"},
			URL:              "",
			Fixture:          "list.organization.response.golden",
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --page '0'")),
		},
		{
			Name:             "given a negative --page when organization list then throw invalid flag error",
			Args:             []string{"list", "--page", "-1"},
			URL:              "",
			Fixture:          "list.organization.response.golden",
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --page '-1'")),
		},
		{
			Name:             "given --pagesize 0 when organization list then throw invalid flag error",
			Args:             []string{"list", "--pagesize", "0"},
			URL:              "",
			Fixture:          "list.organization.response.golden",
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --pagesize '0'")),
		},
		{
			Name:             "given a negative --pagesize when organization list then throw invalid flag error",
			Args:             []string{"list", "--pagesize", "-1"},
			URL:              "",
			Fixture:          "list.organization.response.golden",
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --pagesize '-1'")),
		},
		{
			Name:             "given valid --page and --pagesize when organization list then list organizations",
			Args:             []string{"list", "--page", "2", "--pagesize", "5"},
			URL:              fmt.Sprintf("/%s?page=1&pagesize=5", organizationsApiPath),
			Fixture:          "list.organization.response.golden",
			ExpectedResponse: "list.organization.page2.golden",
			ExpectError:      false,
		},
		{
			Name:             "given a legacy non-UUID organization ID when organization list then list organizations",
			Args:             []string{"list"},
			URL:              fmt.Sprintf("/%s?page=0&pagesize=10", organizationsApiPath),
			Fixture:          "list.organization.legacy-id.response.golden",
			ExpectedResponse: "list.organization.legacy-id.golden",
			ExpectError:      false,
		},
	}

	mesheryctlflags.InitValidators(OrgCmd)
	utils.InvokeMesheryctlTestListCommand(t, update, OrgCmd, tests, currentDirectory, "organization")
}

func TestProcessOrgData_NilResponse(t *testing.T) {
	rows, total := processOrgData(nil)
	if len(rows) != 0 {
		t.Fatalf("expected 0 rows, got %d", len(rows))
	}
	if total != 0 {
		t.Fatalf("expected total 0, got %d", total)
	}
}

func TestOrganizationsPageUnmarshal(t *testing.T) {
	const (
		legacyID = "1a2B3c4D5e6F7g8H9i0J"
		uuidID   = "d475eb6c-e26c-4eb6-b110-22653de9b2fd"
	)

	// The legacy page uses snake_case count keys, and both the id and owner of
	// the first organization are non-UUID strings.
	body := fmt.Sprintf(`{
		"page": 2,
		"page_size": 3,
		"total_count": 2,
		"organizations": [
			{"id": %q, "name": "legacy", "owner": %q, "createdAt": "2024-03-16T01:39:35.179176Z"},
			{"id": %q, "name": "modern", "createdAt": "2024-03-16T01:39:35.179176Z"}
		]
	}`, legacyID, legacyID, uuidID)

	var page organizationsPage
	if err := json.Unmarshal([]byte(body), &page); err != nil {
		t.Fatalf("unmarshal organizations page: %v", err)
	}

	if page.TotalCount != 2 {
		t.Errorf("totalCount = %d, want 2", page.TotalCount)
	}
	if page.Page != 2 {
		t.Errorf("page = %d, want 2", page.Page)
	}
	if page.PageSize != 3 {
		t.Errorf("pageSize = %d, want 3", page.PageSize)
	}
	if len(page.Organizations) != 2 {
		t.Fatalf("got %d organizations, want 2", len(page.Organizations))
	}
	if got := page.Organizations[0].ID.String(); got != legacyID {
		t.Errorf("legacy ID = %q, want %q", got, legacyID)
	}
	if _, ok := page.Organizations[0].ID.UUID(); ok {
		t.Errorf("legacy ID %q was parsed as a UUID", legacyID)
	}
	if got := page.Organizations[1].ID.String(); got != uuidID {
		t.Errorf("UUID ID = %q, want %q", got, uuidID)
	}
	parsed, ok := page.Organizations[1].ID.UUID()
	if !ok {
		t.Fatalf("UUID ID %q was not parsed as a UUID", uuidID)
	}
	if parsed.String() != uuidID {
		t.Errorf("parsed UUID = %q, want %q", parsed, uuidID)
	}
}

func TestOrganizationIDUnmarshal(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		wantString string
		wantUUID   string
		wantParsed bool
	}{
		{
			name:       "legacy opaque ID",
			input:      "1a2B3c4D5e6F7g8H9i0J",
			wantString: "1a2B3c4D5e6F7g8H9i0J",
		},
		{
			name:       "canonical UUID",
			input:      "D475EB6C-E26C-4EB6-B110-22653DE9B2FD",
			wantString: "d475eb6c-e26c-4eb6-b110-22653de9b2fd",
			wantUUID:   "d475eb6c-e26c-4eb6-b110-22653de9b2fd",
			wantParsed: true,
		},
		{
			name:       "non-hyphenated UUID",
			input:      "d475eb6ce26c4eb6b11022653de9b2fd",
			wantString: "d475eb6c-e26c-4eb6-b110-22653de9b2fd",
			wantUUID:   "d475eb6c-e26c-4eb6-b110-22653de9b2fd",
			wantParsed: true,
		},
		{
			name:       "malformed UUID stays opaque",
			input:      "d475eb6c-e26c-4eb6-b110-22653de9b2f",
			wantString: "d475eb6c-e26c-4eb6-b110-22653de9b2f",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var id organizationID
			if err := json.Unmarshal([]byte(fmt.Sprintf("%q", tc.input)), &id); err != nil {
				t.Fatalf("unmarshal organization ID: %v", err)
			}
			if got := id.String(); got != tc.wantString {
				t.Errorf("String() = %q, want %q", got, tc.wantString)
			}
			parsed, ok := id.UUID()
			if ok != tc.wantParsed {
				t.Errorf("UUID() parsed = %t, want %t", ok, tc.wantParsed)
			}
			if tc.wantParsed && parsed.String() != tc.wantUUID {
				t.Errorf("UUID() = %q, want %q", parsed, tc.wantUUID)
			}
		})
	}
}

func TestOrganizationsPageUnmarshal_CanonicalCountKeysWin(t *testing.T) {
	var page organizationsPage
	if err := json.Unmarshal([]byte(`{"totalCount": 5, "total_count": 9, "pageSize": 2, "page_size": 7}`), &page); err != nil {
		t.Fatalf("unmarshal organizations page: %v", err)
	}
	if page.TotalCount != 5 {
		t.Errorf("totalCount = %d, want 5", page.TotalCount)
	}
	if page.PageSize != 2 {
		t.Errorf("pageSize = %d, want 2", page.PageSize)
	}
}

func TestProcessOrgData(t *testing.T) {
	createdAt := time.Date(2024, 3, 16, 1, 39, 35, 0, time.UTC)
	page := &organizationsPage{
		Organizations: []organizationListItem{
			{ID: parseOrganizationID("1a2B3c4D5e6F7g8H9i0J"), Name: "legacy", CreatedAt: createdAt},
			{ID: parseOrganizationID("d475eb6c-e26c-4eb6-b110-22653de9b2fd"), Name: "modern", CreatedAt: createdAt},
		},
		TotalCount: 2,
	}

	rows, total := processOrgData(page)
	if total != 2 {
		t.Errorf("total = %d, want 2", total)
	}
	if len(rows) != 2 {
		t.Fatalf("got %d rows, want 2", len(rows))
	}
	if rows[0][0] != "1a2B3c4D5e6F7g8H9i0J" {
		t.Errorf("legacy row ID = %q, want %q", rows[0][0], "1a2B3c4D5e6F7g8H9i0J")
	}
	if rows[1][0] != "d475eb6c-e26c-4eb6-b110-22653de9b2fd" {
		t.Errorf("UUID row ID = %q, want %q", rows[1][0], "d475eb6c-e26c-4eb6-b110-22653de9b2fd")
	}
	if rows[0][2] != "2024-03-16 01:39:35" {
		t.Errorf("created-at = %q, want %q", rows[0][2], "2024-03-16 01:39:35")
	}
}
