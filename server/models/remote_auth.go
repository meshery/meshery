package models

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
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
)

// JWK - a type respresting the JSON web Key
type JWK map[string]string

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

type tokenRefreshCall struct {
	done         chan struct{}
	waiterJoined chan struct{}
	token        string
	err          error
}

// refreshToken takes a tokenString and returns a new tokenString. Only one
// refresh per token is sent at a time, while callers waiting on that refresh
// remain independently cancellable.
func (l *RemoteProvider) refreshToken(ctx context.Context, tokenString string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
	}
	for {
		l.TokenStoreMut.Lock()
		newTokenString := strings.TrimSpace(l.TokenStore[tokenString])
		if newTokenString != "" {
			l.TokenStoreMut.Unlock()
			return newTokenString, nil
		}
		if l.tokenRefreshes == nil {
			l.tokenRefreshes = make(map[string]*tokenRefreshCall)
		}
		call, ok := l.tokenRefreshes[tokenString]
		if !ok {
			call = &tokenRefreshCall{
				done:         make(chan struct{}),
				waiterJoined: make(chan struct{}, 1),
			}
			l.tokenRefreshes[tokenString] = call
			l.TokenStoreMut.Unlock()
			return l.runTokenRefresh(ctx, tokenString, call)
		}
		l.TokenStoreMut.Unlock()
		select {
		case call.waiterJoined <- struct{}{}:
		default:
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-call.done:
			_, providerRejected := httputil.ProviderStatusCode(call.err)
			if !providerRejected && ctx.Err() == nil && (errors.Is(call.err, context.Canceled) || errors.Is(call.err, context.DeadlineExceeded)) {
				continue
			}
			return call.token, call.err
		}
	}
}

func (l *RemoteProvider) runTokenRefresh(ctx context.Context, tokenString string, call *tokenRefreshCall) (string, error) {
	newTokenString, err := l.requestTokenRefresh(ctx, tokenString)

	l.TokenStoreMut.Lock()
	if err == nil {
		l.TokenStore[tokenString] = newTokenString
	}
	call.token = newTokenString
	call.err = err
	delete(l.tokenRefreshes, tokenString)
	close(call.done)
	l.TokenStoreMut.Unlock()

	if err != nil {
		return "", err
	}
	time.AfterFunc(time.Hour, func() {
		l.Log.Info("deleting old token string")
		l.TokenStoreMut.Lock()
		delete(l.TokenStore, tokenString)
		l.TokenStoreMut.Unlock()
	})
	return newTokenString, nil
}

