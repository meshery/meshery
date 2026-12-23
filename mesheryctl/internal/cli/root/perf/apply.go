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

package perf

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/asaskevich/govalidator"
	"github.com/ghodss/yaml"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	servermodels "github.com/meshery/meshery/server/models"
	perfprofile "github.com/meshery/schemas/models/v1beta3/performance_profile"

	"github.com/pkg/errors"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"golang.org/x/net/http/httpguts"
	yamlv2 "gopkg.in/yaml.v2"
	yamlv3 "gopkg.in/yaml.v3"
)

var (
	profileName        string
	testURL            string
	testName           string
	testMesh           string
	qps                string
	concurrentRequests string
	testDuration       string
	loadGenerator      string
	filePath           string
	profileID          string
	req                *http.Request
	loadTestBody       string
	additionalOptions  string
	certPath           string
	disableCert        bool
	requestHeaderFlags []string
	requestCookieFlags []string
	requestHeaders     string
	requestCookies     string
	contentType        string
)

func resolveSMPNode(node *yamlv3.Node) *yamlv3.Node {
	for node != nil && node.Kind == yamlv3.AliasNode {
		node = node.Alias
	}
	return node
}

func smpFieldNodes(mapping *yamlv3.Node, name string) []*yamlv3.Node {
	mapping = resolveSMPNode(mapping)
	if mapping == nil || mapping.Kind != yamlv3.MappingNode {
		return nil
	}
	var values []*yamlv3.Node
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		key := mapping.Content[i]
		if key.Kind == yamlv3.ScalarNode && strings.EqualFold(key.Value, name) {
			values = append(values, mapping.Content[i+1])
		}
	}
	return values
}

func isSMPMergeKey(node *yamlv3.Node) bool {
	return node.Kind == yamlv3.ScalarNode && node.Tag == "!!merge"
}

func smpMergeValueSources(value *yamlv3.Node) []*yamlv3.Node {
	value = resolveSMPNode(value)
	if value == nil {
		return nil
	}
	switch value.Kind {
	case yamlv3.MappingNode:
		return []*yamlv3.Node{value}
	case yamlv3.SequenceNode:
		var sources []*yamlv3.Node
		for _, item := range value.Content {
			if source := resolveSMPNode(item); source != nil && source.Kind == yamlv3.MappingNode {
				sources = append(sources, source)
			}
		}
		return sources
	}
	return nil
}

func smpMergeSources(node *yamlv3.Node) []*yamlv3.Node {
	node = resolveSMPNode(node)
	if node == nil || node.Kind != yamlv3.MappingNode {
		return nil
	}
	var sources []*yamlv3.Node
	for i := 0; i+1 < len(node.Content); i += 2 {
		if isSMPMergeKey(node.Content[i]) {
			sources = append(sources, smpMergeValueSources(node.Content[i+1])...)
		}
	}
	return sources
}

// smpAllMergeSources returns every mapping reachable through YAML merge keys,
// including nested merges.
func smpAllMergeSources(node *yamlv3.Node, visited map[*yamlv3.Node]struct{}) []*yamlv3.Node {
	var sources []*yamlv3.Node
	for _, source := range smpMergeSources(node) {
		if _, seen := visited[source]; seen {
			continue
		}
		visited[source] = struct{}{}
		sources = append(sources, source)
		sources = append(sources, smpAllMergeSources(source, visited)...)
	}
	return sources
}

// smpOptionKey formats an option key the way the final YAML decoder resolves
// it. Quoted keys stay verbatim unless they carry an explicit non-string tag.
// Explicitly tagged string keys also stay verbatim. Other scalars are resolved
// with YAML 1.1 (yaml.v2) semantics and formatted like ghodss/yaml.
func smpOptionKey(node *yamlv3.Node) string {
	node = resolveSMPNode(node)
	if node == nil {
		return ""
	}
	if node.Kind != yamlv3.ScalarNode {
		return node.Value
	}
	explicitTag := node.Style&yamlv3.TaggedStyle != 0
	if explicitTag && node.Tag == "!!str" {
		return node.Value
	}
	const quoteStyles = yamlv3.DoubleQuotedStyle | yamlv3.SingleQuotedStyle | yamlv3.LiteralStyle | yamlv3.FoldedStyle
	if !explicitTag && node.Style&quoteStyles != 0 {
		return node.Value
	}
	src := node.Value
	if explicitTag && node.Tag != "" {
		// Quoted tagged keys keep the quotes out of node.Value, so resolve
		// with the explicit tag rather than the bare scalar text.
		src = node.Tag + " " + node.Value
	}
	var value any
	if err := yamlv2.Unmarshal([]byte(src), &value); err != nil {
		return node.Value
	}
	if explicitTag && node.Tag == "!!float" {
		switch typed := value.(type) {
		case int:
			value = float64(typed)
		case int64:
			value = float64(typed)
		}
	}
	return smpFormatOptionKey(value)
}

// smpFormatOptionKey mirrors ghodss/yaml's conversion of resolved YAML map keys
// to JSON object names.
func smpFormatOptionKey(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	case float64:
		s := strconv.FormatFloat(typed, 'g', -1, 32)
		switch s {
		case "+Inf":
			return ".inf"
		case "-Inf":
			return "-.inf"
		case "NaN":
			return ".nan"
		}
		return s
	case bool:
		if typed {
			return "true"
		}
		return "false"
	}
	return fmt.Sprint(value)
}

