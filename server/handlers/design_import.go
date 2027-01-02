package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gofrs/uuid"
	serverutils "github.com/meshery/meshery/server/helpers/utils"
	"github.com/meshery/meshery/server/models"
	pCore "github.com/meshery/meshery/server/models/pattern/core"
	"github.com/meshery/meshkit/encoding"
	mesherrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/files"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	"github.com/meshery/meshkit/utils"
	"github.com/meshery/schemas/models/core"
	pattern "github.com/meshery/schemas/models/v1beta3/design"
	"helm.sh/helm/v3/pkg/chart"
	utilnet "k8s.io/apimachinery/pkg/util/net"
)

// maxDesignImportPayloadSize bounds the import request body. Design files are
// materialized in memory before the import pipeline runs, so an unbounded
// decode lets one request pin as much memory as it sends.
//
// The UI uploads files as a JSON number array (each raw byte becomes 0-255),
// which takes up to ~4 bytes per file byte on the wire (three digits plus a
// comma), not base64's 4/3. Size the cap from the largest raw design, manifest,
// or Helm chart payload we intend to accept (~4 MiB) times that 4x expansion:
// 16 MiB allows ~4 MiB files in the UI's number-array encoding.
const maxDesignImportPayloadSize = 16 << 20 // 16 MiB (~4 MiB raw file as a JSON byte array)

// FileToImport is the internal tuple of bytes + filename that the
// import pipeline works with after the request-body variant has been
// resolved. It is not part of the wire contract — see the schemas
// repo's MesheryPatternImportRequestBody for that.
type FileToImport struct {
	Data     []byte
	FileName string
}

// importVariant captures the content extracted from one arm of the
// MesheryPatternImportRequestBody oneOf. Keeping the display name
// alongside FileToImport lets callers derive event descriptions without
// re-inspecting the raw payload.
type importVariant struct {
	Name string
	File FileToImport
}

// designImportHTTPClient is the shared client used for URL-variant
// imports. It enforces a bounded 60s timeout and uses a safe transport
// that rejects private, loopback, and cloud metadata addresses (SSRF protection).
var designImportHTTPClient = serverutils.NewSafeHTTPClient(60 * time.Second)

// resolveImportVariant decodes the request body against the two oneOf
// variants published in the schema, enforces the "exactly one of"
// invariant, and — for the URL variant — fetches the remote file
// before returning. On error, the returned importVariant carries any
// context we could extract (the caller's supplied Name plus, for the
// URL variant, the URL echoed in FileName) so that the downstream
// ImportErrorEvent can name the design and its source
// for unhappy-path requests.
func resolveImportVariant(body pattern.MesheryPatternImportRequestBody) (importVariant, error) {
	filePayload, fileErr := body.AsMesheryPatternImportFilePayload()
	urlPayload, urlErr := body.AsMesheryPatternImportURLPayload()

	hasFile := fileErr == nil && len(filePayload.File) > 0 && filePayload.FileName != ""
	hasURL := urlErr == nil && urlPayload.Url != ""

	switch {
	case hasFile && hasURL:
		// Echo the filename so the error event can name what was
		// rejected; both variants look plausible to the decoder.
		return importVariant{
				Name: stringFromPtr(filePayload.Name),
				File: FileToImport{FileName: filePayload.FileName},
			},
			ErrInvalidImportRequest(errors.New("request body must contain exactly one of File Import (file + fileName) or URL Import (url), not both"))
	case !hasFile && !hasURL:
		return importVariant{}, ErrInvalidImportRequest(errors.New("request body must contain either a File Import (file + fileName) or a URL Import (url)"))
	case hasFile:
		return importVariant{
			Name: stringFromPtr(filePayload.Name),
			File: FileToImport{Data: filePayload.File, FileName: filePayload.FileName},
		}, nil
	default:
		fetched, err := fetchFileFromURL(urlPayload.Url)
		if err != nil {
			// Preserve the URL as the "source" for the failure event.
			return importVariant{
				Name: stringFromPtr(urlPayload.Name),
				File: FileToImport{FileName: urlPayload.Url},
			}, err
		}
		return importVariant{Name: stringFromPtr(urlPayload.Name), File: fetched}, nil
	}
}

