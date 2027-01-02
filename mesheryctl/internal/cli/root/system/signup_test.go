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

package system

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chzyer/readline"
	"github.com/gofrs/uuid"
	"github.com/manifoldco/promptui"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitErrors "github.com/meshery/meshkit/errors"
	signupmodel "github.com/meshery/schemas/models/v1beta3/account_signup"
	openapi_types "github.com/oapi-codegen/runtime/types"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const (
	testDifficulty      = 8
	testChallenge       = "asc1.AAAAAAAAAAAAAAAAAAAAAA.8.1700000000.AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	testChallengeSecond = "asc1.BBBBBBBBBBBBBBBBBBBBBB.8.1700000000.BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB"
	testAccessTok       = "test-access-token-value"
)

// scriptedPrompter answers prompts from queues so tests need no terminal.
type scriptedPrompter struct {
	texts     []string
	passwords []string
	labels    []string
}

func (p *scriptedPrompter) Text(label string, _ func(string) error) (string, error) {
	p.labels = append(p.labels, label)
	if len(p.texts) == 0 {
		return "", fmt.Errorf("unexpected text prompt %q", label)
	}
	v := p.texts[0]
	p.texts = p.texts[1:]
	return v, nil
}

func (p *scriptedPrompter) Password(label string) (string, error) {
	if len(p.passwords) == 0 {
		return "", fmt.Errorf("unexpected password prompt %q", label)
	}
	v := p.passwords[0]
	p.passwords = p.passwords[1:]
	return v, nil
}

// mockCloud implements the four contract operations and checks, server side,
// the proof of work and the PKCE verifier the client sent.
type mockCloud struct {
	t   *testing.T
	srv *httptest.Server

	mu            sync.Mutex
	id            uuid.UUID
	codeChallenge string
	email         string
	attempts      int
	resends       int
	code          string // the currently valid code
	cmdsSeen      []string
	sawAuthHeader bool

	emailInUse       bool
	rejectPasswords  []string // create answers password_rejected for any of these
	provisioningPoll int      // verify answers 202 this many times before 201
	rateLimitCreate  bool
	expireCode       bool // the first verify answers verification_code_expired
	resendAllowed    time.Time
	resendsLeft      int

	upstreamFailures map[string]int // op ("create", "verify", "resend") -> 502s before succeeding
	inProgress       int            // verify answers 409 signup_in_progress this many times
	locked           bool           // verify answers verification_locked until a resend
	powReused        int            // create answers proof_of_work_reused this many times
	meshkit500       bool           // verify answers a MeshKit 500 body
	verifyRateLimit  int            // verify answers 429 this many times
	retryAfter       string         // Retry-After of a provisioning 202 (default "3")
	redirectCreateTo string         // create answers 307 to this URL
	challengeCount   int
	lastChallenge    string // the challenge most recently issued
	calls            map[string]int

	rejectAllPasswords   bool
	echoRejectedPassword bool
	unexpected400Echo    bool
	invalidRequestEcho   bool
	dropCreate           int // create: close the connection without answering this many times
	create500            int // create: answer a MeshKit 500 this many times
	createBodies         [][]byte
	malformedCreate202   bool // create: answer 202 with a body that is not JSON
	resendInProgress     int  // resend answers 409 signup_in_progress this many times
	onCreate             func()
	verifyCodes          []string      // codes sent to verify, in order
	noDate               bool          // omit the Date header
	challengeLifetime    time.Duration // default one minute
	verifyFailCode       signupmodel.AccountSignupErrorCode
	verifyFailStatus     int

	challenge429   int    // challenge: answer 429 this many times
	create429      int    // create: answer 429 this many times
	resend429      int    // resend: answer 429 this many times
	rlRetryAfter   string // Retry-After of those 429s (default "5")
	rlDate         string // optional Date header on 429 and provisioning 202 responses
	resendFailCode signupmodel.AccountSignupErrorCode
	userAgents     []string
}

func (m *mockCloud) rateLimited(w http.ResponseWriter) {
	if m.rlDate != "" {
		w.Header().Set("Date", m.rlDate)
	}
	w.Header().Set("Retry-After", m.rlRetryAfter)
	writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "slow down"})
}

var verifierPattern = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)

// failUpstream answers a 502 upstream_unavailable while the op still has failures queued.
func (m *mockCloud) failUpstream(w http.ResponseWriter, op string) bool {
	m.calls[op]++
	if m.upstreamFailures[op] > 0 {
		m.upstreamFailures[op]--
		m.apiError(w, 502, signupmodel.AccountSignupErrorCodeUpstreamUnavailable, "upstream", nil, nil)
		return true
	}
	return false
}

func newMockCloud(t *testing.T) *mockCloud {
	m := &mockCloud{t: t, id: uuid.Must(uuid.NewV4()), challengeLifetime: time.Minute, code: "123456", attempts: 5, resendsLeft: 3, upstreamFailures: map[string]int{}, calls: map[string]int{}, retryAfter: "3", rlRetryAfter: "5"}
	m.srv = httptest.NewServer(http.HandlerFunc(m.handle))
	t.Cleanup(m.srv.Close)
	return m
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (m *mockCloud) apiError(w http.ResponseWriter, status int, code signupmodel.AccountSignupErrorCode, msg string, attempts *int, reasons []string) {
	e := signupmodel.AccountSignupError{Code: code, Message: msg, AttemptsRemaining: attempts}
	if reasons != nil {
		e.Reasons = &reasons
	}
	writeJSON(w, status, e)
}

func (m *mockCloud) state() signupmodel.AccountSignup {
	return signupmodel.AccountSignup{
		ID: m.id, Status: signupmodel.AccountSignupStatusPendingVerification,
		Email: openapi_types.Email(m.email), ClientName: signupClientName,
		Verification: signupmodel.AccountSignupVerificationState{
			Method: signupmodel.Code, Channel: signupmodel.Email,
			AttemptsRemaining: m.attempts, ResendsRemaining: m.resendsLeft, ResendAvailableAt: m.resendAllowed,
		},
		ExpiresAt: time.Now().Add(time.Hour), CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
}

func (m *mockCloud) handle(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.noDate {
		w.Header()["Date"] = nil
	}
	if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
		m.sawAuthHeader = true
	}
	m.cmdsSeen = append(m.cmdsSeen, r.Method+" "+r.URL.Path)
	m.userAgents = append(m.userAgents, r.Header.Get("User-Agent"))
	if r.Method != http.MethodPost {
		m.t.Errorf("unexpected method %s", r.Method)
	}
	if r.URL.Path != signupChallengePath && r.Header.Get("Content-Type") != "application/json" {
		m.t.Errorf("Content-Type = %q on %s", r.Header.Get("Content-Type"), r.URL.Path)
	}

	switch {
	case r.URL.Path == signupChallengePath:
		m.challengeCount++
		if m.challenge429 > 0 {
			m.challenge429--
			m.rateLimited(w)
			return
		}
		// Issue a distinct challenge after the first, so a client that
		// resubmits the old one is caught by the create validation.
		challenge := testChallenge
		if m.challengeCount > 1 {
			challenge = testChallengeSecond
		}
		m.lastChallenge = challenge
		writeJSON(w, http.StatusCreated, signupmodel.AccountSignupChallenge{
			Challenge: challenge, Algorithm: signupmodel.Sha256LeadingZeroBits,
			Difficulty: testDifficulty, ExpiresAt: time.Now().Add(m.challengeLifetime),
		})
	case r.URL.Path == signupCreatePath:
		m.create(w, r)
	case r.URL.Path == signupCreatePath+"/"+m.id.String()+"/verify":
		m.verify(w, r)
	case r.URL.Path == signupCreatePath+"/"+m.id.String()+"/resend-code":
		m.resend(w, r)
	case strings.HasSuffix(r.URL.Path, "/verify") || strings.HasSuffix(r.URL.Path, "/resend-code"):
		// The contract answers an unknown sign-up ID with 404.
		m.apiError(w, 404, signupmodel.AccountSignupErrorCodeSignupNotFound, "not found", nil, nil)
	default:
		http.NotFound(w, r)
	}
}

func (m *mockCloud) create(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	m.createBodies = append(m.createBodies, body)
	if m.onCreate != nil {
		m.onCreate()
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	if m.dropCreate > 0 {
		m.dropCreate--
		if hj, ok := w.(http.Hijacker); ok {
			if conn, _, err := hj.Hijack(); err == nil {
				_ = conn.Close()
			}
		}
		return
	}
	if m.create500 > 0 {
		m.create500--
		writeJSON(w, 500, map[string]string{"code": "meshery-cloud-1", "error": "boom"})
		return
	}
	if m.failUpstream(w, "create") {
		return
	}
	if m.redirectCreateTo != "" {
		http.Redirect(w, r, m.redirectCreateTo, http.StatusTemporaryRedirect)
		return
	}
	if m.create429 > 0 {
		m.create429--
		m.rateLimited(w)
		return
	}
	if m.powReused > 0 {
		m.powReused--
		m.apiError(w, 409, signupmodel.AccountSignupErrorCodeProofOfWorkReused, "reused", nil, nil)
		return
	}
	if m.rateLimitCreate {
		w.Header().Set("Retry-After", "42")
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "slow down"})
		return
	}
	var p signupmodel.AccountSignupPayload
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		m.apiError(w, 400, signupmodel.AccountSignupErrorCodeInvalidRequest, err.Error(), nil, []string{err.Error()})
		return
	}
	if p.ClientName != "mesheryctl" || p.CodeChallengeMethod != signupmodel.S256 {
		m.t.Errorf("clientName=%q method=%q", p.ClientName, p.CodeChallengeMethod)
	}
	if p.ProofOfWork.Challenge != m.lastChallenge {
		m.apiError(w, 422, signupmodel.AccountSignupErrorCodeProofOfWorkInvalid, "bad challenge", nil, nil)
		return
	}
	digest := sha256.Sum256([]byte(p.ProofOfWork.Challenge + "|" + strings.ToLower(strings.TrimSpace(string(p.Email))) + "|" + p.ProofOfWork.Solution))
	if leadingZeroBits(digest[:]) < testDifficulty {
		m.apiError(w, 422, signupmodel.AccountSignupErrorCodeProofOfWorkInvalid, "short digest", nil, nil)
		return
	}
	if len(p.CodeChallenge) != 43 {
		m.t.Errorf("codeChallenge length %d", len(p.CodeChallenge))
	}
	if m.emailInUse {
		m.apiError(w, 409, signupmodel.AccountSignupErrorCodeEmailInUse, "exists", nil, nil)
		return
	}
	if m.unexpected400Echo {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid password " + p.Password})
		return
	}
	if m.rejectAllPasswords || m.rejectsPassword(p.Password) {
		msg := "weak"
		reasons := []string{"password is too common"}
		if m.echoRejectedPassword {
			msg = "rejected: " + p.Password
			reasons = []string{"cannot contain " + p.Password}
		}
		m.apiError(w, 422, signupmodel.AccountSignupErrorCodePasswordRejected, msg, nil, reasons)
		return
	}
	m.codeChallenge, m.email = p.CodeChallenge, string(p.Email)
	if m.malformedCreate202 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte("{not json"))
		return
	}
	writeJSON(w, http.StatusAccepted, m.state())
}

func (m *mockCloud) checkVerifier(w http.ResponseWriter, verifier string) bool {
	d := sha256.Sum256([]byte(verifier))
	if base64URL(d[:]) != m.codeChallenge {
		m.apiError(w, 404, signupmodel.AccountSignupErrorCodeSignupNotFound, "not found", nil, nil)
		return false
	}
	return true
}

func (m *mockCloud) verify(w http.ResponseWriter, r *http.Request) {
	if m.failUpstream(w, "verify") {
		return
	}
	var p signupmodel.AccountSignupVerificationPayload
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		m.apiError(w, 400, signupmodel.AccountSignupErrorCodeInvalidRequest, err.Error(), nil, []string{err.Error()})
		return
	}
	if !verifierPattern.MatchString(p.CodeVerifier) || !signupCodePattern.MatchString(p.Code) {
		m.apiError(w, 400, signupmodel.AccountSignupErrorCodeInvalidRequest, "bad format", nil, []string{"bad format"})
		return
	}
	m.verifyCodes = append(m.verifyCodes, p.Code)
	if m.unexpected400Echo {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad verifier " + p.CodeVerifier})
		return
	}
	if m.invalidRequestEcho {
		m.apiError(w, 400, signupmodel.AccountSignupErrorCodeInvalidRequest, "bad verify "+p.CodeVerifier+" "+p.Code, nil, []string{"echoed verifier " + p.CodeVerifier, "echoed code " + p.Code})
		return
	}
	if m.meshkit500 {
		writeJSON(w, 500, map[string]string{"code": "meshery-cloud-1234", "error": "database exploded"})
		return
	}
	if m.verifyRateLimit > 0 {
		m.verifyRateLimit--
		w.Header().Set("Retry-After", "7")
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "slow down"})
		return
	}
	if m.inProgress > 0 {
		m.inProgress--
		m.apiError(w, 409, signupmodel.AccountSignupErrorCodeSignupInProgress, "in progress", nil, nil)
		return
	}
	if m.unexpected400Echo {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad resend " + p.CodeVerifier})
		return
	}
	if m.invalidRequestEcho {
		m.apiError(w, 400, signupmodel.AccountSignupErrorCodeInvalidRequest, "bad resend "+p.CodeVerifier, nil, []string{"echoed verifier " + p.CodeVerifier})
		return
	}
	if !m.checkVerifier(w, p.CodeVerifier) {
		return
	}
	if m.verifyFailCode != "" {
		m.apiError(w, m.verifyFailStatus, m.verifyFailCode, "nope", nil, nil)
		return
	}
	if m.locked {
		m.apiError(w, 409, signupmodel.AccountSignupErrorCodeVerificationLocked, "locked", nil, nil)
		return
	}
	if m.expireCode {
		m.expireCode = false
		m.apiError(w, 422, signupmodel.AccountSignupErrorCodeVerificationCodeExpired, "expired", nil, nil)
		return
	}
	if p.Code != m.code {
		m.attempts--
		left := m.attempts
		m.apiError(w, 422, signupmodel.AccountSignupErrorCodeVerificationCodeInvalid, "wrong", &left, nil)
		return
	}
	if m.provisioningPoll > 0 {
		m.provisioningPoll--
		if m.rlDate != "" {
			w.Header().Set("Date", m.rlDate)
		}
		w.Header().Set("Retry-After", m.retryAfter)
		st := m.state()
		st.Status = signupmodel.AccountSignupStatusProvisioning
		writeJSON(w, http.StatusAccepted, st)
		return
	}
	c := signupmodel.AccountSignupCompletion{SignupID: m.id, Status: signupmodel.AccountSignupCompletionStatusCompleted, UserID: uuid.Must(uuid.NewV4())}
	c.Token.AccessToken = testAccessTok
	writeJSON(w, http.StatusCreated, c)
}

func (m *mockCloud) resend(w http.ResponseWriter, r *http.Request) {
	if m.failUpstream(w, "resend") {
		return
	}
	if m.resend429 > 0 {
		m.resend429--
		m.rateLimited(w)
		return
	}
	if m.resendFailCode != "" {
		m.apiError(w, 404, m.resendFailCode, "nope", nil, nil)
		return
	}
	if m.resendInProgress > 0 {
		m.resendInProgress--
		m.apiError(w, 409, signupmodel.AccountSignupErrorCodeSignupInProgress, "in progress", nil, nil)
		return
	}
	var p signupmodel.AccountSignupResendPayload
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil || !verifierPattern.MatchString(p.CodeVerifier) {
		m.apiError(w, 400, signupmodel.AccountSignupErrorCodeInvalidRequest, "bad body", nil, []string{"bad body"})
		return
	}
	if m.unexpected400Echo {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad resend " + p.CodeVerifier})
		return
	}
	if m.invalidRequestEcho {
		m.apiError(w, 400, signupmodel.AccountSignupErrorCodeInvalidRequest, "bad resend "+p.CodeVerifier, nil, []string{"echoed verifier " + p.CodeVerifier})
		return
	}
	if !m.checkVerifier(w, p.CodeVerifier) {
		return
	}
	m.locked = false
	m.resends++
	m.resendsLeft--
	m.attempts = 5
	m.code = "654321"
	writeJSON(w, http.StatusAccepted, m.state())
}

// rejectsPassword reports whether the mock provider rejects pw.
func (m *mockCloud) rejectsPassword(pw string) bool {
	for _, r := range m.rejectPasswords {
		if r == pw {
			return true
		}
	}
	return false
}

// bodies returns the create bodies received so far; the handler may still be
// finishing a connection the client already saw closed, so read under the lock.
func (m *mockCloud) bodies() [][]byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([][]byte(nil), m.createBodies...)
}

func newTestFlow(m *mockCloud, p signupPrompter) (*signupFlow, *bytes.Buffer, *[]time.Duration) {
	out := &bytes.Buffer{}
	var slept []time.Duration
	api := newSignupAPI(m.srv.URL)
	rec := func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }
	api.sleep = rec
	f := &signupFlow{
		api: api, prompt: p, out: out, rand: rand.Reader, now: time.Now,
		sleep:            rec,
		maxProvisionWait: time.Minute,
	}
	return f, out, &slept
}

var testInput = signupInput{Email: " Jane@Example.com ", FirstName: "Jane", LastName: "Doe", Password: "correct horse battery"}

func TestSignupHappyPathWritesToken(t *testing.T) {
	m := newMockCloud(t)
	f, out, _ := newTestFlow(m, &scriptedPrompter{texts: []string{"123456"}})

	tok, err := f.run(context.Background(), testInput)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if tok != testAccessTok {
		t.Fatalf("token = %q", tok)
	}
	if m.authHeaderSeen() {
		t.Error("sign-up requests must carry no credentials")
	}
	if strings.Contains(out.String(), testAccessTok) {
		t.Error("the token must never be printed")
	}
	if !strings.Contains(out.String(), "verification code was sent") {
		t.Errorf("no delivery notice in output: %s", out.String())
	}

	path := filepath.Join(t.TempDir(), "auth.json")
	if err := writeSignupToken(path, "Meshery", tok); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	var got map[string]string
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got["token"] != testAccessTok || got["meshery-provider"] != "Meshery" || len(got) != 2 {
		t.Errorf("token file = %v", got)
	}
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(path)
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("mode = %v, want 0600", fi.Mode().Perm())
		}
	}
}

func TestSignupResendThenVerify(t *testing.T) {
	m := newMockCloud(t)
	f, out, _ := newTestFlow(m, &scriptedPrompter{texts: []string{"r", "654321"}})
	if _, err := f.run(context.Background(), testInput); err != nil {
		t.Fatalf("run: %v", err)
	}
	if m.resendCount() != 1 {
		t.Errorf("resends = %d", m.resendCount())
	}
	if !strings.Contains(out.String(), "new verification code") {
		t.Errorf("output: %s", out.String())
	}
}

