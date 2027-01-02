package models

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/big"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/meshery/meshery/server/models/httputil"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/tracing"
	"github.com/spf13/viper"
	"golang.org/x/oauth2"
)

const (
	// Stores meshery provider related info.
	ProviderCookieName = "meshery-provider"

	// Stores the JWT issued by the remote provider to provide secure access to its API
	TokenCookieName = "token"

	// Stores the remote provider session cookie (identity cookie) to facilitate logout from remote provider as user logs out of Meshery
	ProviderSessionCookieName = "session_cookie"

	// Tracks the number of consecutive auth redirect attempts to detect and break redirect loops
	AuthRetryCookieName = "meshery_auth_retries"

	// Maximum number of auth redirect attempts before breaking the loop
	MaxAuthRetries = 3

	// LoginStateCookieName carries the one-shot nonce binding a login
	// callback to the login attempt this browser started.
	LoginStateCookieName = "meshery_login_state"

	// LoginStateQueryParam carries the same nonce back from the remote
	// provider in the callback URL's query string.
	LoginStateQueryParam = "state"

	// LoginStateCookieDuration bounds a login attempt between InitiateLogin
	// (or the anonymous Sign In link) and returning through TokenHandler.
	LoginStateCookieDuration = 10 * time.Minute
)

// remoteAuthTimeout bounds token refresh calls Meshery makes to the remote provider.
const remoteAuthTimeout = 30 * time.Second

// remoteAuthClient provides the 30s default timeout for performTokenRefresh and the
// shared tracing.NewTransport(http.DefaultTransport) for remote provider auth calls;
// authHTTPClient() (used by UpdateJWKs, revokeToken, and introspectToken) reuses this
// transport while capping its timeout at defaultTokenIntrospectTimeout (10s).
// http.DefaultClient has no timeout, so an unresponsive provider would otherwise block
// the caller indefinitely. Its transport is wrapped for tracing, as in doRequestHelper,
// so these calls are traced and send trace headers. Token refresh, revocation and
// introspection build their requests from the caller context so they continue an
// incoming trace when one is present; callers without a request context (such as
// UpdateJWKs and LogoutMesheryServer) start their own trace.
var remoteAuthClient = &http.Client{
	Timeout:   remoteAuthTimeout,
	Transport: tracing.NewTransport(http.DefaultTransport),
}

// JWK - a type respresting the JSON web Key
type JWK map[string]string

var errTokenRefreshOutcomeUnknown = errors.New("token refresh failed after it may have reached the provider; outcome is unknown")

// errTokenRefreshNotSent marks a refresh that was given up before a provider
// call was started or joined, because the caller's context had already ended,
// while no refresh under way for the same token had been refused with a
// client error.
var errTokenRefreshNotSent = errors.New("token refresh not sent")

const tokenRefreshTombstoneRetention = time.Hour

func tokenRefreshKey(tokenString string) [32]byte {
	return sha256.Sum256([]byte(tokenString))
}

type tokenRefreshCall struct {
	done           chan struct{}
	token          string
	err            error
	outcomeUnknown bool
	// refusalStatus and refusalRetryAfter are the status and Retry-After of a
	// refresh the provider refused, known from the moment its headers arrive
	// and before its body is read. TokenStoreMut guards them.
	refusalStatus     int
	refusalRetryAfter string
}

// SafeClose is a helper function help to close the io
func SafeClose(co io.Closer, log logger.Handler) {
	if cerr := co.Close(); cerr != nil {
		log.Error(ErrCloseIoReader(cerr))
	}
}

// DoRequest - executes a request and does refreshing automatically
func (l *RemoteProvider) DoRequest(req *http.Request, tokenString string) (*http.Response, error) {
	resp, err := l.doRequestHelper(req, tokenString)
	if err != nil {
		return nil, ErrDoRequest(err, req.Method, req.URL.String())
	}

	if resp.StatusCode == 401 {
		if !l.canRefreshToken(tokenString) {
			return resp, nil
		}

		// Read and close response body before reusing request
		// https://github.com/golang/go/issues/19653#issuecomment-341540384
		_, _ = io.ReadAll(resp.Body)
		if err := resp.Body.Close(); err != nil {
			l.Log.Error(err)
		}
		l.Log.Warn(ErrTokenRetry)
		newToken, err := l.refreshToken(req.Context(), tokenString)
		if err != nil {
			if errors.Is(err, errTokenRefreshNotSent) {
				// No refresh was sent for this caller, so the 401 is still
				// the provider's answer to it.
				err = httputil.WithProviderStatus(err, http.StatusUnauthorized)
			}
			return nil, httputil.PreserveProviderResponseMetadata(ErrTokenRefresh(err), err)
		}
		l.Log.Info("token refresh successful")
		retryReq, err := cloneRequestForRetry(req)
		if err != nil {
			return nil, ErrDoRequest(err, req.Method, req.URL.String())
		}

		resp, err := l.doRequestHelper(retryReq, newToken)
		if err != nil {
			return nil, ErrDoRequest(err, req.Method, req.URL.String())
		}
		return resp, nil
	}
	return resp, err
}