// checkSMPOptionMapping rejects duplicate keys in a headers or cookies mapping,
// including duplicates inside YAML merge sources. An explicit key overriding an
// inherited key, and precedence between merge sources, stay valid because only
// duplicates within the same mapping are rejected. visiting detects cyclic
// merges; done skips mappings already validated in this traversal.
func checkSMPOptionMapping(node *yamlv3.Node, seen map[string]struct{}, visiting, done map[*yamlv3.Node]struct{}) error {
	node = resolveSMPNode(node)
	if node == nil || node.Kind != yamlv3.MappingNode {
		return nil
	}
	if _, complete := done[node]; complete {
		return nil
	}
	if _, cycle := visiting[node]; cycle {
		return fmt.Errorf("cyclic YAML merge in request options")
	}
	visiting[node] = struct{}{}
	defer delete(visiting, node)
	for i := 0; i+1 < len(node.Content); i += 2 {
		key := node.Content[i]
		if isSMPMergeKey(key) {
			for _, source := range smpMergeValueSources(node.Content[i+1]) {
				if err := checkSMPOptionMapping(source, make(map[string]struct{}), visiting, done); err != nil {
					return err
				}
			}
			continue
		}
		name := smpOptionKey(key)
		if _, exists := seen[name]; exists {
			return fmt.Errorf("duplicate request option %q", name)
		}
		seen[name] = struct{}{}
	}
	done[node] = struct{}{}
	return nil
}

// smpEffectiveFieldNodes returns the direct values for name when present, or
// else the values inherited through YAML merge keys. An explicit key hides
// merged ones and earlier merge sources take precedence over later ones.
func smpEffectiveFieldNodes(mapping *yamlv3.Node, name string, visited map[*yamlv3.Node]struct{}) []*yamlv3.Node {
	mapping = resolveSMPNode(mapping)
	if mapping == nil || mapping.Kind != yamlv3.MappingNode {
		return nil
	}
	if _, seen := visited[mapping]; seen {
		return nil
	}
	visited[mapping] = struct{}{}
	if values := smpFieldNodes(mapping, name); len(values) > 0 {
		return values
	}
	for _, source := range smpMergeSources(mapping) {
		if values := smpEffectiveFieldNodes(source, name, visited); len(values) > 0 {
			return values
		}
	}
	return nil
}

