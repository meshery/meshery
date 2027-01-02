package handlers

import (
	"archive/tar"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gofrs/uuid"
	"github.com/google/go-containerregistry/pkg/v1/tarball"
	"github.com/gorilla/mux"
	helpers "github.com/meshery/meshery/server/helpers/utils"
	"github.com/meshery/meshery/server/meshes"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/httputil"
	patterncore "github.com/meshery/meshery/server/models/pattern/core"
	"github.com/meshery/meshery/server/models/pattern/resource/selector"
	patternutils "github.com/meshery/meshery/server/models/pattern/utils"
	"github.com/meshery/meshkit/encoding"
	"github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/models/converter"
	_errors "github.com/pkg/errors"

	"github.com/meshery/meshkit/models/catalog/v1alpha1"
	"github.com/meshery/meshkit/models/events"
	meshmodel "github.com/meshery/meshkit/models/meshmodel/registry"
	"github.com/meshery/meshkit/models/oci"
	meshkitPatternHelpers "github.com/meshery/meshkit/models/patterns"
	"github.com/meshery/meshkit/utils"
	"github.com/meshery/meshkit/utils/catalog"

	regv1beta1 "github.com/meshery/meshkit/models/meshmodel/registry/v1beta1"
	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1alpha2"
	"github.com/meshery/schemas/models/v1beta2/component"
	connectionv1beta3 "github.com/meshery/schemas/models/v1beta3/connection"
	design "github.com/meshery/schemas/models/v1beta3/design"
	"go.yaml.in/yaml/v3"
)

// MesheryPatternPOSTRequestBody refers to the type of request body that
// SaveMesheryPattern would receive. Canonical wire form for the
// wrapper is `patternData` (camelCase) per the identifier-naming
// migration; the legacy snake_case `pattern_data` spelling is still
// dual-accepted via UnmarshalJSON for the deprecation window so
// unmigrated clients keep working. Canonical wins when both are
// present.
//
// Deprecated: retained for API compatibility; no live call site reads
// this type today (POST /api/pattern decodes directly into
// DesignPostPayload). Kept so external tooling that reflects on the
// server package still finds the shape.
type MesheryPatternPOSTRequestBody struct {
	Name        string             `json:"name,omitempty"`
	URL         string             `json:"url,omitempty"`
	Path        string             `json:"path,omitempty"`
	Save        bool               `json:"save,omitempty"`
	PatternData *DesignPostPayload `json:"patternData,omitempty"`
}

// UnmarshalJSON dual-accepts the canonical camelCase `patternData`
// and the legacy snake_case `pattern_data` wrapper keys for
// PatternData. Canonical wins when both are present. Other fields
// unmarshal via stdlib default rules through the embedded-alias
// pattern; PatternData is explicitly re-zeroed before the precedence
// switch so a reused receiver does not carry a stale pointer when
// the next payload omits both spellings.
func (p *MesheryPatternPOSTRequestBody) UnmarshalJSON(data []byte) error {
	type alias MesheryPatternPOSTRequestBody
	aux := &struct {
		*alias
		PatternDataCanonical *DesignPostPayload `json:"patternData,omitempty"`
		PatternDataLegacy    *DesignPostPayload `json:"pattern_data,omitempty"`
	}{alias: (*alias)(p)}
	if err := json.Unmarshal(data, aux); err != nil {
		return err
	}
	p.PatternData = nil
	switch {
	case aux.PatternDataCanonical != nil:
		p.PatternData = aux.PatternDataCanonical
	case aux.PatternDataLegacy != nil:
		p.PatternData = aux.PatternDataLegacy
	}
	return nil
}

// MesheryPatternUPDATERequestBody is the request body for the pattern
// UPDATE / save path handled by handlePatternUpdate. Canonical wire
// form for both PatternData (`patternData`) and CytoscapeJSON
// (`cytoscapeJSON`) is camelCase per the identifier-naming migration;
// legacy snake_case spellings (`pattern_data`, `cytoscape_json`) are
// dual-accepted via UnmarshalJSON for the deprecation window.
// Canonical wins when both are present.
type MesheryPatternUPDATERequestBody struct {
	Name          string                 `json:"name,omitempty"`
	URL           string                 `json:"url,omitempty"`
	Path          string                 `json:"path,omitempty"`
	Save          bool                   `json:"save,omitempty"`
	PatternData   *models.MesheryPattern `json:"patternData,omitempty"`
	CytoscapeJSON string                 `json:"cytoscapeJSON,omitempty"`
}

// UnmarshalJSON dual-accepts the canonical camelCase keys
// (`patternData`, `cytoscapeJSON`) and the legacy snake_case keys
// (`pattern_data`, `cytoscape_json`) on the UPDATE request body.
// Canonical wins when both are present for a given field. Other
// fields unmarshal via stdlib default rules through the embedded-alias
// pattern; PatternData and CytoscapeJSON are explicitly reset before
// the precedence switches so a reused receiver does not carry stale
// values when the next payload omits both spellings.
func (p *MesheryPatternUPDATERequestBody) UnmarshalJSON(data []byte) error {
	type alias MesheryPatternUPDATERequestBody
	aux := &struct {
		*alias
		PatternDataCanonical   *models.MesheryPattern `json:"patternData,omitempty"`
		PatternDataLegacy      *models.MesheryPattern `json:"pattern_data,omitempty"`
		CytoscapeJSONCanonical *string                `json:"cytoscapeJSON,omitempty"`
		CytoscapeJSONLegacy    *string                `json:"cytoscape_json,omitempty"`
	}{alias: (*alias)(p)}
	if err := json.Unmarshal(data, aux); err != nil {
		return err
	}
	p.PatternData = nil
	switch {
	case aux.PatternDataCanonical != nil:
		p.PatternData = aux.PatternDataCanonical
	case aux.PatternDataLegacy != nil:
		p.PatternData = aux.PatternDataLegacy
	}
	p.CytoscapeJSON = ""
	switch {
	case aux.CytoscapeJSONCanonical != nil:
		p.CytoscapeJSON = *aux.CytoscapeJSONCanonical
	case aux.CytoscapeJSONLegacy != nil:
		p.CytoscapeJSON = *aux.CytoscapeJSONLegacy
	}
	return nil
}

// DesignPostPayload is the request body for POST /api/pattern. Canonical
// wire form is camelCase (`designFile`) per the identifier-naming
// migration; legacy snake_case (`design_file`) and the alternate
// "pattern file" vocabulary (`patternFile`, `pattern_file`) are still
// accepted for the deprecation window so unmigrated clients on either
// shape) keep working. Custom MarshalJSON emits both canonical and
// legacy spellings so any external consumer still reading either form
// continues to round-trip.
//
// Once every known consumer (meshery-cloud, meshery-extensions)
// has migrated off the legacy spellings, drop MarshalJSON/UnmarshalJSON
// and keep only the `designFile` struct tag.
type DesignPostPayload struct {
	ID         *core.Uuid         `json:"id,omitempty"`
	Name       string             `json:"name,omitempty"`
	DesignFile design.PatternFile `json:"designFile"`
	// UserID is the id of the design's owner, emitted as "userId" per the
	// schemas v1beta3 design.MesheryPatternPayload contract. The remote
	// provider (meshery-cloud) supplies it; Meshery's built-in provider is
	// single-user and stamps the owner on read.
	UserID      *core.Uuid           `json:"userId,omitempty"`
	Visibility  string               `json:"visibility"`
	CatalogData v1alpha1.CatalogData `json:"catalogData,omitempty"`
	// ExpectedUpdatedAt is the updatedAt of the copy the client edited. When
	// set, the save answers 412 if the stored design has changed since.
	ExpectedUpdatedAt *time.Time `json:"expectedUpdatedAt,omitempty"`

	// designFilePresent records whether the request carried any design-file
	// key. A zero DesignFile cannot tell an omitted key from an empty design.
	designFilePresent bool
}

// MarshalJSON emits both the canonical (`designFile`) and legacy
// (`design_file`) spellings for the design payload field so external
// consumers on either vocabulary keep working while they migrate.
// The alternate "pattern file" spellings (`patternFile` / `pattern_file`)
// are accepted on the Unmarshal path but not emitted — they exist only
// so clients that speak the legacy "pattern" vocabulary continue to
// parse, not so Meshery introduces new wire forms.
func (p DesignPostPayload) MarshalJSON() ([]byte, error) {
	type alias DesignPostPayload
	return json.Marshal(struct {
		alias
		DesignFileLegacy design.PatternFile `json:"design_file"`
	}{
		alias:            alias(p),
		DesignFileLegacy: p.DesignFile,
	})
}

// UnmarshalJSON accepts any of `designFile` (canonical), `patternFile`
// (alternate camelCase vocabulary), `design_file` (legacy snake_case),
// or `pattern_file` (legacy alternate). Precedence when multiple are
// present: canonical camelCase wins over legacy; `designFile` wins
// over `patternFile`.
//
// Implementation uses the embedded-alias pattern so every non-custom
// field on DesignPostPayload (including any added later) unmarshals
// via stdlib default rules — only the design-file key-precedence is
// custom-handled here. The inner `*alias` is initialised to point at
// the receiver, so fields absent from the input naturally reset to
// their zero value per stdlib json.Unmarshal semantics; DesignFile is
// explicitly re-zeroed before the precedence switch so a reused
// receiver does not retain stale design data when the next payload
// omits all four spellings.
func (p *DesignPostPayload) UnmarshalJSON(data []byte) error {
	type alias DesignPostPayload
	aux := &struct {
		*alias
		DesignFileCanonical  *design.PatternFile `json:"designFile,omitempty"`
		PatternFileCanonical *design.PatternFile `json:"patternFile,omitempty"`
		DesignFileLegacy     *design.PatternFile `json:"design_file,omitempty"`
		PatternFileLegacy    *design.PatternFile `json:"pattern_file,omitempty"`
	}{alias: (*alias)(p)}
	if err := json.Unmarshal(data, aux); err != nil {
		return err
	}
	// Depth-0 aux fields win the `designFile` tag over the embedded
	// alias's DesignFile by Go's json struct-tag precedence rules, so
	// the alias's DesignFile is never populated directly — we apply the
	// precedence-winning spelling below. Reset first so a reused receiver
	// zeros cleanly when all four spellings are absent.
	p.DesignFile = design.PatternFile{}
	p.designFilePresent = aux.DesignFileCanonical != nil || aux.PatternFileCanonical != nil ||
		aux.DesignFileLegacy != nil || aux.PatternFileLegacy != nil
	switch {
	case aux.DesignFileCanonical != nil:
		p.DesignFile = *aux.DesignFileCanonical
	case aux.PatternFileCanonical != nil:
		p.DesignFile = *aux.PatternFileCanonical
	case aux.DesignFileLegacy != nil:
		p.DesignFile = *aux.DesignFileLegacy
	case aux.PatternFileLegacy != nil:
		p.DesignFile = *aux.PatternFileLegacy
	}
	return nil
}

// PatternFileRequestHandler will handle requests of both type GET and POST
// on the route /api/pattern
func (h *Handler) PatternFileRequestHandler(
	rw http.ResponseWriter,
	r *http.Request,
	prefObj *models.Preference,
	user *models.User,
	provider models.Provider,
) {
	if r.Method == http.MethodGet {
		h.GetMesheryPatternsHandler(rw, r, prefObj, user, provider)
		return
	}

	if r.Method == http.MethodPost {
		h.handlePatternPOST(rw, r, prefObj, user, provider)
		return
	}
}

// buildDesignSavedEventMetadata builds the metadata map emitted on the
// design-saved event: the design's identity, the `design` {name, id} object
// the notification center's "Saved design" link reads, historyTitle and
// doclink. It never carries the design's contents (#22764). Keys are
// camelCase and pinned by TestBuildDesignSavedEventMetadata_UsesCanonicalCamelCaseKeys.
func buildDesignSavedEventMetadata(designFile design.PatternFile, serverURL string) map[string]interface{} {
	metadata := models.DesignEventIdentity(serverURL, designFile.ID, designFile.Name, string(designFile.Version))
	metadata[models.EventMetadataDesign] = map[string]interface{}{
		"name": designFile.Name,
		"id":   designFile.ID.String(),
	}
	metadata[models.EventMetadataHistoryTitle] = fmt.Sprintf("Version %s - %d components and %d relationships",
		designFile.Version, len(designFile.Components), len(designFile.Relationships))
	metadata["doclink"] = "https://docs.meshery.io/concepts/logical/designs"
	return metadata
}

// savedDesignVersion returns the version in the design a save returned, which
// can differ from the submitted one. It falls back to submitted when the
// response has none, for example from a provider that omits the design file.
func savedDesignVersion(saved []byte, submitted string) string {
	var designs []models.MesheryPattern
	if err := json.Unmarshal(saved, &designs); err != nil || len(designs) == 0 {
		return submitted
	}
	var file struct {
		Version string `json:"version" yaml:"version"`
	}
	if err := encoding.Unmarshal([]byte(designs[0].PatternFile), &file); err != nil || file.Version == "" {
		return submitted
	}
	return file.Version
}

// designSaveError renders a failed design save as the MeshKit error and HTTP
// status to answer with. A provider's tagged status is preserved, the response
// body's MeshKit error is preferred when the provider sent one, and an
// untagged failure becomes 400 only when its code names a client validation
// failure, or 412 when the design changed since the copy the client edited.
func designSaveError(body []byte, err error) (status int, saveErr error) {
	saveErr = ErrSavePattern(err)
	status = providerStatusOrInternal(err)

	var meshkitErr errors.Error
	errorParsingToMeshkitError := json.Unmarshal(body, &meshkitErr)
	if len(body) > 0 && errorParsingToMeshkitError == nil {
		hasCode := meshkitErr.Code != "" && meshkitErr.Code != "None"
		if hasCode {
			if _, tagged := httputil.ProviderStatusCode(err); !tagged {
				if meshkitErr.Code == models.ErrDesignChangedCode {
					status = http.StatusPreconditionFailed
				} else if isDesignSaveValidationCode(meshkitErr.Code) {
					status = http.StatusBadRequest
				}
			}
		}
		hasShortDescription := false
		for _, entry := range meshkitErr.ShortDescription {
			trimmed := strings.TrimSpace(entry)
			if trimmed != "" && trimmed != "None" {
				hasShortDescription = true
				break
			}
		}
		if hasShortDescription {
			saveErr = &meshkitErr
		} else if hasCode {
			// Preserve the provider code without exposing diagnostic fields such as
			// LongDescription when no ShortDescription was provided.
			saveErr = errors.New(meshkitErr.Code, errors.Alert, []string{"Error failed to save design."}, nil, nil, nil)
		}
	}
	return status, saveErr
}

func (h *Handler) handleProviderPatternSaveError(rw http.ResponseWriter, eventBuilder *events.EventBuilder, userID core.Uuid, body []byte, err error, provider models.Provider, token string) {

	if err == nil {
		err = fmt.Errorf("failed to save design")
	}
	status, saveErr := designSaveError(body, err)

	if h.log != nil {
		h.log.Error(saveErr)
	}
	writeMeshkitError(rw, saveErr, status)

	var event *events.Event
	if eventBuilder != nil {
		description := saveErr.Error()
		if meshkitErr, ok := saveErr.(*errors.Error); ok && len(meshkitErr.ShortDescription) > 0 {
			description = fmt.Sprintf("Failed To Save Design, %s", meshkitErr.ShortDescription[0])
		}
		event = eventBuilder.WithSeverity(events.Error).WithDescription(description).WithMetadata(map[string]interface{}{
			"error": saveErr,
		}).Build()
	}

	if event != nil && !isNilProvider(provider) {
		h.persistAndPublish(provider, token, userID, event)
	}
}

