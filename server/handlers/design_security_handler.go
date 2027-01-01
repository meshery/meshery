package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	patternutils "github.com/meshery/meshery/server/models/pattern/utils"
	"github.com/meshery/meshery/server/policies/security"
	pattern "github.com/meshery/schemas/models/v1beta1/pattern"
	design "github.com/meshery/schemas/models/v1beta3/design"
)

// AnalyzeDesignSecurityHandler evaluates relationships with GoEngine and runs
// deterministic pre-deploy security checks (SEC-RBAC-001, SEC-NET-001,
// SEC-SECRET-001) over a submitted v1beta3 Design without persisting or
// deploying it.
func (h *Handler) AnalyzeDesignSecurityHandler(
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
	if !h.requireProvider(rw, provider) {
		return
	}

	body, status, err := readBoundedBody(rw, r, maxDesignEnginePayloadSize)
	if err != nil {
		reqErr := ErrInvalidRequestObject(err.Error())
		h.logErr(reqErr)
		writeMeshkitError(rw, reqErr, status)
		return
	}

	// Decode designFile as a pointer so an omitted field returns 400 instead of
	// silently analyzing an empty design.
	var payload struct {
		DesignFile *design.PatternFile `json:"designFile"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		reqErr := ErrInvalidRequestObject(err.Error())
		h.logErr(reqErr)
		writeMeshkitError(rw, reqErr, http.StatusBadRequest)
		return
	}
	if payload.DesignFile == nil {
		reqErr := ErrInvalidRequestObject("designFile is required")
		h.logErr(reqErr)
		writeMeshkitError(rw, reqErr, http.StatusBadRequest)
		return
	}

	if h.GoEngine == nil {
		engineErr := fmt.Errorf("relationship evaluation engine is not initialized")
		h.logErr(engineErr)
		writeJSONError(rw, engineErr.Error(), http.StatusInternalServerError)
		return
	}

	v1beta1Design, err := patternutils.PatternV1beta3ToV1beta1(payload.DesignFile)
	if err != nil || v1beta1Design == nil {
		reqErr := ErrPatternFile(err)
		h.logErr(reqErr)
		writeMeshkitError(rw, reqErr, http.StatusBadRequest)
		return
	}

	evalResp, err := h.EvaluateDesign(r.Context(), pattern.EvaluationRequest{Design: *v1beta1Design}, MAX_RE_EVALUATION_DEPTH)
	if err != nil {
		h.logErr(err)
		writeJSONError(rw, fmt.Sprintf("failed to evaluate design: %v", err), http.StatusInternalServerError)
		return
	}

	evaluated, err := patternutils.PatternV1beta1ToV1beta3(&evalResp.Design)
	if err != nil || evaluated == nil {
		convErr := ErrPatternFile(err)
		h.logErr(convErr)
		writeMeshkitError(rw, convErr, http.StatusInternalServerError)
		return
	}

	report := security.Analyze(*evaluated)
	out := toDesignSecurityReport(report)

	rw.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(rw).Encode(out); err != nil {
		h.logErr(models.ErrMarshal(err, "design security report"))
	}
}

func toDesignSecurityReport(report security.Report) design.DesignSecurityReport {
	findings := make([]design.DesignSecurityFinding, 0, len(report.Findings))
	for _, f := range report.Findings {
		compIDs := make([]uuid.UUID, 0, len(f.ComponentIDs))
		for _, id := range f.ComponentIDs {
			compIDs = append(compIDs, uuid.FromStringOrNil(id))
		}
		item := design.DesignSecurityFinding{
			RuleId:       f.RuleID,
			Severity:     design.DesignSecuritySeverity(f.Severity),
			Scope:        f.Scope,
			Message:      f.Message,
			ComponentIds: compIDs,
			BlastRadius:  f.BlastRadius,
			Remediation:  f.Remediation,
		}
		if len(f.Path) > 0 {
			p := make([]string, len(f.Path))
			copy(p, f.Path)
			item.Path = &p
		}
		findings = append(findings, item)
	}
	return design.DesignSecurityReport{
		DesignId:   uuid.FromStringOrNil(report.DesignID),
		DesignName: report.DesignName,
		Findings:   findings,
	}
}