func checkSMPRequestKeys(client *yamlv3.Node) error {
	client = resolveSMPNode(client)
	if client == nil || client.Kind != yamlv3.MappingNode {
		return nil
	}
	for _, name := range []string{"headers", "cookies"} {
		seen := make(map[string]struct{})
		for _, value := range smpFieldNodes(client, name) {
			if err := checkSMPOptionMapping(value, seen, make(map[*yamlv3.Node]struct{}), make(map[*yamlv3.Node]struct{})); err != nil {
				return err
			}
		}
		// A client may inherit headers or cookies through a YAML merge key; the
		// decoded client omits them, so check those mappings here as well.
		for _, source := range smpAllMergeSources(client, map[*yamlv3.Node]struct{}{}) {
			for _, value := range smpFieldNodes(source, name) {
				if err := checkSMPOptionMapping(value, make(map[string]struct{}), make(map[*yamlv3.Node]struct{}), make(map[*yamlv3.Node]struct{})); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func loadSMPConfigFile(path string) (*servermodels.PerformanceTestConfigFile, []byte, error) {
	// Read the test configuration file
	smpConfig, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, ErrReadFilepath(errors.Wrap(err, "Unable to read test configuration file. \n"))
	}

	var document yamlv3.Node
	if err := yamlv3.Unmarshal(smpConfig, &document); err != nil {
		return nil, nil, ErrFailUnmarshalFile(err)
	}
	root := resolveSMPNode(&document)
	if root != nil && root.Kind == yamlv3.DocumentNode && len(root.Content) > 0 {
		root = resolveSMPNode(root.Content[0])
	}
	for _, value := range smpEffectiveFieldNodes(root, "test", map[*yamlv3.Node]struct{}{}) {
		for _, value := range smpEffectiveFieldNodes(value, "clients", map[*yamlv3.Node]struct{}{}) {
			clients := resolveSMPNode(value)
			if clients == nil || clients.Kind != yamlv3.SequenceNode || len(clients.Content) == 0 {
				continue
			}
			if err := checkSMPRequestKeys(clients.Content[0]); err != nil {
				return nil, nil, ErrFailUnmarshalFile(err)
			}
		}
	}

	testConfig := servermodels.PerformanceTestConfigFile{}
	err = yaml.Unmarshal(smpConfig, &testConfig)
	if err != nil {
		return nil, nil, ErrFailUnmarshalFile(err)
	}

	if testConfig.Config == nil || len(testConfig.Config.Clients) == 0 {
		return nil, nil, ErrInvalidTestConfigFile()
	}

	return &testConfig, smpConfig, nil
}

func consolidateSMPConfig(testConfig *servermodels.PerformanceTestConfigFile) {
	testClient := testConfig.Config.Clients[0]

	// Override values from configuration if passed on as flags
	if testName == "" {
		testName = testConfig.Config.Name
	}

	if testURL == "" {
		testURL = firstString(testClient.EndpointUrls)
	}

	if testMesh == "" {
		testMesh = testConfig.ServiceMesh
	}

	if qps == "" {
		qps = strconv.Itoa(testClient.Rps)
	}

	if concurrentRequests == "" {
		concurrentRequests = strconv.Itoa(testClient.Connections)
	}

	if testDuration == "" {
		testDuration = testConfig.Config.Duration
	}

	if loadGenerator == "" {
		loadGenerator = testClient.LoadGenerator
	}

	if loadTestBody == "" {
		loadTestBody = testClient.Body
	}
}

func consolidateExistingProfileConfig(profile *perfprofile.PerformanceProfile, hasSMPFile bool) (string, string, string) {
	if testURL == "" {
		testURL = firstString(profile.Endpoints)
	}

	// reset profile name without %20
	// pull test configuration from the profile only if a test configuration is not provided and flag is not set
	if !hasSMPFile {
		profileName = profile.Name

		if loadGenerator == "" {
			loadGenerator = firstString(profile.LoadGenerators)
		}

		if concurrentRequests == "" {
			concurrentRequests = strconv.Itoa(profile.ConcurrentRequest)
		}

		if qps == "" {
			qps = strconv.Itoa(profile.QPS)
		}

		if testDuration == "" {
			testDuration = profile.Duration
		}

		if testMesh == "" {
			testMesh = profile.ServiceMesh
		}

		if loadTestBody == "" {
			loadTestBody = profile.RequestBody
		}

	}
	return profile.RequestHeaders, profile.RequestCookies, profile.ContentType
}

func validateTestURL(rawURL string) error {
	if rawURL == "" {
		return ErrNoTestURL()
	}
	if !govalidator.IsURL(rawURL) {
		return ErrNotValidURL()
	}
	return nil
}

var linkDocPerfApply = map[string]string{
	"link":    "![perf-apply-usage](../../../images/perf-apply.png)",
	"caption": "Usage of mesheryctl perf apply",
}

// splitTestDuration converts a Go duration into the value and unit query
// params of a test run. The server only reads a whole number of hours, minutes
// or seconds, so the duration is always sent in seconds, and one that can't be
// expressed that way is rejected rather than run for a different length.
func splitTestDuration(duration string) (string, string, error) {
	normalized := strings.ToLower(strings.TrimSpace(duration))
	if normalized == "" {
		return "30", "s", nil
	}

	// A number without a unit means seconds.
	if _, err := strconv.Atoi(normalized); err == nil {
		normalized += "s"
	}

	parsed, err := time.ParseDuration(normalized)
	if err != nil || parsed < time.Second || parsed%time.Second != 0 {
		return "", "", utils.ErrFlagsInvalid(fmt.Errorf("invalid test duration %q: use a whole number of seconds of at least 1s, such as 30s, 5m or 1h30m", duration))
	}

	return strconv.FormatInt(int64(parsed/time.Second), 10), "s", nil
}

var applyCmd = &cobra.Command{
	Use:   "apply [profile-name]",
	Short: "Run a Performance test",
	Long: `Run Performance test using existing profiles or using flags.
	Find more information at: https://docs.meshery.io/reference/mesheryctl/perf/apply`,
	Args: cobra.MinimumNArgs(0),
	Example: `
// Execute a Performance test with the specified performance profile
mesheryctl perf apply meshery-profile [flags]

// Execute a Performance test with creating a new performance profile
mesheryctl perf apply meshery-profile-new --url "https://google.com"

// Execute a Performance test creating a new performance profile and pass certificate to be used
mesheryctl perf apply meshery-profile-new --url "https://google.com" --cert-path path/to/cert.pem

// Execute a performance profile without using the certificate present in the profile
mesheryctl perf apply meshery-profile --url "https://google.com" --disable-cert

// Run Performance test using SMP compatible test configuration
// If the profile already exists, the test will be run overriding the values with the ones provided in the configuration file
mesheryctl perf apply meshery-profile -f path/to/perf-config.yaml

// Run performance test using SMP compatible test configuration and override values with flags
mesheryctl perf apply meshery-profile -f path/to/perf-config.yaml [flags]

// Execute a Performance test with specified queries per second
mesheryctl perf apply meshery-profile --url https://192.168.1.15/productpage --qps 30

// Execute a Performance test with specified infrastructure
mesheryctl perf apply meshery-profile --url https://192.168.1.15/productpage --mesh istio

// Execute a Performance test creating a new performance profile and pass options to the load generator used
// If any options are already present in the profile or passed through flags, the --options flag will take precedence over the profile and flag options
// Options for fortio - https://github.com/fortio/fortio/blob/v1.57.0/fhttp/httprunner.go#L77-L84
mesheryctl perf apply meshery-profile-new --url "https://google.com" --options [filepath|json-string]
mesheryctl perf apply meshery-profile-new --url "https://google.com" --options path/to/options.json
mesheryctl perf apply meshery-profile-new --url "https://google.com" --load-generator fortio --options '{"MethodOverride": "POST"}'

// Execute a Performance test with request headers, cookies and a content type
mesheryctl perf apply meshery-profile-new --url "https://google.com" --header "Authorization: Bearer token" --cookie "session=abc" --content-type "application/json"
	`,
	Annotations: linkDocPerfApply,
	RunE: func(cmd *cobra.Command, args []string) error {
		userResponse := false
		isExistingProfile := false

		// setting up for error formatting
		cmdUsed = cmd.Name()

		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}

		// The server reads these only from the run request, not from the saved profile.
		requestHeaders, err = flagValuesToJSON("header", ":", requestHeaderFlags)
		if err != nil {
			return err
		}
		requestCookies, err = flagValuesToJSON("cookie", "=", requestCookieFlags)
		if err != nil {
			return err
		}
		// A content type set by flag or file must be a valid media type, so it
		// is rejected here rather than sent as given. A saved profile's value is
		// left as the server stored it. Whitespace-only flags are treated as unset
		// so a file or saved profile can still supply the value.
		contentType = strings.TrimSpace(contentType)
		if err := validatePerfContentType(contentType, "--content-type"); err != nil {
			return err
		}

		// Validate SMP configuration file early if provided. Its request
		// headers, cookies and content type are kept for the precedence
		// flags > file > saved profile below.
		var fileParams *PerformanceTestParams
		if filePath != "" {
			parsed, err := parseSMPConfigFile(filePath)
			if err != nil {
				return err
			}
			fileParams = &parsed
		}

		applyFileRequestOptions := func() error {
			if fileParams == nil {
				return nil
			}
			if requestHeaders == "" && len(fileParams.Headers) > 0 {
				encoded, err := fileOptionsToJSON("header", fileParams.Headers)
				if err != nil {
					return err
				}
				requestHeaders = encoded
			}
			if requestCookies == "" && len(fileParams.Cookies) > 0 {
				encoded, err := fileOptionsToJSON("cookie", fileParams.Cookies)
				if err != nil {
					return err
				}
				requestCookies = encoded
			}
			if contentType == "" {
				contentType = strings.TrimSpace(fileParams.ContentType)
				if err := validatePerfContentType(contentType, "file contentType"); err != nil {
					return err
				}
			}
			return nil
		}
		if err := applyFileRequestOptions(); err != nil {
			return err
		}

		// Throw error if a profile name is not provided
		if len(args) == 0 {
			return ErrNoProfileName()
		}

		// Invalid number of arguments
		if len(args) > 1 {
			return ErrorArgumentOverflow()
		}

		profileName = strings.Join(args, " ")
		searchTerm := strings.ReplaceAll(profileName, " ", "%20")

		// Check if the profile name is valid, if not prompt the user to create a new one
		utils.Log.Debug("Fetching performance profile")
		profiles, err := fetchAllPerformanceProfiles(mctlCfg.GetBaseMesheryURL(), searchTerm)
		if err != nil {
			return err
		}
		profiles = filterExactProfiles(profiles, profileName)
		index := 0
		if len(profiles) == 0 {
			// if the provided performance profile does not exist, prompt the user to create a new one

			// skip asking confirmation if -y flag used
			if utils.SilentFlag {
				userResponse = true
			} else {
				// ask user for confirmation
				userResponse, err = utils.AskForConfirmation("Profile with name '" + profileName + "' does not exist. Do you want to create a new one")
				if err != nil {
					return err
				}
			}

			if userResponse {
				profileID, profileName, err = createPerformanceProfile(mctlCfg, fileParams)
				if err != nil {
					return err
				}
			} else {
				return ErrNoProfileFound()
			}
		} else {
			if len(profiles) == 1 { // if single performance profile found set profileID
				profileID = profiles[0].ID.String()
			} else { // multiple profiles found with matching name ask for profile index
				data := profilesToStringArrays(profiles)
				index, err = userPrompt("profile", "Enter index of the profile", data)
				if err != nil {
					return err
				}
				profileID = profiles[index].ID.String()
			}

			params, err := resolvePerformanceParams(currentFlagParams(), fileParams, &profiles[index], false)
			if err != nil {
				return err
			}
			params.ApplyToGlobals()
			isExistingProfile = true
			profileName = profiles[index].Name
			// Flag values override the saved profile for this run only.
			if requestHeaders == "" {
				requestHeaders = profiles[index].RequestHeaders
			}
			if requestCookies == "" {
				requestCookies = profiles[index].RequestCookies
			}
			if contentType == "" {
				contentType = profiles[index].ContentType
			}
		}

		utils.Log.Debugf("performance profile is: %s", profileName)
		utils.Log.Debugf("test-url set to %s", testURL)

		req, err = utils.NewRequest("GET", mctlCfg.GetBaseMesheryURL()+"/api/user/performance/profiles/"+profileID+"/run", nil)
		if err != nil {
			return utils.ErrCreatingRequest(err)
		}

		q := req.URL.Query()

		if !disableCert {
			q.Add("cert", "true")
		}
		q.Add("name", testName)
		q.Add("loadGenerator", loadGenerator)
		q.Add("c", concurrentRequests)
		q.Add("url", testURL)
		q.Add("qps", qps)
		q.Add("reqBody", loadTestBody)
		q.Add("headers", requestHeaders)
		q.Add("cookies", requestCookies)
		q.Add("contentType", contentType)

		testDurationValue, testDurationUnit, err := splitTestDuration(testDuration)
		if err != nil {
			return err
		}
		q.Add("dur", testDurationUnit)
		q.Add("t", testDurationValue)

		if testMesh != "" {
			q.Add("mesh", testMesh)
		}
		req.URL.RawQuery = q.Encode()

		// Update the saved profile last, so a command that fails validation
		// leaves it unchanged.
		if isExistingProfile {
			if err := applyMetadataFlagsToProfile(mctlCfg, profileID); err != nil {
				return err
			}
		}

		utils.Log.Info("Initiating Performance test ...")

		resp, err := utils.MakeRequest(req)
		if err != nil {
			return err
		}

		defer utils.SafeClose(resp.Body)
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			return utils.ErrReadResponseBody(err)
		}
		utils.Log.Debug(string(data))

		hasSuccess, errMsgs := parseLoadTestEvents(data)
		if len(errMsgs) > 0 {
			return utils.ErrMesheryServerInternalError(fmt.Errorf("%s", strings.Join(errMsgs, "; ")))
		}
		if !hasSuccess {
			return utils.ErrMesheryServerInternalError(fmt.Errorf("load test ended without a completion status"))
		}

		utils.Log.Info("Test Completed!")
		return nil
	},
}

type loadTestSSEEvent struct {
	Status  servermodels.LoadTestStatus `json:"status"`
	Message string                      `json:"message"`
}

func parseLoadTestEvents(data []byte) (hasSuccess bool, errMsgs []string) {
	for _, rawLine := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(rawLine)
		payload, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		payload = strings.TrimSpace(payload)
		if payload == "" {
			continue
		}

		var event loadTestSSEEvent
		if err := json.Unmarshal([]byte(payload), &event); err != nil {
			errMsgs = append(errMsgs, fmt.Sprintf("malformed SSE event payload: %v", err))
			continue
		}

		switch event.Status {
		case servermodels.LoadTestSuccess:
			hasSuccess = true
		case servermodels.LoadTestError:
			msg := strings.TrimSpace(event.Message)
			if msg == "" {
				msg = "load test failed"
			}
			errMsgs = append(errMsgs, msg)
		}
	}
	return hasSuccess, errMsgs
}

