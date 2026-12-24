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
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/constants"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitErrors "github.com/meshery/meshkit/errors"
	core "github.com/meshery/schemas/models/core"
	signupmodel "github.com/meshery/schemas/models/v1beta3/account_signup"
	openapi_types "github.com/oapi-codegen/runtime/types"
)

// This file implements the client side of the account sign-up contract in
// meshery/schemas (v1beta3/account_signup, docs/account-signup-contract.md):
// exactly the four unauthenticated operations it defines, nothing more.

const (
	// signupClientName names this client to the provider. It must match
	// ^[A-Za-z0-9][A-Za-z0-9 ._-]{0,62}$.
	signupClientName = "mesheryctl"

	signupChallengePath = "/api/identity/signup-challenges"
	signupCreatePath    = "/api/identity/signups"

	signupHTTPTimeout = 30 * time.Second
	// signupMaxBody bounds how much of a response is read.
	signupMaxBody = 1 << 20

	// Bounds on server-controlled waiting.
	signupMaxProvisionWait = 2 * time.Minute
	signupMinRetryAfter    = 1 * time.Second
	// signupMaxRetryAfterSeconds is an overflow guard for a parsed
	// Retry-After, far beyond any wait budget: a delay the provider asked
	// for is never shortened to fit, because polling early would break the
	// contract's wait. 9e9 seconds times time.Second stays inside int64.
	signupMaxRetryAfterSeconds = 9_000_000_000
	signupInProgressWait       = 2 * time.Second // contract: retry signup_in_progress after 2 s
	signupUpstreamRetries      = 3
	// signupMaxCreateTries bounds create attempts lost to an unusable
	// proof-of-work challenge. A rejected password is the user correcting
	// input, not a retry, so it does not count toward this limit.
	signupMaxCreateTries = 3

	// The contract allows difficulty 8..32; anything else is not a challenge
	// this client will grind on.
	signupMinDifficulty = 8
	signupMaxDifficulty = 32

	signupPoWAlgorithm = "sha256-leading-zero-bits"

	opCreateSignup    = "createAccountSignup"
	opCreateChallenge = "createAccountSignupChallenge"
	opVerifySignup    = "verifyAccountSignup"

	// A 429 on a challenge or create is waited out when its Retry-After is
	// at most signupMaxRateLimitWait, up to signupRateLimitRetries times and
	// signupRateLimitBudget in total.
	signupMaxRateLimitWait = 60 * time.Second
	signupRateLimitRetries = 3
	signupRateLimitBudget  = 2 * time.Minute
)

var signupCodePattern = regexp.MustCompile(`^[0-9]{6}$`)

// signupAPIError is a refusal carrying the contract's AccountSignupError body.
type signupAPIError struct {
	Status int
	signupmodel.AccountSignupError
}

func (e *signupAPIError) Error() string {
	return fmt.Sprintf("sign-up refused (HTTP %d, %s): %s", e.Status, e.Code, e.Message)
}

// signupRateLimitError wraps ErrSignupRateLimited with the parsed Retry-After
// delay in seconds so split-step JSON output can report retryAfterSeconds.
type signupRateLimitError struct {
	err               error
	retryAfterSeconds int
}

func (e *signupRateLimitError) Error() string { return e.err.Error() }
func (e *signupRateLimitError) Unwrap() error { return e.err }

// signupContractCodes are the AccountSignupError codes the contract defines.
// A body whose code is anything else (for example the "meshery-cloud-NNNN"
// code of a MeshKit 500 body) is not a sign-up refusal.
var signupContractCodes = map[signupmodel.AccountSignupErrorCode]bool{
	signupmodel.AccountSignupErrorCodeEmailInUse:              true,
	signupmodel.AccountSignupErrorCodeInvalidRequest:          true,
	signupmodel.AccountSignupErrorCodePasswordRejected:        true,
	signupmodel.AccountSignupErrorCodeProofOfWorkExpired:      true,
	signupmodel.AccountSignupErrorCodeProofOfWorkInvalid:      true,
	signupmodel.AccountSignupErrorCodeProofOfWorkReused:       true,
	signupmodel.AccountSignupErrorCodeResendLimitReached:      true,
	signupmodel.AccountSignupErrorCodeSignupCompleted:         true,
	signupmodel.AccountSignupErrorCodeSignupExpired:           true,
	signupmodel.AccountSignupErrorCodeSignupInProgress:        true,
	signupmodel.AccountSignupErrorCodeSignupNotFound:          true,
	signupmodel.AccountSignupErrorCodeSignupRejected:          true,
	signupmodel.AccountSignupErrorCodeSignupUnavailable:       true,
	signupmodel.AccountSignupErrorCodeSignupVerifiedElsewhere: true,
	signupmodel.AccountSignupErrorCodeUpstreamUnavailable:     true,
	signupmodel.AccountSignupErrorCodeVerificationCodeExpired: true,
	signupmodel.AccountSignupErrorCodeVerificationCodeInvalid: true,
	signupmodel.AccountSignupErrorCodeVerificationLocked:      true,
}

// signupAPI is the HTTP client for the four sign-up operations.
type signupAPI struct {
	baseURL string
	http    *http.Client
	sleep   sleepFunc
	// createMaybeApplied records that a createAccountSignup request may
	// have been applied but its outcome could not be confirmed: a transport
	// failure, a 5xx, or a 202 whose body could not be decoded.
	createMaybeApplied bool
	userAgent          string
	// notice reports to the user that a request is being waited out.
	notice func(string)
	// noRateLimitWait makes 429 return immediately instead of sleeping/retrying.
	noRateLimitWait bool
}

// sleepFunc waits for d, or returns early with the context's error.
type sleepFunc func(ctx context.Context, d time.Duration) error

// sleepContext is the real sleepFunc: Ctrl+C (which cancels ctx) interrupts the wait.
func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// signupVersion supplies mesheryctl's build version; tests replace it.
var signupVersion = constants.GetMesheryctlVersion