// refreshToken takes a context and tokenString and returns a new tokenString.
// Only one refresh per token is sent at a time, while callers waiting on that
// refresh remain independently cancellable.
func (l *RemoteProvider) refreshToken(ctx context.Context, tokenString string) (string, error) {
	return l.refreshTokenWithContext(ctx, tokenString)
}

// tokenForExport returns a refreshed token when one is already cached or
// waits for an in-flight refresh. It never starts a refresh itself.
func (l *RemoteProvider) tokenForExport(ctx context.Context, tokenString string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}

	refreshKey := tokenRefreshKey(tokenString)

	l.TokenStoreMut.Lock()
	if cached := strings.TrimSpace(l.TokenStore[tokenString]); cached != "" {
		l.TokenStoreMut.Unlock()
		return cached, nil
	}

	call := l.refreshCalls[refreshKey]
	if call == nil {
		l.TokenStoreMut.Unlock()
		return tokenString, nil
	}
	if call.outcomeUnknown {
		l.TokenStoreMut.Unlock()
		return "", errTokenRefreshOutcomeUnknown
	}
	l.TokenStoreMut.Unlock()

	select {
	case <-call.done:
		if call.err != nil {
			return "", call.err
		}
		if strings.TrimSpace(call.token) == "" {
			return "", errors.New("token refresh completed without a replacement token")
		}
		return call.token, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// refreshTokenWithContext refreshes a token without holding TokenStoreMut
// during network I/O. Concurrent refreshes for the same token share one
// in-flight request under a detached bounded context, and every caller can
// independently cancel its own wait.
func (l *RemoteProvider) refreshTokenWithContext(ctx context.Context, tokenString string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		l.TokenStoreMut.Lock()
		err = l.refreshNotJoinedError(err, tokenString)
		l.TokenStoreMut.Unlock()
		return "", err
	}

	l.TokenStoreMut.Lock()

	// The caller may have been canceled while waiting for TokenStoreMut.
	// Do not start a detached refresh on behalf of an already-canceled caller.
	if err := ctx.Err(); err != nil {
		err = l.refreshNotJoinedError(err, tokenString)
		l.TokenStoreMut.Unlock()
		return "", err
	}

	if cached := strings.TrimSpace(l.TokenStore[tokenString]); cached != "" {
		l.TokenStoreMut.Unlock()
		return cached, nil
	}

	refreshKey := tokenRefreshKey(tokenString)
	call := l.refreshCalls[refreshKey]
	if call != nil && call.outcomeUnknown {
		l.TokenStoreMut.Unlock()
		return "", errTokenRefreshOutcomeUnknown
	}
	if call == nil {
		if l.refreshCalls == nil {
			l.refreshCalls = make(map[[32]byte]*tokenRefreshCall)
		}

		call = &tokenRefreshCall{done: make(chan struct{})}
		l.refreshCalls[refreshKey] = call

		refreshCtx := context.WithoutCancel(ctx)
		go l.runTokenRefresh(refreshCtx, tokenString, refreshKey, call)
	}
	l.TokenStoreMut.Unlock()

	select {
	case <-call.done:
		return call.token, call.err
	case <-ctx.Done():
		// The refresh goes on without this caller. If the provider has
		// already refused it, report that refusal with the context error.
		l.TokenStoreMut.Lock()
		statusCode, retryAfter := call.refusalStatus, call.refusalRetryAfter
		l.TokenStoreMut.Unlock()
		return "", withRefreshRefusal(ctx.Err(), statusCode, retryAfter)
	}
}

