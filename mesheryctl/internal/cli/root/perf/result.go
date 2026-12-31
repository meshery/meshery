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
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/gofrs/uuid"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	core "github.com/meshery/schemas/models/core"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// millisecondsPerSecond converts fortio's durations, reported in seconds.
const millisecondsPerSecond = 1000

// formatQPS renders a recorded rate to three decimals with trailing zeros
// trimmed, so 0.9965 shows as 0.997 and 300 stays 300 rather than 0 / 300.
func formatQPS(qps float64) string {
	return strconv.FormatFloat(math.Round(qps*1000)/1000, 'f', -1, 64)
}

// formatLatency renders a latency percentile in milliseconds, or "N/A" when
// the percentile was not reported so missing data is distinct from 0 ms.
func formatLatency(v *float64) string {
	if v == nil {
		return "N/A"
	}
	return strconv.FormatFloat(*v, 'f', -1, 64)
}

// formatRunDuration formats the runner's elapsed nanoseconds as seconds.
func formatRunDuration(ns uint64) string {
	if ns == 0 {
		return "N/A"
	}
	const millisecond = uint64(time.Millisecond)
	ms := ns / millisecond
	if ns%millisecond >= millisecond/2 {
		ms++
	}
	seconds := strconv.FormatUint(ms/millisecondsPerSecond, 10)
	if fraction := ms % millisecondsPerSecond; fraction != 0 {
		seconds += "." + strings.TrimRight(fmt.Sprintf("%03d", fraction), "0")
	}
	return seconds + "s"
}

type latencyPercentiles struct {
	P50 *float64
	P90 *float64
	P99 *float64
}

type resultStruct struct {
	Name        string
	StartTime   *time.Time
	LatenciesMs *models.LatenciesMs
	// Percentiles is authoritative for P50/P90/P99; the matching LatenciesMs fields are left unset.
	Percentiles   latencyPercentiles
	QPS           float64
	URL           string
	Owner         *core.Uuid
	Duration      string
	MesheryID     *core.Uuid
	LoadGenerator string
	RetCodes      map[string]int64
}

var (
	pageNumber       int
	viewSingleResult bool
)

var linkDocPerfResult = map[string]string{
	"link":    "![perf-result-usage](../../../images/perf-result.png)",
	"caption": "Usage of mesheryctl perf result",
}