func (h *Handler) handleProviderPatternGetError(rw http.ResponseWriter, eventBuilder *events.EventBuilder, userID core.Uuid, body []byte, err error, provider models.Provider, token string) {

	var meshkitErr errors.Error
	var event *events.Event
	errorParsingToMeshkitError := json.Unmarshal(body, &meshkitErr)

	description := ""
	if len(meshkitErr.ShortDescription) > 0 {
		description = fmt.Sprintf("Failed to fetch Design, %s", meshkitErr.ShortDescription[0])
	} else {
		description = "Failed to fetch design"
	}

	if errorParsingToMeshkitError == nil {
		// A remote provider's status rides on err (a design it reports missing
		// is a 404); answer with it, and with 400 when err carries none. A 429
		// must carry Retry-After, as writeMeshkitError sets on the other branch.
		status := httputil.StatusForProviderError(err, http.StatusBadRequest)
		if status == http.StatusTooManyRequests {
			forwardProviderRetryAfter(rw, err)
		}
		rw.WriteHeader(status)
		_, _ = rw.Write(body)
		if h.log != nil {
			h.log.Error(&meshkitErr)
		}
		if eventBuilder != nil {
			event = eventBuilder.WithSeverity(events.Error).WithDescription(description).WithMetadata(map[string]interface{}{
				"error": meshkitErr,
			}).Build()
		}
	} else {
		getErr := ErrGetPattern(err)
		if h.log != nil {
			h.log.Error(getErr)
		}
		// ErrGetPattern builds a fresh error, so carry the provider's Retry-After over.
		writeMeshkitError(rw, httputil.PreserveProviderResponseMetadata(getErr, err), providerStatusOrInternal(err))
		if eventBuilder != nil {
			event = eventBuilder.WithSeverity(events.Error).WithMetadata(map[string]interface{}{
				"error": getErr,
			}).WithDescription(getErr.Error()).Build()
		}
	}

	if event != nil && !isNilProvider(provider) {
		h.persistAndPublish(provider, token, userID, event)
	}
}

func (h *Handler) handlePatternPOST(
	rw http.ResponseWriter,
	r *http.Request,
	_ *models.Preference,
	user *models.User,
	provider models.Provider,
) {
	if user == nil {
		writeJSONError(rw, "user unauthorized", http.StatusUnauthorized)
		return
	}
	if isNilProvider(provider) {
		if h.log != nil {
			h.log.Error(ErrNilProvider())
		}
		writeMeshkitError(rw, ErrNilProvider(), http.StatusInternalServerError)
		return
	}

	defer func() {
		_ = r.Body.Close()
	}()

	var err error

	userID := user.ID
	systemID := uuid.Nil
	if h.SystemID != nil {
		systemID = *h.SystemID
	}
	eventBuilder := events.NewEvent().FromOwner(userID).FromSystem(systemID).WithCategory("pattern").WithAction(models.Create).WithSeverity(events.Informational).WithDescription("Save design ")

	requestPayload := &DesignPostPayload{}
	if err := json.NewDecoder(r.Body).Decode(&requestPayload); err != nil {
		h.logErrorParsingRequestBody(rw, provider, err, userID, eventBuilder)
		return
	}

	token, err := provider.GetProviderToken(r)
	if err != nil {
		h.logErrorGettingUserToken(rw, provider, err, userID, eventBuilder)
		return
	}

	// Set the event builder with the pattern ID if available
	if requestPayload.ID != nil {
		eventBuilder = eventBuilder.ActedUpon(*requestPayload.ID)
	}

	// Dehydrate the pattern before saving to the database to reduce size
	meshkitPatternHelpers.DehydratePattern(&requestPayload.DesignFile)

	designFileBytes, err := encoding.Marshal(requestPayload.DesignFile)

	if err != nil {
		h.logErrorParsingRequestBody(rw, provider, err, userID, eventBuilder)
		return
	}

	designFile := string(designFileBytes)

	mesheryPatternRecord := models.MesheryPattern{
		ID:          requestPayload.ID,
		PatternFile: designFile,
		UserID:      requestPayload.UserID,
		Name:        requestPayload.Name,
		Visibility:  requestPayload.Visibility,
		CatalogData: requestPayload.CatalogData,
		// An existing design keeps its stored design file when the request
		// carried none; a new design still stores the empty one.
		PatternFileOmitted: !requestPayload.designFilePresent,
		ExpectedUpdatedAt:  requestPayload.ExpectedUpdatedAt,
	}

	savedDesignByt, err := provider.SaveMesheryPattern(token, &mesheryPatternRecord)

	if err != nil {
		h.handleProviderPatternSaveError(rw, eventBuilder, userID, savedDesignByt, err, provider, token)
		return
	}

	if requestPayload.DesignFile.ID != uuid.Nil {
		eventBuilder = eventBuilder.WithAction(models.Update)
	} else {
		eventBuilder = eventBuilder.WithAction(models.Create)
	}
	requestPayload.DesignFile.Version = savedDesignVersion(savedDesignByt, requestPayload.DesignFile.Version)
	description := fmt.Sprintf("Design %s saved at version %s", requestPayload.DesignFile.Name, requestPayload.DesignFile.Version)
	event := eventBuilder.
		WithDescription(description).
		WithMetadata(buildDesignSavedEventMetadata(requestPayload.DesignFile, models.ServerURLFromRequest(r))).
		Build()
	_, _ = provider.PersistEvent(*event, token)

	_, _ = rw.Write(savedDesignByt)

}

type convertedDesignSaver interface {
	SaveConvertedMesheryPattern(pattern *models.MesheryPattern) ([]byte, error)
}

// saveConvertedDesign persists a design rewritten by an internal format
// conversion. Local provider catalog designs keep Published visibility and
// must bypass the user-save guard; remote providers use their normal save.
func saveConvertedDesign(provider models.Provider, token string, pattern *models.MesheryPattern) ([]byte, error) {
	if saver, ok := provider.(convertedDesignSaver); ok {
		return saver.SaveConvertedMesheryPattern(pattern)
	}
	return provider.SaveMesheryPattern(token, pattern)
}

// VerifyAndConvertToDesign verifies and converts a pattern to design format if required.
// A pattern is required to be converted to design format iff,
// 1. pattern_file attribute is empty, and
// 2. The "type" (sourcetype/original content) is not Design. [is one of compose/helmchart/manifests]
func (h *Handler) VerifyAndConvertToDesign(
	ctx context.Context,
	mesheryPattern *models.MesheryPattern,
	provider models.Provider,
) error {
	// Only proceed if we need to convert a non-design pattern that doesn't have a pattern file yet
	if mesheryPattern.Type.Valid && mesheryPattern.Type.String != string(core.MesheryDesign) && mesheryPattern.PatternFile == "" {
		token, ok := ctx.Value(models.TokenCtxKey).(string)
		if !ok {
			return ErrRetrieveUserToken(fmt.Errorf("failed to retrieve user token"))
		}

		sourceContent := mesheryPattern.SourceContent
		if len(mesheryPattern.SourceContent) == 0 {
			h.log.Info("Pattern file doesn't contain SourceContent, fetching from remote provider")
			var err error
			sourceContent, err = provider.GetDesignSourceContent(token, mesheryPattern.ID.String())
			if err != nil {
				return ErrDesignSourceContent(err, "get ")
			}
			mesheryPattern.SourceContent = sourceContent
		}

		// A design's display name can lack the extension of the original chart,
		// or carry a version suffix like shop.v1 or shop-1.2.3.
		fileName := mesheryPattern.Name
		lowerName := strings.ToLower(fileName)
		isCompressedChart := mesheryPattern.Type.String == string(core.HelmChart) &&
			detectFileType(sourceContent) == ".tar.gz"
		hasChartExtension := strings.HasSuffix(lowerName, ".tgz") || strings.HasSuffix(lowerName, ".tar.gz")
		inferChart := isCompressedChart && !hasChartExtension
		switch {
		case inferChart:
			fileName += ".tgz"
		case isCompressedChart && strings.HasSuffix(lowerName, ".tar.gz"):
			fileName = fileName[:len(fileName)-len(".tar.gz")] + ".tar.gz"
		case isCompressedChart && strings.HasSuffix(lowerName, ".tgz"):
			fileName = fileName[:len(fileName)-len(".tgz")] + ".tgz"
		}
		fileToImport := FileToImport{
			Data:     sourceContent,
			FileName: fileName,
		}

		// Opening or downloading a legacy chart shouldn't wait for an import's optional renders.
		design, sourceType, _, err := convertFileToDesign(ctx, fileToImport, h.registryManager, h.log, helmDefaultsOnly)
		if err != nil {
			// ConvertFileToDesign returns a mix of bare and MeshKit-wrapped
			// errors depending on which import-pipeline stage failed. Wrap
			// so the caller's JSON error envelope always carries MeshKit
			// metadata, regardless of which stage surfaced the failure.
			return ErrConvertToDesign(err)
		}

		if inferChart && sourceType != core.HelmChart {
			return ErrConvertToDesign(fmt.Errorf("expected a Helm chart for %q", mesheryPattern.Name))
		}
		if sourceType == core.HelmChart && design.Version == "" {
			// Give the snapshot the version a first save would assign.
			meshkitPatternHelpers.AssignVersion(&design)
		}
		if sourceType == core.HelmChart && mesheryPattern.ID != nil {
			// A read-only snapshot should give the same resource the same ID
			// on the next read. Keep duplicate declarations distinct.
			seen := make(map[string]int, len(design.Components))
			for _, comp := range design.Components {
				key := helmComponentKey(comp)
				comp.ID = uuid.NewV5(*mesheryPattern.ID, fmt.Sprintf("%s#%d", key, seen[key]))
				seen[key]++
			}
		}

		bytPattern, err := encoding.Marshal(design)
		if err != nil {
			return ErrEncodePattern(err)
		}
		mesheryPattern.PatternFile = string(bytPattern)
		if sourceType == core.HelmChart {
			// Saving this snapshot could undo an edit or recreate a deleted design.
			return nil
		}

		resp, err := saveConvertedDesign(provider, token, mesheryPattern)
		if err != nil {
			status, saveErr := designSaveError(resp, err)
			return httputil.WithProviderStatus(saveErr, status)
		}

		contentMesheryPatternSlice := make([]models.MesheryPattern, 0)
		if err := json.Unmarshal(resp, &contentMesheryPatternSlice); err != nil {
			return models.ErrUnmarshal(err, "pattern")
		}
	}
	return nil
}

// Commenting out unused function
// func unCompressOCIArtifactIntoDesign(artifact []byte) (*models.MesheryPattern, error) {

// 	// Assume design is in OCI Tarball Format
// 	tmpDir, err := oci.CreateTempOCIContentDir()
// 	if err != nil {
// 		return nil, ErrCreateDir(err, "OCI")
// 	}
// 	defer os.RemoveAll(tmpDir)

// 	tmpInputDesignFile := filepath.Join(tmpDir, "design.tar")
// 	file, err := os.Create(tmpInputDesignFile)
// 	if err != nil {
// 		return nil, ErrCreateFile(err, tmpInputDesignFile)
// 	}
// 	defer file.Close()

// 	reader := bytes.NewReader(artifact)
// 	if _, err := io.Copy(file, reader); err != nil {
// 		return nil, ErrWritingIntoFile(err, tmpInputDesignFile)
// 	}

// 	tmpOutputDesignFile := filepath.Join(tmpDir, "output")
// 	// Extract the tarball
// 	if err := oci.UnCompressOCIArtifact(tmpInputDesignFile, tmpOutputDesignFile); err != nil {
// 		return nil, ErrUnCompressOCIArtifact(err)
// 	}

// 	files, err := walker.WalkLocalDirectory(tmpOutputDesignFile)
// 	if err != nil {
// 		return nil, ErrWalkingLocalDirectory(err, tmpOutputDesignFile)
// 	}

// 	// TODO: Add support to merge multiple designs into one
// 	// Currently, assumes to save only the first design
// 	if len(files) == 0 {
// 		return nil, ErrEmptyOCIImage(fmt.Errorf("no design file detected in the imported OCI image"))
// 	}
// 	design := files[0]

// 	var patternFile pattern.PatternFile

// 	err = encoding.Unmarshal([]byte(design.Content), &patternFile)
// 	if err != nil {
// 		return nil, ErrDecodePattern(err)
// 	}
// 	mesheryPattern := &models.MesheryPattern{
// 		PatternFile: design.Content,
// 		Name:        design.Name,
// 	}

// 	return mesheryPattern, nil
// }

// Commenting out unused function
// func githubRepoDesignScan(
// 	owner,
// 	repo,
// 	path,
// 	branch,
// 	sourceType string,
// 	reg *meshmodel.RegistryManager,
// ) ([]models.MesheryPattern, error) {
// 	var mu sync.Mutex
// 	ghWalker := walker.NewGit()
// 	result := make([]models.MesheryPattern, 0)
// 	err := ghWalker.
// 		Owner(owner).
// 		Repo(repo).
// 		Branch(branch).
// 		Root(path).
// 		RegisterFileInterceptor(func(f walker.File) error {
// 			ext := filepath.Ext(f.Name)
// 			var k8sres string
// 			var err error
// 			k8sres = f.Content
// 			if ext == ".yml" || ext == ".yaml" {
// 				if sourceType == string(models.DockerCompose) {
// 					k8sres, err = kompose.Convert([]byte(f.Content))
// 					if err != nil {
// 						return ErrRemoteApplication(err)
// 					}
// 				}
// 				pattern, err := pCore.NewPatternFileFromK8sManifest(k8sres, "", false, reg)
// 				if err != nil {
// 					return err //always a meshkit error
// 				}

// 				patternByt, _ := encoding.Marshal(pattern)

// 				af := models.MesheryPattern{
// 					Name:        strings.TrimSuffix(f.Name, ext),
// 					PatternFile: string(patternByt),
// 					Location: map[string]interface{}{
// 						"type":   "github",
// 						"host":   fmt.Sprintf("github.com/%s/%s", owner, repo),
// 						"path":   f.Path,
// 						"branch": branch,
// 					},
// 					Type: sql.NullString{
// 						String: string(sourceType),
// 						Valid:  true,
// 					},
// 					SourceContent: []byte(f.Content),
// 				}

// 				mu.Lock()
// 				result = append(result, af)
// 				mu.Unlock()
// 			}

// 			return nil
// 		}).
// 		Walk()

// 	return result, ErrRemoteApplication(err)
// }

// Commenting out unused function
// Always returns a meshery pattern slice of length 1 otherwise an error is returned
// func genericHTTPDesignFile(fileURL, patternName, sourceType string, reg *meshmodel.RegistryManager, log logger.Handler) ([]models.MesheryPattern, error) {
// 	resp, err := http.Get(fileURL)
// 	if err != nil {
// 		return nil, ErrRemoteApplication(err)
// 	}
// 	if resp.StatusCode != http.StatusOK {
// 		return nil, ErrRemoteApplication(fmt.Errorf("file not found"))
// 	}

// 	defer models.SafeClose(resp.Body, log)

// 	body, err := io.ReadAll(resp.Body)
// 	if err != nil {
// 		return nil, ErrRemoteApplication(err)
// 	}

// 	res := string(body)

// 	if sourceType == string(models.DockerCompose) {
// 		res, err = kompose.Convert(body)
// 		if err != nil {
// 			return nil, ErrRemoteApplication(err)
// 		}
// 	}

