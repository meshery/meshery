package filter

import (
	"fmt"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	mkerrors "github.com/meshery/meshkit/errors"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/schemas/models/core"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

func TestViewCmd(t *testing.T) {
	mesheryctlflags.InitValidators(FilterCmd)

	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)

	ListTests := []utils.MesheryListCommandTest{
		{
			Name:             "Fetch Filter View",
			Args:             []string{"view", "KumaTest"},
			ExpectedResponse: "view.filter.output.golden",
			Fixture:          "view.filter.api.response.golden",
			URL:              "/api/filter",
			ExpectError:      false,
		},
		{
			Name:             "Fetch Kuma Filter View with ID",
			Args:             []string{"view", "957fbc9b-a655-4892-823d-375102a9587c"},
			ExpectedResponse: "view.id.filter.output.golden",
			Fixture:          "view.id.filter.api.response.golden",
			URL:              "/api/filter/957fbc9b-a655-4892-823d-375102a9587c",
			ExpectError:      false,
		},
	}

	utils.InvokeMesheryctlTestListCommand(t, update, FilterCmd, ListTests, currDir, "filter")
}

func TestFilterViewSaveCreatesFileWithExtension(t *testing.T) {
	mesheryctlflags.InitValidators(FilterCmd)

	const filterID = "957fbc9b-a655-4892-823d-375102a9587c"

	mesheryDir := utils.IsolateMesheryHome(t)

	run := utils.MesheryCommandRun{
		Cmd:        FilterCmd,
		Args:       []string{"view", filterID, "--output-format", "json", "--save"},
		CommandDir: utils.CallerDir(t),
		Mocks: []utils.MockURL{
			{
				URL:      "/api/filter",
				Response: "view.filter.api.response.golden",
			},
			{
				URL:      "/api/filter/" + filterID,
				Response: "view.id.filter.api.response.golden",
			},
		},
	}
	if _, err := utils.RunMesheryctlCommand(t, run); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	utils.AssertFileExists(t, filepath.Join(mesheryDir, "filter_KumaTest_957fbc9b.json"))
}

func TestSelectFilterByName(t *testing.T) {
	original := runFilterSelectPrompt
	t.Cleanup(func() { runFilterSelectPrompt = original })
	first := &models.MesheryFilter{Name: "auth"}
	second := &models.MesheryFilter{Name: "auth"}
	upper := &models.MesheryFilter{Name: "AUTH"}
	partial := &models.MesheryFilter{Name: "oauth2-proxy"}
	tests := []struct {
		name      string
		filters   []*models.MesheryFilter
		query     string
		want      *models.MesheryFilter
		wantError bool
		prompt    bool
	}{
		{"exact before substring", []*models.MesheryFilter{partial, first}, "auth", first, false, false},
		{"exact before case-insensitive", []*models.MesheryFilter{upper, first}, "auth", first, false, false},
		{"case-insensitive", []*models.MesheryFilter{upper}, "auth", upper, false, false},
		{"substring rejected", []*models.MesheryFilter{partial}, "auth", nil, true, false},
		{"duplicate exact prompts", []*models.MesheryFilter{first, second}, "auth", second, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			called := false
			runFilterSelectPrompt = func(_ string, _ []string) (int, error) { called = true; return 1, nil }
			got, err := selectFilterByName(tt.filters, tt.query)
			if (err != nil) != tt.wantError || got != tt.want || called != tt.prompt {
				t.Fatalf("got %v, err %v, prompted %v", got, err, called)
			}
		})
	}
}

func TestFetchFilterSearchPages(t *testing.T) {
	calls := 0
	got, err := fetchFilterPages("auth & token", false, func(raw string) (*models.MesheryFilterPage, error) {
		u, parseErr := url.Parse(raw)
		if parseErr != nil {
			t.Fatal(parseErr)
		}
		if u.Query().Get("search") != "auth & token" || u.Query().Get("page") != fmt.Sprint(calls) || u.Query().Get("pagesize") != "10000" {
			t.Fatalf("unexpected query %s", raw)
		}
		if !strings.Contains(raw, "search=auth+%26+token") {
			t.Fatalf("search term was not URL-escaped: %s", raw)
		}
		calls++
		if calls == 1 {
			return &models.MesheryFilterPage{PageSize: 1, TotalCount: 2, Filters: []*models.MesheryFilter{{Name: "partial"}}}, nil
		}
		return &models.MesheryFilterPage{PageSize: 1, TotalCount: 2, Filters: []*models.MesheryFilter{{Name: "auth & token"}}}, nil
	})
	if err != nil || calls != 2 || len(got.Filters) != 2 || got.Filters[1].Name != "auth & token" {
		t.Fatalf("pages=%d result=%v error=%v", calls, got, err)
	}
	if got.Page != 0 || got.PageSize != 2 || got.TotalCount != 2 {
		t.Fatalf("unexpected aggregate metadata: page=%d pageSize=%d total=%d", got.Page, got.PageSize, got.TotalCount)
	}
}