// refreshNotJoinedError is the error for a caller whose context ended before
// it started or joined a refresh. If a refresh under way for the same token
// has already been refused by the provider with a client error, the caller
// reports that refusal with its context error, as a caller that joined the
// refresh and then left does. Otherwise the error is marked
// errTokenRefreshNotSent: a refresh that is unanswered, or answered with a
// status that is not reported (a redirect), leaves the caller with the answer
// to its own request. TokenStoreMut must be held.
func (l *RemoteProvider) refreshNotJoinedError(ctxErr error, tokenString string) error {
	if call := l.refreshCalls[tokenRefreshKey(tokenString)]; call != nil && call.refusalStatus >= http.StatusBadRequest {
		return withRefreshRefusal(ctxErr, call.refusalStatus, call.refusalRetryAfter)
	}
	return fmt.Errorf("%w: %w", errTokenRefreshNotSent, ctxErr)
}

func (l *RemoteProvider) runTokenRefresh(ctx context.Context, tokenString string, refreshKey [32]byte, call *tokenRefreshCall) {
	newToken, err := l.performTokenRefresh(ctx, tokenString, func(statusCode int, retryAfter string) {
		l.TokenStoreMut.Lock()
		call.refusalStatus, call.refusalRetryAfter = statusCode, retryAfter
		l.TokenStoreMut.Unlock()
	})

	l.TokenStoreMut.Lock()
	if err == nil {
		if l.TokenStore == nil {
			l.TokenStore = make(map[string]string)
		}
		l.TokenStore[tokenString] = newToken
	}
	call.token = newToken
	// Do not retain provider response bodies in the refresh-call map. An
	// ambiguous outcome needs only a replay-blocking marker for its lifetime.
	status, hasStatus := httputil.ProviderStatusCode(err)
	call.outcomeUnknown = err != nil &&
		!isSafeTokenRefreshDialError(err) &&
		(!hasStatus || status != http.StatusTooManyRequests)
	// Preserve the original error for callers waiting on this refresh.
	// Later callers see only the tombstone sentinel, not a retained response body.
	call.err = err
	var tombstone *tokenRefreshCall
	if call.outcomeUnknown {
		tombstone = &tokenRefreshCall{outcomeUnknown: true}
		if l.refreshCalls[refreshKey] == call {
			l.refreshCalls[refreshKey] = tombstone
		}
	} else if l.refreshCalls[refreshKey] == call {
		delete(l.refreshCalls, refreshKey)
	}
	close(call.done)
	l.TokenStoreMut.Unlock()

	if tombstone != nil {
		retention := l.refreshTombstoneDuration
		if retention <= 0 {
			retention = tokenRefreshTombstoneRetention
		}
		time.AfterFunc(retention, func() {
			l.TokenStoreMut.Lock()
			if l.refreshCalls[refreshKey] == tombstone {
				delete(l.refreshCalls, refreshKey)
			}
			l.TokenStoreMut.Unlock()
		})
	}

	if err == nil {
		time.AfterFunc(time.Hour, func() {
			l.TokenStoreMut.Lock()
			if l.TokenStore[tokenString] == newToken {
				delete(l.TokenStore, tokenString)
			}
			l.TokenStoreMut.Unlock()
		})
	}
}

