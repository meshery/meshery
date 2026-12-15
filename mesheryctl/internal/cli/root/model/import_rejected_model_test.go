package model

import (
	"strings"
	"testing"

	"github.com/jarcoal/httpmock"
)

// TestImportModelShowsWhyTheModelWasRejected covers a model definition the
// server refused. Its answer carries the reason under entity type "model".
func TestImportModelShowsWhyTheModelWasRejected(t *testing.T) {
	testContext, buf := setupModelImportTest(t)
	httpmock.RegisterResponder("POST", testContext.BaseURL+"/api/registry/register",
		httpmock.NewStringResponder(200, `{
			"entityCount": {"compCount":0,"relCount":0,"modelCount":0,"errCompCount":0,"errRelCount":0,"errModelCount":1,"totalErrCount":1},
			"errMsg": "Import encountered error for 1 entity (1 model).",
			"entityTypeSummary": {"unsuccessfulComponentNames": [{
				"name": ["my-model"],
				"entityType": ["model"],
				"error": {
					"Code": "meshkit-11271",
					"Severity": 2,
					"ShortDescription": ["Model with name: my-model does not have registrant information"],
					"LongDescription": ["Meshery models are always registered in context of a registrant."],
					"ProbableCause": [""],
					"SuggestedRemediation": ["Make sure that the registrant information is present in the model definition"]
				}
			}]},
			"modelName": ["my-model"]
		}`))

	ModelCmd.SetArgs([]string{"import", "--file", "https://example.com/my-model.tar"})
	err := ModelCmd.Execute()
	if err == nil {
		t.Fatal("expected an error because no model was imported")
	}

	shown := buf.String() + err.Error()
	if !strings.Contains(shown, "registered in context of a registrant") {
		t.Errorf("the reason sent by the server is not shown.\noutput: %q\nerror:  %v", buf.String(), err)
	}
}
