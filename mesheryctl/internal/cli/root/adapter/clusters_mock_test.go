package adapter

import (
	"testing"

	"github.com/jarcoal/httpmock"
)

const (
	clustersConnectionsPath = "api/integrations/connections?kind=kubernetes&status=connected&pagesize=all"
	clustersContextsPath    = "api/system/kubernetes/contexts?pagesize=25&page=0"
	// clustersQuery targets the two clusters served by mockClusters.
	clustersQuery           = "contexts=east-context-id&contexts=west-context-id"
	clustersConnectionsBody = `{"page":0,"pageSize":100,"totalCount":2,"connections":[` +
		`{"id":"3f2504e0-4f89-41d3-9a0c-0305e82c3301","name":"east","kind":"kubernetes","status":"connected"},` +
		`{"id":"9e107d9d-372b-4b55-9c1c-2d3f7a1b2c4d","name":"west","kind":"kubernetes","status":"connected"}]}`
	clustersContextsBody = `{"page":0,"pageSize":25,"totalCount":2,"contexts":[` +
		`{"id":"east-context-id","name":"east","server":"https://east.example.com:6443","connectionId":"3f2504e0-4f89-41d3-9a0c-0305e82c3301"},` +
		`{"id":"west-context-id","name":"west","server":"https://west.example.com:6443","connectionId":"9e107d9d-372b-4b55-9c1c-2d3f7a1b2c4d"}]}`
)

// mockClusters serves the two lists a command reads to resolve --contexts.
func mockClusters(t *testing.T, baseURL string) {
	t.Helper()
	httpmock.RegisterResponder("GET", baseURL+"/"+clustersConnectionsPath,
		httpmock.NewStringResponder(200, clustersConnectionsBody))
	httpmock.RegisterResponder("GET", baseURL+"/"+clustersContextsPath,
		httpmock.NewStringResponder(200, clustersContextsBody))
}