// performTokenRefresh sends the refresh. onRefusal, when it is not nil, is
// called with the status and Retry-After of a refusal as soon as its headers
// have arrived, before its body is read.
func (l *RemoteProvider) performTokenRefresh(ctx context.Context, tokenString string, onRefusal func(statusCode int, retryAfter string)) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), remoteAuthTimeout)
	defer cancel()

	bd := map[string]string{
		TokenCookieName: tokenString,
	}
	jsonString, err := json.Marshal(bd)
	if err != nil {
		return "", ErrMarshal(err, "refreshing token")
	}

	refreshURL, err := url.JoinPath(l.RemoteProviderURL, "refresh")
	if err != nil {
		return "", fmt.Errorf("failed to build token refresh URL: %w", err)
	}

	client := l.refreshHTTPClient
	if client == nil {
		client = remoteAuthClient
	}
	// Do not mutate a client that may be shared by other provider requests.
	clientCopy := *client
	clientCopy.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}

	doAttempt := func() (*http.Response, error, bool) {
		var gotConn atomic.Bool
		var wroteRequest atomic.Bool

		attemptCtx := httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
			GotConn: func(httptrace.GotConnInfo) {
				gotConn.Store(true)
			},
			WroteRequest: func(httptrace.WroteRequestInfo) {
				// Conservatively treat the request as possibly sent even if
				// the transport reports an error while writing it.
				wroteRequest.Store(true)
			},
		})

		req, reqErr := http.NewRequestWithContext(
			attemptCtx,
			http.MethodPost,
			refreshURL,
			bytes.NewReader(jsonString),
		)
		if reqErr != nil {
			return nil, reqErr, false
		}
		req.Header.Set("Content-Type", "application/json; charset=utf-8")

		resp, requestErr := clientCopy.Do(req)
		safeToRetry := requestErr != nil &&
			isSafeTokenRefreshDialError(requestErr) &&
			!gotConn.Load() &&
			!wroteRequest.Load()

		return resp, requestErr, safeToRetry
	}

	resp, err, safeToRetry := doAttempt()
	if safeToRetry {
		resp, err, safeToRetry = doAttempt()
	}
	if err != nil {
		// Preserve the trace-based distinction: a dial-shaped error after
		// connection acquisition is ambiguous and must not permit replay.
		if isSafeTokenRefreshDialError(err) && !safeToRetry {
			return "", fmt.Errorf("%w: %v", errTokenRefreshOutcomeUnknown, err)
		}
		return "", err
	}
	defer SafeClose(resp.Body, l.Log)

	if resp.StatusCode >= http.StatusInternalServerError {
		// A server error may occur after the provider has rotated the token.
		// Treat the result as ambiguous and do not retain its response body.
		return "", httputil.WithProviderStatus(
			fmt.Errorf("%w: refresh provider returned status code %d", errTokenRefreshOutcomeUnknown, resp.StatusCode),
			resp.StatusCode,
		)
	}
	if resp.StatusCode != http.StatusOK {
		// A caller whose own context ends while the body is read must still
		// be able to report the refusal, so publish it first.
		retryAfter := resp.Header.Get("Retry-After")
		if onRefusal != nil {
			onRefusal(resp.StatusCode, retryAfter)
		}

		body, readErr := io.ReadAll(resp.Body)
		var refreshErr error
		if readErr != nil {
			refreshErr = fmt.Errorf("failed to refresh token. status code %d: %w", resp.StatusCode, readErr)
		} else {
			refreshErr = fmt.Errorf(
				"failed to refresh token. status code %d: %s",
				resp.StatusCode,
				strings.TrimSpace(string(body)),
			)
		}
		return "", withRefreshRefusal(refreshErr, resp.StatusCode, retryAfter)
	}

	var target map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&target); err != nil {
		return "", err
	}

	newToken := strings.TrimSpace(target[TokenCookieName])
	if newToken == "" {
		return "", fmt.Errorf("failed to refresh token. response missing %q", TokenCookieName)
	}

	return newToken, nil
}

// withRefreshRefusal tags err with the status the provider refused a refresh
// with and, for a 429, with the delay it asked for. A statusCode of 0 means
// that no refusal is known, and err is returned as it is.
func withRefreshRefusal(err error, statusCode int, retryAfter string) error {
	if statusCode == 0 {
		return err
	}
	err = httputil.WithProviderStatus(err, statusCode)
	if statusCode == http.StatusTooManyRequests {
		err = httputil.WithProviderRetryAfter(err, retryAfter)
	}
	return err
}

// isSafeTokenRefreshDialError only accepts failures that occur before an
// HTTP connection is established. HTTP status codes and errors after connect
// are deliberately not retried because the provider may already have rotated
// the refresh token.
func isSafeTokenRefreshDialError(err error) bool {
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Op == "dial" {
		return true
	}
	var dnsErr *net.DNSError
	return errors.As(err, &dnsErr)
}

func (l *RemoteProvider) canRefreshToken(tokenString string) bool {
	if strings.TrimSpace(tokenString) == "" {
		return false
	}

	token, err := l.DecodeTokenData(tokenString)
	if err != nil {
		return false
	}

	return strings.TrimSpace(token.RefreshToken) != ""
}

func cloneRequestForRetry(req *http.Request) (*http.Request, error) {
	retryReq := req.Clone(req.Context())

	switch {
	case req.GetBody != nil:
		body, err := req.GetBody()
		if err != nil {
			return nil, err
		}
		retryReq.Body = body
	case req.Body == nil || req.Body == http.NoBody:
		retryReq.Body = http.NoBody
	default:
		return nil, fmt.Errorf("request body is not replayable")
	}

	return retryReq, nil
}