// 	var pattern pattern.PatternFile
// 	if sourceType == string(models.DockerCompose) || sourceType == string(models.K8sManifest) {
// 		var err error
// 		pattern, err = pCore.NewPatternFileFromK8sManifest(res, "", false, reg)
// 		if err != nil {
// 			return nil, err //This error is already a meshkit error
// 		}
// 	} else {
// 		err := encoding.Unmarshal([]byte(res), &pattern)
// 		if err != nil {
// 			return nil, ErrDecodePattern(err)
// 		}
// 	}

// 	if patternName != "" {
// 		pattern.Name = patternName
// 	}

// 	patternByt, _ := encoding.Marshal(pattern)

// 	url := strings.Split(fileURL, "/")
// 	af := models.MesheryPattern{
// 		Name:        url[len(url)-1],
// 		PatternFile: string(patternByt),
// 		Location: map[string]interface{}{
// 			"type":   "http",
// 			"host":   fileURL,
// 			"path":   "",
// 			"branch": "",
// 		},
// 		Type: sql.NullString{
// 			String: string(sourceType),
// 			Valid:  true,
// 		},
// 		SourceContent: body,
// 	}
// 	return []models.MesheryPattern{af}, nil
// }

func (h *Handler) GetMesheryPatternsHandler(
	rw http.ResponseWriter,
	r *http.Request,
	_ *models.Preference,
	_ *models.User,
	provider models.Provider,
) {
	if !h.requireProvider(rw, provider) {
		return
	}

	q := r.URL.Query()
	tokenString, _ := r.Context().Value(models.TokenCtxKey).(string)
	updateAfter := q.Get("updated_after")
	includeMetrics := q.Get("metrics")
	err := r.ParseForm() // necessary to get r.Form["visibility"], i.e, ?visibility=public&visbility=private
	if err != nil {
		if h.log != nil {
			h.log.Error(ErrParseForm(err))
		}
		writeMeshkitError(rw, ErrParseForm(err), http.StatusBadRequest)
		return
	}
	filter := struct {
		Visibility []string `json:"visibility"`
	}{}

	visibility := q.Get("visibility")
	populate := q["populate"]
	if visibility != "" {
		err := json.Unmarshal([]byte(visibility), &filter.Visibility)
		if err != nil {
			if h.log != nil {
				h.log.Error(ErrFetchPattern(err))
			}
			// The visibility JSON comes from the query string — a client-side
			// input, so a parse failure is a 400, not a 500.
			writeMeshkitError(rw, ErrFetchPattern(err), http.StatusBadRequest)
			return
		}
	}

	resp, err := provider.GetMesheryPatterns(tokenString, q.Get("page"), pageSizeQueryParam(q), q.Get("search"), q.Get("order"), updateAfter, filter.Visibility, includeMetrics, populate)

	if err != nil {
		if isPaginationError(err) {
			writeMeshkitError(rw, err, http.StatusBadRequest)
			return
		}
		if h.log != nil {
			h.log.Error(ErrFetchPattern(err))
		}
		writeMeshkitError(rw, httputil.PreserveProviderResponseMetadata(ErrFetchPattern(err), err), providerStatusOrInternal(err))
		return
	}

	// mc := NewContentModifier(token, provider, prefObj, user.UserId)
	// //acts like a middleware, modifying the bytes lazily just before sending them back
	// err = mc.AddMetadataForPatterns(r.Context(), &resp)
	// if err != nil {
	// 	fmt.Println("Could not add metadata about pattern's current support ", err.Error())
	// }
	rw.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(rw, string(resp)); err != nil {
		if h.log != nil {
			h.log.Error(err)
		}
	}
}

func (h *Handler) GetCatalogMesheryPatternsHandler(
	rw http.ResponseWriter,
	r *http.Request,
	_ *models.Preference,
	_ *models.User,
	provider models.Provider,
) {
	if !h.requireProvider(rw, provider) {
		return
	}

	q := r.URL.Query()
	tokenString, _ := r.Context().Value(models.TokenCtxKey).(string)

	// Canonical form is `orgId`; `orgID` is dual-accepted during the Phase 2
	// deprecation window. Merge both lists (canonical first, legacy appended
	// unless duplicate) so the provider sees every caller's intended org
	// filter. Retire once Phase 3 consumer migration completes.
	orgIDs := append([]string{}, q["orgId"]...)
	for _, legacy := range q["orgID"] {
		if !slices.Contains(orgIDs, legacy) {
			orgIDs = append(orgIDs, legacy)
		}
	}

	resp, err := provider.GetCatalogMesheryPatterns(tokenString, q.Get("page"), pageSizeQueryParam(q), q.Get("search"), q.Get("order"), q.Get("metrics"), q["populate"], q["class"], q["technology"], q["type"], orgIDs, q["workspaceID"], q["userid"])
	if err != nil {
		if h.log != nil {
			h.log.Error(ErrFetchPattern(err))
		}
		writeMeshkitError(rw, httputil.PreserveProviderResponseMetadata(ErrFetchPattern(err), err), providerStatusOrInternal(err))
		return
	}

	rw.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(rw, string(resp)); err != nil {
		if h.log != nil {
			h.log.Error(err)
		}
	}
}

func (h *Handler) DeleteMesheryPatternHandler(
	rw http.ResponseWriter,
	r *http.Request,
	_ *models.Preference,
	user *models.User,
	provider models.Provider,
) {
	if user == nil {
		writeJSONError(rw, "user unauthorized", http.StatusUnauthorized)
		return
	}
	if !h.requireProvider(rw, provider) {
		return
	}

	patternID := mux.Vars(r)["id"]
	patternUUID, err := uuid.FromString(patternID)
	if err != nil || patternUUID == uuid.Nil {
		deleteErr := ErrDeletePattern(fmt.Errorf("invalid design ID: %s", patternID))
		if h.log != nil {
			h.log.Error(deleteErr)
		}
		writeMeshkitError(rw, deleteErr, http.StatusBadRequest)
		return
	}
	userID := user.ID
	systemID := uuid.Nil
	if h.SystemID != nil {
		systemID = *h.SystemID
	}
	eventBuilder := events.NewEvent().FromOwner(userID).FromSystem(systemID).WithCategory("pattern").WithAction("delete").ActedUpon(patternUUID)

	token, err := provider.GetProviderToken(r)
	if err != nil {
		h.log.Error(ErrRetrieveUserToken(err))
		event := eventBuilder.WithSeverity(events.Critical).WithMetadata(map[string]interface{}{
			"error": ErrRetrieveUserToken(err),
		}).WithDescription("No auth token provided in the request.").Build()
		h.persistAndPublish(provider, "", userID, event)
		writeMeshkitError(rw, ErrRetrieveUserToken(err), http.StatusInternalServerError)
		return
	}

	mesheryPattern := models.MesheryPattern{}

	resp, err := provider.DeleteMesheryPattern(r, patternID)
	if err != nil {
		errPatternDelete := ErrDeletePattern(err)

		h.log.Error(errPatternDelete)
		event := eventBuilder.WithSeverity(events.Error).WithMetadata(map[string]interface{}{
			"error": errPatternDelete,
		}).WithDescription("Error: Could not delete design.").Build()
		h.persistAndPublish(provider, token, userID, event)
		writeMeshkitError(rw, httputil.PreserveProviderResponseMetadata(errPatternDelete, err), providerStatusOrInternal(err))
		return
	}

	_ = json.Unmarshal(resp, &mesheryPattern)
	event := eventBuilder.WithSeverity(events.Informational).WithDescription(fmt.Sprintf("Pattern %s deleted.", mesheryPattern.Name)).Build()
	h.persistAndPublish(provider, token, userID, event)

	rw.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(rw, string(resp)); err != nil {
		h.log.Error(err)
	}
}

// designOCIRepositoryName maps a design name to the repository name of the
// design's OCI image. Spaces are removed and the name is lowercased, as the
// export always did, so a name that already gave a valid repository name keeps
// it. Any other name is sanitized the same way model export sanitizes model
// names.
func designOCIRepositoryName(designName string) string {
	return ociRepositoryNameOr(strings.ToLower(strings.ReplaceAll(designName, " ", "")), "design")
}

// designFileAsYAML encodes a stored design as the YAML an OCI image carries.
// The design is decoded into design.PatternFile, which renames legacy keys, but
// that type's YAML encoding drops the metadata keys its schema does not name,
// and holds JSON numbers as float64, which rounds an integer above 2^53. So the
// metadata of the design, its components, their models and its relationships,
// and the component configurations and styles, are restored from the stored
// design.
func designFileAsYAML(designFile string) ([]byte, error) {
	// Decoding the design expands every alias in it, and reads each expansion
	// of a long string in full. So before the design is decoded the whole of
	// it is copied within the budgets, to refuse one whose aliases expand too
	// far in any value, restored or not. The stored values to restore are then
	// copied within budgets of their own. A design that does not parse is left
	// to the decoder to report.
	byteBudget := designYAMLByteBudget(len(designFile))
	var stored *yaml.Node
	parsed, parseErr := designFileAsYAMLNode(designFile)
	if parseErr == nil {
		preflight := yamlNodeCopier{budget: len(designFile) + yamlAliasAllowance, bytes: byteBudget, expanding: make(map[*yaml.Node]bool), skipCycles: true}
		if _, err := preflight.copy(parsed, nil, 0); err != nil {
			return nil, err
		}
		copier := yamlNodeCopier{budget: len(designFile) + yamlAliasAllowance, bytes: byteBudget, expanding: make(map[*yaml.Node]bool)}
		var err error
		if stored, err = copier.copy(parsed, designRestoredValues, 0); err != nil {
			return nil, err
		}
		if stored.Kind == yaml.DocumentNode && len(stored.Content) > 0 {
			stored = stored.Content[0]
		}
	}
	var designPattern design.PatternFile
	if err := encoding.Unmarshal([]byte(designFile), &designPattern); err != nil {
		return nil, err
	}
	if parseErr != nil {
		return nil, parseErr
	}
	var doc yaml.Node
	if err := doc.Encode(struct {
		Design design.PatternFile `yaml:"design,flow"`
	}{designPattern}); err != nil {
		return nil, err
	}

	root := yamlValue(&doc, "design")
	restoreKey(root, stored, "metadata")
	for list, keys := range map[string][]string{
		"components":    {"metadata", "configuration", "model", "styles"},
		"relationships": {"metadata"},
	} {
		encodedList, storedList := yamlValue(root, list), yamlValue(stored, list)
		if encodedList == nil || storedList == nil || len(encodedList.Content) != len(storedList.Content) {
			continue
		}
		for i, item := range encodedList.Content {
			for _, key := range keys {
				restoreKey(item, storedList.Content[i], key)
			}
		}
	}
	setBlockStyle(root)
	return marshalYAMLWithin(root, byteBudget)
}

// marshalYAMLWithin encodes node as yaml.Marshal does, but stops with
// errDesignYAMLTooLarge once the YAML is longer than limit bytes. The copier
// estimates the size of the values it restores; this is the exact limit, and it
// also covers the values the design type encodes, which hold their aliases
// already expanded.
func marshalYAMLWithin(node *yaml.Node, limit int64) ([]byte, error) {
	out := &cappedYAMLBuffer{left: limit}
	encoder := yaml.NewEncoder(out)
	err := encoder.Encode(node)
	if err == nil {
		err = encoder.Close()
	}
	if out.left < 0 {
		// The encoder reports a failed write as its own error.
		return nil, errDesignYAMLTooLarge
	}
	if err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// cappedYAMLBuffer is a buffer that refuses to grow past left more bytes.
type cappedYAMLBuffer struct {
	bytes.Buffer
	left int64
}

func (b *cappedYAMLBuffer) Write(p []byte) (int, error) {
	if b.left < 0 || int64(len(p)) > b.left {
		b.left = -1
		return 0, errDesignYAMLTooLarge
	}
	b.left -= int64(len(p))
	return b.Buffer.Write(p)
}

// setBlockStyle lays out in block style a tree parsed from flow style. A
// multi-line string is written as a literal block, except one that starts with
// a tab, which a literal block cannot hold.
func setBlockStyle(node *yaml.Node) {
	switch {
	case node.Kind != yaml.ScalarNode:
		node.Style = 0
	case strings.Contains(node.Value, "\n"):
		node.Style = 0
		if strings.HasPrefix(node.Value, "\t") {
			node.Style = yaml.DoubleQuotedStyle
		}
	}
	for _, child := range node.Content {
		setBlockStyle(child)
	}
}

// yamlValue returns the value stored under key in a mapping node, or nil.
func yamlValue(mapping *yaml.Node, key string) *yaml.Node {
	if mapping.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}
	return nil
}

// restoreKey restores the value under key in encoded from the one in stored.
func restoreKey(encoded, stored *yaml.Node, key string) {
	to, from := yamlValue(encoded, key), yamlValue(stored, key)
	if to != nil && from != nil {
		restoreYAML(to, from)
	}
}

// restoreYAML puts back into encoded what encoding lost of stored: the mapping
// keys it left out and the text of its numbers.
func restoreYAML(encoded, stored *yaml.Node) {
	isNumber := func(n *yaml.Node) bool {
		return n.Kind == yaml.ScalarNode && (n.ShortTag() == "!!int" || n.ShortTag() == "!!float")
	}
	switch {
	case encoded.Kind == yaml.MappingNode && stored.Kind == yaml.MappingNode:
		// Index encoded values by key so mappings with many keys are not
		// repeatedly scanned. For duplicate keys, keep the first value,
		// matching yamlValue.
		values := make(map[string]*yaml.Node, len(encoded.Content)/2)
		for i := 0; i+1 < len(encoded.Content); i += 2 {
			if _, seen := values[encoded.Content[i].Value]; !seen {
				values[encoded.Content[i].Value] = encoded.Content[i+1]
			}
		}
		for i := 0; i+1 < len(stored.Content); i += 2 {
			key, value := stored.Content[i], stored.Content[i+1]
			if existing, found := values[key.Value]; found {
				restoreYAML(existing, value)
				continue
			}
			encoded.Content = append(encoded.Content, key, value)
			values[key.Value] = value
		}
	case encoded.Kind == yaml.SequenceNode && stored.Kind == yaml.SequenceNode && len(encoded.Content) == len(stored.Content):
		for i := range encoded.Content {
			restoreYAML(encoded.Content[i], stored.Content[i])
		}
	case isNumber(encoded) && isNumber(stored):
		*encoded = *stored
	}
}

// designFileAsYAMLNode parses a stored design, JSON or YAML, into a YAML node
// tree. JSON is read with a JSON decoder: the YAML parser rejects valid JSON
// strings, such as one with an escaped slash or an escaped surrogate pair.
func designFileAsYAMLNode(designFile string) (*yaml.Node, error) {
	if json.Valid([]byte(designFile)) {
		decoder := json.NewDecoder(strings.NewReader(designFile))
		decoder.UseNumber()
		return jsonAsYAMLNode(decoder)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(designFile), &doc); err != nil {
		return nil, err
	}
	return &doc, nil
}

// jsonAsYAMLNode reads the next JSON value from decoder as a YAML node. An
// object's keys and values arrive as alternating tokens, which is the order a
// mapping node holds them in. A number keeps the text the JSON had.
func jsonAsYAMLNode(decoder *json.Decoder) (*yaml.Node, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	switch token := token.(type) {
	case json.Delim:
		node := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		if token == '{' {
			node.Kind, node.Tag = yaml.MappingNode, "!!map"
		}
		for decoder.More() {
			child, err := jsonAsYAMLNode(decoder)
			if err != nil {
				return nil, err
			}
			node.Content = append(node.Content, child)
		}
		// The closing delimiter.
		_, err := decoder.Token()
		return node, err
	case string:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: token}, nil
	case json.Number:
		// Without a tag the text is written as it is, and read as a number.
		return &yaml.Node{Kind: yaml.ScalarNode, Value: token.String()}, nil
	case bool:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: strconv.FormatBool(token)}, nil
	default:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"}, nil
	}
}

