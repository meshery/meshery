package models

import (
	"encoding/json"
	"fmt"
	"time"

	"fortio.org/fortio/fhttp"
	"fortio.org/fortio/periodic"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/schemas/models/core"
)

// LoadGenerator - represents the load generator type
type LoadGenerator string

const (
	// FortioLG - represents the Fortio load generator. fortio is the only
	// supported load generator; legacy/unknown generator identifiers run
	// on fortio.
	FortioLG LoadGenerator = "fortio"
)

// Name - retrieves a string value for the generator
func (l LoadGenerator) Name() string {
	return string(l)
}

// SupportedLoadTestMethods - represents the load test method type
type SupportedLoadTestMethods int

const (
	// HTTP Load Test
	HTTP SupportedLoadTestMethods = 1

	// gRPC Load Test
	// gRPC SupportedLoadTestMethods = 2

	// TCP Load Test
	TCP SupportedLoadTestMethods = 3
)

// LoadTestOptions represents the load test options
type LoadTestOptions struct {
	Name     string
	Location string
	URL      string

	HTTPQPS float64

	HTTPNumThreads int

	Headers     *map[string]string
	Cookies     *map[string]string
	Body        []byte
	ContentType string

	IsInsecure bool
	Duration   time.Duration

	LoadGenerator LoadGenerator

	SupportedLoadTestMethods SupportedLoadTestMethods

	Cert, Key, CACert string

	AllowInitialErrors bool

	Options string

	// Values required for fortio gRPC health & ping test
	GRPCStreamsCount int
	GRPCDoHealth     bool
	GRPCHealthSvc    string
	GRPCDoPing       bool
	GRPCPingDelay    time.Duration
}

// LoadTestStatus - used for representing load test status
type LoadTestStatus string

const (
	// LoadTestError - respresents an error status
	LoadTestError LoadTestStatus = "error"

	// LoadTestInfo - represents a info status
	LoadTestInfo LoadTestStatus = "info"

	// LoadTestSuccess - represents a success status
	LoadTestSuccess LoadTestStatus = "success"

	// LoadTestComplete - represents the end of a load-test execution
	LoadTestComplete LoadTestStatus = "complete"
)

// LoadTestResponse - used to bundle the response with status to the client
type LoadTestResponse struct {
	Status  LoadTestStatus `json:"status,omitempty"`
	Message string         `json:"message,omitempty"`
	Result  *MesheryResult `json:"result,omitempty"`
}

// MesheryResult - represents the results from Meshery test run to be shipped
type MesheryResult struct {
	ID                 core.Uuid              `json:"mesheryId,omitempty"`
	Name               string                 `json:"name,omitempty"`
	Mesh               string                 `json:"mesh,omitempty"`
	PerformanceProfile *core.Uuid             `json:"performanceProfile,omitempty"`
	TestID             string                 `json:"testId"`
	Result             map[string]interface{} `json:"runnerResults,omitempty" gorm:"type:JSONB"`

	ServerMetrics     interface{} `json:"serverMetrics,omitempty" gorm:"type:JSONB"`
	ServerBoardConfig interface{} `json:"serverBoardConfig,omitempty" gorm:"type:JSONB"`

	TestStartTime          *time.Time         `json:"testStartTime,omitempty"`
	PerformanceProfileInfo PerformanceProfile `json:"-" gorm:"constraint:OnDelete:SET NULL;foreignKey:PerformanceProfile"`

	UpdatedAt string `json:"updatedAt,omitempty"`
	CreatedAt string `json:"createdAt,omitempty"`
	Owner     string `json:"owner,omitempty"`
}

// ConvertToSpec - converts meshery result to SMP
func (m *MesheryResult) ConvertToSpec(log logger.Handler) (*PerformanceSpec, error) {
	if m == nil || m.Result == nil {
		return nil, ErrResultData()
	}

	b := &PerformanceSpec{
		Latencies: &LatenciesMs{},
	}

	if log != nil {
		log.Debug(fmt.Sprintf("retcodes: %+v, %T", m.Result["RetCodes"], m.Result["RetCodes"]))
		log.Debug(fmt.Sprintf("result to be converted: %+v", m))
	}

	runType, ok := m.Result["RunType"].(string)
	if !ok || runType != "HTTP" {
		return nil, fmt.Errorf("unsupported or missing RunType %q", fmt.Sprint(m.Result["RunType"]))
	}

	httpResults := &fhttp.HTTPRunnerResults{}
	resJ, err := json.Marshal(m.Result)
	if err != nil {
		return nil, ErrMarshal(err, "Perf Results")
	}
	if err := json.Unmarshal(resJ, httpResults); err != nil {
		return nil, ErrUnmarshal(err, "Perf Results")
	}

	if log != nil {
		log.Debug(fmt.Sprintf("httpresults: %+v", httpResults))
	}

	var results periodic.HasRunnerResult = httpResults
	result := results.Result()
	if result == nil {
		return nil, ErrResultData()
	}

	// b.SMPVersion = MoreDetails.SmiVersion
	b.SMPVersion = "test_smp_version"
	b.id = "test_id"
	b.labels = map[string]string{"test_label": "test_value"}
	b.StartTime = result.StartTime
	b.EndTime = result.StartTime.Add(result.ActualDuration)
	if result.DurationHistogram != nil {
		b.Latencies = &LatenciesMs{
			Min:     result.DurationHistogram.Min,
			Max:     result.DurationHistogram.Max,
			Average: result.DurationHistogram.Avg,
		}
		for _, p := range result.DurationHistogram.Percentiles {
			switch p.Percentile {
			case 50:
				b.Latencies.P50 = p.Value
			case 90:
				b.Latencies.P90 = p.Value
			case 99:
				b.Latencies.P99 = p.Value
			}
		}
	}
	b.ActualQPS = result.ActualQPS
	b.DetailsURI = "test_details"
	b.TestID = "test_test_id"
	b.MeshConfigID = "test_meshconfigID"
	b.EnvID = "test_envID"
	// b.LoadGenerator = loadGenerator
	// b.Client.Connections = result.NumThreads
	// b.Client.Internal = false

	// k8sI, ok := m.Result["kubernetes"]
	// if ok {
	// 	k8s, _ := k8sI.(map[string]interface{})
	// 	b.Env.Kubernetes, _ = k8s["server_version"].(string)
	// 	nodesI, okk := k8s["nodes"]
	// 	if okk {
	// 		nodes, okkk := nodesI.([]*K8SNode)
	// 		if okkk {
	// 			b.Env.NodeCount = len(nodes)
	// 		}
	// 	}
	// }
	return b, nil
}
