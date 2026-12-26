// Package handlers :  collection of handlers (aka "HTTP middleware")
package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"net/url"
	"os"

	"strconv"
	"strings"
	"sync"
	"time"

	"fortio.org/fortio/periodic"
	yaml "github.com/ghodss/yaml"
	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/helpers"
	"github.com/meshery/meshery/server/helpers/utils"
	"github.com/meshery/meshery/server/models"
	meshkiterrors "github.com/meshery/meshkit/errors"
	pkgerrors "github.com/pkg/errors"
	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
)

// loadTestStreamWriteTimeout bounds each frame write on a load test run's SSE
// stream. The server sets no WriteTimeout, so without it a client that stops
// reading could block a write indefinitely.
const loadTestStreamWriteTimeout = 30 * time.Second

type loadTestTarget struct {
	clientIndex int
	options     *models.LoadTestOptions
}

// LoadTestUsingSMPHandler runs the load test with the given parameters and SMP
func (h *Handler) LoadTestUsingSMPHandler(w http.ResponseWriter, req *http.Request, prefObj *models.Preference, _ *models.User, provider models.Provider) {
	// if req.Method != http.MethodPost && req.Method != http.MethodGet {
	// 	w.WriteHeader(http.StatusNotFound)
	// 	return
	// }

	if !h.requireProvider(w, provider) {
		return
	}

	// Read the SMP File
	body, err := io.ReadAll(req.Body)
	if err != nil {
		if h != nil && h.log != nil {
			h.log.Error(ErrRequestBody(err))
		}
		writeMeshkitError(w, ErrRequestBody(err), http.StatusBadRequest)
		return
	}

	if req.Header.Get("Content-Type") == "application/json" {
		body, err = yaml.JSONToYAML(body)
		if err != nil {
			if h != nil && h.log != nil {
				h.log.Error(models.ErrUnmarshal(err, "performance test config"))
			}
			writeMeshkitError(w, models.ErrUnmarshal(err, "performance test config"), http.StatusBadRequest)
			return
		}
	}

	jsonBytes, err := yaml.YAMLToJSON(body)
	if err != nil {
		if h != nil && h.log != nil {
			h.log.Error(models.ErrUnmarshal(err, "performance test config"))
		}
		writeMeshkitError(w, models.ErrUnmarshal(err, "performance test config"), http.StatusBadRequest)
		return
	}

	perfTest := &models.PerformanceTestConfigFile{}
	if err := json.Unmarshal(jsonBytes, perfTest); err != nil {
		if h != nil && h.log != nil {
			h.log.Error(ErrParseBool(err, "provided input"))
		}
		writeMeshkitError(w, ErrParseBool(err, "provided input"), http.StatusBadRequest)
		return
	}

	// Guard against a missing/empty "test" config before dereferencing it
	// below (name, id, duration, clients[0]); a malformed body must not panic.
	if perfTest == nil || perfTest.Config == nil || len(perfTest.Config.Clients) == 0 {
		err := fmt.Errorf("request body is missing the required \"test\" performance configuration or load-test clients")
		if h != nil && h.log != nil {
			h.log.Error(models.ErrUnmarshal(err, "performance test config"))
		}
		writeMeshkitError(w, models.ErrUnmarshal(err, "performance test config"), http.StatusBadRequest)
		return
	}

	// testName - should be loaded from the file and updated with a random string appended to the end of the name
	testName := perfTest.Config.Name
	if testName == "" {
		blankNameErr := ErrBlankName(nil)
		if h != nil && h.log != nil {
			h.log.Error(blankNameErr)
		}
		writeMeshkitError(w, blankNameErr, http.StatusBadRequest)
		return
	}

	// The technology under test is identified by a Meshery Registry model
	// name (free-form string), replacing the constraining SMP service-mesh enum.
	meshName := perfTest.ServiceMesh

	profileID := perfTest.Config.ID

	loadTestOptions := &models.LoadTestOptions{}

	testDuration, err := time.ParseDuration(perfTest.Config.Duration)
	if err != nil {
		if h != nil && h.log != nil {
			h.log.Error(ErrParseDuration)
		}
		writeMeshkitError(w, ErrParseDuration, http.StatusBadRequest)
		return
	}
	loadTestOptions.Duration = testDuration
	if loadTestOptions.Duration.Seconds() <= 0 {
		loadTestOptions.Duration = time.Second
	}

	loadTestOptions.Name = testName
	// fortio is the only supported load generator. Any generator carried by
	// an existing profile (including the removed "wrk2") runs on fortio.
	loadTestOptions.LoadGenerator = models.FortioLG
	loadTestOptions.AllowInitialErrors = true

	targets, err := buildLoadTestTargets(perfTest, loadTestOptions)
	if err != nil {
		if h != nil && h.log != nil {
			h.log.Error(err)
		}
		if invalidURL, ok := err.(invalidLoadTestEndpointError); ok {
			writeMeshkitError(w, ErrInvalidLTURL(invalidURL.endpoint), http.StatusBadRequest)
			return
		}
		writeMeshkitError(w, models.ErrUnmarshal(err, "performance test config"), http.StatusBadRequest)
		return
	}
	h.loadTestHelperHandler(w, req, profileID, testName, meshName, "", prefObj, targets, provider)
}