func init() {
	applyCmd.Flags().StringVar(&testURL, "url", "", "(optional) Endpoint URL to test (required when creating a new profile, unless the --file configuration sets one; file headers, cookies and content type still apply unless the matching flags replace them)")
	applyCmd.Flags().StringVar(&testName, "name", "", "(optional) Name of the Test")
	applyCmd.Flags().StringVar(&testMesh, "mesh", "", "(optional) Name of the infrastructure")
	applyCmd.Flags().StringVar(&qps, "qps", "", "(optional) Queries per second")
	applyCmd.Flags().StringVar(&concurrentRequests, "concurrent-requests", "", "(optional) Number of Parallel Requests")
	applyCmd.Flags().StringVar(&testDuration, "duration", "", "(optional) Length of test (e.g. 10s, 5m, 2h). For more, see https://golang.org/pkg/time/#ParseDuration")
	applyCmd.Flags().StringVar(&loadGenerator, "load-generator", "", "(optional) Load-Generator to be used (fortio)")
	applyCmd.Flags().StringVarP(&filePath, "file", "f", "", "(optional) File containing SMP-compatible test configuration. For more, see https://smp-spec.io")
	applyCmd.Flags().StringVarP(&loadTestBody, "body", "b", "", "(optional) Load test body. Can be a filepath/string")
	applyCmd.Flags().StringVar(&additionalOptions, "options", "", "(optional) Additional options to be passed to the load generator. Can be a json string or a filepath containing json")
	applyCmd.Flags().StringVar(&certPath, "cert-path", "", "(optional) Path to the certificate to be used for the load test")
	applyCmd.Flags().BoolVar(&disableCert, "disable-cert", false, "(optional) Do not use certificate present in the profile")
	applyCmd.Flags().StringArrayVar(&requestHeaderFlags, "header", nil, "(optional) Request header to send during the test, as \"Name: value\". Can be used more than once")
	applyCmd.Flags().StringArrayVar(&requestCookieFlags, "cookie", nil, "(optional) Request cookie to send during the test, as \"name=value\". Can be used more than once")
	applyCmd.Flags().StringVar(&contentType, "content-type", "", "(optional) Content type of the load test body")
}