// yamlAliasAllowance is the number of nodes aliases may add to a design when
// it is copied. It matches the alias-driven decodes the YAML decoder itself
// accepts from a small document.
const yamlAliasAllowance = 400_000

const (
	// yamlAliasByteAllowance is the number of bytes aliases may add to a
	// design when it is written out, the limit the Helm import sets on the
	// aliases of a List (helmAliasBudget).
	yamlAliasByteAllowance = 10 << 20
	// yamlBytesPerDesignByte is how much longer than the stored design its
	// YAML may be before aliases are counted. Block style indents every line
	// by its depth, so a deeply nested design grows several times over when
	// it is written out, and a string of control characters is escaped to
	// four times its length.
	yamlBytesPerDesignByte = 16
	// yamlIndent is the indentation yaml.Marshal adds per level.
	yamlIndent = 4
	// yamlNodeBytes is the least a node adds to a document besides its
	// value: a separator and a line end.
	yamlNodeBytes = 2
)

var (
	errDesignAliasExpansion = stderrors.New("design: aliases expand to more than the design holds")
	errDesignYAMLTooLarge   = stderrors.New("design: YAML is larger than an export may be")
)

// designYAMLByteBudget is the number of bytes of YAML a stored design of
// designBytes bytes may be exported as.
func designYAMLByteBudget(designBytes int) int64 {
	if int64(designBytes) > (math.MaxInt64-yamlAliasByteAllowance)/yamlBytesPerDesignByte {
		return math.MaxInt64
	}
	return int64(designBytes)*yamlBytesPerDesignByte + yamlAliasByteAllowance
}

// yamlNodeCopier copies parsed YAML nodes for use in another document. An
// alias becomes a copy of the value it names, as its anchor may not be in that
// document, and a mapping holds each key once, with merge keys resolved.
// Anchors, comments and the source's flow and quoting styles are
// dropped; tags and values are kept, so every scalar keeps its type and text.
//
// budget is the number of nodes that may still be copied. Aliases can make a
// small design expand without bound, so the caller limits it to the size of the
// design plus yamlAliasAllowance.
//
// bytes is the number of bytes of YAML the copy may still take when it is
// written out. The node budget alone does not bound that: a few aliases to one
// long string, or a long list under many levels of indentation, are few nodes
// and many bytes. Every node is charged before it is copied, a node reached
// through an alias like any other, so an oversized copy is refused before it is
// built or encoded. Both budgets must hold.
type yamlNodeCopier struct {
	budget int
	bytes  int64
	// expanding holds the alias targets being copied, to catch an anchor
	// whose value contains an alias to itself.
	expanding map[*yaml.Node]bool
	// skipCycles leaves out an alias to an anchor that contains it instead of
	// failing. It is for a copy made only to measure a whole design: such an
	// alias expands to nothing, the decoder refuses it where it reads it, and
	// a design may hold one in a value that is never read.
	skipCycles bool
}

// yamlPick names the part of a value to copy. A nil *yamlPick is all of it.
// Otherwise only the keys named are copied of a mapping, each as its own pick
// says, and of a sequence every item is copied as items says, or none when
// items is nil. A value left out is not read at all, so an alias in it that
// cannot be copied does not fail the copy.
type yamlPick struct {
	keys  map[string]*yamlPick
	items *yamlPick
}

// designRestoredValues is the part of a stored design that designFileAsYAML
// restores.
var designRestoredValues = &yamlPick{keys: map[string]*yamlPick{
	"metadata": nil,
	"components": {items: &yamlPick{keys: map[string]*yamlPick{
		"metadata":      nil,
		"configuration": nil,
		"model":         {keys: map[string]*yamlPick{"metadata": nil}},
		"styles":        nil,
	}}},
	"relationships": {items: &yamlPick{keys: map[string]*yamlPick{"metadata": nil}}},
}}

// take removes count*size bytes from the byte budget and reports whether it
// held them. It divides so that the product cannot overflow.
func (c *yamlNodeCopier) take(count, size int) bool {
	if size > 0 && int64(count) > c.bytes/int64(size) {
		c.bytes = 0
		return false
	}
	c.bytes -= int64(count) * int64(size)
	return true
}

// copy copies node as pick says. indent is the column the entries of node
// start at in block style, when node is a mapping or a sequence.
func (c *yamlNodeCopier) copy(node *yaml.Node, pick *yamlPick, indent int) (*yaml.Node, error) {
	if node.Kind == yaml.AliasNode {
		target := node.Alias
		if target == nil || c.expanding[target] {
			if c.skipCycles {
				return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null"}, nil
			}
			return nil, fmt.Errorf("design: anchor %q contains itself", node.Value)
		}
		c.expanding[target] = true
		defer delete(c.expanding, target)
		return c.copy(target, pick, indent)
	}
	if c.budget--; c.budget < 0 {
		return nil, errDesignAliasExpansion
	}
	// What the node takes when written: its text, a tag the design spelled
	// out, and the indentation of the line each of its entries starts.
	tag, lines, childIndent := 0, 0, indent
	if node.Style&yaml.TaggedStyle != 0 {
		tag = len(node.Tag)
	}
	switch node.Kind {
	case yaml.MappingNode:
		lines, childIndent = len(node.Content)/2, indent+yamlIndent
	case yaml.SequenceNode:
		lines, childIndent = len(node.Content), indent+yamlIndent
	}
	if !c.take(1, len(node.Value)) || !c.take(1, tag) || !c.take(1, yamlNodeBytes) || !c.take(lines, indent) {
		if len(c.expanding) > 0 {
			return nil, errDesignAliasExpansion
		}
		return nil, errDesignYAMLTooLarge
	}
	out := &yaml.Node{Kind: node.Kind, Tag: node.Tag, Value: node.Value}
	add := func(child *yaml.Node, childPick *yamlPick) error {
		childCopy, err := c.copy(child, childPick, childIndent)
		if err == nil {
			out.Content = append(out.Content, childCopy)
		}
		return err
	}
	switch {
	case pick == nil || node.Kind == yaml.DocumentNode:
		for _, child := range node.Content {
			if err := add(child, pick); err != nil {
				return nil, err
			}
		}
	case node.Kind == yaml.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			key, value := node.Content[i], node.Content[i+1]
			name := key.Value
			if key.Kind == yaml.AliasNode && key.Alias != nil {
				name = key.Alias.Value
			}
			valuePick, wanted := pick.keys[name]
			if key.ShortTag() == "!!merge" {
				// The entries a merge key names become entries of this
				// mapping, so the same keys are picked from them. It names
				// one mapping or a sequence of them.
				valuePick, wanted = pick, true
				merged := value
				if merged.Kind == yaml.AliasNode && merged.Alias != nil {
					merged = merged.Alias
				}
				if merged.Kind == yaml.SequenceNode {
					valuePick = &yamlPick{items: pick}
				}
			}
			if !wanted {
				continue
			}
			if err := add(key, nil); err != nil {
				return nil, err
			}
			if err := add(value, valuePick); err != nil {
				return nil, err
			}
		}
	case node.Kind == yaml.SequenceNode && pick.items != nil:
		for _, child := range node.Content {
			if err := add(child, pick.items); err != nil {
				return nil, err
			}
		}
	}
	if out.Kind == yaml.MappingNode {
		out.Content = flattenYAMLMapping(out.Content)
	}
	return out, nil
}

// flattenYAMLMapping returns the key and value nodes of a mapping with each key
// once. Of a repeated key the last value is kept, as JSON decoding keeps it. A
// merge key is replaced by the entries it names that the mapping lacks; of a
// sequence of mappings the earlier one wins.
//
// Two scalar keys are the same key when their tag and their text are: the
// integer 1 and the string "1" are different keys. Two keys that are mappings
// or sequences are the same key when yamlKeyID gives them the same text; one
// too long for it to compare is never taken for another key, so it is kept.
func flattenYAMLMapping(content []*yaml.Node) []*yaml.Node {
	type keyID struct {
		kind       yaml.Kind
		tag, value string
	}
	var out, merged []*yaml.Node
	position := make(map[keyID]int)
	// add appends an entry, or, for a key the mapping already has, replaces
	// its value when replace is set.
	add := func(key, value *yaml.Node, replace bool) {
		id := keyID{key.Kind, key.ShortTag(), key.Value}
		if key.Kind != yaml.ScalarNode {
			var comparable bool
			if id.value, comparable = yamlKeyID(key); !comparable {
				out = append(out, key, value)
				return
			}
		}
		if at, seen := position[id]; seen {
			if replace {
				out[at] = value
			}
			return
		}
		position[id] = len(out) + 1
		out = append(out, key, value)
	}
	for i := 0; i+1 < len(content); i += 2 {
		key, value := content[i], content[i+1]
		if key.ShortTag() == "!!merge" {
			merged = append(merged, value)
			continue
		}
		add(key, value, true)
	}
	for _, value := range merged {
		sources := []*yaml.Node{value}
		if value.Kind == yaml.SequenceNode {
			sources = value.Content
		}
		for _, source := range sources {
			for i := 0; i+1 < len(source.Content); i += 2 {
				add(source.Content[i], source.Content[i+1], false)
			}
		}
	}
	return out
}

// yamlKeyIDLimit is the longest text yamlKeyID writes. A mapping holds a key
// inside a key inside a key, and each level compares the keys below it again,
// so the limit keeps that work in proportion to the design.
const yamlKeyIDLimit = 256

// yamlKeyID returns a text that two keys share only when they hold the same
// values in the same order: the same kinds, tags, texts and items. Every part
// is written with its length, so different keys cannot give the same text. It
// reports false for a key whose text would pass yamlKeyIDLimit.
func yamlKeyID(key *yaml.Node) (string, bool) {
	var id strings.Builder
	var write func(*yaml.Node) bool
	write = func(node *yaml.Node) bool {
		if id.Len()+len(node.Tag)+len(node.Value) > yamlKeyIDLimit {
			return false
		}
		tag := node.ShortTag()
		fmt.Fprintf(&id, "%d %d:%s %d:%s %d[", node.Kind, len(tag), tag, len(node.Value), node.Value, len(node.Content))
		for _, item := range node.Content {
			if !write(item) {
				return false
			}
		}
		return id.Len() <= yamlKeyIDLimit
	}
	comparable := write(key)
	return id.String(), comparable
}

// attachmentDisposition returns a Content-Disposition value that carries
// filename as a valid parameter. A design name with a space or a quote is
// quoted, so mime.ParseMediaType reads the whole name back. A name with
// non-ASCII characters also gets the plain quoted form next to the encoded
// filename* (RFC 6266), because the Meshery UI reads only filename=.
func attachmentDisposition(filename string) string {
	value := mime.FormatMediaType("attachment", map[string]string{"filename": filename})
	if value == "" {
		return "attachment"
	}
	// Look for the encoded parameter itself: a quoted name may contain the
	// text filename*= too.
	if !strings.HasPrefix(value, "attachment; filename*=") {
		return value
	}
	plain := strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return -1
		}
		return r
	}, filename)
	plain = strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(plain)
	return fmt.Sprintf(`attachment; filename="%s"; %s`, plain, strings.TrimPrefix(value, "attachment; "))
}

// GetMesheryPatternHandler returns the pattern file with the given id

