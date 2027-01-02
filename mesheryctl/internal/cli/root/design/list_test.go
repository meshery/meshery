package design

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/schemas/models/core"
	pattern "github.com/meshery/schemas/models/v1beta3/design"
)

func TestDesignListCmd(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)

	// test scenarios for fetching data
	tests := []utils.MesheryListCommandTest{
		{
			Name:             "given no arguments provided when design list then design list is displayed",
			Args:             []string{"list", "--page", "1"},
			ExpectedResponse: "list.design.output.golden",
			Fixture:          "list.design.api.response.golden",
			URL:              "/api/pattern?page=0&pagesize=10",
			ExpectError:      false,
		},
		{
			Name:             "given --catalog when design list then the catalog designs are displayed",
			Args:             []string{"list", "--catalog", "--page", "1"},
			ExpectedResponse: "list.design.catalog.output.golden",
			Fixture:          "list.design.catalog.api.response.golden",
			URL:              "/api/pattern/catalog?page=0&pagesize=10",
			ExpectError:      false,
		},
		{
			Name:             "given --catalog and --count when design list then only the catalog count is displayed",
			Args:             []string{"list", "--catalog", "--count"},
			ExpectedResponse: "list.design.catalog.count.output.golden",
			Fixture:          "list.design.catalog.api.response.golden",
			URL:              "/api/pattern/catalog?page=0&pagesize=10",
			ExpectError:      false,
		},
		{
			Name:             "given extra positional arguments when design list then throw error",
			Args:             []string{"list", "extra-arg"},
			ExpectedResponse: "",
			Fixture:          "list.design.api.response.golden",
			URL:              "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", listUsageMsg)),
		},
		{
			Name:             "given --page 0 when design list then throw invalid flag error",
			Args:             []string{"list", "--page", "0"},
			ExpectedResponse: "",
			URL:              "",
			Fixture:          "list.design.api.response.golden",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --page '0'")),
		},
		{
			Name:             "given a negative --page when design list then throw invalid flag error",
			Args:             []string{"list", "--page", "-1"},
			ExpectedResponse: "",
			URL:              "",
			Fixture:          "list.design.api.response.golden",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --page '-1'")),
		},
		{
			Name:             "given --pagesize 0 when design list then throw invalid flag error",
			Args:             []string{"list", "--pagesize", "0"},
			ExpectedResponse: "",
			URL:              "",
			Fixture:          "list.design.api.response.golden",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --pagesize '0'")),
		},
		{
			Name:             "given a negative --pagesize when design list then throw invalid flag error",
			Args:             []string{"list", "--pagesize", "-1"},
			ExpectedResponse: "",
			URL:              "",
			Fixture:          "list.design.api.response.golden",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --pagesize '-1'")),
		},
	}

	mesheryctlflags.InitValidators(DesignCmd)
	utils.InvokeMesheryctlTestListCommand(t, update, DesignCmd, tests, currDir, "design")
}