var resultCmd = &cobra.Command{
	Use:   "result [profile-name]",
	Short: "List performance test results",
	Long: `List all the available test results of a performance profile.
	Duration is the runner's measured elapsed time in seconds, rounded to the nearest millisecond. A missing or zero measurement displays as N/A.
	Find more information at: https://docs.meshery.io/reference/mesheryctl/perf/result`,
	Args: cobra.MinimumNArgs(0),
	Example: `
// List Test results (maximum 25 results)
mesheryctl perf result saturday-profile

// View other set of performance results with --page (maximum 25 results)
mesheryctl perf result saturday-profile --page 2

// View single performance result with detailed information
mesheryctl perf result saturday-profile --view
`,
	Annotations: linkDocPerfResult,
	PreRunE: func(cmd *cobra.Command, args []string) error {
		if pageNumber < 1 {
			return utils.ErrFlagsInvalid(fmt.Errorf("invalid value for --page '%d'", pageNumber))
		}
		if pageSize < 1 {
			return utils.ErrFlagsInvalid(fmt.Errorf("invalid value for --pagesize '%d'", pageSize))
		}
		// Check for valid output Format
		if outputFormatFlag != "" {
			return display.ValidateOutputFormat(outputFormatFlag)
		}
		return nil
	},

	RunE: func(cmd *cobra.Command, args []string) error {
		// used for searching performance profile
		var profileID string
		// setting up for error formatting
		cmdUsed = cmd.Name()

		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}

		// Throw error if a profile name is not provided
		if len(args) == 0 {
			return ErrNoProfileName()
		}

		rawProfileName := strings.Join(args, " ")

		profiles, err := fetchAllPerformanceProfiles(mctlCfg.GetBaseMesheryURL(), rawProfileName)
		if err != nil {
			utils.Log.Error(err)
			return err
		}

		profiles = filterExactProfiles(profiles, rawProfileName)

		if len(profiles) == 0 {
			return ErrNoProfileFound()
		}

		data := profilesToStringArrays(profiles)

		if len(profiles) == 1 {
			// found only one profile with matching name
			profileID = data[0][1]
		} else {
			// user prompt to select profile
			selectedProfileIndex, err := userPrompt("profile", "Found multiple profiles with given name, select a profile", data)
			if err != nil {
				return ErrUserPrompt(err)
			}
			// ids got shifted with 1 in userPrompt()
			profileID = data[selectedProfileIndex][2]
		}

		results, _, err := fetchPerformanceProfileResults(mctlCfg.GetBaseMesheryURL(), profileID, pageSize, pageNumber-1)
		if err != nil {
			return ErrPerformanceProfileResult(err)
		}

		if len(results) == 0 {
			// Only the human-readable path short-circuits. With -o json/yaml an empty
			// list is still a valid document, so fall through to the formatter.
			if outputFormatFlag == "" {
				utils.Log.Info("No test results to display")
				return nil
			}
			// A nil slice would serialise as null rather than [].
			results = []models.PerformanceResult{}
		}

		// get performance results in format of string arrays and resultStruct
		data, expandedData := performanceResultsToStringArrays(results)

		if outputFormatFlag != "" {
			outputFormatterFactory := display.OutputFormatterFactory[[]models.PerformanceResult]{}
			outputFormatter, err := outputFormatterFactory.New(strings.ToLower(outputFormatFlag), results)
			if err != nil {
				return err
			}

			if err := outputFormatter.Display(); err != nil {
				return err
			}
		} else if !viewSingleResult { // print all results
			utils.PrintToTable([]string{"NAME", "MESH", "QPS", "DURATION", "FAILED", "P50 (MS)", "P99.9 (MS)", "START-TIME"}, data, nil)
		} else {
			index := 0
			// if more than one result exist ask for index
			if len(data) > 1 {
				index, err = userPrompt("result", "Select Performance-test result to expand", data)
				if err != nil {
					return err
				}
			}
			a := expandedData[index]
			out := cmd.OutOrStdout()
			var writeErr error
			printf := func(format string, args ...any) {
				if writeErr == nil {
					_, writeErr = fmt.Fprintf(out, format, args...)
				}
			}
			printf("Name: %v\n", a.Name)
			ownerStr := "None"
			if a.Owner != nil && *a.Owner != uuid.Nil {
				ownerStr = a.Owner.String()
			}
			printf("Owner: %s\n", ownerStr)
			printf("Endpoint: %v\n", a.URL)
			printf("QPS: %s\n", formatQPS(a.QPS))
			printf("Test run duration: %v\n", a.Duration)
			if failed, total := countFailedRequests(a.RetCodes); total > 0 {
				printf("Failed requests: %d of %d (%s)\n", failed, total, formatStatusCodes(a.RetCodes))
			}
			printf(
				"Latencies _ms: Avg: %v, Max: %v, Min: %v, P50: %s, P90: %s, P99: %s\n",
				a.LatenciesMs.Average,
				a.LatenciesMs.Max,
				a.LatenciesMs.Min,
				formatLatency(a.Percentiles.P50),
				formatLatency(a.Percentiles.P90),
				formatLatency(a.Percentiles.P99),
			)
			startTimeStr := "None"
			if a.StartTime != nil {
				startTimeStr = a.StartTime.Format("2006-01-02 15:04:05")
			}
			printf("Start Time: %s\n", startTimeStr)
			mesheryIDStr := "None"
			if a.MesheryID != nil && *a.MesheryID != uuid.Nil {
				mesheryIDStr = a.MesheryID.String()
			}
			printf("Meshery ID: %v\n", mesheryIDStr)
			printf("Load Generator: %v\n", a.LoadGenerator)
			if writeErr != nil {
				return writeErr
			}
		}
		return nil
	},
}

// Fetch results for a specific profile
func fetchPerformanceProfileResults(baseURL, profileID string, pageSize, pageNumber int) ([]models.PerformanceResult, []byte, error) {
	// Decode into a value, not a pointer: a response body of null leaves a value
	// as an empty page, but would leave a pointer nil for the next line to crash on.
	var response models.PerformanceResultsAPIResponse

	url := baseURL + "/api/user/performance/profiles/" + profileID + "/results"

	tempURL := fmt.Sprintf("%s?pagesize=%d&page=%d", url, pageSize, pageNumber)

	req, err := utils.NewRequest("GET", tempURL, nil)
	if err != nil {
		return nil, nil, err
	}

	resp, err := utils.MakeRequest(req)
	if err != nil {
		return nil, nil, err
	}

	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, nil, utils.ErrReadResponseBody(err)
	}
	err = json.Unmarshal(body, &response)
	if err != nil {
		return nil, nil, ErrFailUnmarshal(err)
	}
	return response.Results, body, nil
}