func (h *Handler) DownloadMesheryPatternHandler(
	rw http.ResponseWriter,
	r *http.Request,
	_ *models.Preference,
	user *models.User,
	provider models.Provider,
) {
	if user == nil {
		writeJSONError(rw, "user unauthorized", http.StatusUnauthorized)
		return
	}
	if !h.requireProvider(rw, provider) {
		return
	}

	patternID, ok := h.requirePathUUID(rw, r, "id")
	if !ok {
		return
	}

	var formatConverter converter.ConvertFormat
	userID := user.ID
	systemID := uuid.Nil
	if h.SystemID != nil {
		systemID = *h.SystemID
	}
	// Every event of the download starts from its own builder.
	newDownloadEvent := func() *events.EventBuilder {
		return events.NewEvent().FromOwner(userID).FromSystem(systemID).WithCategory("pattern").WithAction("download").ActedUpon(userID).WithSeverity(events.Informational)
	}

	token, err := provider.GetProviderToken(r)
	if err != nil {
		if h.log != nil {
			h.log.Error(ErrRetrieveUserToken(err))
		}
		event := newDownloadEvent().WithSeverity(events.Critical).WithMetadata(map[string]interface{}{
			"error": ErrRetrieveUserToken(err),
		}).WithDescription("No auth token provided in the request.").Build()
		h.persistAndPublish(provider, "", userID, event)
		writeMeshkitError(rw, ErrRetrieveUserToken(err), http.StatusInternalServerError)
		return
	}

	exportFormat := r.URL.Query().Get("export")
	if h.log != nil {
		h.log.Info(fmt.Sprintf("Export format received: '%s'", exportFormat))
	}

	if exportFormat != "" {
		var errConvert error
		if h.log != nil {
			h.log.Info(fmt.Sprintf("Attempting to create converter for format: '%s'", exportFormat))
			h.log.Info(fmt.Sprintf("Available formats - K8sManifest: '%s', HelmChart: '%s'",
				converter.K8sManifest, converter.HelmChart))
		}

		formatConverter, errConvert = converter.NewFormatConverter(converter.DesignFormat(exportFormat))
		if errConvert != nil {
			if h.log != nil {
				h.log.Info(fmt.Sprintf("Failed to create converter: %v", errConvert))
			}
			err := ErrExportPatternInFormat(errConvert, exportFormat, "")
			if h.log != nil {
				h.log.Error(err)
			}
			writeMeshkitError(rw, err, http.StatusBadRequest)
			return
		}
		if h.log != nil {
			h.log.Info(fmt.Sprintf("Successfully created converter for format: '%s'", exportFormat))
		}
	}

	ociFormat, _ := strconv.ParseBool(r.URL.Query().Get("oci"))
	ahpkg, _ := strconv.ParseBool(r.URL.Query().Get("pkg"))

	resp, err := provider.GetMesheryPattern(r, patternID, "false")
	if err != nil {
		if h.log != nil {
			h.log.Error(ErrGetPattern(err))
		}
		event := newDownloadEvent().WithSeverity(events.Error).WithMetadata(map[string]interface{}{
			"error": ErrGetPattern(err),
		}).WithDescription(fmt.Sprintf("Failed to fetch design file for ID: %s.", patternID)).Build()
		h.persistAndPublish(provider, token, userID, event)

		// ErrGetPattern builds a fresh error, so carry the provider's Retry-After over.
		writeMeshkitError(rw, httputil.PreserveProviderResponseMetadata(ErrGetPattern(err), err), providerStatusOrInternal(err))
		return
	}
	pattern := &models.MesheryPattern{}
	err = json.Unmarshal(resp, &pattern)
	if err != nil {
		obj := "download pattern"
		if h.log != nil {
			h.log.Error(models.ErrUnmarshal(err, obj))
		}
		event := newDownloadEvent().WithSeverity(events.Error).WithMetadata(map[string]interface{}{
			"error": models.ErrUnmarshal(err, obj),
		}).WithDescription(fmt.Sprintf("Failed to unmarshal design file for ID: %s.", patternID)).Build()
		h.persistAndPublish(provider, token, userID, event)

		writeMeshkitError(rw, models.ErrUnmarshal(err, obj), http.StatusInternalServerError)
		return
	}

	// json.Unmarshal succeeds with nil when the provider returns JSON "null".
	if pattern == nil {
		err := ErrGetPattern(fmt.Errorf("design not found"))
		if h.log != nil {
			h.log.Error(err)
		}
		writeMeshkitError(rw, err, http.StatusNotFound)
		return
	}
	// Fall back to the validated path UUID so downstream event builders never dereference a nil ID.
	if pattern.ID == nil {
		patternUUID := uuid.FromStringOrNil(patternID)
		pattern.ID = &patternUUID
	}

	// publish a download event
	downloadEvent := events.DesignDownloadEvent(*pattern.ID, pattern.Name, userID, systemID)
	h.persistAndPublish(provider, token, userID, downloadEvent)

	err = h.VerifyAndConvertToDesign(r.Context(), pattern, provider)
	if err != nil {
		event := events.NewEvent().ActedUpon(*pattern.ID).FromSystem(systemID).FromOwner(userID).WithCategory("pattern").WithAction("convert").WithDescription(fmt.Sprintf("The \"%s\" is not in the design format, failed to convert and persist the original source content from \"%s\" to design file format", pattern.Name, pattern.Type.String)).WithMetadata(map[string]interface{}{"error": err}).Build()
		h.persistAndPublish(provider, token, userID, event)
		h.log.Error(err)
		writeMeshkitError(rw, err, providerStatusOrInternal(err))
		return
	}

	// Detect and migrate legacy v1alpha2 designs to the current schema.
	isOldFormat, err := patternutils.IsDesignInAlpha2Format(pattern.PatternFile)
	if err != nil {
		err = ErrPatternFile(err)
		event := events.NewEvent().ActedUpon(*pattern.ID).FromSystem(systemID).FromOwner(userID).WithCategory("pattern").WithAction("download").WithDescription(fmt.Sprintf("Failed to parse design \"%s\".", pattern.Name)).WithMetadata(map[string]interface{}{"error": err, "id": pattern.ID}).Build()
		h.persistAndPublish(provider, token, userID, event)
		h.log.Error(err)
		writeMeshkitError(rw, err, http.StatusInternalServerError)
		return
	}

	if isOldFormat {

		eventBuilder := events.NewEvent().ActedUpon(*pattern.ID).FromSystem(systemID).FromOwner(userID).WithCategory("pattern").WithAction("convert")
		_, patternFileStr, err := h.convertV1alpha2ToV1beta3(pattern, eventBuilder)
		event := eventBuilder.Build()
		h.persistAndPublish(provider, token, userID, event)
		if err != nil {
			h.log.Error(err)
			writeMeshkitError(rw, err, http.StatusInternalServerError)
			return
		}

		pattern.PatternFile = patternFileStr
	}

	if formatConverter != nil {
		patternFile, err := formatConverter.Convert(pattern.PatternFile)
		if err != nil {
			err = ErrExportPatternInFormat(err, exportFormat, pattern.Name)
			h.log.Error(err)
			writeMeshkitError(rw, err, http.StatusInternalServerError)
			return
		}
		if exportFormat == string(core.HelmChart) {
			rw.Header().Set("Content-Type", "application/x-gzip")
			rw.Header().Add("Content-Disposition", attachmentDisposition(pattern.Name+".tgz"))
		} else {
			rw.Header().Set("Content-Type", "application/yaml")
			rw.Header().Add("Content-Disposition", attachmentDisposition(pattern.Name+".yml"))
		}
		_, err = fmt.Fprint(rw, patternFile)
		if err != nil {
			// Headers were already committed above (Content-Type:
			// application/yaml or application/x-gzip), so we cannot send
			// a fresh JSON error response. Log only.
			err = ErrWriteResponse(_errors.Wrapf(err, "failed to export design %q in %s format", pattern.Name, exportFormat))
			h.log.Error(err)
			return
		}
		return
	}

	if ociFormat {
		tmpDir, err := oci.CreateTempOCIContentDir()
		if err != nil {
			h.log.Error(ErrCreateDir(err, "OCI"))

			event := newDownloadEvent().WithSeverity(events.Error).WithMetadata(map[string]interface{}{
				"error": ErrCreateDir(err, "OCI"),
			}).WithDescription("Error creating tmp directory under ~/.meshery/content/").Build()
			h.persistAndPublish(provider, token, userID, event)

			writeMeshkitError(rw, ErrCreateDir(err, "OCI"), http.StatusInternalServerError)
			return
		}
		defer func() {
			if err := os.RemoveAll(tmpDir); err != nil {
				h.log.Error(err)
			}
		}()

		tmpDesignFile := filepath.Join(tmpDir, "design.yml")
		file, err := os.Create(tmpDesignFile)
		if err != nil {
			h.log.Error(ErrCreateFile(err, tmpDesignFile))
			event := newDownloadEvent().WithSeverity(events.Error).WithMetadata(map[string]interface{}{
				"error": ErrCreateFile(err, tmpDesignFile),
			}).WithDescription(fmt.Sprintf("Error creating tmp file %s", tmpDesignFile)).Build()
			h.persistAndPublish(provider, token, userID, event)

			writeMeshkitError(rw, ErrCreateFile(err, tmpDesignFile), http.StatusInternalServerError)
			return
		}
		defer func() {
			if err := file.Close(); err != nil {
				h.log.Error(err)
			}
		}()

		ymlDesign, err := designFileAsYAML(pattern.PatternFile)

		if err != nil {
			err = ErrEncodePattern(err)
			h.log.Error(err)
			event := newDownloadEvent().WithSeverity(events.Error).WithMetadata(map[string]interface{}{
				"error": err,
			}).WithDescription(fmt.Sprintf("Failed to export design \"%s\" as OCI image.", pattern.Name)).Build()
			h.persistAndPublish(provider, token, userID, event)

			writeMeshkitError(rw, err, http.StatusInternalServerError)
			return
		}

		if _, err := file.Write(ymlDesign); err != nil {
			h.log.Error(ErrWritingIntoFile(err, tmpDesignFile))
			event := newDownloadEvent().WithSeverity(events.Error).WithMetadata(map[string]interface{}{
				"error": ErrWritingIntoFile(err, tmpDesignFile),
			}).WithDescription(fmt.Sprintf("Error writing into tmp design file %s at %s", pattern.Name, tmpDesignFile)).Build()
			h.persistAndPublish(provider, token, userID, event)

			writeMeshkitError(rw, ErrWritingIntoFile(err, tmpDesignFile), http.StatusInternalServerError)
			return
		}

		artifactHubPkgFilePath := filepath.Join(tmpDir, "artifacthub-pkg.yml")
		artifactHubPkgFile, err := os.Create(artifactHubPkgFilePath)
		if err != nil {
			h.log.Error(ErrCreateFile(err, "artifacthub-pkg.yml"))
			event := newDownloadEvent().WithSeverity(events.Error).WithDescription(fmt.Sprintf("Unable to create artifacthub pkg for the design \"%s\"", pattern.Name)).WithMetadata(map[string]interface{}{"error": err}).Build()
			h.persistAndPublish(provider, token, userID, event)
		} else {
			defer func() {
				_ = artifactHubPkgFile.Close()
			}()
		}

		data, err := createArtifactHubPkg(pattern, strings.Trim(fmt.Sprintf("%s %s", user.FirstName, user.LastName), " "))
		if err != nil {
			h.log.Error(err)
			event := newDownloadEvent().WithSeverity(events.Error).WithDescription(fmt.Sprintf("Unable to create artifacthub pkg for the design \"%s\"", pattern.Name)).WithMetadata(map[string]interface{}{"error": err}).Build()
			h.persistAndPublish(provider, token, userID, event)
		}

		if artifactHubPkgFile != nil {
			_, writeErr := artifactHubPkgFile.Write(data)
			closeErr := artifactHubPkgFile.Close()
			if writeErr != nil {
				err = writeErr
			} else if closeErr != nil {
				err = closeErr
			}
		}
		if err != nil {
			err = ErrWritingIntoFile(err, "artifacthub-pkg.yml")
			h.log.Error(err)
			event := newDownloadEvent().WithSeverity(events.Error).WithDescription(fmt.Sprintf("Unable to create artifacthub pkg for the design \"%s\"", pattern.Name)).WithMetadata(map[string]interface{}{"error": err}).Build()
			h.persistAndPublish(provider, token, userID, event)
		}

		ociImg, err := oci.BuildImage(tmpDir)
		if err != nil {
			h.log.Error(ErrBuildOCIImg(err))
			event := newDownloadEvent().WithSeverity(events.Error).WithMetadata(map[string]interface{}{
				"error": ErrBuildOCIImg(err),
			}).WithDescription(fmt.Sprintf("Error building OCI Image from contents at %s", tmpDesignFile)).Build()
			h.persistAndPublish(provider, token, userID, event)

			writeMeshkitError(rw, ErrBuildOCIImg(err), http.StatusInternalServerError)
			return
		}

		digest, err := ociImg.Digest()
		if err != nil {
			h.log.Error(ErrBuildOCIImg(err))
			event := newDownloadEvent().WithSeverity(events.Error).WithMetadata(map[string]interface{}{
				"error": ErrBuildOCIImg(err),
			}).WithDescription(fmt.Sprintf("Error getting image digest for %s", tmpDesignFile)).Build()
			h.persistAndPublish(provider, token, userID, event)

			writeMeshkitError(rw, ErrBuildOCIImg(err), http.StatusInternalServerError)
			return
		}

		size, err := ociImg.Size()
		if err != nil {
			h.log.Error(ErrBuildOCIImg(err))
			event := newDownloadEvent().WithSeverity(events.Error).WithMetadata(map[string]interface{}{
				"error": ErrBuildOCIImg(err),
			}).WithDescription(fmt.Sprintf("Error getting calculating image size for %s", tmpDesignFile)).Build()
			h.persistAndPublish(provider, token, userID, event)

			writeMeshkitError(rw, ErrBuildOCIImg(err), http.StatusInternalServerError)
			return
		}

		h.log.Info(fmt.Sprintf("OCI Image built. Digest: %v, Size: %v", digest, size))

		event := newDownloadEvent().WithSeverity(events.Informational).WithDescription(fmt.Sprintf("OCI Image built. Digest: %v, Size: %v", digest, size)).Build()
		h.persistAndPublish(provider, token, userID, event)

		repositoryName := designOCIRepositoryName(pattern.Name)
		tmpOCITarFilePath := filepath.Join(tmpDir, "design.tar")
		err = oci.SaveOCIArtifact(ociImg, tmpOCITarFilePath, repositoryName)
		if err != nil {
			h.log.Error(ErrSaveOCIArtifact(err))
			event := newDownloadEvent().WithSeverity(events.Error).WithMetadata(map[string]interface{}{
				"error": ErrSaveOCIArtifact(err),
			}).WithDescription(fmt.Sprintf("Failed to save OCI Artifact %s temporarily", tmpOCITarFilePath)).Build()
			h.persistAndPublish(provider, token, userID, event)

			writeMeshkitError(rw, ErrSaveOCIArtifact(err), http.StatusInternalServerError)
			return
		}

		ociTarFile, err := os.OpenFile(tmpOCITarFilePath, os.O_RDONLY, 0444)
		if err != nil {
			h.log.Error(ErrOpenFile(tmpOCITarFilePath))
			event := newDownloadEvent().WithSeverity(events.Error).WithMetadata(map[string]interface{}{
				"error": ErrOpenFile(tmpOCITarFilePath),
			}).WithDescription(fmt.Sprintf("Failed to read contents of OCI Artifact %s", tmpOCITarFilePath)).Build()
			h.persistAndPublish(provider, token, userID, event)

			writeMeshkitError(rw, ErrOpenFile(tmpOCITarFilePath), http.StatusInternalServerError)
			return
		}
		defer func() {
			_ = ociTarFile.Close()
		}()
		content, err := io.ReadAll(ociTarFile)
		if err != nil {
			h.log.Error(ErrIOReader(err))
			event := newDownloadEvent().WithSeverity(events.Error).WithMetadata(map[string]interface{}{
				"error": ErrIOReader(err),
			}).WithDescription(fmt.Sprintf("Failed to read contents of OCI artifact %s", tmpOCITarFilePath)).Build()
			h.persistAndPublish(provider, token, userID, event)

			writeMeshkitError(rw, ErrIOReader(err), http.StatusInternalServerError)
			return
		}

		h.log.Info("OCI Artifact saved at: ", tmpOCITarFilePath)

		event = newDownloadEvent().WithSeverity(events.Informational).WithDescription(fmt.Sprintf("OCI Artifact temporarily saved at: %s", tmpOCITarFilePath)).Build()
		h.persistAndPublish(provider, token, userID, event)

		rw.Header().Set("Content-Type", "application/tar")
		rw.Header().Add("Content-Disposition", attachmentDisposition(pattern.Name+".tar"))

		reader := bytes.NewReader(content)
		if _, err := io.Copy(rw, reader); err != nil {
			// Headers have already been committed and the tar stream has
			// started — we cannot send a fresh JSON error response here.
			// Log and emit the event, then return.
			h.log.Error(ErrIOReader(err))
			event := newDownloadEvent().WithSeverity(events.Error).WithMetadata(map[string]interface{}{
				"error": ErrIOReader(err),
			}).WithDescription("Failed to save contents of OCI Artifact at requested path").Build()
			h.persistAndPublish(provider, token, userID, event)

			return
		}
		return
	}

	if ahpkg {
		tarWriter := utils.NewTarWriter()
		data, err := createArtifactHubPkg(pattern, strings.Trim(fmt.Sprintf("%s %s", user.FirstName, user.LastName), " "))
		if err != nil {
			h.log.Error(err)
			event := newDownloadEvent().WithSeverity(events.Error).WithDescription(fmt.Sprintf("Unable to create artifacthub pkg for the design \"%s\"", pattern.Name)).WithMetadata(map[string]interface{}{"error": err}).Build()
			h.persistAndPublish(provider, token, userID, event)

			writeMeshkitError(rw, err, http.StatusInternalServerError)
			return
		}
		err = tarWriter.Compress("artifacthub-pkg.yml", data)
		if err != nil {
			wrappedErr := ErrCompressArtifact(err)
			h.log.Error(wrappedErr)
			event := newDownloadEvent().WithSeverity(events.Error).WithDescription(fmt.Sprintf("Unable to compress artifacthub pkg for design \"%s\".", pattern.Name)).WithMetadata(map[string]interface{}{"error": wrappedErr}).Build()
			h.persistAndPublish(provider, token, userID, event)
			tarWriter.Close()
			writeMeshkitError(rw, wrappedErr, http.StatusInternalServerError)
			return
		}
		ymlDesign, err := packagedDesignYAML([]byte(pattern.PatternFile))
		if err != nil {
			err = ErrEncodePattern(err)
			h.log.Error(err)
			event := newDownloadEvent().WithSeverity(events.Error).WithMetadata(map[string]interface{}{
				"error": err,
			}).WithDescription(fmt.Sprintf("Failed to export design \"%s\" as package.", pattern.Name)).Build()
			h.persistAndPublish(provider, token, userID, event)

			writeMeshkitError(rw, err, http.StatusInternalServerError)
			return
		}
		err = tarWriter.Compress(pattern.Name+".yml", ymlDesign)
		if err != nil {
			wrappedErr := ErrCompressArtifact(err)
			h.log.Error(wrappedErr)
			event := newDownloadEvent().WithSeverity(events.Error).WithDescription(fmt.Sprintf("Unable to compress design \"%s\" and artifacthub pkg.", pattern.Name)).WithMetadata(map[string]interface{}{"error": wrappedErr}).Build()
			h.persistAndPublish(provider, token, userID, event)
			tarWriter.Close()
			writeMeshkitError(rw, wrappedErr, http.StatusInternalServerError)
			return
		}

		tarWriter.Close()

		rw.Header().Set("Content-Type", "application/x-tar")
		rw.Header().Add("Content-Disposition", attachmentDisposition(pattern.Name+".tar"))

		_, err = io.Copy(rw, tarWriter.Buffer)
		if err != nil {
			// Headers were committed above (Content-Type: application/x-tar),
			// so a fresh JSON error response cannot be sent. Log only.
			h.log.Error(ErrIOReader(err))
			return
		}
		return
	}

	yamlBytes, err := encoding.ToYaml([]byte(pattern.PatternFile))
	if err != nil {
		err = ErrParsePattern(err)
		h.log.Error(err)
		writeMeshkitError(rw, err, http.StatusInternalServerError)
		return
	}

	rw.Header().Set("Content-Type", "application/yaml")
	rw.Header().Add("Content-Disposition", attachmentDisposition(pattern.Name+".yml"))

	_, err = rw.Write(yamlBytes)
	if err != nil {
		// Headers were committed above (Content-Type: application/yaml),
		// so a fresh JSON error response cannot be sent. Log only.
		h.log.Error(ErrEncodePattern(err))
		return
	}
}