func TestFilterViewNotFoundReturnsTypedError(t *testing.T) {
	mesheryctlflags.InitValidators(FilterCmd)
	run := utils.MesheryCommandRun{Cmd: FilterCmd, Args: []string{"view", "xyz"}, CommandDir: utils.CallerDir(t), Mocks: []utils.MockURL{{URL: "/api/filter", Response: "view.nonexisting.filter.api.response.golden"}}}
	_, err := utils.RunMesheryctlCommand(t, run)
	if err == nil || mkerrors.GetCode(err) != ErrFilterNotFoundCode {
		t.Fatalf("got %v, want %s", err, ErrFilterNotFoundCode)
	}
}

func TestFetchFilterSearchDeduplicatesAndGuardsProgress(t *testing.T) {
	id1 := uuid.Must(uuid.NewV4())
	id2 := uuid.Must(uuid.NewV4())
	id3 := uuid.Must(uuid.NewV4())

	t.Run("rejects overlapping page that adds no new filter IDs", func(t *testing.T) {
		calls := 0
		_, err := fetchFilterPages("dup", false, func(string) (*models.MesheryFilterPage, error) {
			calls++
			if calls == 1 {
				return &models.MesheryFilterPage{
					PageSize:   2,
					TotalCount: 3,
					Filters: []*models.MesheryFilter{
						{ID: &id1, Name: "dup"},
						{ID: &id2, Name: "dup-other"},
					},
				}, nil
			}
			// Page 1 repeats an already-seen filter due to concurrent update shift.
			return &models.MesheryFilterPage{
				PageSize:   2,
				TotalCount: 3,
				Filters:    []*models.MesheryFilter{{ID: &id1, Name: "dup"}},
			}, nil
		})
		if err == nil || !strings.Contains(err.Error(), "incomplete filter results: received 2 of 3 filters") {
			t.Fatalf("expected incomplete filter search results error, got %v", err)
		}
	})

	t.Run("deduplicates repeated IDs while preserving distinct same-name filters", func(t *testing.T) {
		calls := 0
		got, err := fetchFilterPages("dup", false, func(string) (*models.MesheryFilterPage, error) {
			calls++
			if calls == 1 {
				return &models.MesheryFilterPage{
					PageSize:   2,
					TotalCount: 3,
					Filters: []*models.MesheryFilter{
						{ID: &id1, Name: "dup"},
						{ID: &id2, Name: "dup"},
					},
				}, nil
			}
			return &models.MesheryFilterPage{
				PageSize:   2,
				TotalCount: 3,
				Filters: []*models.MesheryFilter{
					{ID: &id2, Name: "dup"},
					{ID: &id3, Name: "dup"},
				},
			}, nil
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(got.Filters) != 3 {
			t.Fatalf("got %d filters, want 3 unique filters", len(got.Filters))
		}
		if *got.Filters[0].ID != id1 || *got.Filters[1].ID != id2 || *got.Filters[2].ID != id3 {
			t.Fatalf("unexpected filter IDs order/set: %v, %v, %v", *got.Filters[0].ID, *got.Filters[1].ID, *got.Filters[2].ID)
		}
	})
}

func TestFetchFilterPagesNameSearchCompletesWhenTotalFallsOnEmptyTerminalPage(t *testing.T) {
	idA := uuid.Must(uuid.NewV4())
	idB := uuid.Must(uuid.NewV4())
	calls := 0

	got, err := fetchFilterPages("shift", false, func(raw string) (*models.MesheryFilterPage, error) {
		calls++

		switch calls {
		case 1:
			return &models.MesheryFilterPage{
				PageSize:   2,
				TotalCount: 3,
				Filters: []*models.MesheryFilter{
					{ID: &idA, Name: "surviving-filter-a"},
					{ID: &idB, Name: "surviving-filter-b"},
				},
			}, nil
		case 2:
			return &models.MesheryFilterPage{
				PageSize:   2,
				TotalCount: 2,
			}, nil
		default:
			t.Fatalf("unexpected extra page request %d: %s", calls, raw)
			return nil, nil
		}
	})

	if err != nil {
		t.Fatalf("unexpected error after total count fell: %v", err)
	}
	if calls != 2 {
		t.Fatalf("got %d page requests, want 2", calls)
	}
	if got == nil {
		t.Fatal("expected a filter page result")
	}
	if len(got.Filters) != 2 {
		t.Fatalf("got %d filters, want 2 surviving filters", len(got.Filters))
	}
	if got.PageSize != 2 {
		t.Fatalf("got PageSize %d, want 2", got.PageSize)
	}
	if got.TotalCount != 2 {
		t.Fatalf("got TotalCount %d, want 2", got.TotalCount)
	}
	if got.Filters[0].ID == nil || *got.Filters[0].ID != idA {
		t.Fatal("first surviving filter was not preserved")
	}
	if got.Filters[1].ID == nil || *got.Filters[1].ID != idB {
		t.Fatal("second surviving filter was not preserved")
	}
}

func TestFetchFilterPagesAllPreservesNilIDsDeduplicatesZeroIDAndSkipsNilFilters(t *testing.T) {
	zero := core.Uuid{}
	repeatedZero := core.Uuid{}
	got, err := fetchFilterPages("should-be-ignored", true, func(raw string) (*models.MesheryFilterPage, error) {
		if strings.Contains(raw, "search=") {
			t.Fatalf("--all query included search: %s", raw)
		}
		return &models.MesheryFilterPage{PageSize: 10, TotalCount: 3, Filters: []*models.MesheryFilter{
			{ID: nil, Name: "nil-id-one"},
			{ID: nil, Name: "nil-id-two"},
			{ID: &zero, Name: "zero-id"},
			{ID: &repeatedZero, Name: "zero-id"},
			nil,
		}}, nil
	})
	if err != nil || len(got.Filters) != 3 {
		t.Fatalf("result=%v error=%v", got, err)
	}
	if got.Filters[0].ID != nil || got.Filters[1].ID != nil {
		t.Fatalf("nil IDs were not preserved: %#v", got.Filters)
	}
	if got.Filters[2].ID == nil || !got.Filters[2].ID.IsNil() {
		t.Fatalf("zero ID was not kept exactly once: %#v", got.Filters)
	}
}

// Name search keeps its existing zero-UUID handling; only --all deduplicates
// the zero UUID.
func TestFetchFilterSearchKeepsRepeatedZeroIDs(t *testing.T) {
	zero := core.Uuid{}
	got, err := fetchFilterPages("zero", false, func(string) (*models.MesheryFilterPage, error) {
		return &models.MesheryFilterPage{PageSize: 10, TotalCount: 2, Filters: []*models.MesheryFilter{
			{ID: &zero, Name: "zero-id-one"},
			{ID: &zero, Name: "zero-id-two"},
		}}, nil
	})
	if err != nil || len(got.Filters) != 2 {
		t.Fatalf("result=%v error=%v", got, err)
	}
}

func TestFetchFilterPagesOmitsEmptySearchTerm(t *testing.T) {
	_, err := fetchFilterPages("", false, func(raw string) (*models.MesheryFilterPage, error) {
		if strings.Contains(raw, "search=") {
			t.Fatalf("empty name search added a search parameter: %s", raw)
		}
		return &models.MesheryFilterPage{PageSize: 10, TotalCount: 0}, nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestFetchFilterPagesAllWrapsNilResponse(t *testing.T) {
	_, err := fetchFilterPages("", true, func(string) (*models.MesheryFilterPage, error) { return nil, nil })
	if err == nil || mkerrors.GetCode(err) != display.ErrPaginationCode {
		t.Fatalf("got %v, want pagination error", err)
	}
}

func TestFilterViewBlankArgsRejectedInArgs(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "empty argument", args: []string{""}},
		{name: "whitespace-only argument", args: []string{"   "}},
		{name: "tabs and newlines", args: []string{"\t\n "}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			prevAll := filterViewFlagsProvided.ViewAllFlag
			filterViewFlagsProvided.ViewAllFlag = false
			t.Cleanup(func() { filterViewFlagsProvided.ViewAllFlag = prevAll })

			err := viewCmd.Args(viewCmd, tt.args)
			if err == nil {
				t.Fatalf("expected error for args %q, got nil", tt.args)
			}
			if mkerrors.GetCode(err) != utils.ErrInvalidNameOrIDCode {
				t.Fatalf("got code %s, want %s", mkerrors.GetCode(err), utils.ErrInvalidNameOrIDCode)
			}
			if !strings.Contains(err.Error(), errFilterNameOrIDNotProvided) {
				t.Fatalf("expected %q in error %q", errFilterNameOrIDNotProvided, err.Error())
			}
		})
	}
}

func TestFilterViewTrimsPaddedArg(t *testing.T) {
	mesheryctlflags.InitValidators(FilterCmd)

	const filterID = "957fbc9b-a655-4892-823d-375102a9587c"
	tests := []struct {
		name  string
		arg   string
		mocks []utils.MockURL
	}{
		{
			name: "padded filter name",
			arg:  "  KumaTest  ",
			mocks: []utils.MockURL{
				{URL: "/api/filter", Response: "view.filter.api.response.golden"},
			},
		},
		{
			name: "padded filter ID",
			arg:  "  " + filterID + "  ",
			mocks: []utils.MockURL{
				{URL: "/api/filter", Response: "view.filter.api.response.golden"},
				{URL: "/api/filter/" + filterID, Response: "view.id.filter.api.response.golden"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := utils.MesheryCommandRun{
				Cmd:        FilterCmd,
				Args:       []string{"view", tt.arg},
				CommandDir: utils.CallerDir(t),
				Mocks:      tt.mocks,
			}
			if _, err := utils.RunMesheryctlCommand(t, run); err != nil {
				t.Fatalf("unexpected error for %q: %v", tt.arg, err)
			}
		})
	}
}