func TestSignupWrongCodeThenCorrect(t *testing.T) {
	m := newMockCloud(t)
	f, out, _ := newTestFlow(m, &scriptedPrompter{texts: []string{"000000", "123456"}})
	if _, err := f.run(context.Background(), testInput); err != nil {
		t.Fatalf("run: %v", err)
	}
	if !strings.Contains(out.String(), "4 attempt(s) remaining") {
		t.Errorf("attemptsRemaining not shown: %s", out.String())
	}
}

func TestSignupExpiredCodeOffersResend(t *testing.T) {
	m := newMockCloud(t)
	m.expireCode = true
	f, out, _ := newTestFlow(m, &scriptedPrompter{texts: []string{"123456", "r", "654321"}})
	if _, err := f.run(context.Background(), testInput); err != nil {
		t.Fatalf("run: %v", err)
	}
	if !strings.Contains(out.String(), "expired") || !strings.Contains(out.String(), "'r'") {
		t.Errorf("resend not offered: %s", out.String())
	}
	if m.resendCount() != 1 {
		t.Errorf("resends = %d", m.resendCount())
	}
}

func TestSignupProvisioningWaitsRetryAfter(t *testing.T) {
	m := newMockCloud(t)
	m.provisioningPoll = 2
	f, _, slept := newTestFlow(m, &scriptedPrompter{texts: []string{"123456"}})
	if _, err := f.run(context.Background(), testInput); err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(*slept) != 2 || (*slept)[0] != 3*time.Second {
		t.Errorf("slept = %v, want two 3s waits", *slept)
	}
}

func TestSignupProvisioningTimesOut(t *testing.T) {
	m := newMockCloud(t)
	m.provisioningPoll = 1000
	f, out, _ := newTestFlow(m, &scriptedPrompter{texts: []string{"123456"}})
	f.maxProvisionWait = 10 * time.Second
	// The budget is elapsed time, so advance the clock by each simulated
	// wait instead of depending on real scheduling.
	now := time.Now()
	f.now = func() time.Time { return now }
	f.sleep = func(_ context.Context, d time.Duration) error { now = now.Add(d); return nil }
	// The timeout is not fatal: the loop offers to keep waiting and, with no
	// further answers scripted, the prompt is what ends the run.
	_, err := f.run(context.Background(), testInput)
	if err == nil || !strings.Contains(out.String(), "keep waiting") {
		t.Fatalf("err=%v out=%s", err, out.String())
	}
}

func TestSignupEmailInUseSuggestsLogin(t *testing.T) {
	m := newMockCloud(t)
	m.emailInUse = true
	f, _, _ := newTestFlow(m, &scriptedPrompter{})
	_, err := f.run(context.Background(), testInput)
	if meshkitErrors.GetCode(err) != ErrSignupRefusedCode {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(meshkitErrors.GetRemedy(err), "mesheryctl system login") {
		t.Errorf("remediation = %v", meshkitErrors.GetRemedy(err))
	}
}

func TestSignupPasswordRejectedReprompts(t *testing.T) {
	m := newMockCloud(t)
	m.rejectPasswords = []string{testInput.Password}
	p := &scriptedPrompter{texts: []string{"123456"}, passwords: []string{"a much better passphrase", "a much better passphrase"}}
	f, out, _ := newTestFlow(m, p)
	if _, err := f.run(context.Background(), testInput); err != nil {
		t.Fatalf("run: %v", err)
	}
	if !strings.Contains(out.String(), "password is too common") {
		t.Errorf("reasons not shown: %s", out.String())
	}
}

func TestSignupRateLimited(t *testing.T) {
	m := newMockCloud(t)
	m.rateLimitCreate = true
	f, _, _ := newTestFlow(m, &scriptedPrompter{})
	_, err := f.run(context.Background(), testInput)
	if meshkitErrors.GetCode(err) != ErrSignupRateLimitedCode {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(meshkitErrors.GetRemedy(err), "42 seconds") {
		t.Errorf("Retry-After not surfaced: %v", meshkitErrors.GetRemedy(err))
	}
}

func TestSignupRejectsUnknownAlgorithm(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 201, signupmodel.AccountSignupChallenge{Challenge: testChallenge, Algorithm: "scrypt", Difficulty: 10, ExpiresAt: time.Now().Add(time.Minute)})
	}))
	defer srv.Close()
	f := &signupFlow{api: newSignupAPI(srv.URL), prompt: &scriptedPrompter{}, out: &bytes.Buffer{}, now: time.Now, rand: rand.Reader, sleep: sleepContext}
	_, err := f.run(context.Background(), testInput)
	if meshkitErrors.GetCode(err) != ErrSignupProofOfWorkCode {
		t.Fatalf("err = %v", err)
	}
}

func TestSignupLocalProviderRejected(t *testing.T) {
	_, err := signupBaseURL(utils.Provider{ProviderName: "Local"})
	if meshkitErrors.GetCode(err) != ErrSignupLocalProviderCode {
		t.Fatalf("err = %v", err)
	}
	u, err := signupBaseURL(utils.Provider{ProviderName: "Meshery", ProviderURL: "https://cloud.example.com"})
	if err != nil || u != "https://cloud.example.com" {
		t.Fatalf("u=%q err=%v", u, err)
	}
}

func TestSolveProofOfWork(t *testing.T) {
	for _, difficulty := range []int{8, 12, 16} {
		sol, err := solveProofOfWork(context.Background(), testChallenge, "  Jane@Example.COM ", difficulty, time.Time{}, time.Now)
		if err != nil {
			t.Fatal(err)
		}
		d := sha256.Sum256([]byte(testChallenge + "|jane@example.com|" + sol))
		if leadingZeroBits(d[:]) < difficulty {
			t.Errorf("difficulty %d: solution %q has %d zero bits", difficulty, sol, leadingZeroBits(d[:]))
		}
	}
	if _, err := solveProofOfWork(context.Background(), testChallenge, "a@b.co", 32, time.Now().Add(-time.Second), time.Now); err == nil {
		t.Error("expired deadline must stop the search")
	}
}

func TestLeadingZeroBits(t *testing.T) {
	cases := map[string]int{"\x00\x00\xff": 16, "\x00\x0f": 12, "\x80": 0, "\x01": 7, "\x00\x00": 16}
	for in, want := range cases {
		if got := leadingZeroBits([]byte(in)); got != want {
			t.Errorf("%x: got %d want %d", in, got, want)
		}
	}
}

func TestPKCEPair(t *testing.T) {
	v, c, err := newPKCEPair(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	d := sha256.Sum256([]byte(v))
	if len(v) != 43 || len(c) != 43 || c != base64URL(d[:]) || strings.Contains(c, "=") {
		t.Errorf("verifier=%q challenge=%q", v, c)
	}
	// RFC 7636 appendix B vector.
	if got := pkceChallenge("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"); got != "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM" {
		t.Errorf("RFC 7636 vector: %s", got)
	}
}

func TestParseRetryAfterClamps(t *testing.T) {
	// A valid delay is never shortened: 86401 stays 86401, and only values
	// past the overflow guard are capped.
	for in, want := range map[string]time.Duration{"5": 5 * time.Second, "0": time.Second, "60": 60 * time.Second, "86401": 86401 * time.Second, "9999999999": time.Duration(signupMaxRetryAfterSeconds) * time.Second, "99999999999999999999999": time.Duration(signupMaxRetryAfterSeconds) * time.Second, "-5": time.Second, "-10000000000": time.Second, "": 2 * time.Second, "x": 2 * time.Second} {
		if got := parseRetryAfter(in); got != want {
			t.Errorf("%q: %v want %v", in, got, want)
		}
	}
	if got := parseRetryAfterAt("Fri, 01 Jan 2027 00:01:00 GMT", "Fri, 01 Jan 2027 00:00:00 GMT", time.Time{}); got != time.Minute {
		t.Errorf("HTTP-date with Date = %v, want 1m", got)
	}
	if got := parseRetryAfterAt("Fri, 01 Jan 2027 00:00:00 GMT", "Fri, 01 Jan 2027 00:01:00 GMT", time.Time{}); got != signupMinRetryAfter {
		t.Errorf("past HTTP-date = %v, want %v", got, signupMinRetryAfter)
	}
	if got := parseRetryAfterAt("Fri, 01 Jan 2027 00:00:45 GMT", "", time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)); got != 45*time.Second {
		t.Errorf("HTTP-date without Date = %v, want 45s", got)
	}
}

func TestSignupCmdRegistered(t *testing.T) {
	if err := signupCmd.Args(signupCmd, []string{"x"}); err == nil {
		t.Error("positional arguments must be rejected")
	}
	for _, f := range []string{"provider", "email", "first-name", "last-name"} {
		if signupCmd.Flags().Lookup(f) == nil {
			t.Errorf("flag %s missing", f)
		}
	}
	if signupCmd.Flags().Lookup("password") != nil {
		t.Error("there must be no password flag")
	}
	found := false
	for _, c := range SystemCmd.Commands() {
		found = found || c == signupCmd
	}
	if !found {
		t.Error("signup is not registered on the system command")
	}
}

func base64URL(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// ---------------------------------------------------------------- review follow-ups

func TestSignupMeshkit500IsNotARefusal(t *testing.T) {
	m := newMockCloud(t)
	m.meshkit500 = true
	f, out, _ := newTestFlow(m, &scriptedPrompter{texts: []string{"123456"}})
	_, err := f.run(context.Background(), testInput)
	if meshkitErrors.GetCode(err) == ErrSignupRefusedCode {
		t.Errorf("a MeshKit 500 must not be reported as a sign-up refusal: %v", err)
	}
	if !strings.Contains(out.String(), "Unexpected answer") || strings.Contains(out.String(), "meshery-cloud-1234") {
		t.Errorf("output: %s", out.String())
	}
}

func TestSignupMeshkit500BodyOnCreateSurfacesServerText(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 500, map[string]string{"code": "meshery-cloud-1234", "error": "database exploded"})
	}))
	defer srv.Close()
	f := &signupFlow{api: newSignupAPI(srv.URL), prompt: &scriptedPrompter{}, out: &bytes.Buffer{}, now: time.Now, rand: rand.Reader, sleep: sleepContext}
	_, err := f.run(context.Background(), testInput)
	if meshkitErrors.GetCode(err) != ErrSignupUnexpectedResponseCode || !strings.Contains(meshkitErrors.GetLDescription(err), "database exploded") {
		t.Fatalf("err = %v", err)
	}
}

func TestSignupVerify429KeepsVerifierAndReprompts(t *testing.T) {
	m := newMockCloud(t)
	m.verifyRateLimit = 1
	f, out, _ := newTestFlow(m, &scriptedPrompter{texts: []string{"123456", "123456"}})
	if _, err := f.run(context.Background(), testInput); err != nil {
		t.Fatalf("run: %v", err)
	}
	if !strings.Contains(out.String(), "7 seconds") {
		t.Errorf("Retry-After not shown: %s", out.String())
	}
}

func TestSignupFatalAfterCreateDoesNotAdviseRerun(t *testing.T) {
	m := newMockCloud(t)
	f, out, _ := newTestFlow(m, &scriptedPrompter{texts: []string{"123456"}})
	f.prompt = &scriptedPrompter{} // no answers: the code prompt fails
	_, err := f.run(context.Background(), testInput)
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(out.String(), "verification email") || !strings.Contains(out.String(), "system login") {
		t.Errorf("no recovery advice after create: %s", out.String())
	}
}

func TestSignupRefusalAfterCreatePointsToEmailLink(t *testing.T) {
	_, fix := describeSignupRefusal(&signupAPIError{Status: 410, AccountSignupError: signupmodel.AccountSignupError{Code: signupmodel.AccountSignupErrorCodeSignupNotFound}}, true, false)
	if !strings.Contains(fix, "verification email") || !strings.Contains(fix, "system login") {
		t.Errorf("remediation = %q", fix)
	}
	_, fix = describeSignupRefusal(&signupAPIError{Status: 404, AccountSignupError: signupmodel.AccountSignupError{Code: signupmodel.AccountSignupErrorCodeSignupNotFound}}, false, false)
	if !strings.Contains(fix, "system signup") {
		t.Errorf("remediation = %q", fix)
	}
}

func TestSignupDoesNotFollowRedirects(t *testing.T) {
	var hits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer other.Close()
	m := newMockCloud(t)
	m.redirectCreateTo = other.URL + "/steal"
	f, out, _ := newTestFlow(m, &scriptedPrompter{})
	_, err := f.run(context.Background(), testInput)
	if meshkitErrors.GetCode(err) != ErrSignupUnexpectedResponseCode {
		t.Fatalf("err = %v", err)
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("the redirect target received %d request(s); the body must not follow a redirect", n)
	}
	if strings.Contains(out.String()+fmt.Sprint(err), testInput.Password) {
		t.Error("password leaked into output")
	}
}

func TestSignupHonoursLongRetryAfter(t *testing.T) {
	m := newMockCloud(t)
	m.provisioningPoll = 1
	m.retryAfter = "60"
	f, _, slept := newTestFlow(m, &scriptedPrompter{texts: []string{"123456"}})
	f.maxProvisionWait = 2 * time.Minute
	if _, err := f.run(context.Background(), testInput); err != nil {
		t.Fatal(err)
	}
	if len(*slept) != 1 || (*slept)[0] != 60*time.Second {
		t.Errorf("slept = %v, want one 60s wait", *slept)
	}

	m2 := newMockCloud(t)
	m2.provisioningPoll = 1
	m2.retryAfter = "100"
	f2, out2, slept2 := newTestFlow(m2, &scriptedPrompter{texts: []string{"123456", ""}})
	f2.maxProvisionWait = time.Minute
	// A fixed clock makes the remaining-delay assertion exact instead of
	// depending on how promptly the process is scheduled.
	fixedNow := time.Now()
	f2.now = func() time.Time { return fixedNow }
	if _, err := f2.run(context.Background(), testInput); err != nil {
		t.Fatalf("run: %v", err)
	}
	if !strings.Contains(out2.String(), "keep waiting") {
		t.Fatalf("out=%s", out2.String())
	}
	// The first attempt gave up without polling early; continuing waits out
	// the Retry-After it gave up on, then repeats the same verify request.
	if len(*slept2) != 1 || (*slept2)[0] != 100*time.Second {
		t.Fatalf("slept = %v, want one wait of exactly 100s before the repeat", *slept2)
	}
}

func TestSignupSleepIsInterruptible(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if err := sleepContext(ctx, time.Hour); err == nil || time.Since(start) > time.Second {
		t.Fatalf("sleepContext did not return promptly on cancel: %v", err)
	}

	m := newMockCloud(t)
	m.provisioningPoll = 5
	f, _, _ := newTestFlow(m, &scriptedPrompter{texts: []string{"123456"}})
	ctx2, cancel2 := context.WithCancel(context.Background())
	f.sleep = func(c context.Context, d time.Duration) error { cancel2(); return sleepContext(c, d) }
	_, err := f.run(ctx2, testInput)
	if meshkitErrors.GetCode(err) != ErrSignupRequestCode {
		t.Fatalf("err = %v", err)
	}
}

func TestSignupSurvivesLocalClockSkew(t *testing.T) {
	m := newMockCloud(t)
	f, _, _ := newTestFlow(m, &scriptedPrompter{texts: []string{"123456"}})
	f.now = func() time.Time { return time.Now().Add(48 * time.Hour) }
	if _, err := f.run(context.Background(), testInput); err != nil {
		t.Fatalf("a fast local clock must not make every challenge look expired: %v", err)
	}
}

func TestSignupUpstreamRetryOnlyForReplaySafeOps(t *testing.T) {
	m := newMockCloud(t)
	m.upstreamFailures["create"] = 2
	m.upstreamFailures["resend"] = 1
	f, out, slept := newTestFlow(m, &scriptedPrompter{texts: []string{"r", "r", "654321"}})
	if _, err := f.run(context.Background(), testInput); err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(*slept) != 2 || (*slept)[0] != time.Second || (*slept)[1] != 2*time.Second {
		t.Errorf("create backoff = %v, want [1s 2s]", *slept)
	}
	if m.callCount("resend") != 2 || m.resendCount() != 1 {
		t.Errorf("resend calls=%d delivered=%d: a 502 on resend must not be retried automatically", m.callCount("resend"), m.resendCount())
	}
	if !strings.Contains(out.String(), "Could not resend") {
		t.Errorf("output: %s", out.String())
	}
}

func TestSignupUpstreamExhaustedOnVerifyReprompts(t *testing.T) {
	m := newMockCloud(t)
	m.upstreamFailures["verify"] = signupUpstreamRetries + 1
	f, out, _ := newTestFlow(m, &scriptedPrompter{texts: []string{"123456", "123456"}})
	if _, err := f.run(context.Background(), testInput); err != nil {
		t.Fatalf("run: %v", err)
	}
	if !strings.Contains(out.String(), "unavailable") {
		t.Errorf("output: %s", out.String())
	}
}

func TestSignupInProgressWaitsTwoSeconds(t *testing.T) {
	m := newMockCloud(t)
	m.inProgress = 1
	f, _, slept := newTestFlow(m, &scriptedPrompter{texts: []string{"123456"}})
	if _, err := f.run(context.Background(), testInput); err != nil {
		t.Fatal(err)
	}
	if len(*slept) != 1 || (*slept)[0] != 2*time.Second {
		t.Errorf("slept = %v", *slept)
	}
}

func TestSignupLockedThenResend(t *testing.T) {
	m := newMockCloud(t)
	m.locked = true
	f, out, _ := newTestFlow(m, &scriptedPrompter{texts: []string{"123456", "r", "654321"}})
	if _, err := f.run(context.Background(), testInput); err != nil {
		t.Fatalf("run: %v", err)
	}
	if !strings.Contains(out.String(), "Too many wrong codes") {
		t.Errorf("output: %s", out.String())
	}
}

func TestSignupLockedWithNoResendsLeftEnds(t *testing.T) {
	m := newMockCloud(t)
	m.locked = true
	m.resendsLeft = 0
	f, _, _ := newTestFlow(m, &scriptedPrompter{texts: []string{"123456"}})
	_, err := f.run(context.Background(), testInput)
	if meshkitErrors.GetCode(err) != ErrSignupRefusedCode || !strings.Contains(meshkitErrors.GetRemedy(err), "verification email") {
		t.Fatalf("a locked sign-up with no resends must end, got %v", err)
	}
}

func TestSignupResendCooldown(t *testing.T) {
	m := newMockCloud(t)
	m.resendAllowed = time.Now().Add(time.Hour)
	f, out, _ := newTestFlow(m, &scriptedPrompter{texts: []string{"r", "123456"}})
	if _, err := f.run(context.Background(), testInput); err != nil {
		t.Fatal(err)
	}
	if m.callCount("resend") != 0 || !strings.Contains(out.String(), "can be requested in") {
		t.Errorf("resend calls=%d output=%s", m.callCount("resend"), out.String())
	}
}