type invalidLoadTestEndpointError struct {
	endpoint string
	reason   error
}

func (e invalidLoadTestEndpointError) Error() string {
	if e.reason != nil {
		return ErrInvalidLTURL(fmt.Sprintf("%s (%v)", e.endpoint, e.reason)).Error()
	}
	return ErrInvalidLTURL(e.endpoint).Error()
}

func buildLoadTestTargets(perfTest *models.PerformanceTestConfigFile, base *models.LoadTestOptions) ([]loadTestTarget, error) {
	var targets []loadTestTarget
	for clientIndex, client := range perfTest.Config.Clients {
		if len(client.EndpointUrls) == 0 {
			return nil, fmt.Errorf("client %d is missing load-test endpoint URLs", clientIndex+1)
		}
		for _, endpoint := range client.EndpointUrls {
			parsed, err := url.Parse(endpoint)
			if err != nil || !parsed.IsAbs() || parsed.Host == "" {
				return nil, invalidLoadTestEndpointError{endpoint: endpoint, reason: err}
			}
			options := *base
			options.URL = endpoint
			options.HTTPNumThreads = int(client.Connections)
			if options.HTTPNumThreads < 1 {
				options.HTTPNumThreads = 1
			}
			options.HTTPQPS = float64(client.Rps)
			if options.HTTPQPS < 0 {
				options.HTTPQPS = 0
			}
			targets = append(targets, loadTestTarget{clientIndex: clientIndex, options: &options})
		}
	}
	if len(targets) == 0 {
		return nil, fmt.Errorf("request body is missing load-test endpoint URLs")
	}
	return targets, nil
}

func (h *Handler) jsonToMap(headersString string) *map[string]string {
	headers := make(map[string]string)
	err := json.Unmarshal([]byte(headersString), &headers)
	if err != nil {
		return nil
	}
	return &headers
}

// parseLoadTestIntParam parses an optional integer query parameter, returning
// 0, true when absent or empty, and writing HTTP 400 if invalid.
func (h *Handler) parseLoadTestIntParam(w http.ResponseWriter, q url.Values, name string) (int, bool) {
	raw := q.Get(name)
	if raw == "" {
		return 0, true
	}
	val, err := strconv.Atoi(raw)
	if err != nil {
		if h != nil && h.log != nil {
			h.log.Error(ErrParseBool(err, name))
		}
		writeMeshkitError(w, ErrParseBool(err, name), http.StatusBadRequest)
		return 0, false
	}
	return val, true
}

