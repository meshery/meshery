// Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package clusters

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshkit/errors"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	connectionsPathQuery = "api/integrations/connections?kind=kubernetes&status=connected&pagesize=all"
	mockContextsPath     = "api/system/kubernetes/contexts"
)

const (
	twoConnections = `{"page":0,"pageSize":100,"totalCount":2,"connections":[` +
		`{"id":"3f2504e0-4f89-41d3-9a0c-0305e82c3301","name":"east","kind":"kubernetes","status":"connected"},` +
		`{"id":"9e107d9d-372b-4b55-9c1c-2d3f7a1b2c4d","name":"west","kind":"kubernetes","status":"connected"}]}`
	// twoContexts pairs each connection with the context ID Meshery Server
	// matches `contexts` against.
	twoContexts = `{"page":0,"pageSize":25,"totalCount":2,"contexts":[` +
		`{"id":"east-context-id","name":"east","server":"https://east.example.com:6443","connectionId":"3f2504e0-4f89-41d3-9a0c-0305e82c3301"},` +
		`{"id":"west-context-id","name":"west","server":"https://west.example.com:6443","connectionId":"9e107d9d-372b-4b55-9c1c-2d3f7a1b2c4d"}]}`
	// metadataContexts carry connection metadata IDs that differ from the
	// context IDs Meshery Server targets.
	metadataContexts = `{"page":0,"pageSize":25,"totalCount":1,"contexts":[` +
		`{"id":"east-context-id","name":"east","server":"https://east.example.com:6443","connectionId":"3f2504e0-4f89-41d3-9a0c-0305e82c3301"}]}`
)

// mockAPI registers a responder for one cluster list request.
func mockAPI(t *testing.T, method, url string, status int, body string) {
	t.Helper()
	httpmock.RegisterResponder(method, url, httpmock.NewStringResponder(status, body))
}

func newCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "test", RunE: func(*cobra.Command, []string) error { return nil }}
	AddFlag(cmd)
	return cmd
}