// validatePerfContentType rejects a content type that is not a type/subtype
// media type. An empty value is allowed so callers can fall back to another source.
func validatePerfContentType(value, source string) error {
	if value == "" {
		return nil
	}
	// ParseMediaType accepts a bare token such as "application", so the
	// type/subtype slash is required separately.
	if mediaType, _, err := mime.ParseMediaType(value); err != nil || !strings.Contains(mediaType, "/") {
		return utils.ErrFlagsInvalid(fmt.Errorf("invalid value for %s %q: a media type needs a type and a subtype, such as application/json", source, value))
	}
	return nil
}

// flagValuesToJSON encodes repeated name and value flags as the JSON object the
// server reads. Each one is split at its first separator, so a value may contain it.
func flagValuesToJSON(flag, separator string, flagValues []string) (string, error) {
	if len(flagValues) == 0 {
		return "", nil
	}

	encoded := make(map[string]string, len(flagValues))
	seen := make(map[string]struct{}, len(flagValues))
	for _, flagValue := range flagValues {
		name, value, found := strings.Cut(flagValue, separator)
		name = strings.TrimSpace(name)
		if !found || name == "" {
			return "", utils.ErrFlagsInvalid(fmt.Errorf("invalid value for --%s: expected name%svalue", flag, separator))
		}
		value = strings.TrimSpace(value)
		if err := validateRequestOption(flag, "--"+flag, name, value, seen); err != nil {
			return "", err
		}
		encoded[name] = value
	}

	return encodeRequestOptions(encoded)
}

