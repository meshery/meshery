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
	stderrors "errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitErrors "github.com/meshery/meshkit/errors"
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
	signupMaxRetryAfter    = 30 * time.Second
	signupInProgressWait   = 2 * time.Second // contract: retry signup_in_progress after 2 s
	signupUpstreamRetries  = 3
	signupMaxCreateTries   = 3

	// The contract allows difficulty 8..32; anything else is not a challenge
	// this client will grind on.
	signupMinDifficulty = 8
	signupMaxDifficulty = 32

	signupPoWAlgorithm = "sha256-leading-zero-bits"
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

// signupAPI is the HTTP client for the four sign-up operations.
type signupAPI struct {
	baseURL string
	http    *http.Client
	sleep   func(time.Duration)
}

func newSignupAPI(baseURL string) *signupAPI {
	return &signupAPI{
		baseURL: strings.TrimRight(baseURL, "/"),
		http:    &http.Client{Timeout: signupHTTPTimeout},
		sleep:   time.Sleep,
	}
}

type signupResponse struct {
	Status int
	Header http.Header
	Body   []byte
}

// call posts payload (nil for no body) as JSON, with no credentials, and
// returns the answer when its status is one of want. 429 and contract
// refusals become errors; a 502 upstream_unavailable is retried with backoff
// because every operation is safe to repeat.
func (a *signupAPI) call(ctx context.Context, op, path string, payload any, want ...int) (*signupResponse, error) {
	var body []byte
	if payload != nil {
		var err error
		if body, err = json.Marshal(payload); err != nil {
			return nil, ErrSignupRequest(op, err)
		}
	}

	backoff := time.Second
	for attempt := 0; ; attempt++ {
		resp, err := a.once(ctx, op, path, body)
		if err != nil {
			return nil, err
		}
		for _, w := range want {
			if resp.Status == w {
				return resp, nil
			}
		}
		if resp.Status == http.StatusTooManyRequests {
			return nil, ErrSignupRateLimited(strings.TrimSpace(resp.Header.Get("Retry-After")))
		}
		var apiErr signupmodel.AccountSignupError
		if json.Unmarshal(resp.Body, &apiErr) != nil || apiErr.Code == "" {
			return nil, ErrSignupUnexpectedResponse(op, resp.Status, truncateForDisplay(resp.Body))
		}
		if apiErr.Code == signupmodel.AccountSignupErrorCodeUpstreamUnavailable && attempt < signupUpstreamRetries {
			a.sleep(backoff)
			backoff *= 2
			continue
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

	res, err := a.http.Do(req)
	if err != nil {
		return nil, ErrSignupRequest(op, err)
	}
	defer utils.SafeClose(res.Body)
	data, err := io.ReadAll(io.LimitReader(res.Body, signupMaxBody))
	if err != nil {
		return nil, ErrSignupRequest(op, err)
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

func truncateForDisplay(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 200 {
		s = s[:200] + "..."
	}
	return s
}

func (a *signupAPI) createChallenge(ctx context.Context) (signupmodel.AccountSignupChallenge, error) {
	resp, err := a.call(ctx, "createAccountSignupChallenge", signupChallengePath, nil, http.StatusCreated)
	if err != nil {
		return signupmodel.AccountSignupChallenge{}, err
	}
	return decodeSignupBody[signupmodel.AccountSignupChallenge]("createAccountSignupChallenge", resp)
}

func (a *signupAPI) createSignup(ctx context.Context, p signupmodel.AccountSignupPayload) (signupmodel.AccountSignup, error) {
	resp, err := a.call(ctx, "createAccountSignup", signupCreatePath, p, http.StatusAccepted)
	if err != nil {
		return signupmodel.AccountSignup{}, err
	}
	return decodeSignupBody[signupmodel.AccountSignup]("createAccountSignup", resp)
}

func (a *signupAPI) resendCode(ctx context.Context, id, verifier string) (signupmodel.AccountSignup, error) {
	path := signupCreatePath + "/" + url.PathEscape(id) + "/resend-code"
	resp, err := a.call(ctx, "resendAccountSignupCode", path, signupmodel.AccountSignupResendPayload{CodeVerifier: verifier}, http.StatusAccepted)
	if err != nil {
		return signupmodel.AccountSignup{}, err
	}
	return decodeSignupBody[signupmodel.AccountSignup]("resendAccountSignupCode", resp)
}

// verify returns the completion on 201, or (nil, retryAfter, nil) while the
// account is still being provisioned (202).
func (a *signupAPI) verify(ctx context.Context, id string, p signupmodel.AccountSignupVerificationPayload) (*signupmodel.AccountSignupCompletion, time.Duration, error) {
	const op = "verifyAccountSignup"
	path := signupCreatePath + "/" + url.PathEscape(id) + "/verify"
	resp, err := a.call(ctx, op, path, p, http.StatusCreated, http.StatusAccepted)
	if err != nil {
		return nil, 0, err
	}
	if resp.Status == http.StatusAccepted {
		return nil, parseRetryAfter(resp.Header.Get("Retry-After")), nil
	}
	c, err := decodeSignupBody[signupmodel.AccountSignupCompletion](op, resp)
	if err != nil {
		return nil, 0, err
	}
	return &c, 0, nil
}

// parseRetryAfter reads a delay-seconds Retry-After, clamped to a sane range
// so a hostile or broken server cannot stall the CLI.
func parseRetryAfter(v string) time.Duration {
	secs, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return signupInProgressWait
	}
	d := time.Duration(secs) * time.Second
	if d < signupMinRetryAfter {
		return signupMinRetryAfter
	}
	if d > signupMaxRetryAfter {
		return signupMaxRetryAfter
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
// zero bits. It gives up when ctx is done or the deadline passes.
func solveProofOfWork(ctx context.Context, challenge, email string, difficulty int, deadline time.Time, now func() time.Time) (string, error) {
	prefix := []byte(challenge + "|" + normalizeSignupEmail(email) + "|")
	buf := make([]byte, 0, len(prefix)+20)
	for n := uint64(0); ; n++ {
		if n&0xFFFF == 0 {
			if err := ctx.Err(); err != nil {
				return "", ErrSignupProofOfWork("The proof-of-work search was cancelled.")
			}
			if !deadline.IsZero() && !now().Before(deadline) {
				return "", ErrSignupProofOfWork("The challenge expired before a solution was found.")
			}
		}
		buf = strconv.AppendUint(append(buf[:0], prefix...), n, 10)
		sum := sha256.Sum256(buf)
		if leadingZeroBits(sum[:]) >= difficulty {
			return string(buf[len(prefix):]), nil
		}
	}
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
	sleep   func(time.Duration)
	now     func() time.Time
	rand    io.Reader
	spinner func(label string) (stop func())

	maxProvisionWait time.Duration

	state signupmodel.AccountSignupVerificationState
}

func (f *signupFlow) say(format string, args ...any) {
	_, _ = fmt.Fprintf(f.out, format+"\n", args...)
}

// run performs the whole sign-up and returns the minted API token.
func (f *signupFlow) run(ctx context.Context, in signupInput) (string, error) {
	verifier, challenge, err := newPKCEPair(f.rand)
	if err != nil {
		return "", ErrSignupRequest("pkce", err)
	}

	su, err := f.create(ctx, &in, challenge)
	if err != nil {
		return "", toSignupError(err)
	}
	f.state = su.Verification
	f.say("A six-digit verification code was sent to %s.", su.Email)

	completion, err := f.verifyLoop(ctx, su.ID.String(), verifier)
	if err != nil {
		return "", toSignupError(err)
	}
	if completion.Token.AccessToken == "" {
		return "", ErrSignupUnexpectedResponse("verifyAccountSignup", http.StatusCreated, "no access token in the answer")
	}
	return completion.Token.AccessToken, nil
}

func (f *signupFlow) create(ctx context.Context, in *signupInput, codeChallenge string) (signupmodel.AccountSignup, error) {
	var last error
	for attempt := 0; attempt < signupMaxCreateTries; attempt++ {
		pow, err := f.solve(ctx, in.Email)
		if err != nil {
			return signupmodel.AccountSignup{}, err
		}
		su, err := f.api.createSignup(ctx, signupmodel.AccountSignupPayload{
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
			return su, nil
		}
		last = err
		var apiErr *signupAPIError
		if !stderrors.As(err, &apiErr) {
			return signupmodel.AccountSignup{}, err
		}
		switch apiErr.Code {
		case signupmodel.AccountSignupErrorCodePasswordRejected:
			f.say("The password was rejected:")
			if apiErr.Reasons != nil {
				for _, r := range *apiErr.Reasons {
					f.say("  - %s", r)
				}
			}
			pw, perr := f.promptNewPassword()
			if perr != nil {
				return signupmodel.AccountSignup{}, perr
			}
			in.Password = pw
		case signupmodel.AccountSignupErrorCodeProofOfWorkExpired, signupmodel.AccountSignupErrorCodeProofOfWorkReused:
			f.say("The proof-of-work challenge can no longer be used; requesting a new one.")
		default:
			return signupmodel.AccountSignup{}, err
		}
	}
	return signupmodel.AccountSignup{}, last
}

func (f *signupFlow) solve(ctx context.Context, email string) (signupmodel.AccountSignupProofOfWork, error) {
	ch, err := f.api.createChallenge(ctx)
	if err != nil {
		return signupmodel.AccountSignupProofOfWork{}, err
	}
	if string(ch.Algorithm) != signupPoWAlgorithm {
		return signupmodel.AccountSignupProofOfWork{}, ErrSignupProofOfWork(fmt.Sprintf("The provider asked for unsupported algorithm %q.", ch.Algorithm))
	}
	if ch.Difficulty < signupMinDifficulty || ch.Difficulty > signupMaxDifficulty {
		return signupmodel.AccountSignupProofOfWork{}, ErrSignupProofOfWork(fmt.Sprintf("The provider asked for difficulty %d, outside the supported range %d-%d.", ch.Difficulty, signupMinDifficulty, signupMaxDifficulty))
	}
	if !ch.ExpiresAt.After(f.now()) {
		return signupmodel.AccountSignupProofOfWork{}, ErrSignupProofOfWork("The provider issued a challenge that has already expired.")
	}

	stop := func() {}
	if f.spinner != nil {
		stop = f.spinner("Solving proof-of-work challenge...")
	} else {
		f.say("Solving proof-of-work challenge (difficulty %d)...", ch.Difficulty)
	}
	solution, err := solveProofOfWork(ctx, ch.Challenge, email, ch.Difficulty, ch.ExpiresAt, f.now)
	stop()
	if err != nil {
		return signupmodel.AccountSignupProofOfWork{}, err
	}
	return signupmodel.AccountSignupProofOfWork{Challenge: ch.Challenge, Solution: solution}, nil
}

func (f *signupFlow) verifyLoop(ctx context.Context, id, verifier string) (*signupmodel.AccountSignupCompletion, error) {
	for {
		answer, err := f.prompt.Text("Verification code (type 'r' to resend the code)", nil)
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

		completion, err := f.verify(ctx, id, answer, verifier)
		if err == nil {
			return completion, nil
		}
		var apiErr *signupAPIError
		if !stderrors.As(err, &apiErr) {
			return nil, err
		}
		switch apiErr.Code {
		case signupmodel.AccountSignupErrorCodeVerificationCodeInvalid:
			if apiErr.AttemptsRemaining != nil {
				f.say("That code is not correct. %d attempt(s) remaining. Type 'r' to resend the code.", *apiErr.AttemptsRemaining)
			} else {
				f.say("That code is not correct. Type 'r' to resend the code.")
			}
		case signupmodel.AccountSignupErrorCodeVerificationCodeExpired:
			f.say("That code has expired. Type 'r' to send a new one.")
		case signupmodel.AccountSignupErrorCodeVerificationLocked:
			f.say("Too many wrong codes. Type 'r' to send a new code, which resets the attempts.")
		default:
			return nil, err
		}
	}
}

// verify submits the code and, while the account is provisioning, repeats
// the same request after Retry-After seconds, up to maxProvisionWait overall.
func (f *signupFlow) verify(ctx context.Context, id, code, verifier string) (*signupmodel.AccountSignupCompletion, error) {
	payload := signupmodel.AccountSignupVerificationPayload{Code: code, CodeVerifier: verifier}
	var waited time.Duration
	announced := false
	for {
		completion, retryAfter, err := f.api.verify(ctx, id, payload)
		if err != nil {
			var apiErr *signupAPIError
			if !stderrors.As(err, &apiErr) || apiErr.Code != signupmodel.AccountSignupErrorCodeSignupInProgress {
				return nil, err
			}
			retryAfter = signupInProgressWait
		} else if completion != nil {
			return completion, nil
		}
		waited += retryAfter
		if waited > f.maxProvisionWait {
			return nil, ErrSignupTimeout(f.maxProvisionWait.String())
		}
		if !announced {
			f.say("Your account is being provisioned...")
			announced = true
		}
		f.sleep(retryAfter)
		if err := ctx.Err(); err != nil {
			return nil, ErrSignupRequest("verifyAccountSignup", err)
		}
	}
}

func (f *signupFlow) resend(ctx context.Context, id, verifier string) error {
	if f.state.ResendsRemaining <= 0 {
		f.say("No resends remaining for this sign-up. Enter the latest code, or finish through the link in the verification email.")
		return nil
	}
	if wait := f.state.ResendAvailableAt.Sub(f.now()); wait > 0 {
		f.say("A new code can be requested in %d second(s).", int(wait.Seconds())+1)
		return nil
	}
	su, err := f.api.resendCode(ctx, id, verifier)
	if err != nil {
		var apiErr *signupAPIError
		if stderrors.As(err, &apiErr) {
			switch apiErr.Code {
			case signupmodel.AccountSignupErrorCodeSignupNotFound, signupmodel.AccountSignupErrorCodeSignupExpired,
				signupmodel.AccountSignupErrorCodeResendLimitReached, signupmodel.AccountSignupErrorCodeSignupCompleted,
				signupmodel.AccountSignupErrorCodeSignupVerifiedElsewhere:
				return err
			}
			f.say("Could not resend the code: %s", apiErr.Message)
			return nil
		}
		if meshkitErrors.GetCode(err) == ErrSignupRateLimitedCode {
			f.say("The provider is rate limiting requests. Wait a moment and try again.")
			return nil
		}
		return err
	}
	f.state = su.Verification
	f.say("A new verification code was sent to %s. The previous code no longer works.", su.Email)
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
	if len(pw) < 8 || len(pw) > 256 {
		return stderrors.New("the password must be 8 to 256 characters")
	}
	return nil
}

// toSignupError turns a contract refusal into a MeshKit error with a clear
// message and next step; other errors pass through.
func toSignupError(err error) error {
	var apiErr *signupAPIError
	if !stderrors.As(err, &apiErr) {
		return err
	}
	msg, fix := describeSignupRefusal(apiErr)
	return ErrSignupRefused(string(apiErr.Code), msg, fix)
}

func describeSignupRefusal(e *signupAPIError) (message, remediation string) {
	const retry = "Run `mesheryctl system signup` to start again."
	switch e.Code {
	case signupmodel.AccountSignupErrorCodeEmailInUse:
		return "An account already exists for this email address.", "Sign in with `mesheryctl system login`, or recover the account from the provider's sign-in page."
	case signupmodel.AccountSignupErrorCodePasswordRejected:
		return "The password does not meet the provider's password policy." + reasonsSuffix(e), retry
	case signupmodel.AccountSignupErrorCodeInvalidRequest:
		return "The provider rejected the sign-up details." + reasonsSuffix(e), "Correct the details and run `mesheryctl system signup` again."
	case signupmodel.AccountSignupErrorCodeSignupRejected:
		return "The sign-up was blocked by the provider's spam or validation checks.", "Do not retry; contact the provider if you believe this is a mistake."
	case signupmodel.AccountSignupErrorCodeSignupNotFound:
		return "The sign-up was not found.", retry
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
	}
	msg := e.Message
	if msg == "" {
		msg = fmt.Sprintf("The provider refused the request (HTTP %d).", e.Status)
	}
	return msg, retry
}

func reasonsSuffix(e *signupAPIError) string {
	if e.Reasons == nil || len(*e.Reasons) == 0 {
		return ""
	}
	return " " + strings.Join(*e.Reasons, "; ")
}