// LoadTestHandler executes a performance load test with the provided parameters.
// It parses and validates query parameters and performance profile metadata, safely writes
// temporary CA certificate files when cert=true, ensures their file descriptors are closed
// and unlinked upon exit, and invokes the underlying load generator.
func (h *Handler) LoadTestHandler(w http.ResponseWriter, req *http.Request, prefObj *models.Preference, user *models.User, provider models.Provider) {
	cleanUpFiles := make([]string, 0)

	defer func() {
		for _, file := range cleanUpFiles {
			err := os.Remove(file)
			if err != nil {
				if h != nil && h.log != nil {
					h.log.Error(ErrCleanupCertificate(err, file))
				}
			}
		}
	}()
	body, err := io.ReadAll(req.Body)
	if err != nil {
		if h != nil && h.log != nil {
			h.log.Error(ErrRequestBody(err))
		}
		writeMeshkitError(w, ErrRequestBody(err), http.StatusBadRequest)
		return
	}

	isSSLCertificateProvided := req.URL.Query().Get("cert") == queryParamTrue

	// Validate profileID early so that a malformed or zero UUID is rejected
	// with HTTP 400 before SMP dispatch or provider checks.
	profileID := mux.Vars(req)["id"]
	if profileID != "" {
		key, err := uuid.FromString(profileID)
		if err != nil || key == uuid.Nil {
			invalidUUIDErr := models.ErrInvalidUUID(fmt.Errorf("invalid performance profile id: %q", profileID))
			if h != nil && h.log != nil {
				h.log.Error(invalidUUIDErr)
			}
			writeMeshkitError(w, invalidUUIDErr, http.StatusBadRequest)
			return
		}
	}

	/*
	 When "cert" query param is set the body contains self-signed certs
	 and not the SMP config, hence we shouldn't use SMP Handler,
	 if query param is unset/not present presence of body
	 if values have been passed as body we run test using SMP Handler
	*/
	if !isSSLCertificateProvided && string(body) != "" {
		if h != nil && h.log != nil {
			h.log.Info("Running test with SMP config")
		}
		req.Body = io.NopCloser(strings.NewReader(string(body)))
		h.LoadTestUsingSMPHandler(w, req, prefObj, user, provider)
		return
	}

	if !h.requireProvider(w, provider) {
		return
	}

	loadTestOptions := &models.LoadTestOptions{}

	performanceProfileData, err := provider.GetPerformanceProfile(req, profileID)
	if err != nil {
		obj := "performance profile"
		if errors.Is(err, gorm.ErrRecordNotFound) || meshkiterrors.GetCode(err) == models.ErrResultNotFoundCode || providerStatus(err) == http.StatusNotFound {
			if h != nil && h.log != nil {
				h.log.Warnf("No %s with ID %q found", obj, profileID)
			}
			notFoundErr := err
			if meshkiterrors.GetCode(err) != models.ErrResultNotFoundCode {
				notFoundErr = models.ErrResultNotFound(err)
			}
			writeMeshkitError(w, notFoundErr, http.StatusNotFound)
			return
		}
		if h != nil && h.log != nil {
			h.log.Error(err)
		}
		writeMeshkitError(w, ErrFetchProfile(err), http.StatusInternalServerError)
		return
	}

	performanceProfile := models.PerformanceProfile{}
	err = json.Unmarshal(performanceProfileData, &performanceProfile)
	if err != nil {
		if h != nil && h.log != nil {
			h.log.Error(models.ErrUnmarshal(err, "performance profile"))
		}
		writeMeshkitError(w, models.ErrUnmarshal(err, "performance profile"), http.StatusBadRequest)
		return
	}

	loadTestOptions.Options = savedAdditionalOptions(performanceProfile.Metadata)

	if isSSLCertificateProvided {
		var isErrLoadingCertificate bool
		caCertificate, certificateOk := performanceProfile.Metadata["ca_certificate"].(map[string]interface{})

		if certificateOk {
			certificateName, ok := caCertificate["name"].(string)
			if ok {
				filePath := utils.SanitizeFileName(certificateName)

				file, err := os.CreateTemp(os.TempDir(), filePath)
				if err != nil {
					if h != nil && h.log != nil {
						h.log.Error(ErrCreateFile(err, certificateName))
					}
					writeMeshkitError(w, ErrCreateFile(err, certificateName), http.StatusInternalServerError)
					return
				}
				defer func() {
					if err := file.Close(); err != nil && err != os.ErrClosed {
						if h != nil && h.log != nil {
							h.log.Error(fmt.Errorf("failed to close temp certificate file %s: %w", file.Name(), err))
						}
					}
				}()
				cleanUpFiles = append(cleanUpFiles, file.Name())

				certificateData, ok := caCertificate["file"].(string)
				if !ok {
					createErr := ErrCreateFile(fmt.Errorf("certificate file data is invalid or missing"), certificateName)
					if h != nil && h.log != nil {
						h.log.Error(createErr)
					}
					writeMeshkitError(w, createErr, http.StatusBadRequest)
					return
				}

				_, err = file.Write([]byte(certificateData))
				if err != nil {
					if h != nil && h.log != nil {
						h.log.Error(ErrCreateFile(err, certificateName))
					}
					writeMeshkitError(w, ErrCreateFile(err, certificateName), http.StatusInternalServerError)
					return
				}
				assignCertificatePath("ca_certificate", file.Name(), loadTestOptions)
			} else {
				isErrLoadingCertificate = true
			}

		} else {
			isErrLoadingCertificate = true
		}

		if isErrLoadingCertificate {
			if h != nil && h.log != nil {
				h.log.Info("unable to load SSL certificate, skipping")
			}
		}
	}

	err = req.ParseForm()
	if err != nil {
		obj := "form"
		if h != nil && h.log != nil {
			h.log.Error(ErrParseBool(err, obj))
		}
		writeMeshkitError(w, ErrParseBool(err, obj), http.StatusBadRequest)
		return
	}
	q := req.URL.Query()

	testName := q.Get("name")
	if testName == "" {
		blankNameErr := ErrBlankName(nil)
		if h != nil && h.log != nil {
			h.log.Error(blankNameErr)
		}
		writeMeshkitError(w, blankNameErr, http.StatusBadRequest)
		return
	}
	meshName := q.Get("mesh")
	testUUID := q.Get("uuid")
	// getting profile id from URL

	headersString := q.Get("headers")
	cookiesString := q.Get("cookies")
	contentType := q.Get("contentType")
	bodyString := q.Get("reqBody")

	headers := h.jsonToMap(headersString)
	cookies := h.jsonToMap(cookiesString)
	body = []byte(bodyString)
	if h != nil && h.log != nil {
		h.log.Debug("Headers : ", headers)
	}

	loadTestOptions.Headers = headers
	loadTestOptions.Cookies = cookies
	loadTestOptions.Body = body
	loadTestOptions.ContentType = contentType

	tt, ok := h.parseLoadTestIntParam(w, q, "t")
	if !ok {
		return
	}
	if tt < 1 {
		tt = 1
	}
	dur := ""
	switch strings.ToLower(q.Get("dur")) {
	case "h":
		dur = "h"
	case "m":
		dur = "m"
	// case "s":
	default:
		dur = "s"
	}
	loadTestOptions.Duration, err = time.ParseDuration(fmt.Sprintf("%d%s", tt, dur))
	if err != nil {
		obj := "load test duration"
		if h != nil && h.log != nil {
			h.log.Error(ErrParseBool(err, obj))
		}
		writeMeshkitError(w, ErrParseBool(err, obj), http.StatusBadRequest)
		return
	}

	cc, ok := h.parseLoadTestIntParam(w, q, "c")
	if !ok {
		return
	}
	if cc < 1 {
		cc = 1
	}
	loadTestOptions.HTTPNumThreads = cc

	loadTestURL := q.Get("url")
	ltURL, err := url.Parse(loadTestURL)
	if err != nil || !ltURL.IsAbs() || ltURL.Host == "" {
		invalidURL := loadTestURL
		if err != nil {
			invalidURL = fmt.Sprintf("%s (%v)", loadTestURL, err)
		}
		if h != nil && h.log != nil {
			h.log.Error(ErrInvalidLTURL(invalidURL))
		}
		writeMeshkitError(w, ErrInvalidLTURL(loadTestURL), http.StatusBadRequest)
		return
	}
	loadTestOptions.URL = loadTestURL
	loadTestOptions.Name = testName
	loadTestOptions.AllowInitialErrors = true

	qps := 0.0
	if qpsStr := q.Get("qps"); qpsStr != "" {
		parsedQPS, err := strconv.ParseFloat(qpsStr, 64)
		if err != nil || math.IsNaN(parsedQPS) || math.IsInf(parsedQPS, 0) {
			obj := "qps"
			if h != nil && h.log != nil {
				h.log.Error(ErrParseBool(err, obj))
			}
			writeMeshkitError(w, ErrParseBool(err, obj), http.StatusBadRequest)
			return
		}
		qps = parsedQPS
	}
	if qps < 0 {
		qps = 0
	}
	loadTestOptions.HTTPQPS = qps

	// fortio is the only supported load generator. Any generator passed by
	// the client (including the removed "wrk2") runs on fortio.
	loadTestOptions.LoadGenerator = models.FortioLG
	if h != nil && h.log != nil {
		h.log.Info("perf test with config: ", loadTestOptions)
	}
	h.loadTestHelperHandler(w, req, profileID, testName, meshName, testUUID, prefObj, []loadTestTarget{{options: loadTestOptions}}, provider)
}

