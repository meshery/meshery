package model

import (
	"strings"
	"testing"

	"github.com/jarcoal/httpmock"
)

// registerResponse is the server's answer for one entity it refused.
func registerResponse(entityType, name, counts, longDescription string) string {
	return `{
		"entityCount": {` + counts + `},
		"errMsg": "Import encountered error for 1 entity.",
		"entityTypeSummary": {"unsuccessfulComponentNames": [{
			"name": ["` + name + `"],
			"entityType": ["` + entityType + `"],
			"error": {
				"Code": "meshkit-11271",
				"Severity": 2,
				"ShortDescription": ["Import failed"],
				"LongDescription": ["` + longDescription + `"],
				"ProbableCause": [""],
				"SuggestedRemediation": [""]
			}
		}]},
		"modelName": ["my-model"]
	}`
}

// TestImportShowsWhyAnEntityWasRejected covers entities the server refused.
// Its answer carries each reason, which must reach the user.
func TestImportShowsWhyAnEntityWasRejected(t *testing.T) {
	const existingModelHint = "Ensure that you are importing an existing model"
	tests := []struct {
		name       string
		entityType string
		entityName string
		counts     string
		reason     string
	}{
		{
			name:       "refused model",
			entityType: "model",
			entityName: "my-model",
			counts:     `"compCount":0,"relCount":0,"modelCount":0,"errCompCount":0,"errRelCount":0,"errModelCount":1,"totalErrCount":1`,
			reason:     "Meshery models are always registered in context of a registrant.",
		},
		{
			name:       "refused component",
			entityType: "component",
			entityName: "my-model",
			counts:     `"compCount":0,"relCount":0,"modelCount":1,"errCompCount":1,"errRelCount":0,"errModelCount":0,"totalErrCount":1`,
			reason:     "Not a valid component definition, model definition, relationship definition, or connection definition",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testContext, buf := setupModelImportTest(t)
			httpmock.RegisterResponder("POST", testContext.BaseURL+"/api/registry/register",
				httpmock.NewStringResponder(200, registerResponse(tt.entityType, tt.entityName, tt.counts, tt.reason)))

			ModelCmd.SetArgs([]string{"import", "--file", "https://example.com/my-model.tar"})
			err := ModelCmd.Execute()

			shown := buf.String()
			if err != nil {
				shown += err.Error()
			}
			if !strings.Contains(shown, tt.reason) {
				t.Errorf("the reason sent by the server is not shown.\noutput: %q\nerror:  %v", buf.String(), err)
			}
			if strings.Contains(shown, existingModelHint) {
				t.Errorf("a refused %s must not be told to import an existing model.\noutput: %q", tt.entityType, buf.String())
			}
		})
	}
}