func (l *RemoteProvider) doRequestHelper(req *http.Request, token string) (*http.Response, error) {
	c := l.requestHTTPClient
	if c == nil {
		c = &http.Client{
			Transport: tracing.NewTransport(http.DefaultTransport), // Create tracing transport to pass tracing context
		}
	}
	req.Header.Set("Authorization", fmt.Sprintf("bearer %s", token))
	if token == GlobalTokenForAnonymousResults {
		req.Header.Set("X-API-Key", token)
	} else {
		// Defensive: drop any inbound X-API-Key copied through proxy paths
		// (e.g. ExtensionProxy). The cloud's static-token fallback rejects
		// anything other than GlobalTokenForAnonymousResults, so leaking a
		// caller-supplied value here would only confuse the auth path.
		req.Header.Del("X-API-Key")
	}
	req.Header.Set("SystemID", viper.GetString("INSTANCE_ID")) // Adds the system id to the header for event tracking
	resp, err := c.Do(req)
	if err != nil {
		return nil, ErrTokenClientCheck(err)
	}
	return resp, nil
}

// GetToken - extracts token form a request
func (l *RemoteProvider) GetToken(req *http.Request) (string, error) {
	ck, err := req.Cookie(TokenCookieName)
	if err != nil {
		return "", ErrGetToken(err)
	}
	return ck.Value, nil
}

// DecodeTokenData - Decodes a tokenString to a token
func (l *RemoteProvider) DecodeTokenData(tokenStringB64 string) (*oauth2.Token, error) {
	var token oauth2.Token
	// logrus.Debugf("Token string %s", tokenStringB64)
	tokenString, err := base64.RawStdEncoding.DecodeString(tokenStringB64)
	if err != nil {
		// Some providers set raw access tokens in cookies instead of base64-encoded payloads.
		return &oauth2.Token{AccessToken: tokenStringB64}, nil
	}
	err = json.Unmarshal(tokenString, &token)
	if err != nil {
		return nil, ErrUnmarshal(err, "Token String")
	}
	return &token, nil
}

// UpdateJWKs - Updates Keys to the JWKS
func (l *RemoteProvider) UpdateJWKs() error {
	resp, err := l.authHTTPClient().Get(l.RemoteProviderURL + "/keys")
	if err != nil {
		return ErrJWKsKeys(err)
	}
	defer SafeClose(resp.Body, l.Log)
	jsonDataFromHTTP, err := io.ReadAll(resp.Body)
	if err != nil {
		return ErrDataRead(err, "Response Body")
	}
	jwksJSON := map[string][]map[string]string{}
	if err := json.Unmarshal([]byte(jsonDataFromHTTP), &jwksJSON); err != nil {
		return ErrUnmarshal(err, "JWKs Keys")
	}

	jwks := jwksJSON["keys"]

	if jwks == nil {
		return ErrNilJWKs
	}

	l.keysMu.Lock()
	l.Keys = jwks
	l.keysMu.Unlock()

	return nil
}

func (l *RemoteProvider) findJWK(kid string) (JWK, bool) {
	l.keysMu.RLock()
	defer l.keysMu.RUnlock()

	for _, key := range l.Keys {
		if key["kid"] == kid {
			return maps.Clone(key), true
		}
	}
	return nil, false
}

// GetJWK - Takes a keyId and returns the JWK
func (l *RemoteProvider) GetJWK(kid string) (JWK, error) {
	if key, ok := l.findJWK(kid); ok {
		return key, nil
	}
	err := l.UpdateJWKs()
	if err != nil {
		return nil, err
	}
	if key, ok := l.findJWK(kid); ok {
		return key, nil
	}
	return nil, ErrNilKeys
}

// GenerateKey - generate the actual key from the JWK
func (l *RemoteProvider) GenerateKey(jwk JWK) (*rsa.PublicKey, error) {
	// decode the base64 bytes for n
	nb, err := base64.RawURLEncoding.DecodeString(jwk["n"])
	if err != nil {
		return nil, ErrDecodeBase64(err, "JWK")
	}

	e := 0
	// The default exponent is usually 65537, so just compare the
	// base64 for [1,0,1] or [0,1,0,1]
	if jwk["e"] == "AQAB" || jwk["e"] == "AAEAAQ" {
		e = 65537
	} else {
		// need to decode "e" as a big-endian int
		return nil, ErrDecodeBase64(err, "JWK as big-endian int")
	}

	pk := &rsa.PublicKey{
		N: new(big.Int).SetBytes(nb),
		E: e,
	}

	der, err := x509.MarshalPKIXPublicKey(pk)
	if err != nil {
		return nil, ErrMarshalPKIX(err)
	}

	block := &pem.Block{
		Type:  "RSA PUBLIC KEY",
		Bytes: der,
	}

	var out bytes.Buffer
	if err := pem.Encode(&out, block); err != nil {
		return nil, ErrEncodingPEM(err)
	}
	return jwt.ParseRSAPublicKeyFromPEM(out.Bytes())
}