func (h *Handler) CloneMesheryPatternHandler(
	rw http.ResponseWriter,
	r *http.Request,
	_ *models.Preference,
	user *models.User,
	provider models.Provider,
) {
	if !h.requireProvider(rw, provider) {
		return
	}

	defer func() {
		_ = r.Body.Close()
	}()

	patternID, ok := h.requirePathUUID(rw, r, "id")
	if !ok {
		return
	}

	patternUUID := uuid.FromStringOrNil(patternID)

	var userID core.Uuid
	if user != nil {
		userID = user.ID
	}
	eventBuilder := events.NewEvent().FromOwner(userID).WithCategory("pattern").WithAction("clone").ActedUpon(patternUUID).WithSeverity(events.Informational)
	if h.SystemID != nil {
		eventBuilder = eventBuilder.FromSystem(*h.SystemID)
	}

	token, err := provider.GetProviderToken(r)
	if err != nil {
		h.log.Error(ErrRetrieveUserToken(err))
		event := eventBuilder.WithSeverity(events.Critical).WithMetadata(map[string]interface{}{
			"error": ErrRetrieveUserToken(err),
		}).WithDescription("No auth token provided in the request.").Build()
		h.persistAndPublish(provider, "", userID, event)
		writeMeshkitError(rw, ErrRetrieveUserToken(err), http.StatusInternalServerError)
		return
	}

	var parsedBody *models.MesheryClonePatternRequestBody
	body, status, err := readBoundedBody(rw, r, maxCatalogPatternPayloadSize)
	if err == nil {
		if err = json.Unmarshal(body, &parsedBody); err != nil {
			status = http.StatusBadRequest
		}
	}
	if err != nil {
		h.log.Error(ErrRequestBody(err))
		writeMeshkitError(rw, ErrRequestBody(err), status)
		return
	}

	if parsedBody == nil || parsedBody.Name == "" {
		cloneErr := ErrClonePattern(fmt.Errorf("design name is required"))
		h.log.Error(cloneErr)
		writeMeshkitError(rw, cloneErr, http.StatusBadRequest)
		return
	}

	mesheryPatternByt, err := provider.GetMesheryPattern(r, patternID, "false")
	if err != nil {
		h.log.Error(ErrGetPattern(err))
		event := eventBuilder.WithSeverity(events.Error).WithMetadata(map[string]interface{}{
			"error": ErrGetPattern(err),
		}).WithDescription(fmt.Sprintf("Failed to fetch meshery pattern \"%s\" with id: %s.", parsedBody.Name, patternID)).Build()
		h.persistAndPublish(provider, token, userID, event)

		// Answer with the provider's status (401, 403, 404 from local
		// ErrResultNotFound or remote 404, 429 with its Retry-After, 5xx) when
		// it reported one, and fall back to 500 for untagged failures such as
		// local database errors.
		writeMeshkitError(rw, httputil.PreserveProviderResponseMetadata(ErrGetPattern(err), err), providerStatusOrInternal(err))
		return
	}

	pattern := &models.MesheryPattern{}
	err = json.Unmarshal(mesheryPatternByt, &pattern)
	if err != nil {
		obj := "pattern: " + patternID
		h.log.Error(models.ErrUnmarshal(err, obj))
		event := eventBuilder.WithSeverity(events.Error).WithMetadata(map[string]interface{}{
			"error": models.ErrUnmarshal(err, obj),
		}).WithDescription(fmt.Sprintf("Failed to fetch meshery pattern \"%s\" with ID: %s.", parsedBody.Name, patternID)).Build()
		h.persistAndPublish(provider, token, userID, event)

		writeMeshkitError(rw, models.ErrUnmarshal(err, obj), http.StatusInternalServerError)
		return
	}

	if pattern == nil {
		cloneErr := ErrClonePattern(fmt.Errorf("design not found"))
		h.log.Error(cloneErr)
		writeMeshkitError(rw, cloneErr, http.StatusNotFound)
		return
	}

	if pattern.ID != nil {
		patternUUID = *pattern.ID
	} else if patternUUID != uuid.Nil {
		pattern.ID = &patternUUID
	} else {
		cloneErr := ErrClonePattern(fmt.Errorf("design ID is required"))
		h.log.Error(cloneErr)
		writeMeshkitError(rw, cloneErr, http.StatusBadRequest)
		return
	}

	isOldFormat, err := patternutils.IsDesignInAlpha2Format(pattern.PatternFile)
	if err != nil {
		err = ErrPatternFile(err)
		parseEventBuilder := events.NewEvent().ActedUpon(patternUUID).FromOwner(userID).WithDescription(fmt.Sprintf("Failed to parse design \"%s\".", pattern.Name)).WithMetadata(map[string]interface{}{"error": err, "id": patternID})
		if h.SystemID != nil {
			parseEventBuilder = parseEventBuilder.FromSystem(*h.SystemID)
		}
		event := parseEventBuilder.Build()
		h.persistAndPublish(provider, token, userID, event)
		h.log.Error(err)
		writeMeshkitError(rw, err, http.StatusInternalServerError)
		return
	}

	if isOldFormat {
		convertEventBuilder := events.NewEvent().ActedUpon(patternUUID).FromOwner(userID).WithCategory("pattern").WithAction("convert")
		if h.SystemID != nil {
			convertEventBuilder = convertEventBuilder.FromSystem(*h.SystemID)
		}
		_, patternFileStr, err := h.convertV1alpha2ToV1beta3(pattern, convertEventBuilder)
		event := convertEventBuilder.Build()
		h.persistAndPublish(provider, token, userID, event)
		if err != nil {
			h.log.Error(err)
			writeMeshkitError(rw, err, http.StatusInternalServerError)
			return
		}
		pattern.PatternFile = patternFileStr
		saveResp, err := saveConvertedDesign(provider, token, pattern)
		if err != nil {
			status, saveErr := designSaveError(saveResp, err)
			h.log.Error(saveErr)

			saveEventBuilder := events.NewEvent().ActedUpon(patternUUID).FromOwner(userID).WithCategory("pattern").WithAction("convert").WithSeverity(events.Error).WithMetadata(map[string]interface{}{
				"error": ErrSavePattern(_errors.Wrapf(err, "failed to persist converted v1beta3 design file \"%s\" with id: %s", parsedBody.Name, patternID)),
			}).WithDescription(saveErr.Error())
			if h.SystemID != nil {
				saveEventBuilder = saveEventBuilder.FromSystem(*h.SystemID)
			}
			event := saveEventBuilder.Build()

			h.persistAndPublish(provider, token, userID, event)
			writeMeshkitError(rw, saveErr, status)
			return
		}
	}

	resp, err := provider.CloneMesheryPattern(r, patternID, parsedBody)
	if err != nil {
		if h.log != nil {
			h.log.Error(ErrClonePattern(err))
		}
		// ErrClonePattern keeps only the text of err, so reattach the
		// provider's status and Retry-After for writeMeshkitError.
		writeMeshkitError(rw, httputil.PreserveProviderResponseMetadata(ErrClonePattern(err), err), providerStatusOrInternal(err))
		return
	}

	rw.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(rw, string(resp)); err != nil {
		h.log.Error(err)
	}
}

func (h *Handler) PublishCatalogPatternHandler(
	rw http.ResponseWriter,
	r *http.Request,
	_ *models.Preference,
	user *models.User,
	provider models.Provider,
) {
	if user == nil {
		writeJSONError(rw, "user unauthorized", http.StatusUnauthorized)
		return
	}
	if !h.requireProvider(rw, provider) {
		return
	}

	defer func() {
		_ = r.Body.Close()
	}()

	userID := user.ID
	systemID := uuid.Nil
	if h.SystemID != nil {
		systemID = *h.SystemID
	}
	eventBuilder := events.NewEvent().
		FromOwner(userID).
		FromSystem(systemID).
		WithCategory("pattern").
		WithAction("publish").
		ActedUpon(userID)

	token, err := provider.GetProviderToken(r)
	if err != nil {
		h.log.Error(ErrRetrieveUserToken(err))
		event := eventBuilder.WithSeverity(events.Critical).WithMetadata(map[string]interface{}{
			"error": ErrRetrieveUserToken(err),
		}).WithDescription("No auth token provided in the request.").Build()
		h.persistAndPublish(provider, "", userID, event)
		writeMeshkitError(rw, ErrRetrieveUserToken(err), http.StatusInternalServerError)
		return
	}

	var parsedBody *models.MesheryCatalogPatternRequestBody
	body, status, err := readBoundedBody(rw, r, maxCatalogPatternPayloadSize)
	if err == nil {
		if err = json.Unmarshal(body, &parsedBody); err != nil {
			status = http.StatusBadRequest
		}
	}
	if err != nil {
		h.log.Error(ErrRequestBody(err))
		e := eventBuilder.WithSeverity(events.Error).
			WithMetadata(map[string]interface{}{
				"error": ErrRequestBody(err),
			}).
			WithDescription("Error parsing design payload.").Build()
		h.persistAndPublish(provider, token, userID, e)
		writeMeshkitError(rw, ErrRequestBody(err), status)
		return
	}

	if parsedBody == nil {
		err := fmt.Errorf("request body cannot be empty")
		h.log.Error(ErrRequestBody(err))
		e := eventBuilder.WithSeverity(events.Error).
			WithMetadata(map[string]interface{}{
				"error": ErrRequestBody(err),
			}).
			WithDescription("Design payload cannot be empty.").Build()
		h.persistAndPublish(provider, token, userID, e)
		writeMeshkitError(rw, ErrRequestBody(err), http.StatusBadRequest)
		return
	}

	resp, err := provider.PublishCatalogPattern(r, parsedBody)
	if err != nil {
		h.log.Error(ErrPublishCatalogPattern(err))
		e := eventBuilder.WithSeverity(events.Error).
			WithMetadata(map[string]interface{}{
				"error": ErrPublishCatalogPattern(err),
			}).
			WithDescription("Error publishing design.").Build()
		h.persistAndPublish(provider, token, userID, e)
		writeMeshkitError(rw, httputil.PreserveProviderResponseMetadata(ErrPublishCatalogPattern(err), err), providerStatusOrInternal(err))
		return
	}

	var respBody *models.CatalogRequest
	err = json.Unmarshal(resp, &respBody)
	if err != nil {
		h.log.Error(ErrPublishCatalogPattern(err))
		e := eventBuilder.WithSeverity(events.Error).WithMetadata(map[string]interface{}{
			"error": ErrPublishCatalogPattern(err),
		}).WithDescription("Error parsing response.").Build()
		h.persistAndPublish(provider, token, userID, e)
		writeMeshkitError(rw, ErrPublishCatalogPattern(err), http.StatusInternalServerError)
		return
	}

	e := eventBuilder.WithSeverity(events.Informational).ActedUpon(parsedBody.ID).WithDescription(fmt.Sprintf("Request to publish '%s' design submitted with status: %s", respBody.ContentName, respBody.Status)).Build()
	h.persistAndPublish(provider, token, userID, e)

	rw.Header().Set("Content-Type", "application/json")
	rw.WriteHeader(http.StatusAccepted)
	if _, err := fmt.Fprint(rw, string(resp)); err != nil {
		h.log.Error(err)
	}
}

func (h *Handler) UnPublishCatalogPatternHandler(
	rw http.ResponseWriter,
	r *http.Request,
	_ *models.Preference,
	user *models.User,
	provider models.Provider,
) {
	if user == nil {
		writeJSONError(rw, "user unauthorized", http.StatusUnauthorized)
		return
	}
	if !h.requireProvider(rw, provider) {
		return
	}

	defer func() {
		_ = r.Body.Close()
	}()

	userID := user.ID
	systemID := uuid.Nil
	if h.SystemID != nil {
		systemID = *h.SystemID
	}
	eventBuilder := events.NewEvent().
		FromOwner(userID).
		FromSystem(systemID).
		WithCategory("pattern").
		WithAction("unpublish_request").
		ActedUpon(userID)

	token, err := provider.GetProviderToken(r)
	if err != nil {
		h.log.Error(ErrRetrieveUserToken(err))
		event := eventBuilder.WithSeverity(events.Critical).WithMetadata(map[string]interface{}{
			"error": ErrRetrieveUserToken(err),
		}).WithDescription("No auth token provided in the request.").Build()
		h.persistAndPublish(provider, "", userID, event)
		writeMeshkitError(rw, ErrRetrieveUserToken(err), http.StatusInternalServerError)
		return
	}

	var parsedBody *models.MesheryCatalogPatternRequestBody
	body, status, err := readBoundedBody(rw, r, maxCatalogPatternPayloadSize)
	if err == nil {
		if err = json.Unmarshal(body, &parsedBody); err != nil {
			status = http.StatusBadRequest
		}
	}
	if err != nil {
		h.log.Error(ErrRequestBody(err))
		e := eventBuilder.WithSeverity(events.Error).
			WithMetadata(map[string]interface{}{
				"error": ErrRequestBody(err),
			}).
			WithDescription("Error parsing design payload.").Build()
		h.persistAndPublish(provider, token, userID, e)
		writeMeshkitError(rw, ErrRequestBody(err), status)
		return
	}

	if parsedBody == nil {
		err := fmt.Errorf("request body cannot be empty")
		h.log.Error(ErrRequestBody(err))
		e := eventBuilder.WithSeverity(events.Error).
			WithMetadata(map[string]interface{}{
				"error": ErrRequestBody(err),
			}).
			WithDescription("Design payload cannot be empty.").Build()
		h.persistAndPublish(provider, token, userID, e)
		writeMeshkitError(rw, ErrRequestBody(err), http.StatusBadRequest)
		return
	}

	resp, err := provider.UnPublishCatalogPattern(r, parsedBody)
	if err != nil {
		h.log.Error(ErrPublishCatalogPattern(err))
		e := eventBuilder.WithSeverity(events.Error).
			WithMetadata(map[string]interface{}{
				"error": ErrPublishCatalogPattern(err),
			}).
			WithDescription("Error publishing design.").Build()
		h.persistAndPublish(provider, token, userID, e)
		writeMeshkitError(rw, httputil.PreserveProviderResponseMetadata(ErrPublishCatalogPattern(err), err), providerStatusOrInternal(err))
		return
	}

	var respBody *models.CatalogRequest
	err = json.Unmarshal(resp, &respBody)
	if err != nil {
		h.log.Error(ErrPublishCatalogPattern(err))
		e := eventBuilder.WithSeverity(events.Error).WithMetadata(map[string]interface{}{
			"error": ErrPublishCatalogPattern(err),
		}).WithDescription("Error parsing response.").Build()
		h.persistAndPublish(provider, token, userID, e)
		writeMeshkitError(rw, ErrPublishCatalogPattern(err), http.StatusInternalServerError)
		return
	}

	e := eventBuilder.WithSeverity(events.Informational).ActedUpon(parsedBody.ID).WithDescription(fmt.Sprintf("'%s' design unpublished", respBody.ContentName)).Build()
	h.persistAndPublish(provider, token, userID, e)

	rw.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(rw, string(resp)); err != nil {
		h.log.Error(err)
	}
}