func fileOptionsToJSON(kind string, options map[string]string) (string, error) {
	seen := make(map[string]struct{}, len(options))
	for name, value := range options {
		if err := validateRequestOption(kind, "file "+kind, name, value, seen); err != nil {
			return "", err
		}
	}
	return encodeRequestOptions(options)
}

func encodeRequestOptions(options map[string]string) (string, error) {
	data, err := json.Marshal(options)
	if err != nil {
		return "", ErrFailMarshal(err)
	}

	return string(data), nil
}

func validateRequestOption(kind, source, name, value string, seen map[string]struct{}) error {
	if !httpguts.ValidHeaderFieldName(name) {
		return utils.ErrFlagsInvalid(fmt.Errorf("invalid name for %s: %q is not a valid token", source, name))
	}
	key := name
	if kind == "header" {
		key = strings.ToLower(name)
	}
	if _, exists := seen[key]; exists {
		return utils.ErrFlagsInvalid(fmt.Errorf("duplicate value for %s: %q", source, name))
	}
	seen[key] = struct{}{}

	switch kind {
	case "header":
		if !httpguts.ValidHeaderFieldValue(value) {
			return utils.ErrFlagsInvalid(fmt.Errorf("invalid value for %s %q: a header value may not contain control characters such as CR or LF", source, name))
		}
	case "cookie":
		if !isValidCookieValue(value) {
			return utils.ErrFlagsInvalid(fmt.Errorf("invalid value for %s %q: a cookie value may not contain spaces, commas, semicolons, backslashes, double quotes or control characters", source, name))
		}
	}
	return nil
}

// isValidCookieValue reports whether v is a valid RFC 6265 cookie value: a run of
// cookie-octets, optionally wrapped in a single pair of double quotes. "abc=def"
// is valid; a value with a space, comma, semicolon, backslash or control
// character is not.
func isValidCookieValue(v string) bool {
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		v = v[1 : len(v)-1]
	}
	for i := 0; i < len(v); i++ {
		b := v[i]
		// cookie-octet = %x21 / %x23-2B / %x2D-3A / %x3C-5B / %x5D-7E
		switch {
		case b == 0x21,
			b >= 0x23 && b <= 0x2B,
			b >= 0x2D && b <= 0x3A,
			b >= 0x3C && b <= 0x5B,
			b >= 0x5D && b <= 0x7E:
			continue
		default:
			return false
		}
	}
	return true
}

// createPerformanceProfile creates a new performance profile on the Meshery server
// using resolved and validated parameters.
func createPerformanceProfile(mctlCfg *config.MesheryCtlConfig, fileParams *PerformanceTestParams) (string, string, error) {
	utils.Log.Debug("Creating new performance profile inside function")

	if profileName == "" {
		return "", "", ErrNoProfileName()
	}

	params, err := resolvePerformanceParams(currentFlagParams(), fileParams, nil, true)
	if err != nil {
		return "", "", err
	}
	params.ApplyToGlobals()

	convReq, _ := strconv.Atoi(concurrentRequests)
	convQPS, _ := strconv.Atoi(qps)

	values := map[string]interface{}{
		"concurrentRequest": convReq,
		"duration":          testDuration,
		"endpoints":         []string{testURL},
		"loadGenerators":    []string{loadGenerator},
		"name":              profileName,
		"qps":               convQPS,
		"serviceMesh":       testMesh,
		"requestBody":       loadTestBody,
		"requestCookies":    requestCookies,
		"requestHeaders":    requestHeaders,
		"contentType":       contentType,
	}

	metadata, err := profileMetadataFromFlags()
	if err != nil {
		return "", "", err
	}
	if len(metadata) > 0 {
		values["metadata"] = metadata
	}

	jsonValue, err := json.Marshal(values)
	if err != nil {
		return "", "", ErrFailMarshal(err)
	}

	response, err := savePerformanceProfile(mctlCfg, jsonValue)
	if err != nil {
		return "", "", err
	}

	profileID = response.ID.String()
	profileName = response.Name

	utils.Log.Debug("New profile created")
	return profileID, profileName, nil
}