// VerifyToken - verifies the validity of a tokenstring
func (l *RemoteProvider) VerifyToken(tokenString string) (*jwt.MapClaims, error) {
	dtoken, err := l.DecodeTokenData(tokenString)
	if err != nil {
		return nil, ErrTokenDecode(err)
	}
	tokenString = dtoken.AccessToken
	tokenUP, x, err := new(jwt.Parser).ParseUnverified(tokenString, jwt.MapClaims{})
	if err != nil {
		return nil, ErrPraseUnverified(err)
	}
	// The token arrives from the login callback, so its shape is
	// attacker-controlled: never assert on header or claims unchecked.
	kid, ok := tokenUP.Header["kid"].(string)
	if !ok || kid == "" {
		return nil, ErrTokenClaims
	}

	var jtk map[string]interface{}
	t, err := base64.RawURLEncoding.DecodeString(x[1])
	if err != nil {
		return nil, ErrPraseUnverified(err)
	}
	if err := json.Unmarshal(t, &jtk); err != nil {
		return nil, ErrPraseUnverified(err)
	}

	// TODO: Once hydra fixes https://github.com/ory/hydra/issues/1542
	// we should rather configure hydra auth server to remove nbf field in the token
	if expVal, ok := jtk["exp"]; ok {
		exp, ok := expVal.(float64)
		if !ok {
			return nil, ErrTokenClaims
		}
		if time.Now().Unix() > int64(exp) {
			return nil, ErrTokenExpired
		}
	}

	keyJSON, err := l.GetJWK(kid)
	if err != nil {
		return nil, err
	}
	key, err := l.GenerateKey(keyJSON)
	if err != nil {
		return nil, err
	}

	// Verifies the signature
	claims := jwt.MapClaims{}
	tokenParser := jwt.NewParser()
	token, err := tokenParser.ParseWithClaims(tokenString, claims, func(token *jwt.Token) (interface{}, error) {
		return key, nil
	})

	if err != nil {
		return nil, ErrTokenPrase(err)
	}
	if tokenClaims, ok := token.Claims.(jwt.MapClaims); ok {
		return &tokenClaims, nil
	}
	if tokenClaims, ok := token.Claims.(*jwt.MapClaims); ok {
		return tokenClaims, nil
	}
	return nil, ErrTokenClaims
}

func (l *RemoteProvider) revokeToken(ctx context.Context, tokenString string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	jsonData := make(map[string]string)
	token, err := l.DecodeTokenData(tokenString)

	if err != nil {
		return ErrTokenDecode(err)
	}

	jsonData["token"] = token.RefreshToken

	body, err := json.Marshal(jsonData)

	if err != nil {
		return ErrMarshal(err, "refresh token")
	}

	remoteURL, err := url.Parse(fmt.Sprintf("%s/revoke", l.RemoteProviderURL))
	if err != nil {
		l.Log.Error(ErrUrlParse(err))
		return err
	}
	revokeReq, err := http.NewRequestWithContext(ctx, http.MethodPost, remoteURL.String(), bytes.NewReader(body))
	if err != nil {
		err = ErrTokenRevoke(err)
		l.Log.Error(err)
		return err
	}
	revokeReq.Header.Set("Content-Type", "application/json")
	r, err := l.authHTTPClient().Do(revokeReq)

	if err != nil {
		err = ErrTokenRevoke(err)
		l.Log.Error(err)
		return err
	}
	defer SafeClose(r.Body, l.Log)

	if r.StatusCode != http.StatusOK {
		return ErrTokenRevoke(fmt.Errorf("failed to revoke token: status %d", r.StatusCode))
	}
	return nil
}

// defaultTokenIntrospectTimeout bounds authHTTPClient() calls (UpdateJWKs,
// revokeToken, and introspectToken).
// Introspection sits on request paths (GetSession, the login callback), so
// a provider that accepts the connection and never responds must not hang
// the handler goroutine indefinitely. It sits between the 3s capabilities
// fetch and the 30s token refresh budgets used elsewhere in this package.
const defaultTokenIntrospectTimeout = 10 * time.Second