// change performance results into string arrays(for tabular format printing) and profileStruct (to print single performance result)
func performanceResultsToStringArrays(results []models.PerformanceResult) ([][]string, []resultStruct) {
	var data [][]string
	var expendedData []resultStruct

	// append data for single profile
	for _, result := range results {
		serviceMesh := "No Mesh"
		p50 := ""
		p99_9 := ""

		if result.Mesh != "" {
			serviceMesh = result.Mesh
		}
		qps := formatQPS(result.RunnerResults.QPS)
		duration := formatRunDuration(result.RunnerResults.ActualDuration)
		percentiles := result.RunnerResults.DurationHistogram.Percentiles
		// percentileValue looks a percentile up by its Percentile field
		// instead of by slice position, so a list in any order (or with
		// extra entries such as wrk2's 99.99/99.999) still maps each value
		// to the right percentile.
		percentileValue := func(want float64) (float64, bool) {
			for _, p := range percentiles {
				if p.Percentile == want {
					return p.Value, true
				}
			}
			return 0, false
		}
		pctMs := func(want float64) *float64 {
			if v, ok := percentileValue(want); ok {
				ms := v * millisecondsPerSecond
				return &ms
			}
			return nil
		}
		p50Ms := pctMs(50)
		p90Ms := pctMs(90)
		p99Ms := pctMs(99)
		if p50Ms != nil {
			p50 = fmt.Sprintf("%.8f", *p50Ms)
		}
		if v, ok := percentileValue(99.9); ok {
			p99_9 = fmt.Sprintf("%.8f", v*millisecondsPerSecond)
		}
		startTime := "None"
		if result.TestStartTime != nil {
			startTime = result.TestStartTime.Format("2006-01-02 15:04:05")
		}
		data = append(data, []string{result.Name, serviceMesh, qps, duration, formatFailedRequests(result.RunnerResults.RetCodes), p50, p99_9, startTime})

		// append data for extended output
		name := "None"
		owner := uuid.Nil
		mesheryid := uuid.Nil
		url := "None"
		loadGenerator := "None"

		if result.Owner != nil {
			owner = *result.Owner
		}

		if result.MesheryID != nil {
			mesheryid = *result.MesheryID
		}

		if result.Name != "" {
			name = result.Name
		}

		if result.RunnerResults.URL != "" {
			url = result.RunnerResults.URL
		}

		if result.RunnerResults.LoadGenerator != "" {
			loadGenerator = result.RunnerResults.LoadGenerator
		}

		a := resultStruct{
			Name:     name,
			Owner:    &owner,
			URL:      url,
			QPS:      result.RunnerResults.QPS,
			Duration: duration,
			LatenciesMs: &models.LatenciesMs{
				Average: result.RunnerResults.DurationHistogram.Average * millisecondsPerSecond,
				Max:     result.RunnerResults.DurationHistogram.Max * millisecondsPerSecond,
				Min:     result.RunnerResults.DurationHistogram.Min * millisecondsPerSecond,
			},
			Percentiles: latencyPercentiles{
				P50: p50Ms,
				P90: p90Ms,
				P99: p99Ms,
			},
			StartTime:     result.TestStartTime,
			MesheryID:     &mesheryid,
			LoadGenerator: loadGenerator,
			RetCodes:      result.RunnerResults.RetCodes,
		}

		expendedData = append(expendedData, a)
	}

	return data, expendedData
}

func init() {
	resultCmd.Flags().BoolVarP(&viewSingleResult, "view", "", false, "(optional) View single performance results with more info")
	resultCmd.Flags().IntVarP(&pageNumber, "page", "p", 1, "(optional) List next set of performance results with --page (default = 1)")
	resultCmd.Flags().IntVarP(&pageSize, "pagesize", "s", 25, "(optional) Number of performance results to be displayed per page (default = 25)")
	resultCmd.Flags().IntVar(&pageSize, "page-size", 25, "(optional) Number of performance results to be displayed per page")
	_ = resultCmd.Flags().MarkHidden("page-size")
}