func (l *RemoteProvider) requestTokenRefresh(ctx context.Context, tokenString string) (string, error) {
	bd := map[string]string{
		TokenCookieName: tokenString,
	}
	jsonString, err := json.Marshal(bd)
	if err != nil {
		return "", ErrMarshal(err, "refreshing token")
	}
	refreshReq, err := http.NewRequestWithContext(ctx, http.MethodPost, l.RemoteProviderURL+"/refresh", bytes.NewReader(jsonString))
	if err != nil {
		return "", err
	}
	refreshReq.Header.Set("Content-Type", "application/json; charset=utf-8")
	c := &http.Client{}
	r, err := c.Do(refreshReq)
	if err != nil {
		return "", err
	}

	defer SafeClose(r.Body, l.Log)
	if r.StatusCode != http.StatusOK {
		body, readErr := io.ReadAll(r.Body)
		var refreshErr error
		if readErr != nil {
			refreshErr = fmt.Errorf("failed to refresh token: %w", readErr)
		} else {
			refreshErr = fmt.Errorf("failed to refresh token. status code %d: %s", r.StatusCode, strings.TrimSpace(string(body)))
		}
		refreshErr = httputil.WithProviderStatus(refreshErr, r.StatusCode)
		if r.StatusCode == http.StatusTooManyRequests {
			refreshErr = httputil.WithProviderRetryAfter(refreshErr, r.Header.Get("Retry-After"))
		}
		return "", refreshErr
	}

	var target map[string]string
	err = json.NewDecoder(r.Body).Decode(&target)
	if err != nil {
		return "", err
	}
	newTokenString := strings.TrimSpace(target[TokenCookieName])
	if newTokenString == "" {
		return "", fmt.Errorf("failed to refresh token. response missing %q", TokenCookieName)
	}
	return newTokenString, nil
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
	c := &http.Client{
		Transport: tracing.NewTransport(http.DefaultTransport), // Create tracing transport to pass tracing context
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
	resp, err := http.Get(l.RemoteProviderURL + "/keys")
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

	l.Keys = jwks

	return nil
}

// GetJWK - Takes a keyId and returns the JWK
func (l *RemoteProvider) GetJWK(kid string) (JWK, error) {
	for _, key := range l.Keys {
		if key["kid"] == kid {
			return key, nil
		}
	}
	err := l.UpdateJWKs()
	if err != nil {
		return nil, err
	}
	for _, key := range l.Keys {
		if key["kid"] == kid {
			return key, nil
		}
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
	tokenUP, _, err := new(jwt.Parser).ParseUnverified(tokenString, jwt.MapClaims{})
	if err != nil {
		return nil, ErrPraseUnverified(err)
	}
	// The token is unverified at this point, so its header and claims are
	// attacker-controlled and every field read from them must be checked.
	// An unchecked assertion on a missing or mistyped "kid" panics and
	// aborts the request before authentication (pre-auth DoS).
	kid, ok := tokenUP.Header["kid"].(string)
	if !ok || kid == "" {
		return nil, ErrPraseUnverified(fmt.Errorf("token header missing kid"))
	}

	unverifiedClaims, ok := tokenUP.Claims.(jwt.MapClaims)
	if !ok {
		return nil, ErrPraseUnverified(fmt.Errorf("token claims are not MapClaims"))
	}

	// TODO: Once hydra fixes https://github.com/ory/hydra/issues/1542
	// we should rather configure hydra auth server to remove nbf field in the token
	// Read exp from the claims ParseUnverified already decoded (base64url)
	// instead of decoding the payload by hand: JWTs use base64url, so
	// decoding with base64.RawStdEncoding silently fails on payloads
	// containing '-' or '_' and expired tokens were not recognised.
	expTime, err := unverifiedClaims.GetExpirationTime()
	if err != nil {
		return nil, ErrPraseUnverified(err)
	}
	// GetExpirationTime reports a numeric zero exp as absent, but
	// exp 0 means expired at the epoch, so reject it explicitly:
	// the jwt validator treats zero the same way, and without this
	// a signed token with exp 0 would verify as never expiring.
	if expVal, ok := unverifiedClaims["exp"]; ok {
		if expNum, ok := expVal.(float64); ok && expNum == 0 {
			return nil, ErrTokenExpired
		}
	}
	if expTime != nil && time.Now().After(expTime.Time) {
		return nil, ErrTokenExpired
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

func (l *RemoteProvider) revokeToken(tokenString string) error {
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
	r, err := http.Post(remoteURL.String(), "application/json", bytes.NewReader(body))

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

func (l *RemoteProvider) introspectToken(tokenString string) error {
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
	r, err := http.Post(remoteURL.String(), "application/json", bytes.NewReader(body))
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

func (l *RemoteProvider) SetProviderCookie(w http.ResponseWriter, provider string) {
	setCookie(w, ProviderCookieName, provider, l.CookieDuration)
}

func (l *RemoteProvider) UnSetProviderCookie(w http.ResponseWriter) {
	unsetCookie(w, ProviderCookieName)
}

func (l *RemoteProvider) SetJWTCookie(w http.ResponseWriter, token string) {
	setCookie(w, TokenCookieName, token, l.CookieDuration)
}

func (l *RemoteProvider) UnSetJWTCookie(w http.ResponseWriter) {
	unsetCookie(w, TokenCookieName)
}

func (l *RemoteProvider) SetProviderSessionCookie(w http.ResponseWriter, sessionCookie string) {
	setCookie(w, ProviderSessionCookieName, sessionCookie, l.CookieDuration)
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