func (l *RemoteProvider) authHTTPClient() *http.Client {
	if l != nil && l.requestHTTPClient != nil {
		return l.requestHTTPClient
	}
	client := *remoteAuthClient
	if client.Timeout <= 0 || client.Timeout > defaultTokenIntrospectTimeout {
		client.Timeout = defaultTokenIntrospectTimeout
	}
	return &client
}

func (l *RemoteProvider) introspectToken(ctx context.Context, tokenString string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	timeout := l.introspectTimeout
	if timeout <= 0 {
		timeout = defaultTokenIntrospectTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	jsonData := make(map[string]string)
	token, err := l.DecodeTokenData(tokenString)

	if err != nil {
		return ErrTokenDecode(err)
	}

	jsonData["token"] = token.AccessToken
	body, err := json.Marshal(jsonData)

	if err != nil {
		return ErrMarshal(err, "refresh token")
	}

	remoteURL, err := url.Parse(fmt.Sprintf("%s/introspect", l.RemoteProviderURL))
	if err != nil {
		l.Log.Error(ErrUrlParse(err))
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, remoteURL.String(), bytes.NewReader(body))
	if err != nil {
		err = ErrTokenIntrospect(err)
		l.Log.Error(err)
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	client := l.authHTTPClient()
	r, err := client.Do(req)
	if err != nil {
		err = ErrTokenIntrospect(err)
		l.Log.Error(err)
		return err
	}
	defer SafeClose(r.Body, l.Log)

	if r.StatusCode == http.StatusUnauthorized {
		return ErrTokenIntrospect(fmt.Errorf("unauthorized access: status %d", r.StatusCode))
	}

	if r.StatusCode != http.StatusOK {
		return ErrTokenIntrospect(fmt.Errorf("failed to introspect token: status %d", r.StatusCode))
	}

	return nil
}

func setCookie(w http.ResponseWriter, name, value string, duration time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		// Lax sends cookies on the top-level cross-site GET back from the
		// provider while withholding them from cross-site subrequests.
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Now().Add(duration),
	})
}

// RequestIsTLS reports whether the browser reached Meshery over TLS, directly
// or via a TLS-terminating ingress (X-Forwarded-Proto, first value of a
// possible comma chain). Secure is only set on this basis: on plain HTTP it
// would stop the browser sending the cookie back and break login.
func RequestIsTLS(r *http.Request) bool {
	if r == nil {
		return false
	}
	if r.TLS != nil {
		return true
	}
	proto, _, _ := strings.Cut(r.Header.Get("X-Forwarded-Proto"), ",")
	return strings.EqualFold(strings.TrimSpace(proto), "https")
}

// setSessionCookie sets a session credential with HttpOnly, SameSite=Lax,
// and Secure whenever the browser arrived over TLS.
func setSessionCookie(w http.ResponseWriter, r *http.Request, name, value string, duration time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		Secure:   RequestIsTLS(r),
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Now().Add(duration),
	})
}

func unsetCookie(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Path:     "/",
		HttpOnly: true,
		MaxAge:   -1,
	})
}

func isPlainIPv6ZoneKey(s string) bool {
	if !strings.HasPrefix(s, "[") {
		return false
	}
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b <= 0x20 || b >= 0x7f || b == '"' || b == ',' || b == ';' || b == '\\' {
			return false
		}
	}
	if strings.HasSuffix(s, "]") {
		addr, err := netip.ParseAddr(s[1 : len(s)-1])
		return err == nil && addr.Is6() && addr.Zone() != ""
	}
	addrPort, err := netip.ParseAddrPort(s)
	return err == nil && addrPort.Addr().Is6() && addrPort.Addr().Zone() != ""
}

// EncodeProviderCookieValue encodes provider URL keys so characters such as
// ';' are not dropped by net/http when writing the meshery-provider cookie.
// Plain host-only keys (including IPv6 zone host keys) are left untouched for
// backwards compatibility.
func EncodeProviderCookieValue(provider string) string {
	if isPlainIPv6ZoneKey(provider) {
		return provider
	}
	if strings.Contains(provider, "://") || strings.Contains(provider, ";") || strings.Contains(provider, "%") {
		return url.QueryEscape(provider)
	}
	return provider
}