// maxPatternDeletePayloadSize limits the maximum allowed request body size (4 MB)
// for multi-pattern deletion requests, preventing unbounded memory allocation and denial-of-service
// vulnerabilities via oversized payloads.
const maxPatternDeletePayloadSize = 4 << 20 // 4MB

// maxCatalogPatternPayloadSize bounds the clone, publish and unpublish request bodies.
const maxCatalogPatternPayloadSize = 4 << 20 // 4 MiB

func (h *Handler) DeleteMultiMesheryPatternsHandler(
	rw http.ResponseWriter,
	r *http.Request,
	_ *models.Preference,
	user *models.User,
	provider models.Provider,
) {
	if user == nil {
		writeJSONError(rw, "user unauthorized", http.StatusUnauthorized)
		return
	}
	if !h.requireProvider(rw, provider) {
		return
	}

	defer func() {
		_ = r.Body.Close()
	}()

	body, err := io.ReadAll(http.MaxBytesReader(rw, r.Body, maxPatternDeletePayloadSize))
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if stderrors.As(err, &maxBytesErr) {
			if h != nil && h.log != nil {
				h.log.Error(ErrRequestBody(err))
			}
			writeMeshkitError(rw, ErrRequestBody(err), http.StatusRequestEntityTooLarge)
			return
		}
		if h != nil && h.log != nil {
			h.log.Error(ErrRequestBody(err))
		}
		writeMeshkitError(rw, ErrRequestBody(err), http.StatusBadRequest)
		return
	}

	body = bytes.Trim(body, " \t\r\n")
	if len(body) == 0 || bytes.Equal(body, []byte("null")) {
		err := fmt.Errorf("pattern delete request body is empty or null")
		if h != nil && h.log != nil {
			h.log.Error(ErrRequestBody(err))
		}
		writeMeshkitError(rw, ErrRequestBody(err), http.StatusBadRequest)
		return
	}

	var patterns models.MesheryPatternDeleteRequestBody
	err = json.Unmarshal(body, &patterns)
	if err != nil {
		if h != nil && h.log != nil {
			h.log.Error(ErrDecoding(err, "pattern delete request"))
		}
		writeMeshkitError(rw, ErrDecoding(err, "pattern delete request"), http.StatusBadRequest)
		return
	}

	if len(patterns.Patterns) == 0 {
		err := fmt.Errorf("patterns list cannot be empty")
		if h != nil && h.log != nil {
			h.log.Error(ErrRequestBody(err))
		}
		writeMeshkitError(rw, ErrRequestBody(err), http.StatusBadRequest)
		return
	}

	seen := make(map[uuid.UUID]struct{}, len(patterns.Patterns))
	deduped := patterns.Patterns[:0]
	for _, p := range patterns.Patterns {
		parsedUUID, err := uuid.FromString(p.ID)
		if err != nil || parsedUUID == uuid.Nil {
			invalidErr := models.ErrInvalidUUID(fmt.Errorf("invalid pattern ID in batch delete: %.36s", p.ID))
			if h != nil && h.log != nil {
				h.log.Error(invalidErr)
			}
			writeMeshkitError(rw, invalidErr, http.StatusBadRequest)
			return
		}
		if _, exists := seen[parsedUUID]; !exists {
			seen[parsedUUID] = struct{}{}
			deduped = append(deduped, p)
		}
	}
	patterns.Patterns = deduped

	if h != nil && h.log != nil {
		h.log.Debug("patterns to be deleted: ", patterns)
	}

	resp, err := provider.DeleteMesheryPatterns(r, patterns)
	if err != nil {
		if h != nil && h.log != nil {
			h.log.Error(ErrDeletePattern(err))
		}
		writeMeshkitError(rw, httputil.PreserveProviderResponseMetadata(ErrDeletePattern(err), err), providerStatusOrInternal(err))
		return
	}
	rw.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(rw, string(resp)); err != nil {
		if h != nil && h.log != nil {
			h.log.Error(err)
		}
	}
}

// GetMesheryPatternHandler fetched the pattern with the given id
func (h *Handler) GetMesheryPatternHandler(
	rw http.ResponseWriter,
	r *http.Request,
	_ *models.Preference,
	user *models.User,
	provider models.Provider,
) {
	if user == nil {
		writeJSONError(rw, "user unauthorized", http.StatusUnauthorized)
		return
	}
	if !h.requireProvider(rw, provider) {
		return
	}

	patternID, ok := h.requirePathUUID(rw, r, "id")
	if !ok {
		return
	}
	patternUUID := uuid.FromStringOrNil(patternID)
	userID := user.ID
	systemID := uuid.Nil
	if h.SystemID != nil {
		systemID = *h.SystemID
	}
	eventBuilder := events.NewEvent().FromOwner(userID).FromSystem(systemID).WithCategory("pattern").WithAction("view").ActedUpon(patternUUID)

	token, err := provider.GetProviderToken(r)
	if err != nil {
		h.log.Error(ErrRetrieveUserToken(err))
		event := eventBuilder.WithSeverity(events.Critical).WithMetadata(map[string]interface{}{
			"error": ErrRetrieveUserToken(err),
		}).WithDescription("No auth token provided in the request.").Build()
		h.persistAndPublish(provider, "", userID, event)
		writeMeshkitError(rw, ErrRetrieveUserToken(err), http.StatusInternalServerError)
		return
	}

	resp, err := provider.GetMesheryPattern(r, patternID, r.URL.Query().Get("metrics"))
	if err != nil {
		h.handleProviderPatternGetError(rw, eventBuilder, userID, resp, err, provider, token)
		return
	}

	pattern := &models.MesheryPattern{}
	err = json.Unmarshal(resp, &pattern)
	if err != nil {
		h.log.Error(ErrGetPattern(err))
		writeMeshkitError(rw, ErrGetPattern(err), http.StatusInternalServerError)
		return
	}

	// json.Unmarshal succeeds with nil when the provider returns JSON "null".
	if pattern == nil {
		err := ErrGetPattern(fmt.Errorf("design not found"))
		if h.log != nil {
			h.log.Error(err)
		}
		writeMeshkitError(rw, err, http.StatusNotFound)
		return
	}
	// Fall back to the validated path UUID so downstream event builders never dereference a nil ID.
	if pattern.ID == nil {
		pattern.ID = &patternUUID
	}

	err = h.VerifyAndConvertToDesign(r.Context(), pattern, provider)
	if err != nil {
		event := events.NewEvent().ActedUpon(patternUUID).FromSystem(systemID).FromOwner(userID).WithCategory("pattern").WithAction("convert").WithDescription(fmt.Sprintf("The \"%s\" is not in the design format, failed to convert and persist the original source content from \"%s\" to design file format", pattern.Name, pattern.Type.String)).WithMetadata(map[string]interface{}{"error": err}).Build()
		h.persistAndPublish(provider, token, userID, event)
		h.log.Error(err)
		writeMeshkitError(rw, err, providerStatusOrInternal(err))
		return
	}

	isOldFormat, err := patternutils.IsDesignInAlpha2Format(pattern.PatternFile)
	if err != nil {
		err = ErrPatternFile(err)
		event := events.NewEvent().ActedUpon(patternUUID).FromSystem(systemID).FromOwner(userID).WithCategory("pattern").WithAction("view").WithDescription(fmt.Sprintf("Failed to parse design \"%s\".", pattern.Name)).WithMetadata(map[string]interface{}{"error": err, "id": pattern.ID}).Build()
		h.persistAndPublish(provider, token, userID, event)
		h.log.Error(err)
		writeMeshkitError(rw, err, http.StatusInternalServerError)
		return
	}

	if isOldFormat {
		eventBuilder := events.NewEvent().ActedUpon(*pattern.ID).FromSystem(systemID).FromOwner(userID).WithCategory("pattern").WithAction("convert")
		_, patternFileStr, err := h.convertV1alpha2ToV1beta3(pattern, eventBuilder)
		event := eventBuilder.Build()
		h.persistAndPublish(provider, token, userID, event)
		if err != nil {
			h.log.Error(err)
			writeMeshkitError(rw, err, http.StatusInternalServerError)
			return
		}
		pattern.PatternFile = patternFileStr
	}

	// deprettify pattern for backward compatibility with older designs which had the configuration in prettified format
	var designPattern design.PatternFile
	err = encoding.Unmarshal([]byte(pattern.PatternFile), &designPattern)

	if err != nil {
		err = ErrParsePattern(err)
		h.log.Error(err)
		writeMeshkitError(rw, err, http.StatusInternalServerError)
		return
	}

	for _, component := range designPattern.Components {
		component.Configuration = patterncore.Format.DePrettify(component.Configuration, false)
	}

	patternBytes, err := encoding.Marshal(designPattern)
	pattern.PatternFile = string(patternBytes)
	// done deprettifying

	if err != nil {
		h.log.Error(ErrEncodePattern(err))
		writeMeshkitError(rw, ErrEncodePattern(err), http.StatusInternalServerError)
		return
	}

	// done deprettifying

	rw.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(rw).Encode(pattern); err != nil {
		// Content-Type header is already set, so the response has started.
		// Log only — a fresh JSON error response cannot be sent.
		h.log.Error(ErrEncodeResponse(err))
		return
	}
}

func (h *Handler) formatPatternOutput(rw http.ResponseWriter, content []byte, format, sourcetype string, eventBuilder *events.EventBuilder, URL, action string) {
	contentMesheryPatternSlice := make([]models.MesheryPattern, 0)

	if err := json.Unmarshal(content, &contentMesheryPatternSlice); err != nil {
		h.log.Error(ErrDecodePattern(err))
		writeMeshkitError(rw, ErrDecodePattern(err), http.StatusInternalServerError)
		return
	}

	result := []models.MesheryPattern{}
	names := []string{}
	for _, content := range contentMesheryPatternSlice {
		if content.ID != nil {
			eventBuilder.ActedUpon(*content.ID)
		}

		result = append(result, content)
		names = append(names, content.Name)
	}

	data, err := json.Marshal(&result)
	if err != nil {
		obj := "pattern file"
		h.log.Error(models.ErrMarshal(err, obj))
		writeMeshkitError(rw, models.ErrMarshal(err, obj), http.StatusInternalServerError)
		return
	}
	var response string
	if URL == "" {
		actionDesc := "updated"
		if action == models.Create {
			actionDesc = "created"
		}
		response = fmt.Sprintf("%s \"%s\" %s.", sourcetype, strings.Join(names, ","), actionDesc)
	} else {
		response = fmt.Sprintf("%s \"%s\" imported from URL %s", sourcetype, strings.Join(names, ","), URL)
	}
	eventBuilder.WithDescription(response)
	rw.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(rw, string(data)); err != nil {
		h.log.Error(err)
	}
}

// Since the client currently does not support pattern imports and externalized variables, the first(import) stage of pattern engine
// is evaluated here to simplify the pattern file such that it is valid when a deploy takes place

//unsued currently

// func evalImportAndReferenceStage(p *pattern.PatternFile) (newp pattern.PatternFile) {
// 	chain := stages.CreateChain()
// 	chain.
// 		// Add(stages.Import(sip, sap)). enable this
// 		Add(stages.Filler()).
// 		Add(func(data *stages.Data, err error, next stages.ChainStageNextFunction) {
// 			data.Lock.Lock()
// 			newp = *data.Pattern
// 			data.Lock.Unlock()
// 		}).
// 		Process(&stages.Data{
// 			Pattern: p,
// 		})
// 	return newp
// }

// Only pass Meshkit err here or there will be a panic
func addMeshkitErr(res *meshes.EventsResponse, err error) {
	if err != nil {
		res.EventType = meshes.EventType_ERROR
		res.ProbableCause = errors.GetCause(err)
		res.SuggestedRemediation = errors.GetRemedy(err)
		res.Details = err.Error()
		res.Summary = errors.GetSDescription(err)
		res.ErrorCode = errors.GetCode(err)
	}
}

func isDesignSaveValidationCode(code string) bool {
	switch code {
	case models.ErrPublishedVisibilityCode, models.ErrNilPatternCode, models.ErrInvalidDesignVersionCode:
		return true
	default:
		return false
	}
}

func (h *Handler) handlePatternUpdate(
	rw http.ResponseWriter,
	r *http.Request,
	_ *models.Preference,
	user *models.User,
	provider models.Provider,
) {
	if user == nil {
		writeJSONError(rw, "user unauthorized", http.StatusUnauthorized)
		return
	}
	if !h.requireProvider(rw, provider) {
		return
	}

	defer func() {
		_ = r.Body.Close()
	}()
	userID := user.ID
	systemID := uuid.Nil
	if h.SystemID != nil {
		systemID = *h.SystemID
	}
	eventBuilder := events.NewEvent().FromOwner(userID).FromSystem(systemID).WithCategory("pattern").WithAction("update").FromOwner(userID)

	token, err := provider.GetProviderToken(r)
	if err != nil {
		h.log.Error(ErrRetrieveUserToken(err))
		event := eventBuilder.WithSeverity(events.Critical).WithMetadata(map[string]interface{}{
			"error": ErrRetrieveUserToken(err),
		}).WithDescription("No auth token provided in the request.").Build()
		h.persistAndPublish(provider, "", userID, event)
		writeMeshkitError(rw, ErrRetrieveUserToken(err), http.StatusInternalServerError)
		return
	}

	res := meshes.EventsResponse{
		Component:     "core",
		ComponentName: "Design",
		OperationId:   uuid.Must(uuid.NewV4()).String(),
		EventType:     meshes.EventType_INFO,
	}

	sourcetype := mux.Vars(r)["sourcetype"]
	if sourcetype == "" {
		// Domain-correct error: this is the pattern (design) handler, so a
		// missing source-type should surface as a pattern-save failure, not
		// the legacy "application" domain error.
		missingRouteErr := ErrMissingRouteVariable("sourcetype", string(models.K8sManifest), string(models.DockerCompose), string(models.HelmChart))
		h.log.Error(missingRouteErr)

		event := eventBuilder.WithSeverity(events.Error).WithMetadata(map[string]interface{}{
			"error": missingRouteErr,
		}).WithDescription("Please provide design source-type").Build()

		h.persistAndPublish(provider, token, userID, event)
		if h.EventsBuffer != nil {
			addMeshkitErr(&res, missingRouteErr)
			go h.EventsBuffer.Publish(&res)
		}
		writeMeshkitError(rw, missingRouteErr, http.StatusBadRequest)
		return
	}

	var parsedBody *MesheryPatternUPDATERequestBody
	if err := json.NewDecoder(r.Body).Decode(&parsedBody); err != nil {
		h.log.Error(ErrRetrieveData(err))
		writeMeshkitError(rw, ErrRetrieveData(err), http.StatusBadRequest)
		return
	}

	if parsedBody == nil || parsedBody.PatternData == nil {
		err := ErrRequestBody(fmt.Errorf("patternData is required in request body"))
		h.log.Error(err)
		event := eventBuilder.WithSeverity(events.Error).WithMetadata(map[string]interface{}{
			"error": err,
		}).WithDescription("Please provide design payload.").Build()

		h.persistAndPublish(provider, token, userID, event)
		if h.EventsBuffer != nil {
			addMeshkitErr(&res, err)
			go h.EventsBuffer.Publish(&res)
		}
		writeMeshkitError(rw, err, http.StatusBadRequest)
		return
	}

	actedUpon := &userID
	if parsedBody.PatternData.ID != nil {
		actedUpon = parsedBody.PatternData.ID
	}

	eventBuilder.ActedUpon(*actedUpon)

	format := r.URL.Query().Get("output")

	mesheryPattern := parsedBody.PatternData
	mesheryPattern.Type = sql.NullString{
		String: sourcetype,
		Valid:  true,
	}
	// Same as POST: an existing design keeps its stored design file when the
	// request carried none.
	mesheryPattern.PatternFileOmitted = mesheryPattern.PatternFile == ""
	resp, err := provider.SaveMesheryPattern(token, mesheryPattern)
	if err != nil {
		status, errPatternSave := designSaveError(resp, err)
		h.log.Error(errPatternSave)

		event := eventBuilder.WithSeverity(events.Error).WithMetadata(map[string]interface{}{
			"error": errPatternSave,
		}).WithDescription(fmt.Sprintf("Error saving design %s", parsedBody.PatternData.Name)).Build()

		h.persistAndPublish(provider, token, userID, event)

		writeMeshkitError(rw, errPatternSave, status)
		return
	}

	// Remote providers return the saved design without setting mesheryPattern.ID.
	savedID, ok := extractSavedDesignID(resp, mesheryPattern)
	if !ok {
		savedID = userID
	}
	eventBuilder = eventBuilder.WithSeverity(events.Informational).ActedUpon(savedID)

	h.formatPatternOutput(rw, resp, format, sourcetype, eventBuilder, parsedBody.URL, models.Update)
	event := eventBuilder.Build()
	h.persistAndPublish(provider, token, userID, event)

}

