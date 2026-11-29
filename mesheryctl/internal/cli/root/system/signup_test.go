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
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitErrors "github.com/meshery/meshkit/errors"
	signupmodel "github.com/meshery/schemas/models/v1beta3/account_signup"
	openapi_types "github.com/oapi-codegen/runtime/types"
)

const (
	testDifficulty = 8
	testChallenge  = "asc1.AAAAAAAAAAAAAAAAAAAAAA.8.1700000000.AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	testAccessTok  = "test-access-token-value"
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
	challengeUsed bool
	id            uuid.UUID
	codeChallenge string
	email         string
	attempts      int
	resends       int
	code          string // the currently valid code
	cmdsSeen      []string
	sawAuthHeader bool

	emailInUse       bool
	rejectPasswords  []string // first create attempts answer password_rejected with these
	provisioningPoll int      // verify answers 202 this many times before 201
	rateLimitCreate  bool
	expireCode       bool // the first verify answers verification_code_expired
	resendAllowed    time.Time
	resendsLeft      int
}

func newMockCloud(t *testing.T) *mockCloud {
	m := &mockCloud{t: t, id: uuid.Must(uuid.NewV4()), code: "123456", attempts: 5, resendsLeft: 3}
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
		Email: openapiEmail(m.email), ClientName: signupClientName,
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
	if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
		m.sawAuthHeader = true
	}
	m.cmdsSeen = append(m.cmdsSeen, r.Method+" "+r.URL.Path)
	if r.Method != http.MethodPost {
		m.t.Errorf("unexpected method %s", r.Method)
	}
	if r.URL.Path != signupChallengePath && r.Header.Get("Content-Type") != "application/json" {
		m.t.Errorf("Content-Type = %q on %s", r.Header.Get("Content-Type"), r.URL.Path)
	}

	switch {
	case r.URL.Path == signupChallengePath:
		writeJSON(w, http.StatusCreated, signupmodel.AccountSignupChallenge{
			Challenge: testChallenge, Algorithm: signupmodel.Sha256LeadingZeroBits,
			Difficulty: testDifficulty, ExpiresAt: time.Now().Add(time.Minute),
		})
	case r.URL.Path == signupCreatePath:
		m.create(w, r)
	case strings.HasSuffix(r.URL.Path, "/verify"):
		m.verify(w, r)
	case strings.HasSuffix(r.URL.Path, "/resend-code"):
		m.resend(w, r)
	default:
		http.NotFound(w, r)
	}
}

func openapiEmail(s string) (e signupEmail) { return signupEmail(s) }

func (m *mockCloud) create(w http.ResponseWriter, r *http.Request) {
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
	if p.ProofOfWork.Challenge != testChallenge {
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
	if len(m.rejectPasswords) > 0 && p.Password == m.rejectPasswords[0] {
		m.apiError(w, 422, signupmodel.AccountSignupErrorCodePasswordRejected, "weak", nil, []string{"password is too common"})
		return
	}
	m.codeChallenge, m.email = p.CodeChallenge, string(p.Email)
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
	var p signupmodel.AccountSignupVerificationPayload
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		m.t.Errorf("verify body: %v", err)
	}
	if !m.checkVerifier(w, p.CodeVerifier) {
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
		w.Header().Set("Retry-After", "3")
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
	var p signupmodel.AccountSignupResendPayload
	_ = json.NewDecoder(r.Body).Decode(&p)
	if !m.checkVerifier(w, p.CodeVerifier) {
		return
	}
	m.resends++
	m.resendsLeft--
	m.attempts = 5
	m.code = "654321"
	writeJSON(w, http.StatusAccepted, m.state())
}

func newTestFlow(m *mockCloud, p signupPrompter) (*signupFlow, *bytes.Buffer, *[]time.Duration) {
	out := &bytes.Buffer{}
	var slept []time.Duration
	api := newSignupAPI(m.srv.URL)
	api.sleep = func(d time.Duration) { slept = append(slept, d) }
	f := &signupFlow{
		api: api, prompt: p, out: out, rand: rand.Reader, now: time.Now,
		sleep:            func(d time.Duration) { slept = append(slept, d) },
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
	if m.sawAuthHeader {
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
	if m.resends != 1 {
		t.Errorf("resends = %d", m.resends)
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
	if m.resends != 1 {
		t.Errorf("resends = %d", m.resends)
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
	f, _, _ := newTestFlow(m, &scriptedPrompter{texts: []string{"123456"}})
	f.maxProvisionWait = 10 * time.Second
	_, err := f.run(context.Background(), testInput)
	if meshkitErrors.GetCode(err) != ErrSignupTimeoutCode {
		t.Fatalf("err = %v", err)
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
	f := &signupFlow{api: newSignupAPI(srv.URL), prompt: &scriptedPrompter{}, out: &bytes.Buffer{}, now: time.Now, rand: rand.Reader}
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
	for in, want := range map[string]time.Duration{"5": 5 * time.Second, "0": time.Second, "9999": 30 * time.Second, "": 2 * time.Second, "x": 2 * time.Second} {
		if got := parseRetryAfter(in); got != want {
			t.Errorf("%q: %v want %v", in, got, want)
		}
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

type signupEmail = openapi_types.Email

func base64URL(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