// DecodeProviderCookieValue reverses EncodeProviderCookieValue while leaving
// legacy plain host-only cookie values (including IPv6 zone host keys)
// unchanged.
func DecodeProviderCookieValue(raw string) string {
	if isPlainIPv6ZoneKey(raw) {
		return raw
	}
	if strings.Contains(raw, "%") {
		if decoded, err := url.QueryUnescape(raw); err == nil {
			return decoded
		}
	}
	return raw
}

func (l *RemoteProvider) SetProviderCookie(w http.ResponseWriter, provider string) {
	setCookie(w, ProviderCookieName, EncodeProviderCookieValue(provider), l.CookieDuration)
}

func (l *RemoteProvider) UnSetProviderCookie(w http.ResponseWriter) {
	unsetCookie(w, ProviderCookieName)
}

func (l *RemoteProvider) SetJWTCookie(w http.ResponseWriter, r *http.Request, token string) {
	setSessionCookie(w, r, TokenCookieName, token, l.CookieDuration)
}

func (l *RemoteProvider) UnSetJWTCookie(w http.ResponseWriter) {
	unsetCookie(w, TokenCookieName)
}

func (l *RemoteProvider) SetProviderSessionCookie(w http.ResponseWriter, r *http.Request, sessionCookie string) {
	setSessionCookie(w, r, ProviderSessionCookieName, sessionCookie, l.CookieDuration)
}

func (l *RemoteProvider) UnSetProviderSessionCookie(w http.ResponseWriter) {
	unsetCookie(w, ProviderSessionCookieName)
}

// GetAuthRetryCount reads the auth retry counter from the request cookie.
// Returns 0 if the cookie is missing or malformed.
func GetAuthRetryCount(req *http.Request) int {
	ck, err := req.Cookie(AuthRetryCookieName)
	if err != nil {
		return 0
	}
	count := 0
	_, _ = fmt.Sscanf(ck.Value, "%d", &count)
	if count < 0 {
		count = 0
	}
	return count
}

// SetAuthRetryCookie sets the auth retry counter cookie with a short TTL.
// The short TTL ensures stale counters are automatically cleaned up.
func SetAuthRetryCookie(w http.ResponseWriter, count int) {
	http.SetCookie(w, &http.Cookie{
		Name:     AuthRetryCookieName,
		Value:    fmt.Sprintf("%d", count),
		Path:     "/",
		HttpOnly: true,
		MaxAge:   120, // 2 minutes — enough to detect loops, auto-cleans after
	})
}

// ClearAuthRetryCookie removes the auth retry counter cookie.
// Called after a successful authentication to reset the counter.
func ClearAuthRetryCookie(w http.ResponseWriter) {
	unsetCookie(w, AuthRetryCookieName)
}

// newLoginState mints a one-shot nonce: 32 random bytes, base64url-encoded
// without padding so it travels safely in a query parameter and a cookie.
func newLoginState() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

// setLoginStateCookie stores the nonce in an HttpOnly, SameSite=Lax cookie
// on Meshery's own origin, Secure when the login started over TLS. Lax lets
// it travel on the top-level GET the provider redirects back with.
func setLoginStateCookie(w http.ResponseWriter, r *http.Request, state string) {
	http.SetCookie(w, &http.Cookie{
		Name:     LoginStateCookieName,
		Value:    state,
		Path:     "/",
		HttpOnly: true,
		Secure:   RequestIsTLS(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(LoginStateCookieDuration.Seconds()),
	})
}

// clearLoginStateCookie redeems the nonce so it cannot authorize a second
// callback.
func clearLoginStateCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     LoginStateCookieName,
		Path:     "/",
		HttpOnly: true,
		MaxAge:   -1,
	})
}

// validLoginState reports whether this callback belongs to a login attempt
// this browser started: the nonce cookie must be present, and an echoed
// ?state= must match it. No state cookie — the shape of a planted login
// link — is rejected.
//
// The echo match is opportunistic, not required: whether the provider
// preserves the callback URL's query is provider behavior this server cannot
// verify, and requiring it could break legitimate logins. Residual window:
// cookie presence alone is accepted, so a planted attacker-token link
// clicked within the cookie's 10-minute lifetime after this browser started
// a login could still fixate the session. Requiring the echo, once providers
// are known to preserve it, would close that window.
func validLoginState(r *http.Request) bool {
	ck, err := r.Cookie(LoginStateCookieName)
	if err != nil || ck.Value == "" {
		return false
	}
	if state := r.URL.Query().Get(LoginStateQueryParam); state != "" {
		return subtle.ConstantTimeCompare([]byte(state), []byte(ck.Value)) == 1
	}
	return true
}