// DesignFileRequestHandlerWithSourceType will handle requests of both type POST and PUT
// on the route /api/pattern/{sourcetype}
func (h *Handler) DesignFileRequestHandlerWithSourceType(
	rw http.ResponseWriter,
	r *http.Request,
	prefObj *models.Preference,
	user *models.User,
	provider models.Provider,
) {
	if r.Method == http.MethodPost {
		h.handlePatternPOST(rw, r, prefObj, user, provider)
		return
	}

	if r.Method == http.MethodPut {
		h.handlePatternUpdate(rw, r, prefObj, user, provider)
		return
	}
}

func (h *Handler) GetMesheryDesignTypesHandler(
	rw http.ResponseWriter,
	_ *http.Request,
	_ *models.Preference,
	_ *models.User,
	_ models.Provider,
) {
	response := models.GetDesignsTypes()
	b, err := json.Marshal(response)
	if err != nil {
		obj := "available types"
		h.log.Error(models.ErrMarshal(err, obj))
		writeMeshkitError(rw, models.ErrMarshal(err, obj), http.StatusInternalServerError)
		return
	}
	rw.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprint(rw, string(b)); err != nil {
		h.log.Error(err)
	}
}

func isDesignImageArchive(data []byte) bool {
	reader := tar.NewReader(bytes.NewReader(data))
	members := make(map[string]*tar.Header)
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return false
		}
		if _, ok := members[header.Name]; !ok {
			var firstByte [1]byte
			n, err := reader.Read(firstByte[:])
			if err != nil && err != io.EOF {
				return false
			}
			members[header.Name] = nil
			if n > 0 || header.Typeflag == tar.TypeLink || header.Typeflag == tar.TypeSymlink {
				members[header.Name] = header
			}
		}
	}

	manifestName := resolveImageArchiveMember(members, "manifest.json")
	if manifestName == "" {
		return false
	}
	reader = tar.NewReader(bytes.NewReader(data))
	var manifest tarball.Manifest
	for {
		header, err := reader.Next()
		if err != nil {
			return false
		}
		if header.Name == manifestName {
			if json.NewDecoder(reader).Decode(&manifest) != nil {
				return false
			}
			break
		}
	}
	if len(manifest) != 1 || len(manifest[0].Layers) == 0 || resolveImageArchiveMember(members, manifest[0].Config) == "" {
		return false
	}
	for _, layer := range manifest[0].Layers {
		if resolveImageArchiveMember(members, layer) == "" {
			return false
		}
	}
	return true
}

func resolveImageArchiveMember(members map[string]*tar.Header, name string) string {
	seen := make(map[string]struct{})
	for {
		header := members[name]
		if _, repeated := seen[name]; header == nil || repeated {
			return ""
		}
		switch header.Typeflag {
		case tar.TypeLink, tar.TypeSymlink:
			seen[name] = struct{}{}
			if header.Typeflag == tar.TypeLink {
				// A tar hard link stores its target as an archive-root-relative
				// path, so resolve it from the root. Joining it with the link's
				// own directory would double the prefix for a link nested in a
				// subdirectory (e.g. the OCI blobs/sha256/ layout) and lose it.
				name = path.Clean(header.Linkname)
			} else {
				// A symlink's target is relative to the link's own directory.
				name = path.Join(filepath.Dir(name), path.Clean(header.Linkname))
			}
		default:
			for link := range seen {
				members[link] = header
			}
			return header.Name
		}
	}
}

// GetMesheryPatternSourceHandler fetches the design using the given id and sourcetype
func (h *Handler) GetMesheryPatternSourceHandler(
	rw http.ResponseWriter,
	r *http.Request,
	_ *models.Preference,
	user *models.User,
	provider models.Provider,
) {
	if user == nil {
		writeJSONError(rw, "user unauthorized", http.StatusUnauthorized)
		return
	}
	if !h.requireProvider(rw, provider) {
		return
	}

	designID, ok := h.requirePathUUID(rw, r, "id")
	if !ok {
		return
	}

	token, _ := r.Context().Value(models.TokenCtxKey).(string)
	if token == "" {
		var err error
		token, err = provider.GetProviderToken(r)
		if err != nil {
			if h.log != nil {
				h.log.Error(ErrRetrieveUserToken(err))
			}
			writeMeshkitError(rw, ErrRetrieveUserToken(err), http.StatusInternalServerError)
			return
		}
	}

	resp, err := provider.GetDesignSourceContent(token, designID)
	if err != nil {
		if h.log != nil {
			h.log.Error(ErrGetPattern(err))
		}
		writeMeshkitError(rw, ErrGetPattern(err), providerStatusOrInternal(err))
		return
	}

	mimeType := "application/x-yaml"
	sourcetype := mux.Vars(r)["sourcetype"]

	switch models.DesignType(sourcetype) {
	case models.HelmChart, "helmchart", "helm-chart":
		mimeType = "application/x-tar"
	case models.Design, models.DesignType(core.MesheryDesign):
		if isDesignImageArchive(resp) {
			mimeType = "application/tar"
			rw.Header().Set("Content-Disposition", attachmentDisposition(designID+".tar"))
		}
	}

	reader := bytes.NewReader(resp)
	rw.Header().Set("Content-Type", mimeType)
	_, err = io.Copy(rw, reader)
	if err != nil {
		// The download may have already committed the response headers.
		if h.log != nil {
			h.log.Error(ErrApplicationSourceContent(err, "download"))
		}
	}
}

// packagedDesignYAML puts the design identity before potentially large component
// lists without sorting the remaining fields or decoding their scalar values.
func packagedDesignYAML(data []byte) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil || len(doc.Content) == 0 {
		return data, nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return data, nil
	}

	prepareDesignYAML(root, 0)

	// A mapping stores alternating key and value nodes. Move each pair together.
	fields := root.Content
	var effective map[string]yaml.Node
	for i := 0; i < len(fields); i += 2 {
		if fields[i].ShortTag() == "!!merge" {
			if err := root.Decode(&effective); err != nil {
				return nil, err
			}
			break
		}
	}

	next := 0
	for _, key := range []string{"name", "schemaVersion", "version"} {
		i := next
		for i < len(fields) && designScalar(fields[i]).Value != key {
			i += 2
		}
		var k, v *yaml.Node
		if i == len(fields) {
			value, ok := effective[key]
			if !ok {
				continue
			}
			value.Anchor = ""
			k = &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}
			v = designScalar(&value)
		} else {
			k, v = designScalar(fields[i]), designScalar(fields[i+1])
		}
		// Moving a collection can place nested aliases before their anchors.
		// Leave it in its original position or inherit it through the merge.
		if v.Kind != yaml.ScalarNode {
			continue
		}
		if i == len(fields) {
			fields = append(fields, k, v)
		}
		copy(fields[next+2:i+2], fields[next:i])
		fields[next], fields[next+1] = k, v
		next += 2
	}
	root.Content = fields

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(root); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func designScalar(node *yaml.Node) *yaml.Node {
	if node.Kind == yaml.AliasNode && node.Alias.Kind == yaml.ScalarNode {
		value := *node.Alias
		value.Anchor = ""
		return &value
	}
	return node
}

func prepareDesignYAML(node *yaml.Node, anchors int) int {
	node.Style &^= yaml.FlowStyle
	if node.Kind == yaml.AliasNode {
		node.Value = node.Alias.Anchor
	} else if node.Anchor != "" {
		anchors++
		node.Anchor = "anchor" + strconv.Itoa(anchors)
	}
	for _, child := range node.Content {
		anchors = prepareDesignYAML(child, anchors)
	}
	return anchors
}

func createArtifactHubPkg(pattern *models.MesheryPattern, user string) ([]byte, error) {
	isCatalogItem := pattern.Visibility == models.Published
	var version string
	if isCatalogItem {
		version = pattern.CatalogData.PublishedVersion
	}
	artifactHubPkg := catalog.BuildArtifactHubPkg(pattern.Name, "", user, version, pattern.CreatedAt, &pattern.CatalogData)

	data, err := yaml.Marshal(artifactHubPkg)
	if err != nil {
		return nil, models.ErrMarshalYAML(err, "artifacthub-pkg")
	}

	return data, nil
}

func (h *Handler) convertV1alpha2ToV1beta3(mesheryPattern *models.MesheryPattern, eventBuilder *events.EventBuilder) (*design.PatternFile, string, error) {

	v1alpha1PatternFile := v1alpha2.PatternFile{}

	v1beta3PatternFile := design.PatternFile{}

	err := encoding.Unmarshal([]byte(mesheryPattern.PatternFile), &v1alpha1PatternFile)
	if err != nil {
		return nil, "", ErrParsePattern(err)
	}

	for _, svc := range v1alpha1PatternFile.Services {
		svc.Settings = helpers.RecursiveCastMapStringInterfaceToMapStringInterface(svc.Settings)
		svc.Traits = helpers.RecursiveCastMapStringInterfaceToMapStringInterface(svc.Traits)
	}

	err = v1beta3PatternFile.ConvertFrom(&v1alpha1PatternFile)
	if err != nil {
		// Wrap so the JSON error envelope returned to the client carries
		// MeshKit metadata (code, severity, suggested_remediation) instead
		// of just the bare conversion message.
		wrappedErr := ErrConvertPattern(err)
		eventBuilder.WithSeverity(events.Error).
			WithDescription(fmt.Sprintf("Failed to migrate design \"%s\" to current schema version", mesheryPattern.Name)).
			WithMetadata(map[string]interface{}{"error": wrappedErr})
		return nil, "", wrappedErr
	}

	v1beta3PatternFile.ID = *mesheryPattern.ID
	v1beta3PatternFile.Version = v1alpha1PatternFile.Version

	h.log.Infof("Converted design file with id \"%s\" to v1beta3 format", *mesheryPattern.ID)

	err = mapModelRelatedData(h.registryManager, &v1beta3PatternFile)
	if err != nil {
		wrappedErr := ErrGetComponentDefinition(err)
		eventBuilder.WithSeverity(events.Error).
			WithDescription(fmt.Sprintf("Failed to enrich converted design \"%s\" with styles and metadata", mesheryPattern.Name)).
			WithMetadata(map[string]interface{}{"error": wrappedErr, "id": *mesheryPattern.ID})
		return nil, "", wrappedErr
	}

	v1beta3PatternByt, err := encoding.Marshal(v1beta3PatternFile)
	if err != nil {
		return nil, "", utils.ErrMarshal(err)
	}
	eventBuilder.WithSeverity(events.Informational).WithDescription(fmt.Sprintf("Converted design file \"%s\" with id \"%s\" to v1beta3 format", mesheryPattern.Name, *mesheryPattern.ID))
	return &v1beta3PatternFile, string(v1beta3PatternByt), nil
}

func mapModelRelatedData(reg *meshmodel.RegistryManager, patternFile *design.PatternFile) error {
	s := selector.New(reg)
	for _, comp := range patternFile.Components {
		if comp == nil {
			continue
		}

		wc, err := s.GetDefinition(comp.Component.Kind, comp.Model.Model.Version, comp.Model.Name, comp.Component.Version, true)
		if err != nil {
			m := []string{"meshery", "meshery-core", "meshery-shapes", "meshery-flowchart"}
			// if model is one of those defined in the slice above as meshery, and no matching defs were found,
			// try to find the component just by name, this ensures the component is upgraded to newer model.
			// Eg: Some old designs contains "Comment" component under "meshery" model instead of "meshery-core"

			// Update the component kind to reflect the current registry.
			// Eg: The Connection component for k8s, had "kind" updated to "KuberntesConnection",hence any designs which has model k8s and kind "Connection" will fail, to ensure it gets converted, update the kind
			if comp.Model.Name == "kubernetes" && comp.Component.Kind == "Connection" {
				comp.Component.Kind = "KubernetesConnection"
			} else if comp.Model.Name == "aws" || comp.Model.Name == "gcp" {
				comp.Component.Kind = fmt.Sprintf("%s %s", strings.ToUpper(comp.Model.Name), comp.Component.Kind)
			} else if !slices.Contains(m, comp.Model.Name) {
				return err
			}

			entities, _, _, regErr := reg.GetEntities(&regv1beta1.ComponentFilter{
				Name:       comp.Component.Kind,
				APIVersion: comp.Component.Version,
			})
			if regErr != nil {
				return regErr
			}
			comp, found := selector.FindCompDefinitionWithVersion(entities, comp.Model.Model.Version)

			if !found {
				return err
			}
			wc = *comp
		}

		comp.Model = wc.Model
		if wc.Model.Registrant.Status == "" {
			comp.Model.Registrant.Status = connectionv1beta3.ConnectionStatusRegistered
		}
		comp.Format = wc.Format
		comp.Version = wc.Version
		status := component.ComponentDefinitionStatus(wc.Model.Status)
		comp.Status = &status

		// Replace the SVG value with the  svg path. UI uses the path to fetch the SVG from the server.

		// helpers.WriteSVGsOnFileSystem()
		if comp.Model.Metadata.SvgComplete != nil && *comp.Model.Metadata.SvgComplete == "" {
			comp.Model.Metadata.SvgComplete = nil
		}
		comp.Capabilities = wc.Capabilities
		if comp.Capabilities == nil {
			comp.Capabilities = models.K8sMeshModelMetadata.Capabilities
		}
		comp.Metadata.Genealogy = wc.Metadata.Genealogy
		comp.Metadata.IsAnnotation = wc.Metadata.IsAnnotation
		comp.Metadata.Published = wc.Metadata.Published

		var styles core.ComponentStyles

		if comp.Styles != nil {
			styles = *comp.Styles
		} else {
			comp.Styles = &core.ComponentStyles{}
		}

		// Assign the other styles and reassign the position.
		if wc.Styles != nil {
			comp.Styles = wc.Styles
		}
		if styles.Position != nil {
			comp.Styles.Position = styles.Position
		}

	}

	return nil
}