// fetchFileFromURL performs the remote GET behind a URL-variant import
// and derives a filename from either Content-Disposition or the path
// segment of the URL. Uses designImportHTTPClient so every fetch is
// bounded by a timeout and guarded against SSRF, and rejects non-2xx
// responses explicitly so a 404 HTML body isn't handed to the design
// parser as if it were a valid import file.
func fetchFileFromURL(fileURL string) (FileToImport, error) {
	if _, err := serverutils.ValidateSafeURL(fileURL); err != nil {
		return FileToImport{}, models.ErrDoRequest(err, "GET", fileURL)
	}

	resp, err := designImportHTTPClient.Get(fileURL)
	if err != nil {
		return FileToImport{}, models.ErrDoRequest(err, "GET", fileURL)
	}
	defer func() {
		if resp != nil {
			_ = resp.Body.Close()
		}
	}()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// Wrap so every URL-fetch failure path surfaces with MeshKit
		// metadata, matching the http.Client.Get error path above.
		return FileToImport{}, models.ErrDoRequest(fmt.Errorf("returned HTTP %d %s", resp.StatusCode, resp.Status), "GET", fileURL)
	}
	// Cap read at 10 MB to prevent unbounded memory consumption from large remote responses.
	// Reading up to maxImportFileSize+1 allows detecting whether the remote stream exceeds the cap,
	// rejecting truncated downloads instead of accepting partial files.
	const maxImportFileSize = 10 * 1024 * 1024
	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(maxImportFileSize)+1))
	if err != nil {
		return FileToImport{}, models.ErrDoRequest(err, "GET", fileURL)
	}
	if len(body) > maxImportFileSize {
		return FileToImport{}, models.ErrDoRequest(fmt.Errorf("file size exceeds maximum allowed limit of %d bytes", maxImportFileSize), "GET", fileURL)
	}
	return FileToImport{Data: body, FileName: getFileNameFromResponse(resp, fileURL)}, nil
}

