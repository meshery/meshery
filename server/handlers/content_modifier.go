package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/pattern/core"
	"github.com/meshery/meshkit/models/patterns"
)

const maxPatternMetadataConcurrency = 8

// ContentModifier To be used while adding metadata to patterns,filters and applicationss
type ContentModifier struct {
	token          string
	provider       models.Provider
	prefObj        *models.Preference
	userID         string
	processPattern func(*core.ProcessPatternOptions) (map[string]interface{}, error)
}

func NewContentModifier(token string,
	provider models.Provider,
	prefObj *models.Preference,
	userID string) *ContentModifier {
	return &ContentModifier{
		token:          token,
		provider:       provider,
		prefObj:        prefObj,
		userID:         userID,
		processPattern: _processPattern,
	}
}

// AddMetadataForPatterns takes in response bytes, and add metadata to it based on some checks
// TODO: Similar mechanisms for filters and applications
func (mc *ContentModifier) AddMetadataForPatterns(ctx context.Context, contentBytes *[]byte) error {
	if mc == nil {
		return errors.New("content modifier is nil")
	}
	if contentBytes == nil {
		return errors.New("content bytes pointer is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	var patternsPage models.MesheryPatternPage
	if err := json.Unmarshal(*contentBytes, &patternsPage); err != nil {
		return err
	}
	patternsList := patternsPage.Patterns
	var patternsPageMap map[string]interface{}
	patternsPageBytes, err := json.Marshal(patternsPage)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(patternsPageBytes, &patternsPageMap); err != nil {
		return err
	}
	if patternsPageMap == nil {
		patternsPageMap = make(map[string]interface{})
	}

	results := make([]map[string]interface{}, len(patternsList))
	errs := make([]error, len(patternsList))
	sem := make(chan struct{}, maxPatternMetadataConcurrency)

	var wg sync.WaitGroup
	for i, pattern := range patternsList {
		if err := ctx.Err(); err != nil {
			wg.Wait()
			return err
		}
		if pattern == nil {
			continue
		}

		wg.Add(1)
		go func(pattern *models.MesheryPattern, idx int) {
			defer wg.Done()

			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				errs[idx] = ctx.Err()
				return
			}
			defer func() { <-sem }()

			if err := ctx.Err(); err != nil {
				errs[idx] = err
				return
			}

			temp, err := json.Marshal(pattern)
			if err != nil {
				errs[idx] = fmt.Errorf("marshal pattern %d: %w", idx, err)
				return
			}
			var entry map[string]interface{}
			if err := json.Unmarshal(temp, &entry); err != nil {
				errs[idx] = fmt.Errorf("unmarshal pattern %d: %w", idx, err)
				return
			}
			if entry == nil {
				errs[idx] = fmt.Errorf("pattern %d decoded to nil map", idx)
				return
			}

			msg, ok := mc.isPatternSupported(ctx, pattern.PatternFile)
			entry["canSupport"] = ok
			entry["errmsg"] = msg
			results[idx] = entry
		}(pattern, i)
	}
	wg.Wait()

	if err := ctx.Err(); err != nil {
		return err
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}

	patternsPageMap["patterns"] = results
	updated, err := json.Marshal(patternsPageMap)
	if err != nil {
		return err
	}
	*contentBytes = updated
	return nil
}

// isPatternSupported takes a patternfile and returns the status of its current support by using dry run
func (mc *ContentModifier) isPatternSupported(ctx context.Context, patternFileStr string) (msg string, ok bool) {
	if mc == nil {
		return "content modifier is nil", false
	}
	patternFile, err := patterns.GetPatternFormat(patternFileStr)
	if err != nil {
		return err.Error(), false
	}
	if patternFile == nil {
		return "parsed pattern file is nil", false
	}
	processFn := mc.processPattern
	if processFn == nil {
		processFn = _processPattern
	}
	resp, err := processFn(&core.ProcessPatternOptions{
		Context:                ctx,
		Provider:               mc.provider,
		Pattern:                *patternFile,
		PrefObj:                mc.prefObj,
		UserID:                 mc.userID,
		IsDelete:               false,
		Validate:               true,
		DryRun:                 true,
		SkipCRDAndOperator:     true,
		UpgradeExistingRelease: false,
		SkipPrintLogs:          true,
	})
	if err != nil {
		return err.Error(), false
	}
	msg, _ = resp["messages"].(string)
	return msg, true
}
