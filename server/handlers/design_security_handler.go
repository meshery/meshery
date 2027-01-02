package handlers

import (
	"context"
	"encoding/json"
	"errors"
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
	for i, comp := range payload.DesignFile.Components {
		if comp == nil {
			reqErr := ErrInvalidRequestObject(fmt.Sprintf("designFile.components[%d] is null", i))
			h.logErr(reqErr)
			writeMeshkitError(rw, reqErr, http.StatusBadRequest)
			return
		}
	}
	for i, rel := range payload.DesignFile.Relationships {
		if rel == nil {
			reqErr := ErrInvalidRequestObject(fmt.Sprintf("designFile.relationships[%d] is null", i))
			h.logErr(reqErr)
			writeMeshkitError(rw, reqErr, http.StatusBadRequest)
			return
		}
	}

	if h.GoEngine == nil {
		engineErr := ErrPolicyEval(fmt.Errorf("relationship evaluation engine is not initialized"))
		h.logErr(engineErr)
		writeMeshkitError(rw, engineErr, http.StatusInternalServerError)
		return
	}

	v1beta1Design, err := patternutils.PatternV1beta3ToV1beta1(payload.DesignFile)
	if err != nil || v1beta1Design == nil {
		if err == nil {
			err = fmt.Errorf("converted design is nil")
		}
		reqErr := ErrPatternFile(err)
		h.logErr(reqErr)
		writeMeshkitError(rw, reqErr, http.StatusBadRequest)
		return
	}

	evalTimeout := h.policyEvalTimeout()
	workCtx, cancelWork := context.WithTimeout(r.Context(), evalTimeout)
	defer cancelWork()

	tracker := h.evalTracker
	if tracker == nil {
		tracker = newEvaluationTracker()
	}
	respCh := make(chan pattern.EvaluationResponse, 1)
	errCh := make(chan error, 1)
	reportCh := make(chan security.Report, 1)
	evalResult := runRelationshipEvaluation(
		workCtx,
		h.log,
		tracker,
		"security:", // never acquired for coalescing; publish is a no-op
		evalTimeout,
		func() (pattern.EvaluationResponse, error) {
			if err := tracker.acquireSlot(workCtx); err != nil {
				return pattern.EvaluationResponse{}, err
			}
			defer tracker.releaseSlot()
			resp, err := h.EvaluateDesign(workCtx, pattern.EvaluationRequest{Design: *v1beta1Design}, MAX_RE_EVALUATION_DEPTH)
			if err != nil {
				return pattern.EvaluationResponse{}, err
			}
			if err := workCtx.Err(); err != nil {
				return pattern.EvaluationResponse{}, err
			}
			evaluated, err := patternutils.PatternV1beta1ToV1beta3(&resp.Design)
			if err != nil || evaluated == nil {
				if err == nil {
					err = fmt.Errorf("converted design is nil")
				}
				return pattern.EvaluationResponse{}, patternConvertError{err: ErrPatternFile(err)}
			}
			reportCh <- security.Analyze(*evaluated)
			return resp, nil
		},
		respCh,
		errCh,
	)
	if evalResult.err != nil {
		if errors.Is(evalResult.err, errEvalTimeout) {
			if h.log != nil {
				h.log.Warnf("relationship policy evaluation exceeded %s", evalTimeout)
			}
			writeMeshkitError(rw, ErrPolicyEvalTimeout(evalTimeout), http.StatusGatewayTimeout)
			return
		}
		var convErr patternConvertError
		if errors.As(evalResult.err, &convErr) {
			h.logErr(convErr.err)
			writeMeshkitError(rw, convErr.err, http.StatusInternalServerError)
			return
		}
		evalErr := ErrPolicyEval(evalResult.err)
		h.logErr(evalErr)
		writeMeshkitError(rw, evalErr, http.StatusInternalServerError)
		return
	}

	out := h.toDesignSecurityReport(<-reportCh)

	rw.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(rw).Encode(out); err != nil {
		h.logErr(models.ErrMarshal(err, "design security report"))
	}
}

type patternConvertError struct{ err error }

func (e patternConvertError) Error() string { return e.err.Error() }
func (e patternConvertError) Unwrap() error { return e.err }

func (h *Handler) toDesignSecurityReport(report security.Report) design.DesignSecurityReport {
	findings := make([]design.DesignSecurityFinding, 0, len(report.Findings))
	for _, f := range report.Findings {
		compIDs := make([]uuid.UUID, 0, len(f.ComponentIDs))
		for _, id := range f.ComponentIDs {
			parsed, err := uuid.FromString(id)
			if err != nil {
				if h != nil && h.log != nil {
					h.log.Warnf("design security finding %s has invalid component ID %q: %v", f.RuleID, id, err)
				}
				continue
			}
			compIDs = append(compIDs, parsed)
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
	var designID uuid.UUID
	if report.DesignID != "" {
		parsed, err := uuid.FromString(report.DesignID)
		if err != nil {
			if h != nil && h.log != nil {
				h.log.Warnf("design security report has invalid design ID %q: %v", report.DesignID, err)
			}
		} else {
			designID = parsed
		}
	}
	return design.DesignSecurityReport{
		DesignId:   designID,
		DesignName: report.DesignName,
		Findings:   findings,
	}
}