// profileMetadataFromFlags returns the profile metadata set by --options and
// --cert-path. It is empty when neither flag is set.
func profileMetadataFromFlags() (map[string]interface{}, error) {
	metadata := map[string]interface{}{}

	if additionalOptions != "" {
		options := additionalOptions
		// Check if the additional options are a filepath or a string
		if _, err := os.Stat(options); err == nil {
			optFile, err := os.ReadFile(options)
			if err != nil {
				return nil, ErrReadFilepath(errors.Wrap(err, "unable to read options file. "))
			}
			options = string(optFile)
		}

		// Check if the additional options are valid json
		if !govalidator.IsJSON(options) {
			return nil, ErrInvalidJSONFile()
		}

		metadata["additional_options"] = options
	}

	if certPath != "" {
		certFile, err := os.ReadFile(certPath)
		if err != nil {
			return nil, ErrReadFilepath(errors.New("Unable to read certificate file. " + err.Error()))
		}

		metadata["ca_certificate"] = map[string]interface{}{
			"name": filepath.Base(certPath),
			"file": string(certFile),
		}
	}

	return metadata, nil
}

// applyMetadataFlagsToProfile saves --options and --cert-path to an existing
// profile. The server reads both from the saved profile when a test runs, so
// they have no effect unless the profile is updated first.
func applyMetadataFlagsToProfile(mctlCfg *config.MesheryCtlConfig, profileID string) error {
	metadata, err := profileMetadataFromFlags()
	if err != nil {
		return err
	}
	if len(metadata) == 0 {
		return nil
	}

	// Saving replaces the whole profile and the profile list leaves out fields
	// such as the schedule, so start from the full profile.
	profile, err := api.Fetch[perfprofile.PerformanceProfile]("api/performance/profiles/" + profileID)
	if err != nil {
		return err
	}

	updatedMetadata := make(map[string]any, len(profile.Metadata)+len(metadata))
	maps.Copy(updatedMetadata, profile.Metadata)
	maps.Copy(updatedMetadata, metadata)
	profile.Metadata = updatedMetadata

	jsonValue, err := json.Marshal(profile)
	if err != nil {
		return ErrFailMarshal(err)
	}

	if _, err := savePerformanceProfile(mctlCfg, jsonValue); err != nil {
		return err
	}

	utils.Log.Infof("Updated performance profile %s with the provided options", profile.Name)
	return nil
}

// savePerformanceProfile creates a profile, or updates the existing one when
// the payload carries its id, and returns the profile the server saved.
func savePerformanceProfile(mctlCfg *config.MesheryCtlConfig, payload []byte) (*perfprofile.PerformanceProfile, error) {
	req, err := utils.NewRequest("POST", mctlCfg.GetBaseMesheryURL()+"/api/performance/profiles", bytes.NewBuffer(payload))
	if err != nil {
		return nil, err
	}

	resp, err := utils.MakeRequest(req)
	if err != nil {
		return nil, ErrPerfProfileServer(err)
	}

	var response *perfprofile.PerformanceProfile

	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, utils.ErrReadResponseBody(err)
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		serverErrMsg := strings.TrimSpace(string(body))
		if serverErrMsg == "" {
			serverErrMsg = fmt.Sprintf("server returned status: %s", resp.Status)
		}
		return nil, ErrPerfProfileServer(errors.New(serverErrMsg))
	}

	err = json.Unmarshal(body, &response)
	if err != nil {
		return nil, ErrFailUnmarshal(err)
	}

	if response == nil {
		return nil, ErrPerfProfileServer(errors.New("server returned empty performance profile"))
	}

	return response, nil
}

// PerformanceTestParams holds the consolidated performance test parameters
// resolved across CLI flags, configuration files, and performance profiles.
type PerformanceTestParams struct {
	Name               string
	URL                string
	Mesh               string
	QPS                string
	ConcurrentRequests string
	Duration           string
	LoadGenerator      string
	Body               string
	bodyLiteral        bool
	Headers            map[string]string
	Cookies            map[string]string
	ContentType        string
}

// FallbackWith populates unset fields in p with non-empty values from fallback.
func (p *PerformanceTestParams) FallbackWith(fallback PerformanceTestParams) {
	if p.Name == "" {
		p.Name = fallback.Name
	}
	if p.URL == "" {
		p.URL = fallback.URL
	}
	if p.Mesh == "" {
		p.Mesh = fallback.Mesh
	}
	if p.QPS == "" {
		p.QPS = fallback.QPS
	}
	if p.ConcurrentRequests == "" {
		p.ConcurrentRequests = fallback.ConcurrentRequests
	}
	if p.Duration == "" {
		p.Duration = fallback.Duration
	}
	if p.LoadGenerator == "" {
		p.LoadGenerator = fallback.LoadGenerator
	}
	if p.Body == "" && fallback.Body != "" {
		p.Body = fallback.Body
		p.bodyLiteral = fallback.bodyLiteral
	}
}