func TestSignupFreshChallengeAfterPowReused(t *testing.T) {
	m := newMockCloud(t)
	m.powReused = 1
	f, _, _ := newTestFlow(m, &scriptedPrompter{texts: []string{"123456"}})
	if _, err := f.run(context.Background(), testInput); err != nil {
		t.Fatal(err)
	}
	if m.challengesFetched() != 2 {
		t.Errorf("challenges fetched = %d, want 2", m.challengesFetched())
	}
	// The second create must submit the distinct second challenge, not the
	// reused first one.
	bodies := m.bodies()
	if len(bodies) != 2 {
		t.Fatalf("creates = %d, want 2", len(bodies))
	}
	var second signupmodel.AccountSignupPayload
	if err := json.Unmarshal(bodies[1], &second); err != nil {
		t.Fatal(err)
	}
	if second.ProofOfWork.Challenge != testChallengeSecond {
		t.Errorf("second create challenge = %q, want the fresh challenge", second.ProofOfWork.Challenge)
	}
}

func TestSignupPasswordNeverEchoed(t *testing.T) {
	m := newMockCloud(t)
	m.emailInUse = true
	f, out, _ := newTestFlow(m, &scriptedPrompter{})
	_, err := f.run(context.Background(), testInput)
	all := out.String() + fmt.Sprint(err) + meshkitErrors.GetLDescription(err) + meshkitErrors.GetRemedy(err)
	if strings.Contains(all, testInput.Password) {
		t.Error("password leaked")
	}
}

func TestSignupInputValidationCountsCharacters(t *testing.T) {
	if err := validateSignupName(strings.Repeat("名", 22)); err != nil {
		t.Errorf("22 characters (66 bytes) must be accepted: %v", err)
	}
	if err := validateSignupName(strings.Repeat("名", 65)); err == nil {
		t.Error("65 characters must be rejected")
	}
	if err := validateSignupPassword("日本語です"); err == nil {
		t.Error("5 characters (15 bytes) must be rejected")
	}
	if err := validateSignupPassword(strings.Repeat("é", 8)); err != nil {
		t.Errorf("8 characters must be accepted: %v", err)
	}
}

func TestCollectInputTrimsFlagValues(t *testing.T) {
	f := &signupFlow{prompt: &scriptedPrompter{passwords: []string{"correct horse", "correct horse"}}, out: &bytes.Buffer{}}
	in, err := f.collectInput(cmdSystemSignupFlags{Email: " jane@example.com ", FirstName: " Jane", LastName: "Doe "})
	if err != nil {
		t.Fatal(err)
	}
	if in.FirstName != "Jane" || in.LastName != "Doe" || in.Email != "jane@example.com" {
		t.Errorf("input = %+v", in)
	}
}

func TestErrSignupRateLimitedParsesRetryAfter(t *testing.T) {
	if r := meshkitErrors.GetRemedy(ErrSignupRateLimited("Fri, 01 Jan 2027 00:00:00 GMT")); strings.Contains(r, "GMT") || !strings.Contains(r, "a little while") {
		t.Errorf("remedy = %q", r)
	}
	if r := meshkitErrors.GetRemedy(ErrSignupRateLimited("42")); !strings.Contains(r, "42 seconds") {
		t.Errorf("remedy = %q", r)
	}
}

// TestSignupCmdEndToEnd drives RunE against a mock Meshery Server (version and
// providers) and a mock Cloud, with --provider naming a registration key.
func TestSignupCmdEndToEnd(t *testing.T) {
	cloud := newMockCloud(t)
	dir := t.TempDir()
	tokenPath := filepath.Join(dir, "auth.json")

	meshery := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/system/version":
			w.WriteHeader(http.StatusOK)
		case "/api/providers":
			writeJSON(w, 200, map[string]utils.Provider{
				"cloud-key": {ProviderName: "Meshery Cloud", ProviderURL: cloud.srv.URL},
				"None":      {ProviderName: "Local"},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer meshery.Close()

	cfg := filepath.Join(dir, "config.yaml")
	yaml := fmt.Sprintf("contexts:\n  local:\n    endpoint: %s\n    token: default\n    platform: docker\n    components: []\n    channel: stable\n    version: latest\ncurrent-context: local\ntokens:\n  - location: %s\n    name: default\n", meshery.URL, tokenPath)
	if err := os.WriteFile(cfg, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	utils.SetupCustomContextEnv(t, cfg)
	utils.SetupMeshkitLoggerTesting(t, false)

	origInteractive, origPrompter, origFlags := utils.IsInteractiveTerminal, newSignupPrompter, systemSignupFlags
	t.Cleanup(func() {
		utils.IsInteractiveTerminal, newSignupPrompter, systemSignupFlags = origInteractive, origPrompter, origFlags
	})
	utils.IsInteractiveTerminal = func() bool { return true }
	prompter := &scriptedPrompter{texts: []string{"123456"}, passwords: []string{"correct horse battery", "correct horse battery"}}
	newSignupPrompter = func() signupPrompter { return prompter }

	systemSignupFlags = cmdSystemSignupFlags{Provider: "cloud-key", Email: "jane@example.com", FirstName: "Jane", LastName: "Doe"}
	t.Cleanup(func() { signupCmd.SetOut(nil); signupCmd.SetContext(context.TODO()) })
	signupCmd.SetContext(context.Background())
	var out bytes.Buffer
	signupCmd.SetOut(&out)
	if err := signupCmd.RunE(signupCmd, nil); err != nil {
		t.Fatalf("RunE: %v", err)
	}
	data, err := os.ReadFile(tokenPath)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got["meshery-provider"] != "cloud-key" || got["token"] != testAccessTok {
		t.Errorf("token file = %v", got)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(tokenPath); fi.Mode().Perm() != 0o600 {
			t.Errorf("mode = %v", fi.Mode().Perm())
		}
	}
	if strings.Contains(out.String(), testAccessTok) {
		t.Error("token printed")
	}

	// The Local provider (no URL) is refused before any request is made.
	systemSignupFlags.Provider = "None"
	err = signupCmd.RunE(signupCmd, nil)
	if meshkitErrors.GetCode(err) != ErrSignupLocalProviderCode {
		t.Fatalf("local provider: %v", err)
	}
}

// ---------------------------------------------------------------- second review

// A rejected password is the user correcting input, not a retry: sign-up
// keeps asking for a new password, keeping the email and name, past
// signupMaxCreateTries rejections.
func TestSignupPasswordRejectionsDoNotEndTheRun(t *testing.T) {
	m := newMockCloud(t)
	m.rejectPasswords = []string{testInput.Password, "rejected password 1", "rejected password 2", "rejected password 3"}
	p := &scriptedPrompter{
		texts: []string{"123456"},
		passwords: []string{
			"rejected password 1", "rejected password 1",
			"rejected password 2", "rejected password 2",
			"rejected password 3", "rejected password 3",
			"an accepted passphrase", "an accepted passphrase",
		},
	}
	f, _, _ := newTestFlow(m, p)
	if _, err := f.run(context.Background(), testInput); err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(p.passwords) != 0 || len(p.texts) != 0 {
		t.Errorf("unused answers left: passwords=%d texts=%d", len(p.passwords), len(p.texts))
	}
	bodies := m.bodies()
	if len(bodies) != 5 {
		t.Fatalf("create attempts = %d, want 5", len(bodies))
	}
	var last signupmodel.AccountSignupPayload
	if err := json.Unmarshal(bodies[len(bodies)-1], &last); err != nil {
		t.Fatal(err)
	}
	if string(last.Email) != strings.TrimSpace(testInput.Email) || last.FirstName != testInput.FirstName || last.LastName != testInput.LastName {
		t.Errorf("entered details were not kept: email=%q first=%q last=%q", last.Email, last.FirstName, last.LastName)
	}
	if last.Password != "an accepted passphrase" {
		t.Errorf("last create sent the wrong password")
	}
}

// When the user stops answering the password prompt, its error ends the run
// instead of a password refusal.
func TestSignupPasswordRejectionEndsWhenThePromptFails(t *testing.T) {
	m := newMockCloud(t)
	m.rejectAllPasswords = true
	f, _, _ := newTestFlow(m, &scriptedPrompter{})
	_, err := f.run(context.Background(), testInput)
	if err == nil || !strings.Contains(err.Error(), "unexpected password prompt") {
		t.Fatalf("err = %v", err)
	}
	if len(m.bodies()) != 1 {
		t.Errorf("create attempts = %d, want 1", len(m.bodies()))
	}
}

// An unusable proof-of-work challenge still counts toward signupMaxCreateTries.
func TestSignupProofOfWorkRetriesAreBounded(t *testing.T) {
	m := newMockCloud(t)
	m.powReused = signupMaxCreateTries
	f, _, _ := newTestFlow(m, &scriptedPrompter{})
	_, err := f.run(context.Background(), testInput)
	assertProofOfWorkRefusal(t, err)
	if len(m.bodies()) != signupMaxCreateTries {
		t.Errorf("create attempts = %d, want %d", len(m.bodies()), signupMaxCreateTries)
	}
}

// A password rejection between proof-of-work failures does not reset the
// proof-of-work budget: signupMaxCreateTries bounds the total number of
// unusable challenges in one run, however many passwords are rejected.
func TestSignupPasswordRejectionDoesNotResetProofOfWorkBudget(t *testing.T) {
	m := newMockCloud(t)
	m.powReused = signupMaxCreateTries - 1
	m.rejectPasswords = []string{testInput.Password}
	// After the unusable challenges and the rejected password, the next
	// create gets one more unusable challenge.
	m.onCreate = func() {
		if len(m.createBodies) == signupMaxCreateTries+1 {
			m.powReused = 1
		}
	}
	p := &scriptedPrompter{passwords: []string{"an accepted passphrase", "an accepted passphrase"}}
	f, _, _ := newTestFlow(m, p)
	_, err := f.run(context.Background(), testInput)
	assertProofOfWorkRefusal(t, err)
	if len(p.passwords) != 0 {
		t.Errorf("the rejected password was not re-prompted: %d answers left", len(p.passwords))
	}
	if got, want := len(m.bodies()), signupMaxCreateTries+1; got != want {
		t.Errorf("create attempts = %d, want %d", got, want)
	}
}

// assertProofOfWorkRefusal checks that err is the sign-up refusal for the
// provider's proof_of_work_reused answer, so a test proves the run ended
// because the proof-of-work retry budget ran out.
func assertProofOfWorkRefusal(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("expected the run to end with the provider's proof-of-work refusal")
	}
	if got := meshkitErrors.GetCode(err); got != ErrSignupRefusedCode {
		t.Fatalf("code = %q, want %q: %v", got, ErrSignupRefusedCode, err)
	}
	if want := string(signupmodel.AccountSignupErrorCodeProofOfWorkReused); !strings.Contains(err.Error(), want) {
		t.Fatalf("refusal does not name %q: %v", want, err)
	}
}

// Only Ctrl+C is a cancelled prompt; any other prompt failure keeps its cause.
func TestSignupPromptErrorKeepsTheCause(t *testing.T) {
	if got := meshkitErrors.GetCode(signupPromptError(readline.ErrInterrupt)); got != utils.ErrPromptCancelledCode {
		t.Errorf("Ctrl+C: code = %q, want %q", got, utils.ErrPromptCancelledCode)
	}
	for _, cause := range []error{io.EOF, promptui.ErrEOF, stderrors.New("read /dev/stdin: bad file descriptor")} {
		err := signupPromptError(cause)
		if got := meshkitErrors.GetCode(err); got != ErrSignupPromptCode {
			t.Errorf("%v: code = %q, want %q", cause, got, ErrSignupPromptCode)
		}
		if !strings.Contains(meshkitErrors.GetLDescription(err), cause.Error()) {
			t.Errorf("%v: cause missing from %q", cause, meshkitErrors.GetLDescription(err))
		}
	}
}

func TestSignupCreateReplaysIdenticalPayloadAfterTransportFailure(t *testing.T) {
	m := newMockCloud(t)
	m.dropCreate = 1
	m.create500 = 1
	f, _, slept := newTestFlow(m, &scriptedPrompter{texts: []string{"123456"}})
	if _, err := f.run(context.Background(), testInput); err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(m.bodies()) != 3 {
		t.Fatalf("create requests = %d, want 3", len(m.bodies()))
	}
	for i := 1; i < 3; i++ {
		if !bytes.Equal(m.bodies()[0], m.bodies()[i]) {
			t.Errorf("replay %d changed the payload (codeChallenge/proofOfWork must be identical)", i)
		}
	}
	if m.challengesFetched() != 1 {
		t.Errorf("challenges = %d: a replay must not fetch a new challenge", m.challengesFetched())
	}
	if len(*slept) != 2 {
		t.Errorf("backoffs = %v", *slept)
	}
}

func TestSignupCreateGivesUpBoundedAndPointsToEmail(t *testing.T) {
	m := newMockCloud(t)
	m.dropCreate = 100
	f, out, _ := newTestFlow(m, &scriptedPrompter{})
	_, err := f.run(context.Background(), testInput)
	if meshkitErrors.GetCode(err) != ErrSignupRequestCode {
		t.Fatalf("err = %v", err)
	}
	if len(m.bodies()) != signupUpstreamRetries+1 {
		t.Errorf("create requests = %d, want %d", len(m.bodies()), signupUpstreamRetries+1)
	}
	if !strings.Contains(out.String(), "verification email") {
		t.Errorf("no pointer to the verification email: %s", out.String())
	}
}

func TestSignupCreateTransportFailureNotReplayedOnCancel(t *testing.T) {
	m := newMockCloud(t)
	m.dropCreate = 100
	f, out, slept := newTestFlow(m, &scriptedPrompter{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Cancel from the server side, after the first create request has
	// arrived and before the connection is dropped: the create may have
	// been applied, and the cancelled context must stop any replay.
	m.onCreate = cancel
	if _, err := f.run(ctx, testInput); err == nil {
		t.Fatal("expected an error")
	}
	if len(m.bodies()) != 1 {
		t.Errorf("create requests = %d after cancel, want exactly 1", len(m.bodies()))
	}
	if len(*slept) != 0 {
		t.Errorf("replay backoffs after cancel: %v", *slept)
	}
	if !strings.Contains(out.String(), "verification email") {
		t.Errorf("no pointer to the verification email: %s", out.String())
	}
}

func TestSignupChallengeWithoutDateUsesExpiresAt(t *testing.T) {
	m := newMockCloud(t)
	m.noDate = true
	f, _, _ := newTestFlow(m, &scriptedPrompter{texts: []string{"123456"}})
	if _, err := f.run(context.Background(), testInput); err != nil {
		t.Fatalf("run: %v", err)
	}
}

func TestSignupChallengeExpiredByServerClock(t *testing.T) {
	m := newMockCloud(t)
	m.challengeLifetime = -time.Minute
	f, _, _ := newTestFlow(m, &scriptedPrompter{})
	_, err := f.run(context.Background(), testInput)
	if meshkitErrors.GetCode(err) != ErrSignupProofOfWorkCode {
		t.Fatalf("err = %v", err)
	}
}

func TestSolveProofOfWorkStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	_, err := solveProofOfWork(ctx, testChallenge, "a@b.co", 32, time.Time{}, time.Now)
	if meshkitErrors.GetCode(err) != ErrSignupProofOfWorkCode || time.Since(start) > time.Second {
		t.Fatalf("err=%v after %v", err, time.Since(start))
	}
}

func TestSignupVerifyRefusalMessages(t *testing.T) {
	for _, tc := range []struct {
		code   signupmodel.AccountSignupErrorCode
		status int
		want   string
		not    string
	}{
		{signupmodel.AccountSignupErrorCodeSignupVerifiedElsewhere, 409, "already verified", "not yet verified"},
		{signupmodel.AccountSignupErrorCodeSignupCompleted, 409, "already verified", "not yet verified"},
		{signupmodel.AccountSignupErrorCodeSignupExpired, 410, "not yet verified", "already verified"},
	} {
		m := newMockCloud(t)
		m.verifyFailCode, m.verifyFailStatus = tc.code, tc.status
		f, out, _ := newTestFlow(m, &scriptedPrompter{texts: []string{"123456"}})
		_, err := f.run(context.Background(), testInput)
		if meshkitErrors.GetCode(err) != ErrSignupRefusedCode {
			t.Fatalf("%s: err = %v", tc.code, err)
		}
		if !strings.Contains(out.String(), tc.want) || strings.Contains(out.String(), tc.not) {
			t.Errorf("%s: output %q", tc.code, out.String())
		}
		if !strings.Contains(meshkitErrors.GetRemedy(err), "system login") && tc.code != signupmodel.AccountSignupErrorCodeSignupExpired {
			t.Errorf("%s: remedy %q", tc.code, meshkitErrors.GetRemedy(err))
		}
	}
}

func TestSignupProvisioningTimeoutLetsUserKeepWaiting(t *testing.T) {
	m := newMockCloud(t)
	m.provisioningPoll = 4 // 3s each against a 10s budget: the first attempt times out
	f, out, _ := newTestFlow(m, &scriptedPrompter{texts: []string{"123456", ""}})
	f.maxProvisionWait = 10 * time.Second
	// The budget is elapsed time, so advance the clock by each simulated
	// wait instead of depending on real scheduling.
	now := time.Now()
	f.now = func() time.Time { return now }
	f.sleep = func(_ context.Context, d time.Duration) error { now = now.Add(d); return nil }
	if _, err := f.run(context.Background(), testInput); err != nil {
		t.Fatalf("run: %v", err)
	}
	if !strings.Contains(out.String(), "keep waiting") {
		t.Errorf("output: %s", out.String())
	}
}

func TestSignupResendCooldownUsesServerClock(t *testing.T) {
	m := newMockCloud(t)
	m.resendAllowed = time.Now().Add(-5 * time.Second) // the server would accept a resend now
	f, _, _ := newTestFlow(m, &scriptedPrompter{texts: []string{"r", "654321"}})
	f.now = func() time.Time { return time.Now().Add(-time.Hour) } // local clock far behind
	if _, err := f.run(context.Background(), testInput); err != nil {
		t.Fatalf("run: %v", err)
	}
	if m.resendCount() != 1 {
		t.Errorf("a skewed local clock blocked an allowed resend (resends=%d)", m.resendCount())
	}
}

func TestSignupStripsControlCharsFromServerText(t *testing.T) {
	if got := sanitizeForDisplay("a\x1b[31mred\x07\n"); strings.ContainsAny(got, "\x1b\x07\n") {
		t.Errorf("sanitized = %q", got)
	}
	e := &signupAPIError{Status: 400, AccountSignupError: signupmodel.AccountSignupError{Code: "x", Message: "\x1b]0;pwn\x07boom"}}
	if msg := describeAPIError(e); strings.ContainsRune(msg, 0x1b) {
		t.Errorf("message = %q", msg)
	}
	reasons := []string{"\x1b[2Jbad"}
	e.Reasons = &reasons
	if r := reasonsSuffix(e); strings.ContainsRune(r, 0x1b) {
		t.Errorf("reasons = %q", r)
	}
}

func TestSignupCmdResolvesTokenLocationBeforeAnyRequest(t *testing.T) {
	cloud := newMockCloud(t)
	dir := t.TempDir()
	meshery := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/system/version":
			w.WriteHeader(http.StatusOK)
		case "/api/providers":
			writeJSON(w, 200, map[string]utils.Provider{"cloud-key": {ProviderName: "Meshery Cloud", ProviderURL: cloud.srv.URL}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer meshery.Close()
	// The context names no token, so there is nowhere to save one.
	cfg := filepath.Join(dir, "config.yaml")
	yaml := fmt.Sprintf("contexts:\n  local:\n    endpoint: %s\n    platform: docker\n    components: []\n    channel: stable\n    version: latest\ncurrent-context: local\ntokens: []\n", meshery.URL)
	if err := os.WriteFile(cfg, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	utils.SetupCustomContextEnv(t, cfg)
	utils.SetupMeshkitLoggerTesting(t, false)

	origInteractive, origPrompter, origFlags := utils.IsInteractiveTerminal, newSignupPrompter, systemSignupFlags
	t.Cleanup(func() {
		utils.IsInteractiveTerminal, newSignupPrompter, systemSignupFlags = origInteractive, origPrompter, origFlags
		signupCmd.SetOut(nil)
		signupCmd.SetContext(context.TODO())
	})
	utils.IsInteractiveTerminal = func() bool { return true }
	newSignupPrompter = func() signupPrompter {
		return &scriptedPrompter{texts: []string{"123456"}, passwords: []string{"correct horse battery", "correct horse battery"}}
	}
	systemSignupFlags = cmdSystemSignupFlags{Provider: "cloud-key", Email: "jane@example.com", FirstName: "Jane", LastName: "Doe"}
	signupCmd.SetContext(context.Background())
	signupCmd.SetOut(&bytes.Buffer{})

	err := signupCmd.RunE(signupCmd, nil)
	if err == nil {
		t.Fatal("expected an error: no token entry for the context")
	}
	if cloud.challengesFetched() != 0 || len(cloud.bodies()) != 0 {
		t.Errorf("the account was created (challenges=%d creates=%d) although the token could not be saved", cloud.challengesFetched(), len(cloud.bodies()))
	}
}

func TestSolveProofOfWorkParallelIsValid(t *testing.T) {
	sol, err := solveProofOfWork(context.Background(), testChallenge, "Jane@Example.com", 18, time.Time{}, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range sol {
		if c < '0' || c > '9' {
			t.Fatalf("solution %q is not a decimal counter", sol)
		}
	}
	d := sha256.Sum256([]byte(testChallenge + "|jane@example.com|" + sol))
	if leadingZeroBits(d[:]) < 18 {
		t.Errorf("solution %q has %d zero bits", sol, leadingZeroBits(d[:]))
	}
}

func TestSignupUnknownCreateOutcomeNoticeSurvivesLaterRefusal(t *testing.T) {
	m := newMockCloud(t)
	m.dropCreate = 1
	m.rateLimitCreate = true // the replay is then rate limited
	f, out, _ := newTestFlow(m, &scriptedPrompter{})
	_, err := f.run(context.Background(), testInput)
	if meshkitErrors.GetCode(err) != ErrSignupRateLimitedCode {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(out.String(), "verification email") {
		t.Errorf("no unknown-outcome notice: %s", out.String())
	}
}

func TestSignupCmdTokenWriteFailureGuidesToLogin(t *testing.T) {
	cloud := newMockCloud(t)
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	tokenPath := filepath.Join(blocker, "auth.json") // a file where a directory is needed
	meshery := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/system/version":
			w.WriteHeader(http.StatusOK)
		case "/api/providers":
			writeJSON(w, 200, map[string]utils.Provider{"cloud-key": {ProviderName: "Meshery Cloud", ProviderURL: cloud.srv.URL}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer meshery.Close()
	cfg := filepath.Join(dir, "config.yaml")
	yaml := fmt.Sprintf("contexts:\n  local:\n    endpoint: %s\n    token: default\n    platform: docker\n    components: []\n    channel: stable\n    version: latest\ncurrent-context: local\ntokens:\n  - location: %s\n    name: default\n", meshery.URL, tokenPath)
	if err := os.WriteFile(cfg, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	utils.SetupCustomContextEnv(t, cfg)
	utils.SetupMeshkitLoggerTesting(t, false)

	origInteractive, origPrompter, origFlags := utils.IsInteractiveTerminal, newSignupPrompter, systemSignupFlags
	t.Cleanup(func() {
		utils.IsInteractiveTerminal, newSignupPrompter, systemSignupFlags = origInteractive, origPrompter, origFlags
		signupCmd.SetOut(nil)
		signupCmd.SetContext(context.TODO())
	})
	utils.IsInteractiveTerminal = func() bool { return true }
	newSignupPrompter = func() signupPrompter {
		return &scriptedPrompter{texts: []string{"123456"}, passwords: []string{"correct horse battery", "correct horse battery"}}
	}
	systemSignupFlags = cmdSystemSignupFlags{Provider: "cloud-key", Email: "jane@example.com", FirstName: "Jane", LastName: "Doe"}
	signupCmd.SetContext(context.Background())
	var out bytes.Buffer
	signupCmd.SetOut(&out)

	err := signupCmd.RunE(signupCmd, nil)
	if err == nil {
		t.Fatal("expected the token write to fail")
	}
	for _, guidance := range []string{"could not be saved", "system login"} {
		if n := strings.Count(err.Error(), guidance); n != 1 {
			t.Errorf("returned error has %q %d times, want once: %v", guidance, n, err)
		}
		if strings.Contains(out.String(), guidance) {
			t.Errorf("stdout printed %q that the returned error already carries: %q", guidance, out.String())
		}
	}
	if strings.Contains(out.String(), testAccessTok) {
		t.Error("token printed to stdout")
	}
	if strings.Contains(err.Error(), testAccessTok) {
		t.Error("token leaked in returned error")
	}
}

// ---------------------------------------------------------------- cloud report follow-ups

func (m *mockCloud) uas() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.userAgents...)
}

// The accessors below read handler-owned state under the lock, as bodies and
// uas do: receiving an HTTP response does not order the handler's writes
// before the test's reads.
func (m *mockCloud) resendCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.resends
}

func (m *mockCloud) challengesFetched() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.challengeCount
}

func (m *mockCloud) callCount(op string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls[op]
}

func (m *mockCloud) authHeaderSeen() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sawAuthHeader
}

func (m *mockCloud) codesSent() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.verifyCodes...)
}

func TestSignupUserAgentOnEveryRequest(t *testing.T) {
	orig := signupVersion
	signupVersion = func() string { return "v9.9.9" }
	t.Cleanup(func() { signupVersion = orig })

	m := newMockCloud(t)
	m.upstreamFailures["create"] = 1 // a retry
	m.provisioningPoll = 1           // a poll
	m.challenge429, m.create429 = 1, 1
	f, _, _ := newTestFlow(m, &scriptedPrompter{texts: []string{"000000", "r", "654321"}})
	if _, err := f.run(context.Background(), testInput); err != nil {
		t.Fatalf("run: %v", err)
	}
	uas := m.uas()
	if len(uas) < 8 {
		t.Fatalf("only %d requests recorded", len(uas))
	}
	for i, ua := range uas {
		if ua != "mesheryctl/v9.9.9" {
			t.Errorf("request %d User-Agent = %q", i, ua)
		}
	}
	paths := strings.Join(m.cmdsSeen, " ")
	for _, want := range []string{signupChallengePath, signupCreatePath, "/verify", "/resend-code"} {
		if !strings.Contains(paths, want) {
			t.Errorf("operation %s was not exercised", want)
		}
	}
}

func TestSignupUserAgentFallback(t *testing.T) {
	orig := signupVersion
	t.Cleanup(func() { signupVersion = orig })
	for _, v := range []string{"", "Not Set", "  "} {
		signupVersion = func() string { return v }
		if got := signupUserAgent(); got != "mesheryctl/dev" {
			t.Errorf("version %q: %q", v, got)
		}
	}
}

func TestSignupChallengeAndCreate429AreWaitedOut(t *testing.T) {
	m := newMockCloud(t)
	m.challenge429, m.create429 = 1, 2
	f, out, slept := newTestFlow(m, &scriptedPrompter{texts: []string{"123456"}})
	if _, err := f.run(context.Background(), testInput); err != nil {
		t.Fatalf("run: %v", err)
	}
	want := []time.Duration{5 * time.Second, 5 * time.Second, 5 * time.Second}
	if fmt.Sprint(*slept) != fmt.Sprint(want) {
		t.Errorf("slept = %v, want %v", *slept, want)
	}
	if !strings.Contains(out.String(), "rate limiting") {
		t.Errorf("no notice: %s", out.String())
	}
}

func TestSignup429BeyondBoundExitsWithWaitTime(t *testing.T) {
	for _, op := range []string{"challenge", "create"} {
		m := newMockCloud(t)
		m.rlRetryAfter = "300"
		if op == "challenge" {
			m.challenge429 = 1
		} else {
			m.create429 = 1
		}
		f, _, slept := newTestFlow(m, &scriptedPrompter{})
		_, err := f.run(context.Background(), testInput)
		if meshkitErrors.GetCode(err) != ErrSignupRateLimitedCode || !strings.Contains(meshkitErrors.GetRemedy(err), "300 seconds") || len(*slept) != 0 {
			t.Errorf("%s: err=%v slept=%v", op, err, *slept)
		}
	}
}

func TestSignup429RetriesAreBounded(t *testing.T) {
	m := newMockCloud(t)
	m.challenge429 = 1000
	m.rlRetryAfter = "30"
	f, _, slept := newTestFlow(m, &scriptedPrompter{})
	_, err := f.run(context.Background(), testInput)
	if meshkitErrors.GetCode(err) != ErrSignupRateLimitedCode {
		t.Fatalf("err = %v", err)
	}
	var total time.Duration
	for _, d := range *slept {
		total += d
	}
	if len(*slept) > signupRateLimitRetries || total > signupRateLimitBudget {
		t.Errorf("waited %v in %d sleeps", total, len(*slept))
	}
}

func TestSignup429MissingOrJunkRetryAfterExits(t *testing.T) {
	m := newMockCloud(t)
	m.challenge429 = 1
	m.rlRetryAfter = "Fri, 01 Jan 2027 00:00:00 GMT"
	f, _, slept := newTestFlow(m, &scriptedPrompter{})
	if _, err := f.run(context.Background(), testInput); meshkitErrors.GetCode(err) != ErrSignupRateLimitedCode || len(*slept) != 0 {
		t.Fatalf("err=%v slept=%v", err, *slept)
	}
}

func TestSignup429WaitIsCancellable(t *testing.T) {
	m := newMockCloud(t)
	m.create429 = 5
	f, _, _ := newTestFlow(m, &scriptedPrompter{})
	ctx, cancel := context.WithCancel(context.Background())
	f.api.sleep = func(c context.Context, d time.Duration) error { cancel(); return sleepContext(c, d) }
	start := time.Now()
	_, err := f.run(ctx, testInput)
	if err == nil || time.Since(start) > 2*time.Second {
		t.Fatalf("err=%v after %v", err, time.Since(start))
	}
}

func TestSignupResend429ShowsWaitAndContinues(t *testing.T) {
	m := newMockCloud(t)
	m.resend429 = 1
	m.rlRetryAfter = "9"
	f, out, _ := newTestFlow(m, &scriptedPrompter{texts: []string{"r", "r", "654321"}})
	if _, err := f.run(context.Background(), testInput); err != nil {
		t.Fatalf("run: %v", err)
	}
	if !strings.Contains(out.String(), "9 seconds") {
		t.Errorf("Retry-After not shown: %s", out.String())
	}
}

func TestSignupNotFoundIsTerminalWithClearMessage(t *testing.T) {
	m := newMockCloud(t)
	m.verifyFailCode, m.verifyFailStatus = signupmodel.AccountSignupErrorCodeSignupNotFound, 404
	f, _, _ := newTestFlow(m, &scriptedPrompter{texts: []string{"123456"}})
	_, err := f.run(context.Background(), testInput)
	if meshkitErrors.GetCode(err) != ErrSignupRefusedCode ||
		!strings.Contains(meshkitErrors.GetLDescription(err), "verifier") ||
		!strings.Contains(meshkitErrors.GetRemedy(err), "verification email") {
		t.Fatalf("verify 404: %v", err)
	}

	m2 := newMockCloud(t)
	m2.resendFailCode = signupmodel.AccountSignupErrorCodeSignupNotFound
	f2, _, _ := newTestFlow(m2, &scriptedPrompter{texts: []string{"r"}})
	_, err = f2.run(context.Background(), testInput)
	if meshkitErrors.GetCode(err) != ErrSignupRefusedCode || !strings.Contains(meshkitErrors.GetRemedy(err), "verification email") {
		t.Fatalf("resend 404: %v", err)
	}
}

func TestSignupHTMLBlockPageIsNotDumped(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("<html><body>Attention Required! SECRET-BLOCK-MARKER</body></html>"))
	}))
	defer srv.Close()
	f := &signupFlow{api: newSignupAPI(srv.URL), prompt: &scriptedPrompter{}, out: &bytes.Buffer{}, now: time.Now, rand: rand.Reader, sleep: sleepContext}
	_, err := f.run(context.Background(), testInput)
	desc := meshkitErrors.GetLDescription(err) + meshkitErrors.GetSDescription(err)
	if meshkitErrors.GetCode(err) != ErrSignupUnexpectedResponseCode || !strings.Contains(desc, "403") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(desc, "<html") || strings.Contains(desc, "SECRET-BLOCK-MARKER") {
		t.Errorf("HTML dumped: %s", desc)
	}
}