// signupUserAgent is the User-Agent of every sign-up request. Some edge
// networks refuse the default Go agent with a 403 block page.
func signupUserAgent() string {
	v := strings.TrimSpace(signupVersion())
	if v == "" || v == "Not Set" {
		v = "dev"
	}
	return "mesheryctl/" + v
}

func newSignupAPI(baseURL string) *signupAPI {
	return &signupAPI{
		baseURL:   strings.TrimRight(baseURL, "/"),
		userAgent: signupUserAgent(),
		http: &http.Client{
			Timeout: signupHTTPTimeout,
			// Never follow a redirect: a 307 or 308 would replay the POST body
			// (password, verifier, code) to wherever Location points. A
			// redirect is reported as an unexpected answer instead.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		sleep: sleepContext,
	}
}

type signupResponse struct {
	Status int
	Header http.Header
	Body   []byte
}

// callMode says which failures call may repeat the identical request for.
type callMode int

const (
	// callOnce never repeats (resend: a repeat can mail a second code).
	callOnce callMode = iota
	// callReplayUpstream repeats a 502 upstream_unavailable (verify).
	callReplayUpstream
	// callReplayAll also repeats after a transport failure or a 500 whose
	// outcome is unknown. Only for operations the contract makes idempotent:
	// a challenge request, and a create, which with the same email and
	// codeChallenge returns the live sign-up again.
	callReplayAll
)

// call posts payload (nil for no body) as JSON, with no credentials, and
// returns the answer when its status is one of want. 429 and contract
// refusals become errors. A 502 upstream_unavailable is retried with backoff
// only when replaySafe is set: creating a sign-up and verifying a code can be
// repeated harmlessly, but repeating a resend can mail a second code, spend
// resend budget and invalidate a code that was in fact delivered.
func (a *signupAPI) call(ctx context.Context, op, path string, payload any, mode callMode, want ...int) (*signupResponse, error) {
	var body []byte
	if payload != nil {
		var err error
		if body, err = json.Marshal(payload); err != nil {
			return nil, ErrSignupRequest(op, err)
		}
	}

	backoff := time.Second
	rateLimitRetries := 0
	var rateLimitWaited time.Duration
	for attempt := 0; ; attempt++ {
		resp, err := a.once(ctx, op, path, body)
		if err != nil {
			// A body that could not be read still carries its status and
			// headers. A 429 and a provisioning 202 are decided from
			// Retry-After alone, so those answers are usable as they are;
			// any other answer needs its body and stays a failure.
			usable := resp != nil && (resp.Status == http.StatusTooManyRequests ||
				(resp.Status == http.StatusAccepted && op == opVerifySignup))
			if !usable {
				if op == opCreateSignup {
					a.createMaybeApplied = true
				}
				if mode == callReplayAll && ctx.Err() == nil && attempt < signupUpstreamRetries {
					if serr := a.sleep(ctx, backoff); serr != nil {
						return nil, ErrSignupRequest(op, serr)
					}
					backoff *= 2
					continue
				}
				return nil, err
			}
		}
		for _, w := range want {
			if resp.Status == w {
				return resp, nil
			}
		}
		if resp.Status == http.StatusTooManyRequests {
			retryAfter := strings.TrimSpace(resp.Header.Get("Retry-After"))
			// Nothing has been spent before a challenge or a create is
			// accepted, so a short Retry-After is waited out (bounded in
			// length, count and total) instead of ending the command.
			if !a.noRateLimitWait {
				if wait, ok := rateLimitWait(retryAfter); ok && (op == opCreateSignup || op == opCreateChallenge) &&
					rateLimitRetries < signupRateLimitRetries && rateLimitWaited+wait <= signupRateLimitBudget {
					rateLimitRetries++
					rateLimitWaited += wait
					if a.notice != nil {
						a.notice(fmt.Sprintf("The provider is rate limiting requests. Waiting %d second(s) before trying again...", int(wait.Seconds())))
					}
					if serr := a.sleep(ctx, wait); serr != nil {
						return nil, ErrSignupRequest(op, serr)
					}
					continue
				}
			}
			return nil, &signupRateLimitError{
				err:               ErrSignupRateLimited(retryAfter),
				retryAfterSeconds: ceilSeconds(parseRetryAfterAt(retryAfter, resp.Header.Get("Date"), time.Now())),
			}
		}
		var apiErr signupmodel.AccountSignupError
		if resp.Status == http.StatusInternalServerError || json.Unmarshal(resp.Body, &apiErr) != nil || !signupContractCodes[apiErr.Code] {
			if op == opCreateSignup && resp.Status >= 500 {
				a.createMaybeApplied = true
			}
			if mode == callReplayAll && resp.Status >= 500 && attempt < signupUpstreamRetries {
				if serr := a.sleep(ctx, backoff); serr != nil {
					return nil, ErrSignupRequest(op, serr)
				}
				backoff *= 2
				continue
			}
			detail := "unexpected response body omitted in non-interactive mode"
			if !a.noRateLimitWait {
				detail = describeUnexpectedBody(resp.Body, resp.Header.Get("Content-Type"), requestSecrets(payload)...)
			}
			return nil, ErrSignupUnexpectedResponse(op, resp.Status, detail)
		}
		if mode != callOnce && apiErr.Code == signupmodel.AccountSignupErrorCodeUpstreamUnavailable && attempt < signupUpstreamRetries {
			if err := a.sleep(ctx, backoff); err != nil {
				return nil, ErrSignupRequest(op, err)
			}
			backoff *= 2
			continue
		}
		secrets := requestSecrets(payload)
		apiErr.Message = redactSignupSecrets(apiErr.Message, secrets...)
		if apiErr.Reasons != nil {
			for i, reason := range *apiErr.Reasons {
				(*apiErr.Reasons)[i] = redactSignupSecrets(reason, secrets...)
			}
		}
		return nil, &signupAPIError{Status: resp.Status, AccountSignupError: apiErr}
	}
}

func (a *signupAPI) once(ctx context.Context, op, path string, body []byte) (*signupResponse, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL+path, reader)
	if err != nil {
		return nil, ErrSignupRequest(op, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", a.userAgent)

	res, err := a.http.Do(req)
	if err != nil {
		return nil, ErrSignupRequest(op, err)
	}
	defer utils.SafeClose(res.Body)
	data, err := io.ReadAll(io.LimitReader(res.Body, signupMaxBody))
	if err != nil {
		// The headers arrived even though the body did not: return both,
		// so call can still honour a 429 or a provisioning 202, whose
		// decisions need only Retry-After.
		return &signupResponse{Status: res.StatusCode, Header: res.Header, Body: data}, ErrSignupRequest(op, err)
	}
	return &signupResponse{Status: res.StatusCode, Header: res.Header, Body: data}, nil
}

func decodeSignupBody[T any](op string, resp *signupResponse) (T, error) {
	var out T
	if err := json.Unmarshal(resp.Body, &out); err != nil {
		return out, ErrSignupRequest(op, err)
	}
	return out, nil
}

// describeUnexpectedBody prefers the decoded MeshKit error sentence.
// Omit raw JSON excerpts for requests with secrets because JSON escapes
// can hide an echoed secret from literal replacement.
func describeUnexpectedBody(b []byte, contentType string, secrets ...string) string {
	var mk core.MeshkitError
	if json.Unmarshal(b, &mk) == nil && strings.TrimSpace(mk.Error) != "" {
		return truncateForDisplay(redactSignupSecrets(mk.Error, secrets...))
	}
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 {
		return "an empty body"
	}
	// An HTML page (for example a CDN or firewall block page) is not shown.
	if !strings.Contains(strings.ToLower(contentType), "json") || trimmed[0] == '<' {
		return "a non-JSON body (not shown), possibly a firewall or proxy block page"
	}
	if len(secrets) != 0 {
		return "unexpected JSON body omitted"
	}
	return truncateForDisplay(string(b))
}

// sanitizeForDisplay strips Unicode control and format characters, including
// the ESC character, bidi controls, and zero-width spaces.
func sanitizeForDisplay(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
}

func truncateForDisplay(s string) string {
	s = strings.TrimSpace(sanitizeForDisplay(s))
	if utf8.RuneCountInString(s) > 200 {
		s = string([]rune(s)[:200]) + "..."
	}
	return s
}

// createChallenge returns the challenge and the server's clock at the time it
// was issued (the response Date header; zero when absent or malformed).
func (a *signupAPI) createChallenge(ctx context.Context) (signupmodel.AccountSignupChallenge, time.Time, error) {
	const op = opCreateChallenge
	resp, err := a.call(ctx, op, signupChallengePath, nil, callReplayAll, http.StatusCreated)
	if err != nil {
		return signupmodel.AccountSignupChallenge{}, time.Time{}, err
	}
	ch, err := decodeSignupBody[signupmodel.AccountSignupChallenge](op, resp)
	serverNow, _ := http.ParseTime(resp.Header.Get("Date"))
	return ch, serverNow, err
}

// createSignup returns the sign-up and the server's clock when it answered.
func (a *signupAPI) createSignup(ctx context.Context, p signupmodel.AccountSignupPayload) (signupmodel.AccountSignup, time.Time, error) {
	return a.signupAnswer(ctx, opCreateSignup, signupCreatePath, p, callReplayAll)
}

func (a *signupAPI) signupAnswer(ctx context.Context, op, path string, payload any, mode callMode) (signupmodel.AccountSignup, time.Time, error) {
	resp, err := a.call(ctx, op, path, payload, mode, http.StatusAccepted)
	if err != nil {
		return signupmodel.AccountSignup{}, time.Time{}, err
	}
	su, err := decodeSignupBody[signupmodel.AccountSignup](op, resp)
	if err != nil && op == opCreateSignup && resp.Status == http.StatusAccepted {
		// A 202 means the create was accepted, even when its body is
		// malformed or was truncated at signupMaxBody: the account may
		// exist, and the PKCE verifier cannot be reused in a new run.
		a.createMaybeApplied = true
	}
	serverNow, _ := http.ParseTime(resp.Header.Get("Date"))
	return su, serverNow, err
}

func (a *signupAPI) resendCode(ctx context.Context, id, verifier string) (signupmodel.AccountSignup, time.Time, error) {
	path := signupCreatePath + "/" + url.PathEscape(id) + "/resend-code"
	return a.signupAnswer(ctx, "resendAccountSignupCode", path, signupmodel.AccountSignupResendPayload{CodeVerifier: verifier}, callOnce)
}

// verify returns the completion on 201, or (nil, retryAfter, nil) while the
// account is still being provisioned (202).
func (a *signupAPI) verify(ctx context.Context, id string, p signupmodel.AccountSignupVerificationPayload) (*signupmodel.AccountSignupCompletion, time.Duration, error) {
	const op = opVerifySignup
	path := signupCreatePath + "/" + url.PathEscape(id) + "/verify"
	resp, err := a.call(ctx, op, path, p, callReplayUpstream, http.StatusCreated, http.StatusAccepted)
	if err != nil {
		return nil, 0, err
	}
	if resp.Status == http.StatusAccepted {
		return nil, parseRetryAfterAt(resp.Header.Get("Retry-After"), resp.Header.Get("Date"), time.Now()), nil
	}
	c, err := decodeSignupBody[signupmodel.AccountSignupCompletion](op, resp)
	if err != nil {
		return nil, 0, err
	}
	return &c, 0, nil
}

// rateLimitWait reads a 429 Retry-After in seconds. It is usable only when it
// is a positive number no longer than signupMaxRateLimitWait.
func rateLimitWait(v string) (time.Duration, bool) {
	secs, err := strconv.Atoi(strings.TrimSpace(v))
	// Bound the seconds before converting: a huge value multiplied by
	// time.Second wraps around and would pass a duration comparison.
	if err != nil || secs <= 0 || secs > int(signupMaxRateLimitWait/time.Second) {
		return 0, false
	}
	return time.Duration(secs) * time.Second, true
}

// parseRetryAfter reads a Retry-After header (delay-seconds or HTTP-date),
// floored at one second. The server's value is honoured as given and never
// shortened: the caller bounds the total wait by giving up, not by polling
// early. The only cap is an overflow guard far beyond any wait budget.
func parseRetryAfter(v string) time.Duration {
	return parseRetryAfterAt(v, "", time.Now())
}

func parseRetryAfterAt(v, dateHeader string, localNow time.Time) time.Duration {
	v = strings.TrimSpace(v)
	secs64, err := strconv.ParseInt(v, 10, 64)
	if errors.Is(err, strconv.ErrRange) && !strings.HasPrefix(v, "-") {
		secs64, err = signupMaxRetryAfterSeconds, nil
	}
	if err != nil {
		if target, terr := http.ParseTime(v); terr == nil {
			base := localNow
			if serverNow, derr := http.ParseTime(strings.TrimSpace(dateHeader)); derr == nil {
				base = serverNow
			}
			if base.IsZero() {
				base = time.Now()
			}
			return clampRetryAfter(target.Sub(base))
		}
		return signupInProgressWait
	}
	if secs64 <= 0 {
		return signupMinRetryAfter
	}
	if secs64 > signupMaxRetryAfterSeconds {
		secs64 = signupMaxRetryAfterSeconds
	}
	return clampRetryAfter(time.Duration(secs64) * time.Second)
}

func clampRetryAfter(d time.Duration) time.Duration {
	maxWait := time.Duration(signupMaxRetryAfterSeconds) * time.Second
	if d > maxWait {
		return maxWait
	}
	if d < signupMinRetryAfter {
		return signupMinRetryAfter
	}
	return d
}

// ---------------------------------------------------------------- PKCE

// newPKCEPair returns a random code verifier (43 characters of base64url) and
// its S256 challenge, BASE64URL(SHA256(verifier)) without padding.
func newPKCEPair(r io.Reader) (verifier, challenge string, err error) {
	buf := make([]byte, 32)
	if _, err = io.ReadFull(r, buf); err != nil {
		return "", "", err
	}
	verifier = base64.RawURLEncoding.EncodeToString(buf)
	return verifier, pkceChallenge(verifier), nil
}

func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// ---------------------------------------------------------------- proof of work

// leadingZeroBits counts the zero bits at the start of digest, most
// significant bit first.
func leadingZeroBits(digest []byte) int {
	n := 0
	for _, b := range digest {
		if b == 0 {
			n += 8
			continue
		}
		for mask := byte(0x80); mask != 0 && b&mask == 0; mask >>= 1 {
			n++
		}
		break
	}
	return n
}

func normalizeSignupEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// solveProofOfWork finds a decimal counter such that SHA-256 of
// challenge|lowercase(trim(email))|solution has at least difficulty leading
// zero bits. The search is spread over one worker per CPU, each trying every
// k-th counter value, and ends on the first hit, when ctx is done, or when the
// deadline passes.
func solveProofOfWork(ctx context.Context, challenge, email string, difficulty int, deadline time.Time, now func() time.Time) (string, error) {
	prefix := []byte(challenge + "|" + normalizeSignupEmail(email) + "|")
	workers := runtime.NumCPU()
	if workers < 1 {
		workers = 1
	}

	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	found := make(chan string, workers)
	expired := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(first uint64) {
			defer wg.Done()
			buf := make([]byte, 0, len(prefix)+20)
			for i, n := uint64(0), first; ; i, n = i+1, n+uint64(workers) {
				if i&0xFFFF == 0 {
					if cctx.Err() != nil {
						return
					}
					if !deadline.IsZero() && !now().Before(deadline) {
						expired <- struct{}{}
						return
					}
				}
				buf = strconv.AppendUint(append(buf[:0], prefix...), n, 10)
				sum := sha256.Sum256(buf)
				if leadingZeroBits(sum[:]) >= difficulty {
					found <- string(buf[len(prefix):])
					return
				}
			}
		}(uint64(w))
	}

	var (
		solution string
		err      error
	)
	select {
	case solution = <-found:
	case <-expired:
		err = ErrSignupProofOfWork("The challenge expired before a solution was found.")
	case <-ctx.Done():
		err = ErrSignupProofOfWork("The proof-of-work search was cancelled.")
	}
	cancel()
	wg.Wait()
	return solution, err
}

// ---------------------------------------------------------------- flow

// signupPrompter abstracts the terminal so the flow is testable.
type signupPrompter interface {
	Text(label string, validate func(string) error) (string, error)
	Password(label string) (string, error)
}

type signupInput struct {
	Email     string
	FirstName string
	LastName  string
	Password  string
}

type signupFlow struct {
	api     *signupAPI
	prompt  signupPrompter
	out     io.Writer
	sleep   sleepFunc
	now     func() time.Time
	rand    io.Reader
	spinner func(label string) (stop func())

	maxProvisionWait time.Duration

	state signupmodel.AccountSignupVerificationState
	// notBefore is the earliest time verify may be repeated: the server's
	// Retry-After of a provisioning answer the wait budget could not cover.
	notBefore time.Time
	// resendAt is when the server will accept a resend, on the local
	// monotonic clock (see setState).
	resendAt time.Time
}

func ceilSeconds(d time.Duration) int {
	if d <= 0 {
		return 0
	}
	return int((d + time.Second - 1) / time.Second)
}

// translateServerTime converts a server timestamp using the response Date header
// into local wall-clock time so persisted deadlines adjust for clock skew.
// Because separate CLI invocations do not share a monotonic clock across local
// wall-clock jumps, persisted resend cooldown checks in start/resend are best
// effort and the server enforces the cooldown authoritatively.
func translateServerTime(target, serverNow, localNow time.Time) time.Time {
	if target.IsZero() {
		return time.Time{}
	}
	if serverNow.IsZero() {
		return target
	}
	return localNow.Add(target.Sub(serverNow))
}

// setState records the verification state a response carried. The server's
// resendAvailableAt is turned into a remaining duration with the server's own
// clock (the response Date) and counted down locally, so a skewed local wall
// clock neither blocks a resend the server would accept nor allows an early one.
func (f *signupFlow) setState(v signupmodel.AccountSignupVerificationState, serverNow time.Time) {
	f.state = v
	f.resendAt = translateServerTime(v.ResendAvailableAt, serverNow, f.now())
}

func (f *signupFlow) say(format string, args ...any) {
	_, _ = fmt.Fprintf(f.out, format+"\n", args...)
}

// createAccount generates a PKCE pair and creates the remote sign-up, mapping
// contract refusals and uncertain-outcome guidance uniformly for interactive and
// split-step flows.
func (f *signupFlow) createAccount(ctx context.Context, in signupInput) (signupmodel.AccountSignup, string, time.Time, error) {
	f.api.notice = func(msg string) { f.say("%s", msg) }
	verifier, challenge, err := newPKCEPair(f.rand)
	if err != nil {
		return signupmodel.AccountSignup{}, "", time.Time{}, ErrSignupRequest("pkce", err)
	}

	su, serverNow, err := f.create(ctx, &in, challenge)
	if err != nil {
		if f.api.createMaybeApplied {
			// A create whose outcome is unknown was sent; it may have been
			// applied, and a new run (new PKCE challenge) would then answer
			// email_in_use.
			f.say("If the sign-up was accepted before this failure, the account exists: look for the verification email and finish through its link, then run `mesheryctl system login`.")
		}
		var apiErr *signupAPIError
		if errors.As(err, &apiErr) && f.prompt == nil && apiErr.Code == signupmodel.AccountSignupErrorCodePasswordRejected {
			err = omitSignupRefusalText(apiErr)
		}
		mapped := toSignupError(err, false, f.api.createMaybeApplied)
		if f.api.createMaybeApplied && apiErr == nil {
			mapped = wrapUncertainCreateError(mapped)
		}
		return signupmodel.AccountSignup{}, "", time.Time{}, mapped
	}
	return su, verifier, serverNow, nil
}

func wrapUncertainCreateError(err error) error {
	if err == nil {
		return nil
	}
	const guidance = "If the sign-up was accepted before this failure, the account exists: finish verification through the link in the verification email, then run `mesheryctl system login`."
	var mk *meshkitErrors.Error
	if errors.As(err, &mk) {
		updated := meshkitErrors.New(
			mk.Code,
			mk.Severity,
			mk.ShortDescription,
			append(append([]string(nil), mk.LongDescription...), guidance),
			mk.ProbableCause,
			append([]string{guidance}, mk.SuggestedRemediation...),
		)
		return wrapMeshkitError(updated, err)
	}
	return wrapMeshkitError(ErrSignupRequest(opCreateSignup, err), err)
}

func omitSignupRefusalText(e *signupAPIError) *signupAPIError {
	clean := *e
	clean.Message = ""
	clean.Reasons = nil
	return &clean
}

func sanitizeSplitStepSignupError(err error) error {
	var apiErr *signupAPIError
	if errors.As(err, &apiErr) {
		err = omitSignupRefusalText(apiErr)
	}
	return toSignupError(err, true, false)
}

// redactSignupSecrets checks both sides of display filtering because stripping
// invisible characters can change a secret or join fragments into one.
func redactSignupSecrets(s string, secrets ...string) string {
	for _, secret := range secrets {
		if secret != "" {
			s = strings.ReplaceAll(s, secret, "[redacted]")
		}
	}
	s = sanitizeForDisplay(s)
	for _, secret := range secrets {
		secret = sanitizeForDisplay(secret)
		if secret != "" {
			s = strings.ReplaceAll(s, secret, "[redacted]")
		}
	}
	return s
}

func requestSecrets(payload any) []string {
	switch p := payload.(type) {
	case signupmodel.AccountSignupPayload:
		return []string{p.Password}
	case signupmodel.AccountSignupVerificationPayload:
		return []string{p.CodeVerifier, p.Code}
	case signupmodel.AccountSignupResendPayload:
		return []string{p.CodeVerifier}
	}
	return nil
}

// run performs the whole sign-up and returns the minted API token.
func (f *signupFlow) run(ctx context.Context, in signupInput) (string, error) {
	su, verifier, serverNow, err := f.createAccount(ctx, in)
	if err != nil {
		return "", err
	}
	f.setState(su.Verification, serverNow)
	f.say("A six-digit verification code was sent to %s.", truncateForDisplay(string(su.Email)))

	completion, err := f.verifyLoop(ctx, su.ID.String(), verifier)
	if err != nil {
		// The account is registered, but the verifier lives only in this
		// process, so a new run cannot continue it (a new challenge for the
		// same email answers email_in_use). Say how to finish instead.
		var apiErr *signupAPIError
		if errors.As(err, &apiErr) && (apiErr.Code == signupmodel.AccountSignupErrorCodeSignupVerifiedElsewhere || apiErr.Code == signupmodel.AccountSignupErrorCodeSignupCompleted) {
			f.say("Your account is already verified. Sign in with `mesheryctl system login`.")
		} else {
			f.say("Your account is registered but not yet verified. Finish through the link in the verification email, then run `mesheryctl system login`.")
		}
		return "", toSignupError(err, true, false)
	}
	if completion.Token.AccessToken == "" {
		f.say("Your account is verified, but the provider did not return a sign-in token. Sign in with `mesheryctl system login`.")
		return "", ErrSignupUnexpectedResponse(opVerifySignup, http.StatusCreated, "no access token in the answer")
	}
	return completion.Token.AccessToken, nil
}

func (f *signupFlow) create(ctx context.Context, in *signupInput, codeChallenge string) (signupmodel.AccountSignup, time.Time, error) {
	retries := 0
	for {
		pow, err := f.solve(ctx, in.Email)
		if err != nil {
			return signupmodel.AccountSignup{}, time.Time{}, err
		}
		su, serverNow, err := f.api.createSignup(ctx, signupmodel.AccountSignupPayload{
			Email:               openapi_types.Email(strings.TrimSpace(in.Email)),
			FirstName:           in.FirstName,
			LastName:            in.LastName,
			Password:            in.Password,
			ClientName:          signupClientName,
			CodeChallenge:       codeChallenge,
			CodeChallengeMethod: signupmodel.S256,
			ProofOfWork:         pow,
		})
		if err == nil {
			return su, serverNow, nil
		}
		var apiErr *signupAPIError
		if !errors.As(err, &apiErr) {
			return signupmodel.AccountSignup{}, time.Time{}, err
		}
		switch apiErr.Code {
		case signupmodel.AccountSignupErrorCodePasswordRejected:
			// Ask only for a new password, keeping the email and name already
			// entered, until one is accepted or the prompt ends the run.
			if f.prompt == nil {
				return signupmodel.AccountSignup{}, time.Time{}, err
			}
			f.say("The password was rejected:")
			if apiErr.Reasons != nil {
				for _, r := range *apiErr.Reasons {
					f.say("  - %s", truncateForDisplay(r))
				}
			}
			pw, perr := f.promptNewPassword()
			if perr != nil {
				return signupmodel.AccountSignup{}, time.Time{}, perr
			}
			in.Password = pw
		case signupmodel.AccountSignupErrorCodeProofOfWorkExpired, signupmodel.AccountSignupErrorCodeProofOfWorkReused:
			// Only start another attempt when one is left; otherwise report the refusal.
			if retries++; retries >= signupMaxCreateTries {
				return signupmodel.AccountSignup{}, time.Time{}, err
			}
			f.say("The proof-of-work challenge can no longer be used; requesting a new one.")
		default:
			return signupmodel.AccountSignup{}, time.Time{}, err
		}
	}
}

func (f *signupFlow) solve(ctx context.Context, email string) (signupmodel.AccountSignupProofOfWork, error) {
	start := f.now()
	ch, serverNow, err := f.api.createChallenge(ctx)
	if err != nil {
		return signupmodel.AccountSignupProofOfWork{}, err
	}
	if string(ch.Algorithm) != signupPoWAlgorithm {
		return signupmodel.AccountSignupProofOfWork{}, ErrSignupProofOfWork(fmt.Sprintf("The provider asked for unsupported algorithm %q.", ch.Algorithm))
	}
	if ch.Difficulty < signupMinDifficulty || ch.Difficulty > signupMaxDifficulty {
		return signupmodel.AccountSignupProofOfWork{}, ErrSignupProofOfWork(fmt.Sprintf("The provider asked for difficulty %d, outside the supported range %d-%d.", ch.Difficulty, signupMinDifficulty, signupMaxDifficulty))
	}

	// The challenge lifetime is measured on the server's clock (expiresAt
	// minus the response Date), then applied to the local monotonic clock, so
	// a skewed local clock neither rejects every challenge nor outruns the
	// real expiry. The time the answer spent reaching us, measured on the
	// same local clock, is subtracted so a slow body does not restart the
	// lifetime. Without a usable Date, expiresAt is the deadline as is.
	deadline := ch.ExpiresAt
	if !serverNow.IsZero() {
		lifetime := ch.ExpiresAt.Sub(serverNow) - f.now().Sub(start)
		if lifetime <= 0 {
			return signupmodel.AccountSignupProofOfWork{}, ErrSignupProofOfWork("The provider issued a challenge that has already expired.")
		}
		deadline = f.now().Add(lifetime)
	}

	stop := func() {}
	if f.spinner != nil {
		stop = f.spinner("Solving proof-of-work challenge...")
	} else {
		f.say("Solving proof-of-work challenge (difficulty %d)...", ch.Difficulty)
	}
	solution, err := solveProofOfWork(ctx, ch.Challenge, email, ch.Difficulty, deadline, f.now)
	stop()
	if err != nil {
		return signupmodel.AccountSignupProofOfWork{}, err
	}
	return signupmodel.AccountSignupProofOfWork{Challenge: ch.Challenge, Solution: solution}, nil
}

func (f *signupFlow) verifyLoop(ctx context.Context, id, verifier string) (*signupmodel.AccountSignupCompletion, error) {
	// provisioningCode is a code the provider accepted with a provisioning
	// 202 whose wait outlasted the budget. The contract repeats the same
	// verify request after the wait, so continuing reuses this code instead
	// of prompting for a new one.
	provisioningCode := ""
	for {
		var answer string
		if provisioningCode != "" {
			reply, err := f.prompt.Text("Account still provisioning. Press Enter to keep waiting, or type 'q' to stop", nil)
			if err != nil {
				return nil, err
			}
			reply = strings.TrimSpace(reply)
			if strings.EqualFold(reply, "q") || strings.EqualFold(reply, "quit") {
				return nil, ErrSignupTimeout(f.maxProvisionWait.String())
			}
			if reply != "" {
				f.say("Press Enter to keep waiting with the same code, or type 'q' to stop.")
				continue
			}
			answer = provisioningCode
		} else {
			var err error
			answer, err = f.prompt.Text("Verification code (type 'r' to resend the code)", nil)
			if err != nil {
				return nil, err
			}
			answer = strings.TrimSpace(answer)
			if strings.EqualFold(answer, "r") || strings.EqualFold(answer, "resend") {
				if err := f.resend(ctx, id, verifier); err != nil {
					return nil, err
				}
				continue
			}
			if !signupCodePattern.MatchString(answer) {
				f.say("The code is six digits. Type 'r' to resend it.")
				continue
			}
		}

		completion, err := f.verify(ctx, id, answer, verifier)
		if err == nil {
			return completion, nil
		}
		if ctx.Err() != nil {
			return nil, err
		}
		var apiErr *signupAPIError
		if !errors.As(err, &apiErr) {
			// A rate limit or a transient transport failure does not lose
			// the sign-up: keep the verifier and let the user try again.
			switch meshkitErrors.GetCode(err) {
			case ErrSignupRateLimitedCode, ErrSignupRequestCode, ErrSignupUnexpectedResponseCode:
				f.say("Could not verify the code right now: %s Enter the code again to retry.", firstShortDescription(err))
				continue
			case ErrSignupTimeoutCode:
				// The code was accepted and provisioning is slow; the
				// contract repeats the same request after the wait, so
				// keep this code for the continue prompt.
				provisioningCode = answer
				f.say("Your account is still being provisioned. Press Enter to keep waiting.")
				continue
			}
			return nil, err
		}
		// A refusal means the code needs correcting or replacing, so the
		// next prompt asks for a code again.
		provisioningCode = ""
		switch apiErr.Code {
		case signupmodel.AccountSignupErrorCodeVerificationCodeInvalid:
			if apiErr.AttemptsRemaining != nil {
				f.say("That code is not correct. %d attempt(s) remaining. Type 'r' to resend the code.", *apiErr.AttemptsRemaining)
			} else {
				f.say("That code is not correct. Type 'r' to resend the code.")
			}
		case signupmodel.AccountSignupErrorCodeVerificationCodeExpired:
			if f.state.ResendsRemaining <= 0 {
				return nil, errResendsExhausted()
			}
			f.say("That code has expired. Type 'r' to send a new one.")
		case signupmodel.AccountSignupErrorCodeVerificationLocked:
			if f.state.ResendsRemaining <= 0 {
				return nil, errResendsExhausted()
			}
			f.say("Too many wrong codes. Type 'r' to send a new code, which resets the attempts.")
		case signupmodel.AccountSignupErrorCodeUpstreamUnavailable:
			f.say("The provider's identity service is unavailable. Enter the code again to retry.")
		default:
			return nil, err
		}
	}
}

// verify submits the code and, while the account is provisioning, repeats
// the same request after Retry-After seconds, up to maxProvisionWait overall.
// The budget is elapsed time, including each poll's response latency, not
// just the sum of the waits.
func (f *signupFlow) verify(ctx context.Context, id, code, verifier string) (*signupmodel.AccountSignupCompletion, error) {
	payload := signupmodel.AccountSignupVerificationPayload{Code: code, CodeVerifier: verifier}
	announced := false
	// A repeat must wait out the Retry-After a previous attempt gave up on.
	if wait := f.notBefore.Sub(f.now()); wait > 0 {
		f.say("The provider asked to wait %d more second(s) before checking again...", int(wait.Seconds())+1)
		if err := f.sleep(ctx, wait); err != nil {
			return nil, ErrSignupRequest("verifyAccountSignup", err)
		}
	}
	f.notBefore = time.Time{}
	start := f.now()
	for {
		completion, retryAfter, err := f.api.verify(ctx, id, payload)
		if err != nil {
			var apiErr *signupAPIError
			if !errors.As(err, &apiErr) || apiErr.Code != signupmodel.AccountSignupErrorCodeSignupInProgress {
				return nil, err
			}
			retryAfter = signupInProgressWait
		} else if completion != nil {
			return completion, nil
		}
		// Honour the server's Retry-After; one that does not fit the
		// remaining budget would mean polling early, so give up instead.
		elapsed := f.now().Sub(start)
		if elapsed+retryAfter > f.maxProvisionWait {
			f.notBefore = f.now().Add(retryAfter)
			return nil, ErrSignupTimeout((elapsed + retryAfter).String())
		}
		if !announced {
			f.say("Your account is being provisioned...")
			announced = true
		}
		if err := f.sleep(ctx, retryAfter); err != nil {
			return nil, ErrSignupRequest("verifyAccountSignup", err)
		}
	}
}

func (f *signupFlow) resend(ctx context.Context, id, verifier string) error {
	if f.state.ResendsRemaining <= 0 {
		f.say("No resends remaining for this sign-up. Enter the latest code, or finish through the link in the verification email.")
		return nil
	}
	if wait := f.resendAt.Sub(f.now()); wait > 0 {
		f.say("A new code can be requested in %d second(s).", int(wait.Seconds())+1)
		return nil
	}
	su, serverNow, err := f.api.resendCode(ctx, id, verifier)
	if err != nil {
		var apiErr *signupAPIError
		if errors.As(err, &apiErr) {
			switch apiErr.Code {
			case signupmodel.AccountSignupErrorCodeSignupNotFound, signupmodel.AccountSignupErrorCodeSignupExpired,
				signupmodel.AccountSignupErrorCodeResendLimitReached, signupmodel.AccountSignupErrorCodeSignupCompleted,
				signupmodel.AccountSignupErrorCodeSignupVerifiedElsewhere:
				return err
			case signupmodel.AccountSignupErrorCodeSignupInProgress:
				// The contract asks for a two-second delay before this
				// refusal is retried; record it so an immediate 'r' waits.
				f.resendAt = f.now().Add(signupInProgressWait)
				f.say("The provider asked to wait %d second(s) before resending the code.", int(signupInProgressWait.Seconds()))
				return nil
			}
			f.say("Could not resend the code: %s", describeAPIError(apiErr))
			return nil
		}
		if ctx.Err() != nil {
			return err
		}
		switch meshkitErrors.GetCode(err) {
		case ErrSignupRateLimitedCode, ErrSignupRequestCode, ErrSignupUnexpectedResponseCode:
			f.say("Could not resend the code right now: %s Type 'r' to try again, or enter the code you have.", firstShortDescription(err))
			return nil
		}
		return err
	}
	f.setState(su.Verification, serverNow)
	f.say("A new verification code was sent to %s. The previous code no longer works.", truncateForDisplay(string(su.Email)))
	return nil
}

// promptNewPassword reads a password twice with hidden input.
func (f *signupFlow) promptNewPassword() (string, error) {
	p := f.prompt
	for {
		pw, err := p.Password("Password (8-256 characters)")
		if err != nil {
			return "", err
		}
		if err := validateSignupPassword(pw); err != nil {
			f.say("%v", err)
			continue
		}
		again, err := p.Password("Confirm password")
		if err != nil {
			return "", err
		}
		if pw != again {
			f.say("The passwords do not match.")
			continue
		}
		return pw, nil
	}
}

func validateSignupPassword(pw string) error {
	// The contract counts characters, not bytes.
	if n := utf8.RuneCountInString(pw); n < 8 || n > 256 {
		return errors.New("the password must be 8 to 256 characters")
	}
	return nil
}

// toSignupError turns a contract refusal into a MeshKit error with a clear
// message and next step; other errors pass through. created says the account
// is registered; uncertain says a create may have been applied before the
// failure, so its remedy must agree with the conditional message run prints.
func toSignupError(err error, created, uncertain bool) error {
	var apiErr *signupAPIError
	if !errors.As(err, &apiErr) {
		return err
	}
	msg, fix := describeSignupRefusal(apiErr, created, uncertain)
	return ErrSignupRefused(string(apiErr.Code), msg, fix)
}

func describeSignupRefusal(e *signupAPIError, created, uncertain bool) (message, remediation string) {
	retry := "Run `mesheryctl system signup` to start again."
	if created {
		// A new run would answer email_in_use: the account already exists.
		retry = "Finish through the link in the verification email, then run `mesheryctl system login`."
	}
	switch e.Code {
	case signupmodel.AccountSignupErrorCodeEmailInUse:
		return "An account already exists for this email address.", "Sign in with `mesheryctl system login`, or recover the account from the provider's sign-in page."
	case signupmodel.AccountSignupErrorCodePasswordRejected:
		return "The password does not meet the provider's password policy." + reasonsSuffix(e), retry
	case signupmodel.AccountSignupErrorCodeInvalidRequest:
		if created {
			// The account exists, so a new sign-up would be refused; the
			// recovery is the verification email, as run already said.
			return "The provider rejected the sign-up details." + reasonsSuffix(e), retry
		}
		if uncertain {
			// The create may have been applied before this refusal, so
			// neither remedy alone is safe: follow the verification email
			// if one arrived, and only correct the details when none did.
			return "The provider rejected the sign-up details." + reasonsSuffix(e), "Finish through the link in the verification email if one arrived, then run `mesheryctl system login`; if no verification email arrived, correct the details and run `mesheryctl system signup` again."
		}
		return "The provider rejected the sign-up details." + reasonsSuffix(e), "Correct the details and run `mesheryctl system signup` again."
	case signupmodel.AccountSignupErrorCodeSignupRejected:
		return "The sign-up was blocked by the provider's spam or validation checks.", "Do not retry; contact the provider if you believe this is a mistake."
	case signupmodel.AccountSignupErrorCodeSignupNotFound:
		return "The sign-up is unknown to the provider, or this process's verifier does not match it.",
			"Finish through the link in the verification email, then run `mesheryctl system login`; if no verification email arrived, run `mesheryctl system signup` again."
	case signupmodel.AccountSignupErrorCodeSignupExpired:
		return "The sign-up expired before it was verified.", "Finish through the link in the verification email, or recover the account from the provider's sign-in page."
	case signupmodel.AccountSignupErrorCodeResendLimitReached:
		return "No more verification codes can be sent for this sign-up.", "Finish through the link in the verification email, or recover the account from the provider's sign-in page."
	case signupmodel.AccountSignupErrorCodeSignupVerifiedElsewhere:
		return "The email address was already verified through the emailed link, so no token was issued.", "Sign in with `mesheryctl system login`."
	case signupmodel.AccountSignupErrorCodeSignupCompleted:
		return "This sign-up is already complete.", "Sign in with `mesheryctl system login`."
	case signupmodel.AccountSignupErrorCodeUpstreamUnavailable:
		return "The provider's identity service is unavailable.", "Try again in a few minutes."
	case signupmodel.AccountSignupErrorCodeSignupUnavailable:
		return "Account sign-up is disabled or not configured on this provider.", "Sign up through the provider's website instead."
	case signupmodel.AccountSignupErrorCodeProofOfWorkInvalid, signupmodel.AccountSignupErrorCodeProofOfWorkExpired, signupmodel.AccountSignupErrorCodeProofOfWorkReused:
		return "The provider did not accept the proof-of-work solution.", retry
	case signupmodel.AccountSignupErrorCodeVerificationCodeInvalid:
		msg := "That verification code is not correct."
		if e.AttemptsRemaining != nil {
			msg = fmt.Sprintf("That verification code is not correct (%d attempt(s) remaining).", *e.AttemptsRemaining)
		}
		return msg, "Check the code and run `mesheryctl system signup verify` again, or run `mesheryctl system signup resend` to request a new code."
	case signupmodel.AccountSignupErrorCodeVerificationCodeExpired:
		return "That verification code has expired.", "Run `mesheryctl system signup resend` to request a new code, or finish through the link in the verification email."
	case signupmodel.AccountSignupErrorCodeVerificationLocked:
		return "Too many wrong verification codes were entered.", "Run `mesheryctl system signup resend` to send a new code (which resets attempts), or finish through the link in the verification email."
	}
	return describeAPIError(e), retry
}

// describeAPIError is the provider's message, or a generic one when it sent none.
func describeAPIError(e *signupAPIError) string {
	if msg := truncateForDisplay(e.Message); msg != "" {
		return msg
	}
	return fmt.Sprintf("The provider refused the request (HTTP %d).", e.Status)
}

// errResendsExhausted ends a sign-up whose code cannot be used and for which
// no resend is left, instead of prompting forever.
func errResendsExhausted() error {
	return &signupAPIError{Status: http.StatusConflict, AccountSignupError: signupmodel.AccountSignupError{
		Code:    signupmodel.AccountSignupErrorCodeResendLimitReached,
		Message: "No more verification codes can be sent for this sign-up.",
	}}
}

// firstShortDescription is the headline and remediation of a MeshKit error, for one-line messages.
func firstShortDescription(err error) string {
	msg := strings.TrimSpace(meshkitErrors.GetSDescription(err))
	if msg == "" {
		return "the request failed."
	}
	msg = strings.TrimRight(msg, ".") + "."
	if fix := strings.TrimSpace(meshkitErrors.GetRemedy(err)); fix != "" {
		msg += " " + fix
	}
	return msg
}

func reasonsSuffix(e *signupAPIError) string {
	if e.Reasons == nil || len(*e.Reasons) == 0 {
		return ""
	}
	reasons := make([]string, len(*e.Reasons))
	for i, r := range *e.Reasons {
		reasons[i] = truncateForDisplay(r)
	}
	return " " + strings.Join(reasons, "; ")
}