func (h *Handler) loadTestHelperHandler(
	w http.ResponseWriter,
	req *http.Request,
	profileID, testName, meshName, testUUID string,
	prefObj *models.Preference,
	targets []loadTestTarget,
	provider models.Provider,
) {

	flusher, ok := w.(http.Flusher)
	if !ok {
		if h != nil && h.log != nil {
			h.log.Error(ErrEventStreamingNotSupported)
		}
		writeMeshkitError(w, ErrEventStreamingNotSupported, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("Access-Control-Allow-Origin", "*")

	notify := req.Context()

	// Channel ownership contract:
	// - The producer goroutine owns and closes respChan after executeLoadTest completes (deferred).
	// - The streaming goroutine drains respChan and closes endChan to signal completion (deferred).
	// - The main handler waits for client disconnect (notify.Done()) or completion (endChan),
	//   and never closes endChan itself, eliminating send-on-closed-channel races.
	// - writeMu synchronizes writes to ResponseWriter (w). On client disconnect, disconnected is set
	//   under writeMu so no subsequent writes to w occur after the handler returns, satisfying the
	//   Go HTTP contract while continuing to drain respChan to let the producer finish.
	var (
		writeMu      sync.Mutex
		disconnected bool
	)

	respChan := make(chan *models.LoadTestResponse, 100)
	endChan := make(chan struct{})

	// responseController bounds each frame write with a deadline so a client
	// that stops reading cannot wedge the streaming goroutine (and writeMu)
	// on the write. The deadline is reset before every frame, so a run longer
	// than loadTestStreamWriteTimeout still delivers its final result.
	// SetWriteDeadline reports ErrNotSupported for writers that don't
	// implement it; there writes stay unbounded, as before.
	responseController := http.NewResponseController(w)

	go func() {
		defer close(endChan)
		defer func() {
			if r := recover(); r != nil {
				if h != nil && h.log != nil {
					h.log.Error(ErrPanicRecovery(r))
				}
				// Drain respChan in recovery path so producer cannot block if it continues sending
				for range respChan {
				}
			}
		}()
		for data := range respChan {
			writeMu.Lock()
			if !disconnected {
				bd, err := json.Marshal(data)
				if err != nil {
					// We are inside an active SSE connection — Content-Type:
					// text/event-stream has already been committed above. Calling
					// http.Error here would silently corrupt the stream (it tries
					// to set text/plain after headers are flushed, then writes a
					// trailing newline that breaks SSE framing). Instead, emit an
					// in-protocol error event using the same LoadTestResponse
					// envelope the client already understands (status="error" is
					// handled by the EventSource onmessage consumer in the UI).
					//
					// We deliberately do NOT return here: the worker goroutine
					// will keep writing into respChan until executeLoadTest
					// exits, and an early return would block the worker once
					// the buffered slots fill. Continue draining so the worker
					// can finish and close(respChan) terminates this loop.
					if h != nil && h.log != nil {
						h.log.Error(models.ErrMarshal(err, "meshery result for shipping"))
					}
					errPayload, mErr := json.Marshal(&models.LoadTestResponse{
						Status:  models.LoadTestError,
						Message: models.ErrMarshal(err, "meshery result for shipping").Error(),
					})
					if mErr != nil {
						// Last-resort: a static, hand-rolled JSON literal so the
						// stream stays well-formed even if envelope marshal fails.
						errPayload = []byte(`{"status":"error","message":"failed to marshal load test result"}`)
					}
					_ = responseController.SetWriteDeadline(time.Now().Add(loadTestStreamWriteTimeout))
					_, _ = fmt.Fprintf(w, "data: %s\n\n", errPayload)
					flusher.Flush()
				} else {
					if h != nil && h.log != nil {
						h.log.Debug("received new data on response channel")
					}
					_ = responseController.SetWriteDeadline(time.Now().Add(loadTestStreamWriteTimeout))
					_, _ = fmt.Fprintf(w, "data: %s\n\n", bd)
					flusher.Flush()
					if h != nil && h.log != nil {
						h.log.Debug("Flushed the messages on the wire...")
					}
				}
			}
			writeMu.Unlock()
		}
		if h != nil && h.log != nil {
			h.log.Debug("response channel closed")
		}
	}()
	go func() {
		defer close(respChan)
		defer func() {
			if r := recover(); r != nil {
				if h != nil && h.log != nil {
					h.log.Error(ErrPanicRecovery(r))
				}
			}
		}()
		ctx := notify
		h.executeLoadTest(ctx, req, profileID, testName, meshName, testUUID, prefObj, provider, targets, respChan)
	}()
	select {
	case <-notify.Done():
		if h != nil && h.log != nil {
			h.log.Debug("received signal to close connection and channels")
		}
		writeMu.Lock()
		disconnected = true
		writeMu.Unlock()
	case <-endChan:
		if h != nil && h.log != nil {
			h.log.Debug("load test completed")
		}
	}
	_ = req.Body.Close()
}

func (h *Handler) executeLoadTest(ctx context.Context, req *http.Request, profileID, testName, meshName, testUUID string, prefObj *models.Preference, provider models.Provider, targets []loadTestTarget, respChan chan *models.LoadTestResponse) {
	if ctx.Err() != nil {
		return
	}
	respChan <- &models.LoadTestResponse{Status: models.LoadTestInfo, Message: "Initiating load test . . . "}
	for _, target := range targets {
		if ctx.Err() != nil {
			return
		}
		options := target.options
		resultsMap, resultInst, err := helpers.FortioLoadTestContext(ctx, options, h.getLogger())
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			if h != nil && h.log != nil {
				h.log.Error(ErrLoadTest(err, "unable to perform"))
			}
			respChan <- &models.LoadTestResponse{Status: models.LoadTestError, Message: fmt.Sprintf("unable to perform load test for client %d endpoint %s", target.clientIndex+1, options.URL)}
			continue
		}

		respChan <- &models.LoadTestResponse{Status: models.LoadTestInfo, Message: fmt.Sprintf("Load test completed for client %d endpoint %s, fetching metadata now", target.clientIndex+1, options.URL)}
		// Saved additional options can override the URL Fortio actually tests.
		if testedURL, _ := resultsMap["URL"].(string); testedURL == "" {
			resultsMap["URL"] = options.URL
		}
		resultsMap["client-index"] = target.clientIndex + 1
		resultsMap["load-generator"] = options.LoadGenerator

		k8sContexts, ok := req.Context().Value(models.KubeClustersKey).([]models.K8sContext)
		if !ok {
			if h != nil && h.log != nil {
				h.log.Warn(ErrInvalidK8SConfigNil)
			}
		}
		if len(k8sContexts) == 0 {
			result := &models.MesheryResult{Name: testName, Mesh: meshName, Result: resultsMap}
			h.persistPerformanceTestResult(ctx, req, result, testUUID, profileID, resultInst, prefObj, provider, respChan)
			continue
		}

		var wg sync.WaitGroup
		for _, k8sContext := range k8sContexts {
			if ctx.Err() != nil {
				break
			}
			wg.Add(1)
			go func(k8sContext models.K8sContext) {
				defer wg.Done()
				if ctx.Err() != nil {
					return
				}
				var serverVersion string
				var nodes []*models.K8SNode
				var installedMeshes map[string][]corev1.Pod
				k8sConfig, err := k8sContext.GenerateKubeConfig()
				if err == nil {
					nodesChan := make(chan []*models.K8SNode, 1)
					versionChan := make(chan string, 1)
					meshesChan := make(chan map[string][]corev1.Pod, 1)
					go func() {
						value, fetchErr := helpers.FetchKubernetesNodesContext(ctx, k8sConfig, k8sContext.Name, h.getLogger())
						if fetchErr != nil {
							if h != nil && h.log != nil {
								h.log.Warn(ErrFetchKubernetes(pkgerrors.Wrap(fetchErr, "unable to ping kubernetes for context: "+k8sContext.ID)))
							}
						}
						nodesChan <- value
					}()
					go func() {
						value, fetchErr := helpers.FetchKubernetesVersionContext(ctx, k8sConfig, k8sContext.Name, h.getLogger())
						if fetchErr != nil {
							if h != nil && h.log != nil {
								h.log.Error(ErrFetchKubernetes(fetchErr))
							}
						}
						versionChan <- value
					}()
					go func() {
						value, fetchErr := helpers.ScanKubernetesContext(ctx, k8sConfig, k8sContext.Name, h.getLogger())
						if fetchErr != nil {
							if h != nil && h.log != nil {
								h.log.Warn(ErrFetchKubernetes(fetchErr))
							}
						}
						meshesChan <- value
					}()
					var gotNodes, gotVersion, gotMeshes bool
					for !(gotNodes && gotVersion && gotMeshes) {
						select {
						case <-ctx.Done():
							return
						case value := <-nodesChan:
							nodes = value
							gotNodes = true
						case value := <-versionChan:
							serverVersion = value
							gotVersion = true
						case value := <-meshesChan:
							installedMeshes = value
							gotMeshes = true
						}
					}
				}

				if ctx.Err() != nil {
					return
				}

				// Each cluster's result is streamed and persisted concurrently, so it needs its own map.
				contextResults := maps.Clone(resultsMap)
				contextResults["kubernetes"] = nil
				if serverVersion != "" {
					contextResults["kubernetes"] = map[string]interface{}{"server_version": serverVersion, "nodes": nodes}
				}
				contextResults["detected-meshes"] = nil
				if len(installedMeshes) > 0 {
					contextResults["detected-meshes"] = installedMeshes
				}
				respChan <- &models.LoadTestResponse{Status: models.LoadTestInfo, Message: "Obtained the needed metadatas, attempting to persist the result for cluster " + k8sContext.Name}
				result := &models.MesheryResult{Name: testName, Mesh: meshName, Result: contextResults}
				h.persistPerformanceTestResult(ctx, req, result, testUUID, profileID, resultInst, prefObj, provider, respChan)
			}(k8sContext)
		}
		wg.Wait()
	}
	// Keep the terminal frame at the outer execution boundary: every target and
	// every Kubernetes context has finished sending its result before clients
	// are told that this run is complete.
	respChan <- &models.LoadTestResponse{Status: models.LoadTestComplete}
}

// persistPerformanceTestResult takes the test result and saves it on the provider
func (h *Handler) persistPerformanceTestResult(ctx context.Context, req *http.Request, result *models.MesheryResult, testUUID, profileID string, resultInst *periodic.RunnerResults, prefObj *models.Preference, provider models.Provider, respChan chan *models.LoadTestResponse) {
	if ctx.Err() != nil {
		return
	}
	resultID, err := provider.PublishResults(req, result, profileID)
	if err != nil {
		if h != nil && h.log != nil {
			h.log.Error(ErrLoadTest(err, "unable to persist in cluster"))
		}
		respChan <- &models.LoadTestResponse{
			Status:  models.LoadTestError,
			Message: "unable to persist",
		}
		return
	}
	respChan <- &models.LoadTestResponse{
		Status:  models.LoadTestInfo,
		Message: "Done persisting the load test results.",
	}

	key := uuid.FromStringOrNil(resultID)
	if key == uuid.Nil {
		key = uuid.Must(uuid.NewV4())
	}
	result.ID = key
	respChan <- &models.LoadTestResponse{
		Status: models.LoadTestSuccess,
		Result: result,
	}
}

// savedAdditionalOptions returns the load generator options saved on a
// performance profile. mesheryctl saves them as a string and the UI as a
// one-element list of strings, so both shapes are read. An empty value means
// no options.
func savedAdditionalOptions(metadata map[string]interface{}) string {
	switch options := metadata["additional_options"].(type) {
	case string:
		return options
	case []interface{}:
		for _, option := range options {
			if s, ok := option.(string); ok && s != "" {
				return s
			}
		}
	}
	return ""
}

func assignCertificatePath(key, path string, loadTestOptions *models.LoadTestOptions) {
	loadTestOptions.CACert = path
}