// ---------------------------------------------------------------- third review

func TestSignupCreateMalformed202PointsToEmail(t *testing.T) {
	m := newMockCloud(t)
	m.malformedCreate202 = true
	f, out, _ := newTestFlow(m, &scriptedPrompter{})
	_, err := f.run(context.Background(), testInput)
	if meshkitErrors.GetCode(err) != ErrSignupRequestCode {
		t.Fatalf("err = %v", err)
	}
	if len(m.bodies()) != 1 {
		t.Errorf("create requests = %d, want 1", len(m.bodies()))
	}
	// A 202 means the create was accepted even though its body could not be
	// decoded, so the recovery guidance must name the verification email.
	if !strings.Contains(out.String(), "verification email") || !strings.Contains(out.String(), "finish through its link") {
		t.Errorf("no email-link guidance after a malformed 202: %s", out.String())
	}
}

func TestSignupProvisioningContinueReusesAcceptedCode(t *testing.T) {
	m := newMockCloud(t)
	m.provisioningPoll = 1
	m.retryAfter = "5"
	f, _, _ := newTestFlow(m, &scriptedPrompter{texts: []string{"123456", ""}})
	f.maxProvisionWait = 2 * time.Second
	tok, err := f.run(context.Background(), testInput)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if tok != testAccessTok {
		t.Fatalf("token = %q", tok)
	}
	if codes := m.codesSent(); len(codes) != 2 || codes[0] != "123456" || codes[1] != "123456" {
		t.Errorf("verify codes = %v, want the accepted code repeated", codes)
	}
}