func TestProcessDesignDataNilFields(t *testing.T) {
	origProvider := provider
	origVerbose := verbose
	defer func() {
		provider = origProvider
		verbose = origVerbose
	}()

	ts := time.Date(2025, time.January, 2, 3, 4, 5, 0, time.UTC)
	designID := core.Uuid{0x12, 0x34, 0x56, 0x78, 0x90, 0xab, 0xcd, 0xef, 0x12, 0x34, 0x56, 0x78, 0x90, 0xab, 0xcd, 0xef}
	userID := core.Uuid{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff, 0x00, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88, 0x99}

	rows, count := processDesignData(nil)
	if rows != nil || count != 0 {
		t.Fatalf("processDesignData(nil) = (%v, %d), want (nil, 0)", rows, count)
	}

	tests := []struct {
		name      string
		provider  string
		isVerbose bool
		pattern   pattern.MesheryPattern
		wantRow   []string
	}{
		{
			name:      "remote provider handles missing id, userId, and timestamps",
			provider:  "Meshery",
			isVerbose: false,
			pattern:   pattern.MesheryPattern{Name: "my-design.yaml"},
			wantRow:   []string{"N/A", "null", "my-design", "N/A", "N/A"},
		},
		{
			name:      "remote provider verbose handles missing id, userId, and timestamps",
			provider:  "Meshery",
			isVerbose: true,
			pattern:   pattern.MesheryPattern{Name: "my-design.yaml"},
			wantRow:   []string{"N/A", "null", "my-design", "N/A", "N/A"},
		},
		{
			name:      "local provider handles missing timestamps with valid id",
			provider:  "None",
			isVerbose: false,
			pattern:   pattern.MesheryPattern{ID: designID, Name: "local-design.yml"},
			wantRow:   []string{"12345678-90ab-cdef-1234-567890abcdef", "local-design", "N/A", "N/A"},
		},
		{
			name:     "a dot that is not a file extension stays in the name",
			provider: "None",
			pattern:  pattern.MesheryPattern{ID: designID, Name: "istio-1.20"},
			wantRow:  []string{"12345678-90ab-cdef-1234-567890abcdef", "istio-1.20", "N/A", "N/A"},
		},
		{
			name:     "a version suffix stays in the name",
			provider: "None",
			pattern:  pattern.MesheryPattern{ID: designID, Name: "app.v2"},
			wantRow:  []string{"12345678-90ab-cdef-1234-567890abcdef", "app.v2", "N/A", "N/A"},
		},
		{
			name:     "a design file suffix is removed regardless of case",
			provider: "None",
			pattern:  pattern.MesheryPattern{ID: designID, Name: "My-Design.YAML"},
			wantRow:  []string{"12345678-90ab-cdef-1234-567890abcdef", "My-Design", "N/A", "N/A"},
		},
		{
			name:      "remote provider verbose formats populated fields",
			provider:  "Meshery",
			isVerbose: true,
			pattern:   pattern.MesheryPattern{ID: designID, UserId: userID, Name: "full-design.yaml", CreatedAt: ts, UpdatedAt: ts},
			wantRow:   []string{"12345678-90ab-cdef-1234-567890abcdef", "aabbccdd-eeff-0011-2233-445566778899", "full-design", "01-02-2025 03:04:05", "01-02-2025 03:04:05"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			provider = tt.provider
			verbose = tt.isVerbose
			total := 343
			gotRows, gotCount := processDesignData(&pattern.MesheryPatternPage{
				Patterns:   &[]pattern.MesheryPattern{tt.pattern},
				TotalCount: &total,
			})
			if gotCount != int64(total) {
				t.Fatalf("gotCount = %d, want %d", gotCount, total)
			}
			want := [][]string{tt.wantRow}
			if !reflect.DeepEqual(gotRows, want) {
				t.Errorf("gotRows = %#v, want %#v", gotRows, want)
			}
		})
	}
}

func TestProcessDesignDataOptionalFields(t *testing.T) {
	originalProvider := provider
	provider = "Meshery"
	t.Cleanup(func() { provider = originalProvider })

	tests := []struct {
		name      string
		response  string
		wantRows  [][]string
		wantCount int64
	}{
		{
			name:      "count without patterns",
			response:  `{"totalCount":343}`,
			wantCount: 343,
		},
		{
			name:     "null patterns and total",
			response: `{"patterns":null,"totalCount":null}`,
		},
		{
			name:     "null identifiers and timestamps without a total",
			response: `{"patterns":[{"id":null,"userId":null,"name":"example.yaml","createdAt":null,"updatedAt":null}]}`,
			wantRows: [][]string{{"N/A", "null", "example", "N/A", "N/A"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var page pattern.MesheryPatternPage
			if err := json.Unmarshal([]byte(tt.response), &page); err != nil {
				t.Fatal(err)
			}
			rows, count := processDesignData(&page)
			if count != tt.wantCount || !reflect.DeepEqual(rows, tt.wantRows) {
				t.Errorf("got (%v, %d), want (%v, %d)", rows, count, tt.wantRows, tt.wantCount)
			}
		})
	}
}