func stringFromPtr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func getFileNameFromResponse(resp *http.Response, fileURL string) string {
	// Content-Disposition can carry more than the name: other parameters, or
	// a filename* form next to filename (RFC 6266, section 4.3).
	// ParseMediaType returns the filename parameter on its own, decoding
	// filename* into it when present.
	if contentDisp := resp.Header.Get("Content-Disposition"); contentDisp != "" {
		if _, params, err := mime.ParseMediaType(contentDisp); err == nil {
			// Keep the last path element: the name becomes a temporary
			// directory name when the file is an archive.
			if name := path.Base(strings.ReplaceAll(params["filename"], `\`, "/")); params["filename"] != "" && name != "." && name != "/" {
				return name
			}
		}
	}

	// Fallback: Extract filename from URL
	parsedURL, err := url.Parse(fileURL)
	if err != nil {
		return "unknown_file"
	}
	return path.Base(parsedURL.Path)
}

func ConvertFileToManifest(identifiedFile files.IdentifiedFile, rawFile FileToImport) (string, error) {

	switch identifiedFile.Type {

	case core.HelmChart:
		return files.ConvertHelmChartToKubernetesManifest(identifiedFile)
	case core.DockerCompose:
		return files.ConvertDockerComposeToKubernetesManifest(identifiedFile)
	case core.K8sManifest:
		return string(rawFile.Data), nil
	case core.K8sKustomize:
		return files.ConvertKustomizeToKubernetesManifest(identifiedFile)
	default:
		return "", files.ErrUnsupportedFileTypeForConversionToDesign(rawFile.FileName, string(identifiedFile.Type))
	}
}

func trackTime(logger logger.Handler, start time.Time, name string) {
	if logger != nil {
		utils.TrackTime(logger, start, name)
	}
}

type helmConversionMode uint8

const (
	helmDefaultsOnly helmConversionMode = iota
	helmDiscoverDisabled
)

// ConvertFileToDesign returns the design file, the type of file that was identified during conversion, and any error
func ConvertFileToDesign(fileToImport FileToImport, registry *registry.RegistryManager, logger logger.Handler) (pattern.PatternFile, core.IaCFileTypes, error) {
	design, fileType, _, err := convertFileToDesign(context.Background(), fileToImport, registry, logger, helmDiscoverDisabled)
	return design, fileType, err
}

// lowerFileExtension lowercases the extension of name, both parts of a
// .tar.gz, and keeps the rest. files.SanitizeFile matches extensions case
// sensitively, so app.YAML or chart.TGZ would be rejected as unsupported.
func lowerFileExtension(name string) string {
	ext := path.Ext(name)
	base := strings.TrimSuffix(name, ext)
	if strings.EqualFold(ext, ".gz") && strings.EqualFold(path.Ext(base), ".tar") {
		ext = path.Ext(base) + ext
		base = strings.TrimSuffix(base, path.Ext(base))
	}
	return base + strings.ToLower(ext)
}

// convertFileToDesign also returns why the search for a Helm chart's disabled
// resources was incomplete. That does not fail the conversion.
func convertFileToDesign(ctx context.Context, fileToImport FileToImport, registry *registry.RegistryManager, logger logger.Handler, mode helmConversionMode) (_ pattern.PatternFile, _ core.IaCFileTypes, incomplete error, _ error) {

	defer trackTime(logger, time.Now(), "ConvertFileToDesign")

	var emptyDesign pattern.PatternFile

	validImportExtensions := map[string]bool{
		".yml":    true,
		".yaml":   true,
		".json":   true,
		".tar.gz": true,
		".tgz":    true,
		".zip":    true,
		".tar":    true,
	}

	tempDir, err := os.MkdirTemp("", "temp-import")
	if err != nil {
		return emptyDesign, "", nil, fmt.Errorf("failed to create tmp directory %w", err)
	}
	defer func() {
		if err := os.RemoveAll(tempDir); err != nil && logger != nil {
			logger.Error(err)
		}
	}()

	now := time.Now()
	// NOTE: the FileName must also have extension
	name := lowerFileExtension(fileToImport.FileName)
	sanitizedFile, err := files.SanitizeFile(fileToImport.Data, name, tempDir, validImportExtensions)
	if path.Ext(name) == ".tar" && err != nil && mesherrors.GetCode(err) == utils.ErrUnsafeArchiveEntryCode {
		// Only the parsing copy changes. Keep the uploaded bytes for source downloads.
		if image := regularOCIArchive(fileToImport.Data); image != nil {
			clean, cleanErr := files.SanitizeFile(image, name, tempDir, validImportExtensions)
			if cleanErr != nil {
				return emptyDesign, "", nil, cleanErr
			}
			design, parseErr := files.ParseFileAsMesheryDesign(clean)
			return design, core.MesheryDesign, nil, parseErr
		}
	}
	trackTime(logger, now, "SanitizeFile")

	if err != nil {
		return emptyDesign, "", nil, err
	}

	now = time.Now()
	identifiedFile, err := files.IdentifyFile(sanitizedFile)
	trackTime(logger, now, "IdentifyFile")

	if err != nil {
		return emptyDesign, "", nil, err
	}

	if identifiedFile.Type == core.MesheryDesign {
		design := identifiedFile.ParsedFile.(pattern.PatternFile)
		return design, identifiedFile.Type, nil, nil
	}

	now = time.Now()
	render := func() (string, error) {
		return ConvertFileToManifest(identifiedFile, fileToImport)
	}
	var manifest string
	if mode == helmDefaultsOnly && identifiedFile.Type == core.HelmChart {
		manifest, err = runHelmRender(ctx, legacyHelmRenders, render)
	} else {
		manifest, err = render()
	}
	trackTime(logger, now, "ConvertFileToManifest")

	if err != nil {
		return emptyDesign, "", nil, err
	}

	now = time.Now()
	design, err := pCore.NewPatternFileFromK8sManifest(manifest, fileToImport.FileName, true, registry)
	trackTime(logger, now, "ConvertManifestToDesign")

	ch, isChart := identifiedFile.ParsedFile.(*chart.Chart)
	if isChart && ctx.Err() != nil {
		return emptyDesign, "", nil, context.Cause(ctx)
	}
	empty := errors.Is(err, pCore.ErrEmptyK8sManifest)
	if isChart && mode == helmDefaultsOnly && empty {
		return design, identifiedFile.Type, nil, nil
	}
	if isChart && mode == helmDiscoverDisabled && (err == nil || empty) {
		now = time.Now()
		disabled, discoveryErr := disabledHelmComponents(ctx, ch, manifest, registry, design.Components)
		trackTime(logger, now, "FindDisabledHelmResources")
		if err := context.Cause(ctx); err != nil {
			return emptyDesign, "", nil, err
		}
		if discoveryErr != nil {
			// Keep independent settings when Helm rejects an override. A
			// conflict or an invalid manifest discards all optional resources.
			if empty && len(disabled) == 0 {
				return emptyDesign, "", nil, discoveryErr
			}
			if design.Metadata == nil {
				design.Metadata = &pattern.PatternFile_Metadata{}
			}
			design.Metadata.Set("helmDiscoveryIncomplete", true)
			incomplete = discoveryErr
			if logger != nil {
				logger.Warn(fmt.Errorf("could not import all disabled resources of the Helm chart: %w", discoveryErr))
			}
		}

		// A chart can have every resource disabled and still be worth importing.
		if len(disabled) > 0 && empty {
			err = nil
		}
		design.Components = append(design.Components, disabled...)
	}

	if err != nil {
		return emptyDesign, "", nil, err
	}

	return design, identifiedFile.Type, incomplete, err
}

func (h *Handler) logErrorGettingUserToken(rw http.ResponseWriter, provider models.Provider, err error, userID core.Uuid, eventBuilder *events.EventBuilder) {
	if err == nil {
		err = fmt.Errorf("no auth token provided in the request")
	}

	if h.log != nil {
		h.log.Error(ErrRetrieveUserToken(err))
	}
	writeMeshkitError(rw, ErrRetrieveUserToken(err), http.StatusInternalServerError)

	if eventBuilder != nil && !isNilProvider(provider) {
		event := eventBuilder.WithSeverity(events.Critical).WithMetadata(map[string]interface{}{
			"error": ErrRetrieveUserToken(err),
		}).WithDescription("No auth token provided in the request.").Build()

		h.persistAndPublish(provider, "", userID, event)
	}

}

func (h *Handler) logErrorParsingRequestBody(rw http.ResponseWriter, provider models.Provider, err error, userID core.Uuid, eventBuilder *events.EventBuilder) {

	if h.log != nil {
		h.log.Error(ErrRequestBody(err))
	}
	writeMeshkitError(rw, ErrRequestBody(err), http.StatusBadRequest)

	if eventBuilder != nil && !isNilProvider(provider) {
		event := eventBuilder.WithSeverity(events.Error).WithMetadata(map[string]interface{}{
			"error": ErrRequestBody(err),
		}).WithDescription("Unable to parse request body").Build()

		h.persistAndPublish(provider, "", userID, event)
	}
}

func ImportErrorEvent(eventBuilder events.EventBuilder, variant importVariant, err error) *events.Event {

	source := variant.File.FileName
	event := eventBuilder.WithSeverity(events.Error).WithMetadata(map[string]interface{}{
		"error": err,
	}).WithDescription(fmt.Sprintf("Failed to import design '%s' from %s", variant.Name, source)).Build()

	return event

}

func (h *Handler) DesignFileImportHandler(
	rw http.ResponseWriter,
	r *http.Request,
	_ *models.Preference,
	user *models.User,
	provider models.Provider,
) {

	defer func() {
		_ = r.Body.Close()
	}()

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

	var err error
	userID := user.ID
	systemID := uuid.Nil
	if h.SystemID != nil {
		systemID = *h.SystemID
	}
	eventBuilder := events.NewEvent().FromOwner(userID).FromSystem(systemID).WithCategory("pattern").WithAction("create").ActedUpon(userID).WithSeverity(events.Informational)

	var importBody pattern.MesheryPatternImportRequestBody

	body, statusCode, err := readBoundedBody(rw, r, maxDesignImportPayloadSize)
	if err != nil {
		requestBodyErr := ErrRequestBody(err)
		if h.log != nil {
			h.log.Error(requestBodyErr)
		}
		writeMeshkitError(rw, requestBodyErr, statusCode)
		return
	}
	if err := json.Unmarshal(body, &importBody); err != nil {
		h.logErrorParsingRequestBody(rw, provider, err, userID, eventBuilder)
		return
	}
	actedUpon := &userID
	eventBuilder.ActedUpon(*actedUpon)

	token, err := provider.GetProviderToken(r)
	if err != nil || token == " " {
		if err == nil {
			err = fmt.Errorf("no auth token provided in the request")
		}
		h.logErrorGettingUserToken(rw, provider, err, userID, eventBuilder)
		return
	}

	variant, err := resolveImportVariant(importBody)
	if err != nil {
		// resolveImportVariant failures are 400-class — either the body
		// violated the oneOf contract (already wrapped as
		// ErrInvalidImportRequest) or the URL variant couldn't be
		// fetched (already wrapped as models.ErrDoRequest). Either way
		// the caller needs to correct the request, not the server to
		// recover.
		if h.log != nil {
			h.log.Error(fmt.Errorf("resolve import variant: %w", err))
		}
		writeMeshkitError(rw, err, http.StatusBadRequest)
		event := ImportErrorEvent(*eventBuilder, variant, err)
		h.persistAndPublish(provider, token, userID, event)
		return
	}

	fileToImport := variant.File

	design, sourceFileType, helmIncomplete, err := convertFileToDesign(r.Context(), fileToImport, h.registryManager, h.log, helmDiscoverDisabled)

	if err != nil {
		// ConvertFileToDesign returns a mix of bare and MeshKit-wrapped
		// errors depending on which import-pipeline stage failed
		// (sanitize / identify / convert manifest / build pattern).
		// Wrap so the JSON envelope returned to the client always
		// carries MeshKit metadata.
		reason := err
		if errors.Is(err, errHelmSettingRejected) {
			reason = errors.New(helmDiscoveryEventReason(err))
		}
		wrappedErr := ErrConvertToDesign(reason)
		if h.log != nil {
			h.log.Error(fmt.Errorf("conversion: failed to convert to design %w", err))
		}
		writeMeshkitError(rw, wrappedErr, http.StatusBadRequest)
		event := ImportErrorEvent(*eventBuilder, variant, wrappedErr)
		h.persistAndPublish(provider, token, userID, event)
		return
	}

	// Only overwrite the design name when the caller supplied one in
	// the request — leaving it unset should preserve whatever name the
	// import pipeline parsed out of the source file (e.g. `metadata.name`
	// from a design YAML, or the derived name from a Kubernetes manifest).
	// Fall back to the filename (without extension) when neither the caller
	// nor the conversion produced a name.
	if variant.Name != "" {
		design.Name = variant.Name
	} else if design.Name == "" {
		if name := pCore.DesignNameFromFileName(fileToImport.FileName); name != "" {
			design.Name = name
		}
	}
	patternFile, err := encoding.Marshal(design)

	if err != nil {
		if h.log != nil {
			h.log.Error(ErrSavePattern(err))
		}
		writeMeshkitError(rw, ErrSavePattern(err), http.StatusInternalServerError)

		event := eventBuilder.WithSeverity(events.Error).WithMetadata(map[string]interface{}{
			"error": ErrSavePattern(err),
		}).WithDescription(ErrSavePattern(err).Error()).Build()

		h.persistAndPublish(provider, token, userID, event)
		return
	}

	// pattern to be saved in the database
	designRecord := models.MesheryPattern{
		Name:          design.Name,
		PatternFile:   string(patternFile),
		SourceContent: fileToImport.Data,
		Type: sql.NullString{
			String: string(sourceFileType),
			Valid:  true,
		},
	}

	savedDesignByt, err := provider.SaveMesheryPattern(token, &designRecord)
	if err != nil {
		h.handleProviderPatternSaveError(rw, eventBuilder, userID, savedDesignByt, err, provider, token)
		return
	}

	if savedDesignID, ok := extractSavedDesignID(savedDesignByt, &designRecord); ok {
		eventBuilder.ActedUpon(savedDesignID)
	}

	if helmIncomplete != nil {
		// The body is the saved design, so a client that does not read the
		// events, such as mesheryctl, learns about the gap from the header.
		setWarningHeader(rw.Header(), helmIncompleteWarning)
	}
	_, _ = rw.Write(savedDesignByt)

	description := fmt.Sprintf("Imported design '%s' of type '%s'", design.Name, sourceFileType)
	severity := events.Success
	if helmIncomplete != nil {
		// The design is saved, but the user would not notice what it lacks.
		// Only a chart is searched, so importing the saved design again does
		// not repeat the warning.
		description += ". " + helmIncompleteMessage
		severity = events.Warning
		eventBuilder.WithMetadata(map[string]interface{}{"helmDiscoveryError": helmDiscoveryEventReason(helmIncomplete)})
	}
	event := eventBuilder.WithSeverity(severity).WithDescription(description).Build()
	h.persistAndPublish(provider, token, userID, event)

}

const helmIncompleteMessage = "Some of the chart's disabled resources may be missing from it."

// helmIncompleteWarning is sent in a response header, which proxies and access
// logs may record. It is fixed text on purpose: a Helm error can quote the
// chart and its values, so the reason stays in the event and the server log.
const helmIncompleteWarning = helmIncompleteMessage + " Open the import notification in Meshery to see why."

// setWarningHeader adds text as a standard HTTP Warning header, the way the
// Kubernetes API server sends warnings to kubectl. NewWarningHeader rejects
// text with line breaks or other control characters.
func setWarningHeader(header http.Header, text string) {
	if value, err := utilnet.NewWarningHeader(299, "-", text); err == nil {
		header.Add("Warning", value)
	}
}

// Keep the discovery reason in the event even when the full Helm error is
// large enough to exceed the event metadata size limit. The full error is
// logged separately.
func helmDiscoveryEventReason(err error) string {
	const maxBytes = 2 * 1024
	const suffix = "... (truncated)"
	reason := err.Error()
	if len(reason) <= maxBytes {
		return reason
	}
	end := maxBytes - len(suffix)
	for end > 0 && !utf8.RuneStart(reason[end]) {
		end--
	}
	return reason[:end] + suffix
}

func extractSavedDesignID(savedDesignByt []byte, fallback *models.MesheryPattern) (uuid.UUID, bool) {
	type idOnly struct {
		ID *uuid.UUID `json:"id"`
	}

	var patternsSlice []idOnly
	if err := json.Unmarshal(savedDesignByt, &patternsSlice); err == nil {
		for _, p := range patternsSlice {
			if p.ID != nil && *p.ID != uuid.Nil {
				return *p.ID, true
			}
		}
	}

	var singlePattern idOnly
	if err := json.Unmarshal(savedDesignByt, &singlePattern); err == nil {
		if singlePattern.ID != nil && *singlePattern.ID != uuid.Nil {
			return *singlePattern.ID, true
		}
	}

	if fallback != nil && fallback.ID != nil && *fallback.ID != uuid.Nil {
		return *fallback.ID, true
	}

	return uuid.Nil, false
}