func TestSelect(t *testing.T) {
	tests := []struct {
		name string
		// contexts serves the contexts endpoint; empty means no responder.
		contexts string
		// connections replaces the default connected connections page.
		connections string
		contextsURL string
		value       string
		want        []string
		wantErr     string
		wantCode    string
	}{
		{
			name:        "missing flag is rejected",
			contexts:    twoContexts,
			contextsURL: "api/system/kubernetes/contexts?pagesize=25&page=0",
			value:       "",
			wantErr:     "--contexts is required",
		},
		{
			name:        "only separators are rejected",
			contexts:    twoContexts,
			contextsURL: "api/system/kubernetes/contexts?pagesize=25&page=0",
			value:       " , ",
			wantErr:     "--contexts is required",
		},
		{
			name: "all is rejected when a listed cluster has no context ID",
			contexts: `{"page":0,"pageSize":25,"totalCount":2,"contexts":[` +
				`{"id":"","name":"east","connectionId":"3f2504e0-4f89-41d3-9a0c-0305e82c3301"},` +
				`{"id":"west-context-id","name":"west","connectionId":"9e107d9d-372b-4b55-9c1c-2d3f7a1b2c4d"}]}`,
			contextsURL: "api/system/kubernetes/contexts?pagesize=25&page=0",
			value:       "all",
			wantErr:     `cluster "east" has no Kubernetes context ID`,
		},
		{
			name:        "unknown connection ID is rejected",
			contexts:    twoContexts,
			contextsURL: "api/system/kubernetes/contexts?pagesize=25&page=0",
			value:       "no-such-cluster",
			wantErr:     `no connected Kubernetes cluster matches "no-such-cluster"`,
		},
		{
			name:        "connection ID selects the cluster",
			contexts:    twoContexts,
			contextsURL: "api/system/kubernetes/contexts?pagesize=25&page=0",
			value:       "9e107d9d-372b-4b55-9c1c-2d3f7a1b2c4d",
			want:        []string{"west-context-id"},
		},
		{
			name:        "context ID selects the cluster",
			contexts:    twoContexts,
			contextsURL: "api/system/kubernetes/contexts?pagesize=25&page=0",
			value:       "east-context-id",
			want:        []string{"east-context-id"},
		},
		{
			name:        "two IDs select both clusters",
			contexts:    twoContexts,
			contextsURL: "api/system/kubernetes/contexts?pagesize=25&page=0",
			value:       "east-context-id,9e107d9d-372b-4b55-9c1c-2d3f7a1b2c4d",
			want:        []string{"east-context-id", "west-context-id"},
		},
		{
			name:        "a repeated ID is selected once",
			contexts:    twoContexts,
			contextsURL: "api/system/kubernetes/contexts?pagesize=25&page=0",
			value:       "east-context-id,east-context-id",
			want:        []string{"east-context-id"},
		},
		{
			name:        "all selects every connected cluster",
			contexts:    twoContexts,
			contextsURL: "api/system/kubernetes/contexts?pagesize=25&page=0",
			value:       "all",
			want:        []string{"east-context-id", "west-context-id"},
		},
		{
			name:        "all cannot be combined with an ID",
			contexts:    twoContexts,
			contextsURL: "api/system/kubernetes/contexts?pagesize=25&page=0",
			value:       "all,east-context-id",
			wantErr:     "'all' cannot be combined with individual connection IDs",
		},
		{
			name:     "a disconnected cluster is not offered",
			contexts: twoContexts,
			connections: `{"page":0,"pageSize":100,"totalCount":1,"connections":[` +
				`{"id":"3f2504e0-4f89-41d3-9a0c-0305e82c3301","name":"east","kind":"kubernetes","status":"connected"}]}`,
			contextsURL: "api/system/kubernetes/contexts?pagesize=25&page=0",
			value:       "west-context-id",
			wantErr:     `no connected Kubernetes cluster matches "west-context-id"`,
		},
		{
			name: "a cluster of another Meshery Server is not offered",
			contexts: `{"page":0,"pageSize":25,"totalCount":1,"contexts":[` +
				`{"id":"east-context-id","name":"east","server":"https://east.example.com:6443","connectionId":"3f2504e0-4f89-41d3-9a0c-0305e82c3301"}]}`,
			contextsURL: "api/system/kubernetes/contexts?pagesize=25&page=0",
			value:       "west-context-id",
			wantErr:     `no connected Kubernetes cluster matches "west-context-id"`,
		},
		{
			name:        "no connected cluster is reported",
			contexts:    `{"page":0,"pageSize":25,"totalCount":0,"contexts":[]}`,
			connections: `{"page":0,"pageSize":100,"totalCount":0,"connections":[]}`,
			contextsURL: "api/system/kubernetes/contexts?pagesize=25&page=0",
			value:       "all",
			wantErr:     "No Kubernetes cluster is connected",
			wantCode:    ErrNoConnectedClustersCode,
		},
		{
			name: "a cluster without a context ID cannot be targeted",
			contexts: `{"page":0,"pageSize":25,"totalCount":2,"contexts":[` +
				`{"id":"","name":"east","connectionId":"3f2504e0-4f89-41d3-9a0c-0305e82c3301"},` +
				`{"id":"west-context-id","name":"west","connectionId":"9e107d9d-372b-4b55-9c1c-2d3f7a1b2c4d"}]}`,
			contextsURL: "api/system/kubernetes/contexts?pagesize=25&page=0",
			value:       "3f2504e0-4f89-41d3-9a0c-0305e82c3301",
			wantErr:     `cluster "east" has no Kubernetes context ID`,
		},
		{
			name:     "the server's context ID is sent when connection metadata says otherwise",
			contexts: metadataContexts,
			connections: `{"page":0,"pageSize":100,"totalCount":1,"connections":[` +
				`{"id":"3f2504e0-4f89-41d3-9a0c-0305e82c3301","name":"east","metadata":{"id":"metadata-context-id"}}]}`,
			contextsURL: "api/system/kubernetes/contexts?pagesize=25&page=0",
			value:       "3f2504e0-4f89-41d3-9a0c-0305e82c3301",
			want:        []string{"east-context-id"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := utils.InitTestEnvironment(t)
			t.Cleanup(func() { utils.StopMockery(t) })
			_ = utils.SetupMeshkitLoggerTesting(t, false)
			utils.TokenFlag = utils.GetToken(t)

			connections := tt.connections
			if connections == "" {
				connections = twoConnections
			}
			mockAPI(t, http.MethodGet, ctx.BaseURL+"/"+connectionsPathQuery, http.StatusOK, connections)
			if tt.contexts != "" {
				mockAPI(t, http.MethodGet, ctx.BaseURL+"/"+tt.contextsURL, http.StatusOK, tt.contexts)
			}

			cmd := newCommand()
			require.NoError(t, cmd.Flags().Set("contexts", tt.value))
			targets, err := Select(cmd)

			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				wantCode := tt.wantCode
				if wantCode == "" {
					wantCode = ErrClusterSelectionCode
				}
				assert.Equal(t, wantCode, errors.GetCode(err))
				return
			}
			require.NoError(t, err)
			got := make([]string, len(targets))
			for i, target := range targets {
				got[i] = target.ContextID
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestSelectAcrossPages(t *testing.T) {
	ctx := utils.InitTestEnvironment(t)
	t.Cleanup(func() { utils.StopMockery(t) })
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	utils.TokenFlag = utils.GetToken(t)

	// 30 contexts over two pages of 25. The connections API answers
	// `pagesize=all` with the whole filtered list in one response.
	mockAPI(t, http.MethodGet, ctx.BaseURL+"/"+connectionsPathQuery,
		http.StatusOK, `{"page":0,"pageSize":2,"totalCount":2,"connections":[`+
			`{"id":"3f2504e0-4f89-41d3-9a0c-0305e82c3301","name":"east"},`+
			`{"id":"9e107d9d-372b-4b55-9c1c-2d3f7a1b2c4d","name":"west"}]}`)
	mockAPI(t, http.MethodGet, ctx.BaseURL+"/api/system/kubernetes/contexts?pagesize=25&page=0",
		http.StatusOK, `{"page":0,"pageSize":25,"totalCount":30,"contexts":[`+
			`{"id":"east-context-id","name":"east","server":"https://east.example.com:6443","connectionId":"3f2504e0-4f89-41d3-9a0c-0305e82c3301"}]}`)
	mockAPI(t, http.MethodGet, ctx.BaseURL+"/api/system/kubernetes/contexts?pagesize=25&page=1",
		http.StatusOK, `{"page":1,"pageSize":25,"totalCount":30,"contexts":[`+
			`{"id":"west-context-id","name":"west","server":"https://west.example.com:6443","connectionId":"9e107d9d-372b-4b55-9c1c-2d3f7a1b2c4d"}]}`)

	cmd := newCommand()
	require.NoError(t, cmd.Flags().Set("contexts", "all"))
	targets, err := Select(cmd)
	require.NoError(t, err)

	require.Len(t, targets, 2)
	assert.Equal(t, "east-context-id", targets[0].ContextID)
	assert.Equal(t, "west-context-id", targets[1].ContextID)
	assert.Equal(t, "east", targets[0].Name)
	assert.Equal(t, "https://east.example.com:6443", targets[0].Server)
}

// TestConnectedReadsMoreConnectionsThanOneProviderPage pins the connections API
// contract behind `pagesize=all`: the response carries the complete filtered
// list, so a listing longer than one provider page resolves from a single
// request instead of being re-enumerated page by page.
func TestConnectedReadsMoreConnectionsThanOneProviderPage(t *testing.T) {
	ctx := utils.InitTestEnvironment(t)
	t.Cleanup(func() { utils.StopMockery(t) })
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	utils.TokenFlag = utils.GetToken(t)

	const count = 250
	connectionID := func(i int) string { return fmt.Sprintf("3f2504e0-4f89-41d3-9a0c-%012d", i) }

	connections := make([]string, count)
	for i := range connections {
		connections[i] = fmt.Sprintf(`{"id":%q,"name":"cluster-%d"}`, connectionID(i), i)
	}
	mockAPI(t, http.MethodGet, ctx.BaseURL+"/"+connectionsPathQuery, http.StatusOK,
		fmt.Sprintf(`{"page":0,"pageSize":%d,"totalCount":%d,"connections":[%s]}`, count, count, strings.Join(connections, ",")))

	for page := 0; page*contextsPageSize < count; page++ {
		var contexts []string
		for i := page * contextsPageSize; i < count && i < (page+1)*contextsPageSize; i++ {
			contexts = append(contexts, fmt.Sprintf(
				`{"id":"context-%d","name":"cluster-%d","server":"https://cluster-%d.example.com:6443","connectionId":%q}`,
				i, i, i, connectionID(i)))
		}
		mockAPI(t, http.MethodGet, fmt.Sprintf("%s/%s?pagesize=%d&page=%d", ctx.BaseURL, contextsPath, contextsPageSize, page),
			http.StatusOK, fmt.Sprintf(`{"page":%d,"pageSize":%d,"totalCount":%d,"contexts":[%s]}`,
				page, contextsPageSize, count, strings.Join(contexts, ",")))
	}

	cmd := newCommand()
	require.NoError(t, cmd.Flags().Set("contexts", "all"))
	targets, err := Select(cmd)
	require.NoError(t, err)

	require.Len(t, targets, count)
	assert.Equal(t, 1, httpmock.GetCallCountInfo()[http.MethodGet+" "+ctx.BaseURL+"/"+connectionsPathQuery])
}

func TestQuery(t *testing.T) {
	query := Query([]Target{{ContextID: "east-context-id"}, {ContextID: "west-context-id"}})
	assert.Equal(t, "contexts=east-context-id&contexts=west-context-id", query)
	assert.NotContains(t, query, "all")
}

func TestConfirmRemoval(t *testing.T) {
	previous := utils.SilentFlag
	t.Cleanup(func() { utils.SilentFlag = previous })

	utils.SilentFlag = true
	confirmed, err := ConfirmRemoval("Adapter 'linkerd' will be removed", []Target{{Name: "east", ContextID: "east-context-id"}})
	require.NoError(t, err)
	assert.True(t, confirmed)
}