func TestSignupProvisioningStopEndsWithTimeout(t *testing.T) {
	m := newMockCloud(t)
	m.provisioningPoll = 1000
	f, out, _ := newTestFlow(m, &scriptedPrompter{texts: []string{"123456", "q"}})
	f.maxProvisionWait = 2 * time.Second
	_, err := f.run(context.Background(), testInput)
	if meshkitErrors.GetCode(err) != ErrSignupTimeoutCode {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(out.String(), "not yet verified") {
		t.Errorf("no recovery guidance: %s", out.String())
	}
}

func TestSignupResendInProgressRecordsCooldown(t *testing.T) {
	m := newMockCloud(t)
	m.resendInProgress = 1
	// First 'r' is refused with signup_in_progress; the second 'r' must be
	// held by the recorded two-second cooldown without another request,
	// and the original code still verifies.
	f, out, _ := newTestFlow(m, &scriptedPrompter{texts: []string{"r", "r", "123456"}})
	// A fixed clock keeps the second 'r' inside the two-second cooldown
	// however long the test is paused before it.
	fixedNow := time.Now()
	f.now = func() time.Time { return fixedNow }
	if _, err := f.run(context.Background(), testInput); err != nil {
		t.Fatalf("run: %v", err)
	}
	if m.resendCount() != 0 {
		t.Errorf("resends = %d, want 0 (the refused resend must not be replayed early)", m.resendCount())
	}
	if !strings.Contains(out.String(), "wait 2 second(s) before resending") || !strings.Contains(out.String(), "can be requested in") {
		t.Errorf("no resend cooldown guidance: %s", out.String())
	}
}

func TestSignupInvalidRequestRemedyAfterCreate(t *testing.T) {
	e := &signupAPIError{Status: 400, AccountSignupError: signupmodel.AccountSignupError{Code: signupmodel.AccountSignupErrorCodeInvalidRequest, Message: "bad"}}
	_, fix := describeSignupRefusal(e, true, false)
	if !strings.Contains(fix, "verification email") || strings.Contains(fix, "signup` again") {
		t.Errorf("post-create remedy = %q", fix)
	}
	_, fix = describeSignupRefusal(e, false, false)
	if !strings.Contains(fix, "Correct the details") {
		t.Errorf("pre-create remedy = %q", fix)
	}
	// After a create that may have been applied, the remedy must agree with
	// run's conditional account-exists message: the verification email
	// first, and correcting the details only when no email arrived.
	_, fix = describeSignupRefusal(e, false, true)
	if !strings.Contains(fix, "verification email if one arrived") || !strings.Contains(fix, "correct the details") {
		t.Errorf("uncertain-create remedy = %q", fix)
	}
}

func TestSignupMockRejectsUnknownSignupID(t *testing.T) {
	m := newMockCloud(t)
	unknown := uuid.Must(uuid.NewV4())
	for _, suffix := range []string{"/verify", "/resend-code"} {
		req, err := http.NewRequest(http.MethodPost, m.srv.URL+signupCreatePath+"/"+unknown.String()+suffix, strings.NewReader(`{"code":"123456","codeVerifier":"`+strings.Repeat("a", 43)+`"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s with unknown ID: status = %d, want 404", suffix, resp.StatusCode)
		}
	}
}

func resetSignupSubcommandFlags() {
	for _, cmd := range []*cobra.Command{signupCmd, signupStartCmd, signupVerifyCmd, signupResendCmd} {
		cmd.Flags().VisitAll(func(f *pflag.Flag) {
			_ = f.Value.Set(f.DefValue)
			f.Changed = false
		})
	}
}

func executeSignupCmdIO(t *testing.T, stdin io.Reader, args ...string) (stdout, stderr, logs string, err error) {
	t.Helper()
	origFlags := systemSignupFlags
	origStartFlags := systemSignupStartFlags
	origVerifyFlags := systemSignupVerifyFlags
	origResendFlags := systemSignupResendFlags
	origInteractive := utils.IsInteractiveTerminal
	origPrompter := newSignupPrompter
	t.Cleanup(func() {
		BreakupFunc()
		resetSignupSubcommandFlags()
		systemSignupFlags = origFlags
		systemSignupStartFlags = origStartFlags
		systemSignupVerifyFlags = origVerifyFlags
		systemSignupResendFlags = origResendFlags
		utils.IsInteractiveTerminal = origInteractive
		newSignupPrompter = origPrompter
		SystemCmd.SetArgs(nil)
		SystemCmd.SetIn(nil)
		SystemCmd.SetOut(nil)
		SystemCmd.SetErr(nil)
		SystemCmd.SetContext(context.TODO())
		for _, c := range []*cobra.Command{signupCmd, signupStartCmd, signupVerifyCmd, signupResendCmd} {
			c.SetIn(nil)
			c.SetContext(context.TODO())
		}
		SystemCmd.SilenceUsage = false
		SystemCmd.SilenceErrors = false
	})
	BreakupFunc()
	resetSignupSubcommandFlags()
	systemSignupFlags = cmdSystemSignupFlags{}
	systemSignupStartFlags = cmdSystemSignupStartFlags{}
	systemSignupVerifyFlags = cmdSystemSignupVerifyFlags{}
	systemSignupResendFlags = cmdSystemSignupResendFlags{}
	logBuf := utils.SetupMeshkitLoggerTesting(t, false)
	// Capture error logs too, so a test can tell an error that was logged
	// from one that was only returned.
	utils.Log.UpdateErrorLogOutput(logBuf)
	t.Cleanup(func() { utils.Log.UpdateErrorLogOutput(os.Stderr) })
	utils.IsInteractiveTerminal = func() bool { return false }
	SystemCmd.SilenceUsage = true
	SystemCmd.SilenceErrors = true
	var outBuf, errBuf bytes.Buffer
	SystemCmd.SetOut(&outBuf)
	SystemCmd.SetErr(&errBuf)
	SystemCmd.SetIn(stdin)
	// The root command installs the flag validator in the command context;
	// PreRunE reads it from there. Set it on the signup commands too: an
	// earlier test may have left an explicit context on them, which cobra
	// would keep instead of inheriting the parent's.
	for _, c := range []*cobra.Command{SystemCmd, signupCmd, signupStartCmd, signupVerifyCmd, signupResendCmd} {
		mesheryctlflags.InitValidators(c)
	}
	SystemCmd.SetArgs(append([]string{"signup"}, args...))
	err = SystemCmd.Execute()
	return outBuf.String(), errBuf.String(), logBuf.String(), err
}

// executeSignupCmd runs the real Cobra command (flag parsing, PreRunE, RunE)
// through the system command tree, and restores the command and flag state
// afterwards.
func executeSignupCmd(t *testing.T, args ...string) error {
	t.Helper()
	_, _, _, err := executeSignupCmdIO(t, nil, args...)
	return err
}

// A failing sign-up returns its error for the root command to print once,
// and does not log it as well.
func TestSignupErrorsAreNotLogged(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		code string
	}{
		{name: "no terminal", code: ErrSignupTerminalRequiredCode},
		{name: "two password sources", args: []string{"start", "-p", "Meshery", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", "pw.txt", "--password-stdin"}, code: ErrSignupInvalidInputCode},
		{name: "malformed verification code", args: []string{"verify", "--signup-id", "6f1c2b7e-0000-4000-8000-000000000001", "--code", "abc"}, code: ErrSignupInvalidInputCode},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, logs, err := executeSignupCmdIO(t, nil, tc.args...)
			if meshkitErrors.GetCode(err) != tc.code {
				t.Fatalf("err = %v, want code %s", err, tc.code)
			}
			if short := meshkitErrors.GetSDescription(err); strings.Contains(logs, short) {
				t.Errorf("the error was logged before being returned:\n%s", logs)
			}
		})
	}
}

func TestSignupCmdRejectsInvalidEmailFlag(t *testing.T) {
	err := executeSignupCmd(t, "--email", "not-an-email")
	if err == nil {
		t.Fatal("an invalid --email must fail through the command exit path")
	}
	if meshkitErrors.GetCode(err) == ErrSignupTerminalRequiredCode || meshkitErrors.GetCode(err) == utils.ErrCommandContextMissingCode {
		t.Fatalf("flag validation did not run before RunE: %v", err)
	}
	if !strings.Contains(err.Error(), "email") {
		t.Fatalf("validation error does not name the email flag: %v", err)
	}
}

func TestSignupCmdTrimsFlagValuesBeforeValidation(t *testing.T) {
	err := executeSignupCmd(t, "--email", " jane@example.com ", "--first-name", " Jane ", "--last-name", " Doe ")
	// Validation passed (the trimmed email is valid), so RunE is reached
	// and stops at the interactive-terminal requirement.
	if meshkitErrors.GetCode(err) != ErrSignupTerminalRequiredCode {
		t.Fatalf("err = %v, want the terminal requirement after validation passed", err)
	}
	if systemSignupFlags.Email != "jane@example.com" || systemSignupFlags.FirstName != "Jane" || systemSignupFlags.LastName != "Doe" {
		t.Errorf("flags not trimmed: %+v", systemSignupFlags)
	}
}

func TestSignupBaseURLRequiresHTTPS(t *testing.T) {
	for _, tc := range []struct {
		url     string
		wantErr string
	}{
		{"https://cloud.layer5.io", ""},
		{"http://localhost:9081", ""},
		{"http://127.0.0.1:9081", ""},
		{"http://[::1]:9081", ""},
		{"http://cloud.layer5.io", ErrSignupInvalidInputCode},
		{"ftp://cloud.layer5.io", ErrSignupInvalidInputCode},
		{"cloud.layer5.io", ErrSignupInvalidInputCode},
		{"", ErrSignupLocalProviderCode},
	} {
		_, err := signupBaseURL(utils.Provider{ProviderName: "Meshery", ProviderURL: tc.url})
		if tc.wantErr == "" && err != nil {
			t.Errorf("signupBaseURL(%q): %v", tc.url, err)
		}
		if tc.wantErr != "" && meshkitErrors.GetCode(err) != tc.wantErr {
			t.Errorf("signupBaseURL(%q) code = %q, want %q (err %v)", tc.url, meshkitErrors.GetCode(err), tc.wantErr, err)
		}
	}
}

func TestSignupRateLimitWaitBounds(t *testing.T) {
	if wait, ok := rateLimitWait("60"); !ok || wait != 60*time.Second {
		t.Errorf("rateLimitWait(60) = %v, %v", wait, ok)
	}
	// A value whose nanosecond conversion would wrap must be rejected, not
	// read as a short wait.
	if _, ok := rateLimitWait("18446744074"); ok {
		t.Error("rateLimitWait accepted an overflowing Retry-After")
	}
	if _, ok := rateLimitWait("61"); ok {
		t.Error("rateLimitWait accepted a wait over the bound")
	}
}

type failingBody struct{}

func (failingBody) Read([]byte) (int, error) { return 0, fmt.Errorf("connection reset") }
func (failingBody) Close() error             { return nil }

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A response whose body cannot be read still carries its Retry-After: a
// provisioning 202 must yield its delay, and a 429 must be waited out.
func TestSignupBodyReadFailurePreservesRetryAfter(t *testing.T) {
	api := newSignupAPI("https://example.invalid")
	api.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode:    http.StatusAccepted,
			Header:        http.Header{"Retry-After": {"7"}},
			Body:          failingBody{},
			ContentLength: -1,
		}, nil
	})
	completion, retryAfter, err := api.verify(context.Background(), "id", signupmodel.AccountSignupVerificationPayload{})
	if err != nil || completion != nil || retryAfter != 7*time.Second {
		t.Errorf("verify = %v, %v, %v; want nil, 7s, nil", completion, retryAfter, err)
	}

	calls := 0
	var slept []time.Duration
	api.sleep = func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }
	api.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return &http.Response{
				StatusCode:    http.StatusTooManyRequests,
				Header:        http.Header{"Retry-After": {"5"}},
				Body:          failingBody{},
				ContentLength: -1,
			}, nil
		}
		body, _ := json.Marshal(signupmodel.AccountSignupChallenge{
			Challenge: testChallenge, Algorithm: signupmodel.Sha256LeadingZeroBits,
			Difficulty: testDifficulty, ExpiresAt: time.Now().Add(time.Minute),
		})
		return &http.Response{
			StatusCode:    http.StatusCreated,
			Header:        http.Header{"Date": {time.Now().UTC().Format(http.TimeFormat)}},
			Body:          io.NopCloser(bytes.NewReader(body)),
			ContentLength: int64(len(body)),
		}, nil
	})
	if _, _, err := api.createChallenge(context.Background()); err != nil {
		t.Fatalf("createChallenge: %v", err)
	}
	if len(slept) != 1 || slept[0] != 5*time.Second {
		t.Errorf("slept = %v, want one 5s rate-limit wait", slept)
	}
}

func setupSignupTestConfig(t *testing.T, cloudURL string) (dir, tokenPath string) {
	t.Helper()
	dir = t.TempDir()
	tokenPath = filepath.Join(dir, "auth.json")
	meshery := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/system/version":
			w.WriteHeader(http.StatusOK)
		case "/api/providers":
			writeJSON(w, 200, map[string]utils.Provider{
				"cloud-key": {ProviderName: "Meshery Cloud", ProviderURL: cloudURL},
				"None":      {ProviderName: "Local"},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(meshery.Close)

	cfg := filepath.Join(dir, "config.yaml")
	yaml := fmt.Sprintf("contexts:\n  local:\n    endpoint: %s\n    token: default\n    platform: docker\n    components: []\n    channel: stable\n    version: latest\ncurrent-context: local\ntokens:\n  - location: %s\n    name: default\n", meshery.URL, tokenPath)
	if err := os.WriteFile(cfg, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	utils.SetupCustomContextEnv(t, cfg)
	return dir, tokenPath
}

func assertNoSecretLeak(t *testing.T, label, text string, secrets ...string) {
	t.Helper()
	for _, s := range secrets {
		if s != "" && strings.Contains(text, s) {
			t.Errorf("%s leaked secret %q: %s", label, s, text)
		}
	}
}

func assertMode0600(t *testing.T, path string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		return
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("%s mode = %v, want 0600", path, fi.Mode().Perm())
	}
}

func TestSignupSubcommandsRegistered(t *testing.T) {
	subcmds := map[string]*cobra.Command{}
	for _, c := range signupCmd.Commands() {
		subcmds[c.Name()] = c
	}
	for _, name := range []string{"start", "verify", "resend"} {
		if subcmds[name] == nil {
			t.Fatalf("subcommand %q not registered on signup", name)
		}
	}
	if signupStartCmd.Flags().Lookup("password") != nil {
		t.Error("start must not expose a --password value flag")
	}
	for _, f := range []string{"provider", "email", "first-name", "last-name", "password-file", "password-stdin", "output-format"} {
		if signupStartCmd.Flags().Lookup(f) == nil {
			t.Errorf("start missing flag --%s", f)
		}
	}
	for _, f := range []string{"signup-id", "code", "output-format"} {
		if signupVerifyCmd.Flags().Lookup(f) == nil {
			t.Errorf("verify missing flag --%s", f)
		}
	}
	for _, f := range []string{"signup-id", "output-format"} {
		if signupResendCmd.Flags().Lookup(f) == nil {
			t.Errorf("resend missing flag --%s", f)
		}
	}

	_, _, _, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", "pw.txt", "--password-stdin")
	if meshkitErrors.GetCode(err) != ErrSignupInvalidInputCode {
		t.Fatalf("both password flags: err = %v, want %s", err, ErrSignupInvalidInputCode)
	}

	_, _, _, err = executeSignupCmdIO(t, nil, "start", "--output-format", "xml")
	if err == nil || !strings.Contains(err.Error(), "output-format") {
		t.Fatalf("invalid output format: err = %v", err)
	}
}

func TestSignupStartAndVerifyWithPasswordFile(t *testing.T) {
	cloud := newMockCloud(t)
	dir, tokenPath := setupSignupTestConfig(t, cloud.srv.URL)
	pw := "correct horse battery"
	pwFile := filepath.Join(dir, "pw.txt")
	if err := os.WriteFile(pwFile, []byte(pw+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, logs, err := executeSignupCmdIO(t, nil,
		"start", "-p", "cloud-key", "--email", "jane@example.com",
		"--first-name", "Jane", "--last-name", "Doe",
		"--password-file", pwFile, "-o", "json",
	)
	if err != nil {
		t.Fatalf("start: %v (stderr=%s logs=%s)", err, stderr, logs)
	}

	var startOut signupStepOutput
	if err := json.Unmarshal([]byte(stdout), &startOut); err != nil {
		t.Fatalf("start JSON %q: %v", stdout, err)
	}
	if startOut.Status != signupStatusCodeSent || startOut.SignupID != cloud.id.String() || startOut.Email != "jane@example.com" || startOut.RetryAfterSeconds != 0 {
		t.Fatalf("startOut = %+v", startOut)
	}

	statePath := filepath.Join(dir, "signup", startOut.SignupID+".json")
	assertMode0600(t, statePath)
	rawState, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("read state: %v", err)
	}
	if strings.Contains(string(rawState), pw) {
		t.Error("pending state file must never store the password")
	}
	var st pendingSignupState
	if err := json.Unmarshal(rawState, &st); err != nil {
		t.Fatalf("unmarshal state: %v", err)
	}
	if st.SignupID != cloud.id.String() || st.ProviderKey != "cloud-key" || st.ProviderURL != cloud.srv.URL || len(st.CodeVerifier) != 43 {
		t.Fatalf("state = %+v", st)
	}
	assertNoSecretLeak(t, "start output", stdout+stderr+logs, pw, st.CodeVerifier)

	vStdout, vStderr, vLogs, err := executeSignupCmdIO(t, nil,
		"verify", "--signup-id", startOut.SignupID, "--code", "123456", "--output-format", "json",
	)
	if err != nil {
		t.Fatalf("verify: %v (stderr=%s logs=%s)", err, vStderr, vLogs)
	}
	var verifyOut signupStepOutput
	if err := json.Unmarshal([]byte(vStdout), &verifyOut); err != nil {
		t.Fatalf("verify JSON %q: %v", vStdout, err)
	}
	if verifyOut.Status != signupStatusVerified || verifyOut.SignupID != startOut.SignupID || verifyOut.Email != "jane@example.com" {
		t.Fatalf("verifyOut = %+v", verifyOut)
	}

	assertMode0600(t, tokenPath)
	tokData, err := os.ReadFile(tokenPath)
	if err != nil {
		t.Fatalf("read auth.json: %v", err)
	}
	var gotTok map[string]string
	if err := json.Unmarshal(tokData, &gotTok); err != nil {
		t.Fatal(err)
	}
	if gotTok["meshery-provider"] != "cloud-key" || gotTok["token"] != testAccessTok {
		t.Errorf("auth.json = %v", gotTok)
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Errorf("pending state file %s was not deleted after 201", statePath)
	}
	assertNoSecretLeak(t, "verify output", vStdout+vStderr+vLogs, pw, st.CodeVerifier, testAccessTok)
}

func TestSignupStartAndVerifyWithPasswordStdinAndImplicitSignupID(t *testing.T) {
	cloud := newMockCloud(t)
	dir, tokenPath := setupSignupTestConfig(t, cloud.srv.URL)
	pw := "correct horse battery"

	stdout, stderr, logs, err := executeSignupCmdIO(t, strings.NewReader(pw+"\r\n"),
		"start", "-p", "cloud-key", "--email", "jane@example.com",
		"--first-name", "Jane", "--last-name", "Doe",
		"--password-stdin", "-o", "json",
	)
	if err != nil {
		t.Fatalf("start stdin: %v (stderr=%s logs=%s)", err, stderr, logs)
	}
	var startOut signupStepOutput
	if err := json.Unmarshal([]byte(stdout), &startOut); err != nil {
		t.Fatalf("start JSON %q: %v", stdout, err)
	}

	statePath := filepath.Join(dir, "signup", startOut.SignupID+".json")
	rawState, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	var st pendingSignupState
	_ = json.Unmarshal(rawState, &st)

	// Omit --signup-id when only one pending sign-up exists.
	vStdout, vStderr, vLogs, err := executeSignupCmdIO(t, nil, "verify", "--code", "123456", "-o", "json")
	if err != nil {
		t.Fatalf("verify implicit id: %v (stderr=%s logs=%s)", err, vStderr, vLogs)
	}
	var verifyOut signupStepOutput
	if err := json.Unmarshal([]byte(vStdout), &verifyOut); err != nil {
		t.Fatalf("verify JSON %q: %v", vStdout, err)
	}
	if verifyOut.Status != signupStatusVerified || verifyOut.SignupID != startOut.SignupID {
		t.Fatalf("verifyOut = %+v", verifyOut)
	}
	if _, err := os.Stat(tokenPath); err != nil {
		t.Fatalf("auth.json missing: %v", err)
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Errorf("state file still exists: %v", err)
	}
	assertNoSecretLeak(t, "stdin flow", stdout+stderr+logs+vStdout+vStderr+vLogs, pw, st.CodeVerifier, testAccessTok)
}

func TestSignupVerifyRejectsAmbiguousMultiplePending(t *testing.T) {
	cloud := newMockCloud(t)
	dir, _ := setupSignupTestConfig(t, cloud.srv.URL)
	pwFile := filepath.Join(dir, "pw.txt")
	if err := os.WriteFile(pwFile, []byte("correct horse battery"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", pwFile, "-o", "json"); err != nil {
		t.Fatal(err)
	}
	otherID := uuid.Must(uuid.NewV4()).String()
	if _, err := savePendingSignupState(filepath.Join(dir, "signup"), pendingSignupState{
		SignupID: otherID, Email: "other@example.com", ProviderKey: "cloud-key", ProviderURL: cloud.srv.URL, CodeVerifier: strings.Repeat("a", 43),
	}); err != nil {
		t.Fatal(err)
	}

	_, _, _, err := executeSignupCmdIO(t, nil, "verify", "--code", "123456", "-o", "json")
	if meshkitErrors.GetCode(err) != ErrSignupInvalidInputCode {
		t.Fatalf("ambiguous verify err = %v", err)
	}

	// Explicit --signup-id still resolves and completes the intended sign-up.
	if _, _, _, err := executeSignupCmdIO(t, nil, "verify", "--signup-id", cloud.id.String(), "--code", "123456", "-o", "json"); err != nil {
		t.Fatalf("explicit verify failed: %v", err)
	}
}

func TestSignupResendCooldownAndLimit(t *testing.T) {
	// 1. Active cooldown blocks locally without calling POST /resend-code.
	cloud1 := newMockCloud(t)
	cloud1.resendAllowed = time.Now().Add(time.Hour)
	dir1, _ := setupSignupTestConfig(t, cloud1.srv.URL)
	pw1 := filepath.Join(dir1, "pw.txt")
	_ = os.WriteFile(pw1, []byte("correct horse battery"), 0o600)
	if _, _, _, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", pw1, "-o", "json"); err != nil {
		t.Fatal(err)
	}
	rOut1, _, _, err := executeSignupCmdIO(t, nil, "resend", "--signup-id", cloud1.id.String(), "-o", "json")
	if meshkitErrors.GetCode(err) != ErrSignupRateLimitedCode {
		t.Fatalf("cooldown resend err = %v", err)
	}
	var rlOut signupStepOutput
	if err := json.Unmarshal([]byte(rOut1), &rlOut); err != nil {
		t.Fatalf("cooldown JSON %q: %v", rOut1, err)
	}
	if rlOut.RetryAfterSeconds <= 0 || cloud1.callCount("resend") != 0 {
		t.Fatalf("cooldown out=%+v calls=%d", rlOut, cloud1.callCount("resend"))
	}

	// 2. Expired cooldown resends once (resendsLeft=1 -> 0), updates state, and next resend is blocked locally.
	cloud2 := newMockCloud(t)
	cloud2.resendAllowed = time.Now().Add(-5 * time.Second)
	cloud2.resendsLeft = 1
	dir2, tokenPath2 := setupSignupTestConfig(t, cloud2.srv.URL)
	pw2 := filepath.Join(dir2, "pw.txt")
	_ = os.WriteFile(pw2, []byte("correct horse battery"), 0o600)
	if _, _, _, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", pw2, "-o", "json"); err != nil {
		t.Fatal(err)
	}
	rOut2, _, _, err := executeSignupCmdIO(t, nil, "resend", "--signup-id", cloud2.id.String(), "-o", "json")
	if err != nil {
		t.Fatalf("resend: %v", err)
	}
	var sentOut signupStepOutput
	if err := json.Unmarshal([]byte(rOut2), &sentOut); err != nil {
		t.Fatalf("resend JSON %q: %v", rOut2, err)
	}
	if sentOut.Status != signupStatusCodeSent || cloud2.resendCount() != 1 {
		t.Fatalf("sentOut=%+v resends=%d", sentOut, cloud2.resendCount())
	}
	rawState, err := os.ReadFile(filepath.Join(dir2, "signup", cloud2.id.String()+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var updated pendingSignupState
	if err := json.Unmarshal(rawState, &updated); err != nil {
		t.Fatal(err)
	}
	if updated.ResendsRemaining != 0 {
		t.Fatalf("updated ResendsRemaining = %d, want 0", updated.ResendsRemaining)
	}

	_, _, _, err = executeSignupCmdIO(t, nil, "resend", "--signup-id", cloud2.id.String(), "-o", "json")
	if meshkitErrors.GetCode(err) != ErrSignupRefusedCode || cloud2.callCount("resend") != 1 {
		t.Fatalf("exhausted resend err=%v calls=%d", err, cloud2.callCount("resend"))
	}

	// Verify with the newly issued code "654321" still completes.
	if _, _, _, err := executeSignupCmdIO(t, nil, "verify", "--signup-id", cloud2.id.String(), "--code", "654321", "-o", "json"); err != nil {
		t.Fatalf("verify after resend: %v", err)
	}
	if _, err := os.Stat(tokenPath2); err != nil {
		t.Fatalf("auth.json missing after resend+verify: %v", err)
	}
}

func TestSignupVerifyProvisioning202AndInProgressReturnJSONWithoutBlocking(t *testing.T) {
	cloud := newMockCloud(t)
	cloud.inProgress = 1
	cloud.provisioningPoll = 1
	cloud.retryAfter = "5"
	dir, tokenPath := setupSignupTestConfig(t, cloud.srv.URL)
	pwFile := filepath.Join(dir, "pw.txt")
	_ = os.WriteFile(pwFile, []byte("correct horse battery"), 0o600)

	if _, _, _, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", pwFile, "-o", "json"); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(dir, "signup", cloud.id.String()+".json")

	// 1st verify hits 409 signup_in_progress -> returns provisioning JSON (2s) immediately.
	startTime := time.Now()
	out1, _, _, err := executeSignupCmdIO(t, nil, "verify", "--code", "123456", "-o", "json")
	if err != nil || time.Since(startTime) > time.Second {
		t.Fatalf("in_progress verify err=%v elapsed=%v", err, time.Since(startTime))
	}
	var res1 signupStepOutput
	if err := json.Unmarshal([]byte(out1), &res1); err != nil || res1.Status != signupStatusProvisioning || res1.RetryAfterSeconds != 2 {
		t.Fatalf("res1 = %+v (raw=%q err=%v)", res1, out1, err)
	}
	if _, err := os.Stat(statePath); err != nil {
		t.Fatalf("state must be preserved after signup_in_progress: %v", err)
	}

	// 2nd verify hits 202 provisioning with Retry-After: 5 -> returns immediately without sleeping 5s.
	startTime = time.Now()
	out2, _, _, err := executeSignupCmdIO(t, nil, "verify", "--code", "123456", "-o", "json")
	if err != nil || time.Since(startTime) > time.Second {
		t.Fatalf("202 verify err=%v elapsed=%v", err, time.Since(startTime))
	}
	var res2 signupStepOutput
	if err := json.Unmarshal([]byte(out2), &res2); err != nil || res2.Status != signupStatusProvisioning || res2.RetryAfterSeconds != 5 {
		t.Fatalf("res2 = %+v (raw=%q err=%v)", res2, out2, err)
	}
	if _, err := os.Stat(statePath); err != nil {
		t.Fatalf("state must be preserved after 202 provisioning: %v", err)
	}

	// 3rd verify hits 201 -> finishes and deletes state file.
	out3, _, _, err := executeSignupCmdIO(t, nil, "verify", "--code", "123456", "-o", "json")
	if err != nil {
		t.Fatalf("final verify: %v", err)
	}
	var res3 signupStepOutput
	if err := json.Unmarshal([]byte(out3), &res3); err != nil || res3.Status != signupStatusVerified {
		t.Fatalf("res3 = %+v (raw=%q)", res3, out3)
	}
	if _, err := os.Stat(tokenPath); err != nil {
		t.Fatalf("auth.json missing: %v", err)
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatalf("state file still exists after 201")
	}
}

func TestSignupSplitStep429ReturnsJSONWithoutBlocking(t *testing.T) {
	cloud := newMockCloud(t)
	cloud.create429 = 1
	cloud.rlRetryAfter = "7"
	dir, _ := setupSignupTestConfig(t, cloud.srv.URL)
	pwFile := filepath.Join(dir, "pw.txt")
	_ = os.WriteFile(pwFile, []byte("correct horse battery"), 0o600)

	// 429 on start must not sleep 7s and must return JSON with retryAfterSeconds.
	t0 := time.Now()
	sOut, _, _, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", pwFile, "-o", "json")
	if meshkitErrors.GetCode(err) != ErrSignupRateLimitedCode || time.Since(t0) > time.Second {
		t.Fatalf("start 429 err=%v elapsed=%v", err, time.Since(t0))
	}
	var startRL signupStepOutput
	if err := json.Unmarshal([]byte(sOut), &startRL); err != nil || startRL.Status != signupStatusRateLimited || startRL.RetryAfterSeconds != 7 {
		t.Fatalf("start 429 JSON=%q parsed=%+v err=%v", sOut, startRL, err)
	}

	// Retry start succeeds and creates pending state.
	if _, _, _, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", pwFile, "-o", "json"); err != nil {
		t.Fatalf("retry start: %v", err)
	}
	statePath := filepath.Join(dir, "signup", cloud.id.String()+".json")
	rawBefore, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}

	// 429 on verify returns JSON with retryAfterSeconds=7 and preserves codeVerifier.
	cloud.verifyRateLimit = 1
	t0 = time.Now()
	vOut, _, _, err := executeSignupCmdIO(t, nil, "verify", "--code", "123456", "-o", "json")
	if meshkitErrors.GetCode(err) != ErrSignupRateLimitedCode || time.Since(t0) > time.Second {
		t.Fatalf("verify 429 err=%v elapsed=%v", err, time.Since(t0))
	}
	var verifyRL signupStepOutput
	if err := json.Unmarshal([]byte(vOut), &verifyRL); err != nil || verifyRL.Status != signupStatusRateLimited || verifyRL.RetryAfterSeconds != 7 || verifyRL.SignupID != cloud.id.String() {
		t.Fatalf("verify 429 JSON=%q parsed=%+v err=%v", vOut, verifyRL, err)
	}
	rawAfter, err := os.ReadFile(statePath)
	if err != nil || !bytes.Equal(rawBefore, rawAfter) {
		t.Fatalf("verify 429 modified or deleted pending state")
	}

	// 429 on resend returns JSON with retryAfterSeconds=7 and preserves codeVerifier.
	cloud.resend429 = 1
	t0 = time.Now()
	rOut, _, _, err := executeSignupCmdIO(t, nil, "resend", "--signup-id", cloud.id.String(), "-o", "json")
	if meshkitErrors.GetCode(err) != ErrSignupRateLimitedCode || time.Since(t0) > time.Second {
		t.Fatalf("resend 429 err=%v elapsed=%v", err, time.Since(t0))
	}
	var resendRL signupStepOutput
	if err := json.Unmarshal([]byte(rOut), &resendRL); err != nil || resendRL.Status != signupStatusRateLimited || resendRL.RetryAfterSeconds != 7 {
		t.Fatalf("resend 429 JSON=%q parsed=%+v err=%v", rOut, resendRL, err)
	}
	rawAfterResend, err := os.ReadFile(statePath)
	if err != nil || !bytes.Equal(rawBefore, rawAfterResend) {
		t.Fatalf("resend 429 modified or deleted pending state")
	}

	// Retrying verify afterwards completes sign-up with the preserved codeVerifier.
	if _, _, _, err := executeSignupCmdIO(t, nil, "verify", "--code", "123456", "-o", "json"); err != nil {
		t.Fatalf("verify after 429: %v", err)
	}
}

func TestSignupStartLoopbackAndNonLoopbackHTTP(t *testing.T) {
	t.Run("rejects_non_loopback_http", func(t *testing.T) {
		dir, tokenPath := setupSignupTestConfig(t, "http://cloud.example.com")
		pwFile := filepath.Join(dir, "pw.txt")
		_ = os.WriteFile(pwFile, []byte("correct horse battery"), 0o600)
		_, _, _, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", pwFile, "-o", "json")
		if meshkitErrors.GetCode(err) != ErrSignupInvalidInputCode {
			t.Fatalf("non-loopback http err = %v, want %s", err, ErrSignupInvalidInputCode)
		}

		// Tampered state file with non-loopback http:// must also be rejected on verify/resend
		// because of the URL rule itself (not missing context or token metadata).
		tamperedID := uuid.Must(uuid.NewV4()).String()
		if _, err := savePendingSignupState(filepath.Join(dir, "signup"), pendingSignupState{
			SignupID: tamperedID, Email: "jane@example.com", ContextName: "local", TokenLocation: tokenPath, ProviderKey: "cloud-key", ProviderURL: "http://cloud.example.com", CodeVerifier: strings.Repeat("a", 43), ResendsRemaining: 1,
		}); err != nil {
			t.Fatal(err)
		}
		_, _, _, err = executeSignupCmdIO(t, nil, "verify", "--signup-id", tamperedID, "--code", "123456")
		if meshkitErrors.GetCode(err) != ErrSignupInvalidInputCode || !strings.Contains(meshkitErrors.GetLDescription(err), "HTTPS") {
			t.Fatalf("tampered verify err = %v (desc=%q), want HTTPS %s", err, meshkitErrors.GetLDescription(err), ErrSignupInvalidInputCode)
		}
		_, _, _, err = executeSignupCmdIO(t, nil, "resend", "--signup-id", tamperedID)
		if meshkitErrors.GetCode(err) != ErrSignupInvalidInputCode || !strings.Contains(meshkitErrors.GetLDescription(err), "HTTPS") {
			t.Fatalf("tampered resend err = %v (desc=%q), want HTTPS %s", err, meshkitErrors.GetLDescription(err), ErrSignupInvalidInputCode)
		}
	})

	t.Run("allows_loopback_http", func(t *testing.T) {
		cloud := newMockCloud(t)
		if !strings.HasPrefix(cloud.srv.URL, "http://127.0.0.1:") {
			t.Skipf("httptest server not on 127.0.0.1: %s", cloud.srv.URL)
		}
		dir, tokenPath := setupSignupTestConfig(t, cloud.srv.URL)
		pwFile := filepath.Join(dir, "pw.txt")
		_ = os.WriteFile(pwFile, []byte("correct horse battery"), 0o600)
		if _, _, _, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", pwFile, "-o", "json"); err != nil {
			t.Fatalf("loopback start: %v", err)
		}
		vOut, _, _, err := executeSignupCmdIO(t, nil, "verify", "--code", "123456", "-o", "json")
		if err != nil {
			t.Fatalf("loopback verify: %v", err)
		}
		var verifyOut signupStepOutput
		if err := json.Unmarshal([]byte(vOut), &verifyOut); err != nil || verifyOut.Status != signupStatusVerified {
			t.Fatalf("loopback verifyOut = %q (err=%v)", vOut, err)
		}
		if _, err := os.Stat(tokenPath); err != nil {
			t.Fatalf("auth.json missing: %v", err)
		}
	})
}

func TestSignupSplitStepSecretsNeverLeakedOnRefusals(t *testing.T) {
	cloud := newMockCloud(t)
	cloud.rejectAllPasswords = true
	cloud.echoRejectedPassword = true
	dir, _ := setupSignupTestConfig(t, cloud.srv.URL)
	pw := "secret-passphrase-123"
	pwFile := filepath.Join(dir, "pw.txt")
	_ = os.WriteFile(pwFile, []byte(pw), 0o600)

	stdout, stderr, logs, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", pwFile, "-o", "json")
	if meshkitErrors.GetCode(err) != ErrSignupRefusedCode {
		t.Fatalf("password rejected err = %v", err)
	}
	assertNoSecretLeak(t, "password_rejected", stdout+stderr+logs+fmt.Sprint(err)+meshkitErrors.GetLDescription(err), pw)

	t.Run("non_contract_400_body_excludes_echoed_secrets", func(t *testing.T) {
		cloud400 := newMockCloud(t)
		dir400, _ := setupSignupTestConfig(t, cloud400.srv.URL)
		pwFile400 := filepath.Join(dir400, "pw.txt")
		_ = os.WriteFile(pwFile400, []byte(pw), 0o600)

		cloud400.unexpected400Echo = true
		sOut, sErr, sLogs, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", pwFile400, "-o", "json")
		if meshkitErrors.GetCode(err) != ErrSignupUnexpectedResponseCode {
			t.Fatalf("unexpected 400 start err = %v, want %s", err, ErrSignupUnexpectedResponseCode)
		}
		if desc := meshkitErrors.GetLDescription(err); !strings.Contains(desc, opCreateSignup) || !strings.Contains(desc, "400") {
			t.Fatalf("unexpected 400 desc missing op/status: %q", desc)
		}
		assertNoSecretLeak(t, "unexpected 400 start", sOut+sErr+sLogs+fmt.Sprint(err)+meshkitErrors.GetLDescription(err), pw)

		cloud400.unexpected400Echo = false
		if _, _, _, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", pwFile400, "-o", "json"); err != nil {
			t.Fatal(err)
		}
		rawSt, err := os.ReadFile(filepath.Join(dir400, "signup", cloud400.id.String()+".json"))
		if err != nil {
			t.Fatal(err)
		}
		var st pendingSignupState
		_ = json.Unmarshal(rawSt, &st)

		cloud400.unexpected400Echo = true
		vOut, vErr, vLogs, err := executeSignupCmdIO(t, nil, "verify", "--code", "123456", "-o", "json")
		if meshkitErrors.GetCode(err) != ErrSignupUnexpectedResponseCode {
			t.Fatalf("unexpected 400 verify err = %v, want %s", err, ErrSignupUnexpectedResponseCode)
		}
		if desc := meshkitErrors.GetLDescription(err); !strings.Contains(desc, opVerifySignup) || !strings.Contains(desc, "400") {
			t.Fatalf("unexpected 400 verify desc missing op/status: %q", desc)
		}
		assertNoSecretLeak(t, "unexpected 400 verify", vOut+vErr+vLogs+fmt.Sprint(err)+meshkitErrors.GetLDescription(err), st.CodeVerifier)
	})

	t.Run("invalid_request_excludes_echoed_verifier_and_code", func(t *testing.T) {
		cloudIR := newMockCloud(t)
		cloudIR.resendAllowed = time.Now().Add(-5 * time.Second)
		dirIR, _ := setupSignupTestConfig(t, cloudIR.srv.URL)
		pwFileIR := filepath.Join(dirIR, "pw.txt")
		_ = os.WriteFile(pwFileIR, []byte(pw), 0o600)

		if _, _, _, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", pwFileIR, "-o", "json"); err != nil {
			t.Fatal(err)
		}
		rawSt, err := os.ReadFile(filepath.Join(dirIR, "signup", cloudIR.id.String()+".json"))
		if err != nil {
			t.Fatal(err)
		}
		var st pendingSignupState
		_ = json.Unmarshal(rawSt, &st)

		cloudIR.invalidRequestEcho = true
		const code = "654321"
		vOut, vErr, vLogs, err := executeSignupCmdIO(t, nil, "verify", "--code", code, "-o", "json")
		if meshkitErrors.GetCode(err) != ErrSignupRefusedCode {
			t.Fatalf("invalid_request verify err = %v, want %s", err, ErrSignupRefusedCode)
		}
		assertNoSecretLeak(t, "invalid_request verify", vOut+vErr+vLogs+fmt.Sprint(err)+meshkitErrors.GetLDescription(err), st.CodeVerifier, code)

		rOut, rErr, rLogs, err := executeSignupCmdIO(t, nil, "resend", "-o", "json")
		if meshkitErrors.GetCode(err) != ErrSignupRefusedCode {
			t.Fatalf("invalid_request resend err = %v, want %s", err, ErrSignupRefusedCode)
		}
		assertNoSecretLeak(t, "invalid_request resend", rOut+rErr+rLogs+fmt.Sprint(err)+meshkitErrors.GetLDescription(err), st.CodeVerifier)
	})
}

func TestSignupStartRejectsMissingInputsNonInteractive(t *testing.T) {
	cloud := newMockCloud(t)
	dir, _ := setupSignupTestConfig(t, cloud.srv.URL)
	pwFile := filepath.Join(dir, "pw.txt")
	_ = os.WriteFile(pwFile, []byte("correct horse battery"), 0o600)

	cases := [][]string{
		{"start", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", pwFile},
		{"start", "-p", "cloud-key", "--first-name", "Jane", "--last-name", "Doe", "--password-file", pwFile},
		{"start", "-p", "cloud-key", "--email", "jane@example.com", "--last-name", "Doe", "--password-file", pwFile},
		{"start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--password-file", pwFile},
		{"start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe"},
	}
	for _, args := range cases {
		if _, _, _, err := executeSignupCmdIO(t, nil, args...); meshkitErrors.GetCode(err) != ErrSignupInvalidInputCode {
			t.Errorf("args %v: err = %v, want %s", args, err, ErrSignupInvalidInputCode)
		}
	}
}

func TestSignupResendServerLimitUpdatesState(t *testing.T) {
	cloud := newMockCloud(t)
	cloud.resendAllowed = time.Now().Add(-5 * time.Second)
	cloud.resendFailCode = signupmodel.AccountSignupErrorCodeResendLimitReached
	dir, _ := setupSignupTestConfig(t, cloud.srv.URL)
	pwFile := filepath.Join(dir, "pw.txt")
	_ = os.WriteFile(pwFile, []byte("correct horse battery"), 0o600)

	if _, _, _, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", pwFile, "-o", "json"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := executeSignupCmdIO(t, nil, "resend", "-o", "json"); meshkitErrors.GetCode(err) != ErrSignupRefusedCode {
		t.Fatalf("server resend_limit_reached err = %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "signup", cloud.id.String()+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var st pendingSignupState
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	if st.ResendsRemaining != 0 {
		t.Errorf("ResendsRemaining = %d, want 0 after server resend_limit_reached", st.ResendsRemaining)
	}
}

func TestSignupVerifyInvalidCodeAndBadFlags(t *testing.T) {
	cloud := newMockCloud(t)
	dir, tokenPath := setupSignupTestConfig(t, cloud.srv.URL)
	pwFile := filepath.Join(dir, "pw.txt")
	_ = os.WriteFile(pwFile, []byte("correct horse battery"), 0o600)

	if _, _, _, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", pwFile, "-o", "json"); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(dir, "signup", cloud.id.String()+".json")

	// Bad --code formats and invalid UUID --signup-id fail locally before HTTP.
	for _, tc := range []struct {
		args     []string
		wantCode string
		wantText string
	}{
		{args: []string{"verify", "--code", "12345"}, wantCode: ErrSignupInvalidInputCode, wantText: "six digits"},
		{args: []string{"verify", "--code", "abcdef"}, wantCode: ErrSignupInvalidInputCode, wantText: "six digits"},
		{args: []string{"verify", "--signup-id", "../../escape", "--code", "123456"}},
	} {
		_, _, _, err := executeSignupCmdIO(t, nil, tc.args...)
		if err == nil {
			t.Errorf("args %v expected error, got nil", tc.args)
			continue
		}
		if tc.wantCode != "" && meshkitErrors.GetCode(err) != tc.wantCode {
			t.Errorf("args %v err = %v (code %s), want %s", tc.args, err, meshkitErrors.GetCode(err), tc.wantCode)
		}
		if tc.wantText != "" && !strings.Contains(meshkitErrors.GetLDescription(err), tc.wantText) {
			t.Errorf("args %v desc = %q, want substring %q", tc.args, meshkitErrors.GetLDescription(err), tc.wantText)
		}
	}
	for _, cmdSeen := range cloud.cmdsSeen {
		if strings.HasSuffix(cmdSeen, "/verify") {
			t.Fatalf("provider received verification request for invalid inputs: %v", cloud.cmdsSeen)
		}
	}

	// Wrong 6-digit code preserves state and returns clear attempt count, then right code completes.
	_, _, _, err := executeSignupCmdIO(t, nil, "verify", "--code", "000000", "-o", "json")
	if meshkitErrors.GetCode(err) != ErrSignupRefusedCode || !strings.Contains(meshkitErrors.GetLDescription(err), "4 attempt(s)") {
		t.Fatalf("wrong code err = %v (desc=%q)", err, meshkitErrors.GetLDescription(err))
	}
	if _, err := os.Stat(statePath); err != nil {
		t.Fatalf("state file missing after wrong code: %v", err)
	}

	if _, _, _, err := executeSignupCmdIO(t, nil, "verify", "--code", "123456", "-o", "json"); err != nil {
		t.Fatalf("verify after wrong code: %v", err)
	}
	if _, err := os.Stat(tokenPath); err != nil {
		t.Fatalf("auth.json missing: %v", err)
	}
}

func TestSignupStartPasswordFileErrorsAndTextMode(t *testing.T) {
	cloud := newMockCloud(t)
	cloud.resendAllowed = time.Now().Add(-5 * time.Second)
	dir, tokenPath := setupSignupTestConfig(t, cloud.srv.URL)

	// Missing password file fails locally.
	if _, _, _, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", filepath.Join(dir, "missing.txt")); meshkitErrors.GetCode(err) != ErrSignupInvalidInputCode {
		t.Fatalf("missing pw file err = %v", err)
	}
	// Short password fails locally without leaking password.
	shortPw := "short1"
	shortFile := filepath.Join(dir, "short.txt")
	_ = os.WriteFile(shortFile, []byte(shortPw), 0o600)
	stdout, stderr, logs, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", shortFile)
	if meshkitErrors.GetCode(err) != ErrSignupInvalidInputCode {
		t.Fatalf("short pw err = %v", err)
	}
	assertNoSecretLeak(t, "short pw", stdout+stderr+logs+fmt.Sprint(err), shortPw)

	// Text mode (no -o json) works end-to-end across start -> resend -> verify without TTY.
	pwFile := filepath.Join(dir, "pw.txt")
	_ = os.WriteFile(pwFile, []byte("correct horse battery"), 0o600)
	sOut, _, _, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", pwFile)
	if err != nil || !strings.Contains(sOut, cloud.id.String()) {
		t.Fatalf("text start err=%v out=%q", err, sOut)
	}
	rOut, _, _, err := executeSignupCmdIO(t, nil, "resend")
	if err != nil || !strings.Contains(rOut, "new verification code") {
		t.Fatalf("text resend err=%v out=%q", err, rOut)
	}
	if _, _, logs, err := executeSignupCmdIO(t, nil, "verify", "--code", "654321"); err != nil || !strings.Contains(logs, "signed in") {
		t.Fatalf("text verify err=%v logs=%q", err, logs)
	}
	if _, err := os.Stat(tokenPath); err != nil {
		t.Fatalf("auth.json missing: %v", err)
	}
}

func TestSignupStartPreflightsStateDirBeforeAnyRequest(t *testing.T) {
	cloud := newMockCloud(t)
	dir, _ := setupSignupTestConfig(t, cloud.srv.URL)
	pwFile := filepath.Join(dir, "pw.txt")
	_ = os.WriteFile(pwFile, []byte("correct horse battery"), 0o600)
	// Place a regular file at the pending state directory path so preflight fails.
	if err := os.WriteFile(filepath.Join(dir, "signup"), []byte("blocker"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, _, _, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", pwFile, "-o", "json")
	if meshkitErrors.GetCode(err) != ErrCreateDirCode {
		t.Fatalf("preflight err = %v, want code %s", err, ErrCreateDirCode)
	}
	if len(cloud.cmdsSeen) != 0 {
		t.Fatalf("cloud received requests despite unwritable state dir: %v", cloud.cmdsSeen)
	}
}

func TestSignupStartPostCreateStateSaveFailureReportsOrphan(t *testing.T) {
	for _, tc := range []struct {
		name    string
		jsonOut bool
	}{
		{name: "text", jsonOut: false},
		{name: "json", jsonOut: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cloud := newMockCloud(t)
			dir, _ := setupSignupTestConfig(t, cloud.srv.URL)
			pw := "correct horse battery"
			pwFile := filepath.Join(dir, "pw.txt")
			_ = os.WriteFile(pwFile, []byte(pw), 0o600)

			// Pass preflight cleanly, then block saving state once the remote create runs.
			cloud.onCreate = func() {
				stateDir := filepath.Join(dir, "signup")
				_ = os.RemoveAll(stateDir)
				_ = os.WriteFile(stateDir, []byte("blocked"), 0o600)
			}

			args := []string{"start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", pwFile}
			if tc.jsonOut {
				args = append(args, "-o", "json")
			}
			stdout, stderr, logs, err := executeSignupCmdIO(t, nil, args...)
			if err == nil {
				t.Fatal("expected error when saving pending state after create fails")
			}
			if !strings.Contains(err.Error(), "code was sent") || !strings.Contains(err.Error(), "verification email") || !strings.Contains(err.Error(), "system login") {
				t.Fatalf("unexpected error text: %v", err)
			}
			if n := strings.Count(err.Error(), "system login"); n != 1 {
				t.Errorf("returned error has system login guidance %d times, want once: %v", n, err)
			}
			if tc.jsonOut {
				if strings.TrimSpace(stdout) != "" {
					t.Errorf("json failure mode printed non-empty stdout: %q", stdout)
				}
			} else if strings.Contains(stdout, "system login") {
				t.Errorf("text failure mode printed the guidance that the returned error already carries: %q", stdout)
			}
			assertNoSecretLeak(t, "post-create state save failure", stdout+stderr+logs+err.Error(), pw)
		})
	}
}

func TestSignupVerifyRemovesPendingStateOnTokenWriteFailure(t *testing.T) {
	for _, tc := range []struct {
		name    string
		jsonOut bool
	}{
		{name: "text", jsonOut: false},
		{name: "json", jsonOut: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cloud := newMockCloud(t)
			dir, tokenPath := setupSignupTestConfig(t, cloud.srv.URL)
			pwFile := filepath.Join(dir, "pw.txt")
			_ = os.WriteFile(pwFile, []byte("correct horse battery"), 0o600)

			if _, _, _, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", pwFile, "-o", "json"); err != nil {
				t.Fatal(err)
			}
			statePath := filepath.Join(dir, "signup", cloud.id.String()+".json")

			// Make writing to the bound tokenPath fail after verification succeeds
			// by placing a directory at that exact location (same TokenLocation).
			if err := os.MkdirAll(tokenPath, 0o700); err != nil {
				t.Fatal(err)
			}

			args := []string{"verify", "--signup-id", cloud.id.String(), "--code", "123456"}
			if tc.jsonOut {
				args = append(args, "-o", "json")
			}
			stdout, _, _, err := executeSignupCmdIO(t, nil, args...)
			if err == nil {
				t.Fatal("expected error when writing auth.json fails")
			}
			for _, guidance := range []string{"system login", "could not be saved"} {
				if n := strings.Count(err.Error(), guidance); n != 1 {
					t.Errorf("returned error has %q %d times, want once: %v", guidance, n, err)
				}
			}
			if tc.jsonOut {
				if strings.TrimSpace(stdout) != "" {
					t.Errorf("json failure mode printed non-empty stdout: %q", stdout)
				}
			} else if strings.Contains(stdout, "system login") {
				t.Errorf("text failure mode printed the guidance that the returned error already carries: %q", stdout)
			}
			if _, statErr := os.Stat(statePath); !os.IsNotExist(statErr) {
				t.Fatalf("stale pending state %s still exists after verified token-write failure (stat err=%v)", statePath, statErr)
			}
		})
	}
}

func TestWrapVerifyTokenSaveErrorDoesNotDuplicateSignInGuidance(t *testing.T) {
	baseErr := stderrors.New("access denied")

	cases := []struct {
		name     string
		err      error
		wantCode string
		wantIs   error
	}{
		{
			name:     "ErrReplaceTokenFile",
			err:      utils.ErrReplaceTokenFile(baseErr),
			wantCode: utils.ErrReplaceTokenFileCode,
			wantIs:   baseErr,
		},
		{
			name:     "ErrAcquireTokenFileLock",
			err:      utils.ErrAcquireTokenFileLock(baseErr),
			wantCode: utils.ErrAcquireTokenFileLockCode,
			wantIs:   baseErr,
		},
		{
			name:     "ErrVerifyTokenFileACL",
			err:      utils.ErrVerifyTokenFileACL("/tmp/auth.json", 0x1, 0x2, baseErr),
			wantCode: utils.ErrVerifyTokenFileACLCode,
			wantIs:   baseErr,
		},
		{
			name:     "plain_os_error",
			err:      baseErr,
			wantCode: utils.ErrCreateFileCode,
			wantIs:   baseErr,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wrapped := wrapVerifyTokenSaveError("/tmp/auth.json", tc.err)
			if wrapped == nil {
				t.Fatal("expected non-nil wrapped error")
			}
			msg := wrapped.Error()
			if n := strings.Count(msg, "system login"); n != 1 {
				t.Errorf("wrapped error has %q %d times, want 1: %v", "system login", n, wrapped)
			}
			if !strings.Contains(msg, baseErr.Error()) {
				t.Errorf("wrapped error lost underlying cause %q: %v", baseErr.Error(), wrapped)
			}
			if gotCode := meshkitErrors.GetCode(wrapped); gotCode != tc.wantCode {
				t.Errorf("error code = %q, want %q", gotCode, tc.wantCode)
			}
			if !stderrors.Is(wrapped, tc.wantIs) {
				t.Errorf("errors.Is(wrapped, baseErr) = false, want true")
			}
		})
	}
}

func TestSignupInteractiveTokenWriteFailureDoesNotDuplicateSignInGuidance(t *testing.T) {
	cloud := newMockCloud(t)
	_, tokenPath := setupSignupTestConfig(t, cloud.srv.URL)
	utils.SetupMeshkitLoggerTesting(t, false)
	if err := os.MkdirAll(tokenPath, 0o700); err != nil {
		t.Fatal(err)
	}

	origInteractive, origPrompter, origFlags := utils.IsInteractiveTerminal, newSignupPrompter, systemSignupFlags
	t.Cleanup(func() {
		utils.IsInteractiveTerminal, newSignupPrompter, systemSignupFlags = origInteractive, origPrompter, origFlags
	})
	utils.IsInteractiveTerminal = func() bool { return true }
	prompter := &scriptedPrompter{texts: []string{"123456"}, passwords: []string{"correct horse battery", "correct horse battery"}}
	newSignupPrompter = func() signupPrompter { return prompter }

	systemSignupFlags = cmdSystemSignupFlags{Provider: "cloud-key", Email: "jane@example.com", FirstName: "Jane", LastName: "Doe"}
	t.Cleanup(func() { signupCmd.SetOut(nil); signupCmd.SetContext(context.TODO()) })
	signupCmd.SetContext(context.Background())
	var out bytes.Buffer
	signupCmd.SetOut(&out)

	err := signupCmd.RunE(signupCmd, nil)
	if err == nil {
		t.Fatal("expected error when writing auth.json fails")
	}
	for _, guidance := range []string{"system login", "could not be saved"} {
		if n := strings.Count(err.Error(), guidance); n != 1 {
			t.Errorf("returned error has %q %d times, want once: %v", guidance, n, err)
		}
		if strings.Contains(out.String(), guidance) {
			t.Errorf("stdout printed %q that the returned error already carries: %q", guidance, out.String())
		}
	}
	if strings.Contains(out.String(), testAccessTok) {
		t.Error("token printed to stdout")
	}
	if strings.Contains(err.Error(), testAccessTok) {
		t.Error("token leaked in returned error")
	}
}

func TestSignupResolvePendingStateValidationAndAutoResolve(t *testing.T) {
	t.Run("auto_resolve_ignores_non_uuid_json_files", func(t *testing.T) {
		cloud := newMockCloud(t)
		dir, tokenPath := setupSignupTestConfig(t, cloud.srv.URL)
		pwFile := filepath.Join(dir, "pw.txt")
		_ = os.WriteFile(pwFile, []byte("correct horse battery"), 0o600)

		if _, _, _, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", pwFile, "-o", "json"); err != nil {
			t.Fatal(err)
		}
		unrelatedPath := filepath.Join(dir, "signup", "notes.json")
		if err := os.WriteFile(unrelatedPath, []byte(`{"note":"keep me"}`), 0o600); err != nil {
			t.Fatal(err)
		}

		vOut, _, _, err := executeSignupCmdIO(t, nil, "verify", "--code", "123456", "-o", "json")
		if err != nil {
			t.Fatalf("verify with unrelated json file present: %v", err)
		}
		var verifyOut signupStepOutput
		if err := json.Unmarshal([]byte(vOut), &verifyOut); err != nil || verifyOut.Status != signupStatusVerified {
			t.Fatalf("verifyOut = %q (err=%v)", vOut, err)
		}
		if _, err := os.Stat(tokenPath); err != nil {
			t.Fatalf("auth.json missing: %v", err)
		}
		if _, err := os.Stat(unrelatedPath); err != nil {
			t.Errorf("unrelated non-UUID json file should remain untouched: %v", err)
		}
	})

	t.Run("rejects_invalid_or_mismatched_state_signup_id", func(t *testing.T) {
		cloud := newMockCloud(t)
		dir, _ := setupSignupTestConfig(t, cloud.srv.URL)
		stateDir := filepath.Join(dir, "signup")
		if err := os.MkdirAll(stateDir, 0o700); err != nil {
			t.Fatal(err)
		}

		fileID := uuid.Must(uuid.NewV4())
		otherID := uuid.Must(uuid.NewV4())
		statePath := filepath.Join(stateDir, fileID.String()+".json")

		// Write mismatched UUID into <fileID>.json (e.g., renamed or edited file).
		mismatched, _ := json.Marshal(pendingSignupState{
			SignupID: otherID.String(), Email: "jane@example.com", ProviderKey: "cloud-key", ProviderURL: cloud.srv.URL, CodeVerifier: strings.Repeat("a", 43),
		})
		if err := utils.WriteTokenFile(statePath, mismatched); err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := executeSignupCmdIO(t, nil, "verify", "--signup-id", fileID.String(), "--code", "123456"); meshkitErrors.GetCode(err) != ErrSignupInvalidInputCode {
			t.Fatalf("mismatched explicit verify err = %v, want %s", err, ErrSignupInvalidInputCode)
		}
		if _, _, _, err := executeSignupCmdIO(t, nil, "verify", "--code", "123456"); meshkitErrors.GetCode(err) != ErrSignupInvalidInputCode {
			t.Fatalf("mismatched auto-resolve verify err = %v, want %s", err, ErrSignupInvalidInputCode)
		}
		if _, _, _, err := executeSignupCmdIO(t, nil, "resend", "--signup-id", fileID.String()); meshkitErrors.GetCode(err) != ErrSignupInvalidInputCode {
			t.Fatalf("mismatched resend err = %v, want %s", err, ErrSignupInvalidInputCode)
		}

		// Write a non-UUID SignupID inside <fileID>.json.
		nonUUID, _ := json.Marshal(pendingSignupState{
			SignupID: "not-a-uuid", Email: "jane@example.com", ProviderKey: "cloud-key", ProviderURL: cloud.srv.URL, CodeVerifier: strings.Repeat("a", 43),
		})
		if err := utils.WriteTokenFile(statePath, nonUUID); err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := executeSignupCmdIO(t, nil, "verify", "--code", "123456"); meshkitErrors.GetCode(err) != ErrSignupInvalidInputCode {
			t.Fatalf("non-UUID state verify err = %v, want %s", err, ErrSignupInvalidInputCode)
		}
		if len(cloud.cmdsSeen) != 0 {
			t.Fatalf("no server request should happen for invalid state files, got: %v", cloud.cmdsSeen)
		}
	})
}

func TestSignupSplitStepHTTPDateRetryAfterJSON(t *testing.T) {
	cloud := newMockCloud(t)
	cloud.rlDate = "Fri, 01 Jan 2027 00:00:00 GMT"
	cloud.create429 = 1
	cloud.rlRetryAfter = "Fri, 01 Jan 2027 00:01:00 GMT"
	dir, _ := setupSignupTestConfig(t, cloud.srv.URL)
	pwFile := filepath.Join(dir, "pw.txt")
	_ = os.WriteFile(pwFile, []byte("correct horse battery"), 0o600)

	sOut, _, _, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", pwFile, "-o", "json")
	if meshkitErrors.GetCode(err) != ErrSignupRateLimitedCode {
		t.Fatalf("start 429 err=%v", err)
	}
	var startRL signupStepOutput
	if err := json.Unmarshal([]byte(sOut), &startRL); err != nil || startRL.Status != signupStatusRateLimited || startRL.RetryAfterSeconds != 60 {
		t.Fatalf("start HTTP-date 429 JSON=%q parsed=%+v err=%v", sOut, startRL, err)
	}

	// Succeed create, then return 202 provisioning with an HTTP-date Retry-After.
	if _, _, _, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", pwFile, "-o", "json"); err != nil {
		t.Fatal(err)
	}
	cloud.provisioningPoll = 1
	cloud.retryAfter = "Fri, 01 Jan 2027 00:01:00 GMT"
	vOut, _, _, err := executeSignupCmdIO(t, nil, "verify", "--code", "123456", "-o", "json")
	if err != nil {
		t.Fatalf("provisioning verify err=%v", err)
	}
	var provOut signupStepOutput
	if err := json.Unmarshal([]byte(vOut), &provOut); err != nil || provOut.Status != signupStatusProvisioning || provOut.RetryAfterSeconds != 60 {
		t.Fatalf("provisioning HTTP-date JSON=%q parsed=%+v err=%v", vOut, provOut, err)
	}
}

func TestSignupVerifyRequiresStartingContext(t *testing.T) {
	cloud := newMockCloud(t)
	dir := t.TempDir()
	localTok := filepath.Join(dir, "local-auth.json")
	otherTok := filepath.Join(dir, "other-auth.json")
	meshery := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/system/version":
			w.WriteHeader(http.StatusOK)
		case "/api/providers":
			writeJSON(w, 200, map[string]utils.Provider{
				"cloud-key": {ProviderName: "Meshery Cloud", ProviderURL: cloud.srv.URL},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(meshery.Close)

	cfgPath := filepath.Join(dir, "config.yaml")
	yaml := fmt.Sprintf(`contexts:
  local:
    endpoint: %s
    token: tok-local
    platform: docker
    components: []
    channel: stable
    version: latest
  other:
    endpoint: %s
    token: tok-other
    platform: docker
    components: []
    channel: stable
    version: latest
current-context: local
tokens:
  - location: %s
    name: tok-local
  - location: %s
    name: tok-other
`, meshery.URL, meshery.URL, localTok, otherTok)
	if err := os.WriteFile(cfgPath, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	utils.SetupCustomContextEnv(t, cfgPath)

	pwFile := filepath.Join(dir, "pw.txt")
	_ = os.WriteFile(pwFile, []byte("correct horse battery"), 0o600)
	if _, _, _, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", pwFile, "-o", "json"); err != nil {
		t.Fatal(err)
	}

	// Attempting verify under another context must be refused before any /verify call
	// and must never write into other-auth.json.
	_, _, _, err := executeSignupCmdIO(t, nil, "verify", "-c", "other", "--code", "123456", "-o", "json")
	if meshkitErrors.GetCode(err) != ErrSignupInvalidInputCode {
		t.Fatalf("wrong context verify err = %v, want %s", err, ErrSignupInvalidInputCode)
	}
	for _, cmdSeen := range cloud.cmdsSeen {
		if strings.HasSuffix(cmdSeen, "/verify") {
			t.Fatalf("verify should not have called server under wrong context: %v", cloud.cmdsSeen)
		}
	}
	if _, statErr := os.Stat(otherTok); !os.IsNotExist(statErr) {
		t.Fatalf("token must not be written to non-starting context (%v)", statErr)
	}

	// Verifying in the originating context succeeds and writes only local-auth.json.
	if _, _, _, err := executeSignupCmdIO(t, nil, "verify", "-c", "local", "--code", "123456", "-o", "json"); err != nil {
		t.Fatalf("originating context verify failed: %v", err)
	}
	if _, statErr := os.Stat(localTok); statErr != nil {
		t.Fatalf("expected token at starting context %s: %v", localTok, statErr)
	}
	if _, statErr := os.Stat(otherTok); !os.IsNotExist(statErr) {
		t.Fatalf("other context token should still not exist: %v", statErr)
	}
}

func TestSignupVerifyRetiresStateOnVerifiedElsewhere(t *testing.T) {
	cloud := newMockCloud(t)
	dir, _ := setupSignupTestConfig(t, cloud.srv.URL)
	pwFile := filepath.Join(dir, "pw.txt")
	_ = os.WriteFile(pwFile, []byte("correct horse battery"), 0o600)
	if _, _, _, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", pwFile, "-o", "json"); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(dir, "signup", cloud.id.String()+".json")

	cloud.verifyFailStatus = http.StatusConflict
	cloud.verifyFailCode = signupmodel.AccountSignupErrorCodeSignupVerifiedElsewhere
	if _, _, _, err := executeSignupCmdIO(t, nil, "verify", "--code", "123456", "-o", "json"); meshkitErrors.GetCode(err) != ErrSignupRefusedCode {
		t.Fatalf("verified elsewhere err = %v", err)
	}
	if _, statErr := os.Stat(statePath); !os.IsNotExist(statErr) {
		t.Fatalf("pending state %s should be removed on signup_verified_elsewhere (stat=%v)", statePath, statErr)
	}
}

func TestSignupResendInProgressTextSuggestsResend(t *testing.T) {
	cloud := newMockCloud(t)
	cloud.resendAllowed = time.Now().Add(-5 * time.Second)
	cloud.resendInProgress = 1
	dir, _ := setupSignupTestConfig(t, cloud.srv.URL)
	pwFile := filepath.Join(dir, "pw.txt")
	_ = os.WriteFile(pwFile, []byte("correct horse battery"), 0o600)
	if _, _, _, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", pwFile, "-o", "json"); err != nil {
		t.Fatal(err)
	}

	out, _, _, err := executeSignupCmdIO(t, nil, "resend")
	if meshkitErrors.GetCode(err) != ErrSignupTimeoutCode {
		t.Fatalf("resend in-progress err = %v, want %s", err, ErrSignupTimeoutCode)
	}
	if !strings.Contains(out, "system signup resend --signup-id") || strings.Contains(out, "system signup verify") {
		t.Fatalf("resend provisioning message = %q, want resend command guidance", out)
	}
}

func TestSignupVerifyReportsStateCleanupFailureWithoutRepeatingVerify(t *testing.T) {
	cloud := newMockCloud(t)
	dir, tokenPath := setupSignupTestConfig(t, cloud.srv.URL)
	pwFile := filepath.Join(dir, "pw.txt")
	_ = os.WriteFile(pwFile, []byte("correct horse battery"), 0o600)
	if _, _, _, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", pwFile, "-o", "json"); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(dir, "signup")
	statePath := filepath.Join(stateDir, cloud.id.String()+".json")

	// Make removing statePath fail while keeping it readable and tokenPath writable:
	// on Windows an open file handle blocks deletion; on Unix mode 0500 on the dir does.
	if runtime.GOOS == "windows" {
		lockedHandle, err := os.Open(statePath)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = lockedHandle.Close() })
	} else {
		if err := os.Chmod(stateDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(stateDir, 0o700) })
	}

	out, _, _, err := executeSignupCmdIO(t, nil, "verify", "--code", "123456", "-o", "json")
	if err == nil {
		t.Fatal("expected cleanup error when pending state cannot be removed")
	}
	var verifyOut signupStepOutput
	if jerr := json.Unmarshal([]byte(out), &verifyOut); jerr != nil || verifyOut.Status != signupStatusVerified {
		t.Fatalf("stdout should still report verified JSON on cleanup failure, got %q (err=%v)", out, jerr)
	}
	if _, statErr := os.Stat(tokenPath); statErr != nil {
		t.Fatalf("token should have been saved before cleanup failure: %v", statErr)
	}
	if !strings.Contains(err.Error(), "token was saved") || !strings.Contains(err.Error(), "local cleanup") || !strings.Contains(err.Error(), "do not repeat verification") {
		t.Fatalf("unexpected cleanup error text: %v", err)
	}
}

func TestStagePendingStateFilePreservesExistingOnFailure(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "existing.json")
	original := []byte(`{"signupId":"keep-me"}`)
	if err := os.WriteFile(target, original, 0o600); err != nil {
		t.Fatal(err)
	}

	writeFail := stderrors.New("simulated write failure")
	if err := stagePendingStateFile(dir, target, []byte(`{"signupId":"new"}`), func(f *os.File, _ []byte) error {
		_ = f.Close()
		return writeFail
	}); !stderrors.Is(err, writeFail) {
		t.Fatalf("err = %v, want %v", err, writeFail)
	}

	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, original) {
		t.Fatalf("existing state changed after failed write: %q", got)
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(ents) != 1 || ents[0].Name() != "existing.json" {
		t.Fatalf("temporary staging file leaked in dir: %v", ents)
	}
}

func TestSignupStartMalformed202JSONIncludesRecoveryGuidance(t *testing.T) {
	cloud := newMockCloud(t)
	cloud.malformedCreate202 = true
	dir, _ := setupSignupTestConfig(t, cloud.srv.URL)
	pwFile := filepath.Join(dir, "pw.txt")
	_ = os.WriteFile(pwFile, []byte("correct horse battery"), 0o600)

	stdout, _, _, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", pwFile, "-o", "json")
	if meshkitErrors.GetCode(err) != ErrSignupRequestCode {
		t.Fatalf("malformed 202 err = %v, want %s", err, ErrSignupRequestCode)
	}
	if strings.TrimSpace(stdout) != "" {
		t.Fatalf("malformed 202 JSON mode printed stdout: %q", stdout)
	}
	detail := meshkitErrors.GetLDescription(err) + " " + meshkitErrors.GetRemedy(err)
	if !strings.Contains(detail, "verification email") || !strings.Contains(detail, "system login") {
		t.Fatalf("malformed 202 error missing verification email / login recovery guidance: %q", detail)
	}
}

func TestSignupVerifyBindsTokenLocationWithinSameContext(t *testing.T) {
	cloud := newMockCloud(t)
	dir := t.TempDir()
	tokA := filepath.Join(dir, "auth-a.json")
	tokB := filepath.Join(dir, "auth-b.json")
	meshery := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/system/version":
			w.WriteHeader(http.StatusOK)
		case "/api/providers":
			writeJSON(w, 200, map[string]utils.Provider{
				"cloud-key": {ProviderName: "Meshery Cloud", ProviderURL: cloud.srv.URL},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(meshery.Close)

	cfgPath := filepath.Join(dir, "config.yaml")
	writeCfg := func(activeToken string) {
		yaml := fmt.Sprintf(`contexts:
  local:
    endpoint: %s
    token: %s
    platform: docker
    components: []
    channel: stable
    version: latest
current-context: local
tokens:
  - location: %s
    name: tok-a
  - location: %s
    name: tok-b
`, meshery.URL, activeToken, tokA, tokB)
		if err := os.WriteFile(cfgPath, []byte(yaml), 0o600); err != nil {
			t.Fatal(err)
		}
		utils.SetupCustomContextEnv(t, cfgPath)
	}

	writeCfg("tok-a")
	pwFile := filepath.Join(dir, "pw.txt")
	_ = os.WriteFile(pwFile, []byte("correct horse battery"), 0o600)
	if _, _, _, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", pwFile, "-o", "json"); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(dir, "signup", cloud.id.String()+".json")

	// Reassign the same context ("local") to a different token file before verify.
	writeCfg("tok-b")
	_, _, _, err := executeSignupCmdIO(t, nil, "verify", "--code", "123456", "-o", "json")
	if meshkitErrors.GetCode(err) != ErrSignupInvalidInputCode {
		t.Fatalf("token reassignment verify err = %v, want %s", err, ErrSignupInvalidInputCode)
	}
	for _, seen := range cloud.cmdsSeen {
		if strings.HasSuffix(seen, "/verify") {
			t.Fatalf("verify should not call server when token location changed: %v", cloud.cmdsSeen)
		}
	}
	if _, statErr := os.Stat(tokB); !os.IsNotExist(statErr) {
		t.Fatalf("verify must not write to newly assigned token file (%v)", statErr)
	}
	if _, statErr := os.Stat(statePath); statErr != nil {
		t.Fatalf("pending state must be preserved on token mismatch: %v", statErr)
	}

	// Restoring the original token assignment allows verify to succeed and write tok-a.
	writeCfg("tok-a")
	if _, _, _, err := executeSignupCmdIO(t, nil, "verify", "--code", "123456", "-o", "json"); err != nil {
		t.Fatalf("verify after restoring token failed: %v", err)
	}
	if _, statErr := os.Stat(tokA); statErr != nil {
		t.Fatalf("expected token at original location %s: %v", tokA, statErr)
	}
}

func TestSignupExpiredStateExcludedFromImplicitLookupAndRetiredOnVerify(t *testing.T) {
	// 1. Explicit verify on a signup returning signup_expired retires its state file.
	cloudExp := newMockCloud(t)
	dirExp, _ := setupSignupTestConfig(t, cloudExp.srv.URL)
	pwExp := filepath.Join(dirExp, "pw.txt")
	_ = os.WriteFile(pwExp, []byte("correct horse battery"), 0o600)
	if _, _, _, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "expired@example.com", "--first-name", "Exp", "--last-name", "User", "--password-file", pwExp, "-o", "json"); err != nil {
		t.Fatal(err)
	}
	expiredStatePath := filepath.Join(dirExp, "signup", cloudExp.id.String()+".json")
	cloudExp.verifyFailStatus = http.StatusConflict
	cloudExp.verifyFailCode = signupmodel.AccountSignupErrorCodeSignupExpired
	if _, _, _, err := executeSignupCmdIO(t, nil, "verify", "--signup-id", cloudExp.id.String(), "--code", "123456", "-o", "json"); meshkitErrors.GetCode(err) != ErrSignupRefusedCode {
		t.Fatalf("explicit expired verify err = %v, want %s", err, ErrSignupRefusedCode)
	}
	if _, statErr := os.Stat(expiredStatePath); !os.IsNotExist(statErr) {
		t.Fatalf("expired pending state %s should be removed on signup_expired (stat=%v)", expiredStatePath, statErr)
	}

	// 2. Implicit lookup excludes locally expired records while still requiring
	// --signup-id when two live signups remain.
	cloud := newMockCloud(t)
	dir, tokenPath := setupSignupTestConfig(t, cloud.srv.URL)
	stateDir := filepath.Join(dir, "signup")
	pwFile := filepath.Join(dir, "pw.txt")
	_ = os.WriteFile(pwFile, []byte("correct horse battery"), 0o600)

	if _, _, _, err := executeSignupCmdIO(t, nil, "start", "-p", "cloud-key", "--email", "jane@example.com", "--first-name", "Jane", "--last-name", "Doe", "--password-file", pwFile, "-o", "json"); err != nil {
		t.Fatal(err)
	}

	expiredID := uuid.Must(uuid.NewV4()).String()
	if _, err := savePendingSignupState(stateDir, pendingSignupState{
		SignupID:      expiredID,
		Email:         "expired@example.com",
		ContextName:   "local",
		TokenLocation: tokenPath,
		ProviderKey:   "cloud-key",
		ProviderURL:   cloud.srv.URL,
		CodeVerifier:  strings.Repeat("a", 43),
		ExpiresAt:     time.Now().Add(-time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	// With only 1 live signup + 1 expired signup, implicit verify succeeds cleanly on the live one.
	vOut, _, _, err := executeSignupCmdIO(t, nil, "verify", "--code", "123456", "-o", "json")
	if err != nil {
		t.Fatalf("implicit verify with 1 live + 1 expired failed: %v", err)
	}
	var verifyOut signupStepOutput
	if jerr := json.Unmarshal([]byte(vOut), &verifyOut); jerr != nil || verifyOut.SignupID != cloud.id.String() || verifyOut.Status != signupStatusVerified {
		t.Fatalf("verifyOut = %q (err=%v)", vOut, jerr)
	}

	// With only expired signups remaining, implicit lookup fails locally with no HTTP call.
	beforeCalls := len(cloud.cmdsSeen)
	_, _, _, err = executeSignupCmdIO(t, nil, "verify", "--code", "123456", "-o", "json")
	if meshkitErrors.GetCode(err) != ErrSignupInvalidInputCode || !strings.Contains(meshkitErrors.GetLDescription(err), "expired") {
		t.Fatalf("only-expired implicit verify err = %v (desc=%q)", err, meshkitErrors.GetLDescription(err))
	}
	if len(cloud.cmdsSeen) != beforeCalls {
		t.Fatalf("only-expired implicit verify should not hit provider: %v", cloud.cmdsSeen[beforeCalls:])
	}

	// With two live signups (plus the expired one), --signup-id is still required.
	for _, liveID := range []string{uuid.Must(uuid.NewV4()).String(), uuid.Must(uuid.NewV4()).String()} {
		if _, err := savePendingSignupState(stateDir, pendingSignupState{
			SignupID:      liveID,
			Email:         liveID + "@example.com",
			ContextName:   "local",
			TokenLocation: tokenPath,
			ProviderKey:   "cloud-key",
			ProviderURL:   cloud.srv.URL,
			CodeVerifier:  strings.Repeat("b", 43),
			ExpiresAt:     time.Now().Add(time.Hour),
		}); err != nil {
			t.Fatal(err)
		}
	}
	_, _, _, err = executeSignupCmdIO(t, nil, "verify", "--code", "123456", "-o", "json")
	if meshkitErrors.GetCode(err) != ErrSignupInvalidInputCode || !strings.Contains(meshkitErrors.GetLDescription(err), "Multiple pending") {
		t.Fatalf("two live + one expired verify err = %v (desc=%q)", err, meshkitErrors.GetLDescription(err))
	}
}