// Validate validates the parameters: URL must be non-empty and valid,
// Duration (when set) must be accepted by splitTestDuration, QPS and
// ConcurrentRequests must be integers of 0 or more, and Body if pointing to an
// existing file on disk is loaded into memory unless already a literal payload.
func (p *PerformanceTestParams) Validate() error {
	if p.URL == "" {
		return ErrNoTestURL()
	}
	if !govalidator.IsURL(p.URL) {
		return ErrNotValidURL()
	}
	if p.Duration != "" {
		if _, _, err := splitTestDuration(p.Duration); err != nil {
			return err
		}
	}
	if p.QPS != "" {
		if n, err := strconv.Atoi(p.QPS); err != nil || n < 0 {
			return ErrConvertQPS()
		}
	}
	if p.ConcurrentRequests != "" {
		if n, err := strconv.Atoi(p.ConcurrentRequests); err != nil || n < 0 {
			return ErrConvertConcurrentRequest()
		}
	}
	if p.Body != "" && !p.bodyLiteral {
		if _, err := os.Stat(p.Body); err == nil {
			utils.Log.Info("Reading test body from file")
			bodyFile, err := os.ReadFile(p.Body)
			if err != nil {
				return ErrReadFilepath(err)
			}
			p.Body = string(bodyFile)
			p.bodyLiteral = true
		}
	}
	return nil
}

// ApplyToGlobals updates the package-level variables with the values in p.
func (p *PerformanceTestParams) ApplyToGlobals() {
	testName = p.Name
	testURL = p.URL
	testMesh = p.Mesh
	qps = p.QPS
	concurrentRequests = p.ConcurrentRequests
	testDuration = p.Duration
	loadGenerator = p.LoadGenerator
	loadTestBody = p.Body
}

// currentFlagParams returns the parameters currently set by command-line flags.
func currentFlagParams() PerformanceTestParams {
	return PerformanceTestParams{
		Name:               testName,
		URL:                testURL,
		Mesh:               testMesh,
		QPS:                qps,
		ConcurrentRequests: concurrentRequests,
		Duration:           testDuration,
		LoadGenerator:      loadGenerator,
		Body:               loadTestBody,
	}
}

// defaultProfileParams returns standard default parameters used for performance tests.
func defaultProfileParams() PerformanceTestParams {
	return PerformanceTestParams{
		Mesh:               "None",
		QPS:                "0",
		ConcurrentRequests: "1",
		Duration:           "30s",
		LoadGenerator:      "fortio",
	}
}

// parseSMPConfigFile reads and parses an SMP test configuration file into PerformanceTestParams.
func parseSMPConfigFile(path string) (PerformanceTestParams, error) {
	testConfig, smpConfig, err := loadSMPConfigFile(path)
	if err != nil {
		return PerformanceTestParams{}, err
	}

	// Decode rps and connections into pointer fields so omitted keys stay empty
	// for profile/default fallback while explicit zero values remain "0".
	var presence struct {
		Test *struct {
			Clients []struct {
				Rps         *int `json:"rps"`
				Connections *int `json:"connections"`
			} `json:"clients"`
		} `json:"test"`
	}
	if err = yaml.Unmarshal(smpConfig, &presence); err != nil {
		return PerformanceTestParams{}, ErrFailUnmarshalFile(err)
	}

	client := testConfig.Config.Clients[0]
	params := PerformanceTestParams{
		Name:          testConfig.Config.Name,
		URL:           firstString(client.EndpointUrls),
		Mesh:          testConfig.ServiceMesh,
		Duration:      testConfig.Config.Duration,
		LoadGenerator: client.LoadGenerator,
		Body:          client.Body,
		bodyLiteral:   true,
		Headers:       client.Headers,
		Cookies:       client.Cookies,
		ContentType:   client.ContentType,
	}
	if presence.Test != nil && len(presence.Test.Clients) > 0 {
		if presence.Test.Clients[0].Rps != nil {
			params.QPS = strconv.Itoa(*presence.Test.Clients[0].Rps)
		}
		if presence.Test.Clients[0].Connections != nil {
			params.ConcurrentRequests = strconv.Itoa(*presence.Test.Clients[0].Connections)
		}
	}

	return params, nil
}

// extractProfileParams converts a PerformanceProfile into PerformanceTestParams.
func extractProfileParams(p perfprofile.PerformanceProfile) PerformanceTestParams {
	return PerformanceTestParams{
		URL:                firstString(p.Endpoints),
		Mesh:               p.ServiceMesh,
		QPS:                strconv.Itoa(p.QPS),
		ConcurrentRequests: strconv.Itoa(p.ConcurrentRequest),
		Duration:           p.Duration,
		LoadGenerator:      firstString(p.LoadGenerators),
		Body:               p.RequestBody,
		bodyLiteral:        true,
	}
}

// resolvePerformanceParams consolidates performance test parameters across CLI flags,
// an optional SMP configuration file, an optional performance profile, and defaults.
// Precedence: Flags > File > Profile > Defaults.
func resolvePerformanceParams(flags PerformanceTestParams, fileParams *PerformanceTestParams, profile *perfprofile.PerformanceProfile, applyDefaults bool) (PerformanceTestParams, error) {
	resolved := flags

	if fileParams != nil {
		resolved.FallbackWith(*fileParams)
	}

	if profile != nil {
		resolved.FallbackWith(extractProfileParams(*profile))
	}

	if applyDefaults {
		resolved.FallbackWith(defaultProfileParams())
	}

	if resolved.Name == "" {
		utils.Log.Debug("Test Name not provided")
		resolved.Name = utils.StringWithCharset(8)
		utils.Log.Debug("Using random test name: ", resolved.Name)
	}

	if err := resolved.Validate(); err != nil {
		return PerformanceTestParams{}, err
	}

	return resolved, nil
}
