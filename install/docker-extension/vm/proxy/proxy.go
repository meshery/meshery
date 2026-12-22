package proxy

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

var (
	MesheryServerHost = "host.docker.internal:9081"
	TestingServer     = "localhost:9081"

	// MesheryServerURL is where the browser is sent to start a Meshery
	// session once a launch ticket is redeemed.
	MesheryServerURL = "http://localhost:9081"
)

// SecretHeader carries the per-install secret that authenticates the
// extension UI to the proxy. The UI reads the secret from the loopback-only
// /secret route; see the docker-extension README.
const SecretHeader = "X-Meshery-Extension-Secret"

const (
	AuthenticatedMsg     = "Authenticated"
	UnauthenticatedMsg   = "Unauthenticated"
	InitiationSuccessful = "Initiated ws connection"

	// launchTTL bounds how long a launch ticket is valid. A ticket is
	// single-use, so it only has to survive the click that redeems it.
	launchTTL = time.Minute
)

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	// WebSocket handshakes are not covered by CORS. Browsers always send an
	// Origin header, so only the extension UI's loopback origin is allowed;
	// clients without an Origin (mesheryctl, tests) are not browsers.
	CheckOrigin: func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		return origin == "" || isExtensionOrigin(origin)
	},
}

// Hop-by-hop headers. These are removed when sent to the backend.
// http://www.w3.org/Protocols/rfc2616/rfc2616-sec13.html
var hopHeaders = []string{
	"Connection",
	"Keep-Alive",
	"Proxy-Authenticate",
	"Proxy-Authorization",
	"Te", // canonicalized version of "TE"
	"Trailers",
	"Transfer-Encoding",
	"Upgrade",
}

// randomHex returns n random bytes, hex encoded.
func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// NewSecret returns the per-install secret used to authenticate the
// extension UI to the proxy. It comes from crypto/rand so another local
// process cannot predict it.
func NewSecret() (string, error) {
	secret, err := randomHex(32)
	if err != nil {
		return "", fmt.Errorf("generate extension secret: %w", err)
	}
	return secret, nil
}

type launchTicket struct {
	provider string
	expires  time.Time
}

type Proxy struct {
	// mu guards secret, token, authWsChan and launches, which are shared by
	// concurrent requests.
	mu         sync.Mutex
	secret     string
	token      string
	authWsChan chan bool
	launches   map[string]launchTicket
}

// New returns a Proxy that requires secret on every state-changing or
// proxied request.
func New(secret string) *Proxy {
	return &Proxy{
		secret:   secret,
		launches: make(map[string]launchTicket),
	}
}

func (p *Proxy) getToken() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.token
}

// setToken stores the token and tells the connected /ws client, if any, about
// the new auth state. It never blocks: without a client there is nobody to
// notify, and the UI reads the current state from /token when it connects.
func (p *Proxy) setToken(token string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.token = token
	if p.authWsChan == nil {
		return
	}
	// Replace any pending notification with the latest auth state, so a
	// logout is never lost behind a login notification still waiting to be
	// read. The channel is buffered (size 1) and setToken is its only
	// sender, so once drained the send below cannot block.
	select {
	case <-p.authWsChan:
	default:
	}
	p.authWsChan <- token != ""
}

// hasSecret reports whether req carries the per-install secret. The
// comparison is constant time so the header cannot be recovered byte by
// byte from response timing.
func (p *Proxy) hasSecret(req *http.Request) bool {
	given := req.Header.Get(SecretHeader)
	if p.secret == "" || given == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(given), []byte(p.secret)) == 1
}

// requireSecret writes a 403 and returns false when req does not carry the
// per-install secret.
func (p *Proxy) requireSecret(wr http.ResponseWriter, req *http.Request) bool {
	if p.hasSecret(req) {
		return true
	}
	http.Error(wr, "missing or invalid extension secret", http.StatusForbidden)
	return false
}

// isExtensionOrigin reports whether origin is one the extension UI can be
// served from. Docker Desktop serves extension UIs from a loopback origin
// with a port chosen at runtime, so only loopback hosts are accepted; there is
// deliberately no wildcard.
func isExtensionOrigin(origin string) bool {
	if origin == "" {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

// isLoopbackHost reports whether hostport names the local machine. The proxy
// is published on 127.0.0.1 only, so any other Host means the request came
// through a rebound DNS name and is refused.
func isLoopbackHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// isBrowserNavigation reports whether req is a top-level browser navigation.
// Browsers send Sec-Fetch-Mode: navigate for those and never for fetch/XHR,
// which is what stops another site from overwriting the token with a
// cross-origin GET. Non-browser clients send no Sec-Fetch-Mode and are
// accepted because the listener is loopback-only.
func isBrowserNavigation(req *http.Request) bool {
	if origin := req.Header.Get("Origin"); origin != "" && !isExtensionOrigin(origin) {
		return false
	}
	mode := req.Header.Get("Sec-Fetch-Mode")
	return mode == "" || mode == "navigate"
}

// setCORS echoes the request origin back only when it belongs to the extension
// UI, and reports whether it did. No wildcard origin is ever written.
func setCORS(wr http.ResponseWriter, req *http.Request) bool {
	origin := req.Header.Get("Origin")
	if !isExtensionOrigin(origin) {
		return false
	}
	h := wr.Header()
	h.Set("Access-Control-Allow-Origin", origin)
	h.Add("Vary", "Origin")
	return true
}

// handleOptions answers the CORS preflight locally: a preflight must never be
// forwarded to the Meshery server.
func handleOptions(wr http.ResponseWriter, req *http.Request) {
	if !setCORS(wr, req) {
		http.Error(wr, "origin not allowed", http.StatusForbidden)
		return
	}
	h := wr.Header()
	h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
	h.Set("Access-Control-Allow-Headers", "Accept, Accept-Language, Content-Type, "+SecretHeader)
	h.Set("Access-Control-Max-Age", "600")
	wr.WriteHeader(http.StatusNoContent)
}

func delCORSHeaders(header http.Header) {
	for k := range header {
		if strings.HasPrefix(http.CanonicalHeaderKey(k), "Access-Control-") {
			header.Del(k)
		}
	}
}

func copyHeader(dst, src http.Header) {
	for k, vv := range src {
		for _, v := range vv {
			dst.Add(k, v)
		}
	}
}

func delHopHeaders(header http.Header) {
	for _, h := range hopHeaders {
		header.Del(h)
	}
}

func appendHostToXForwardHeader(header http.Header, host string) {
	// If we aren't the first proxy retain prior
	// X-Forwarded-For information as a coma+space
	// separated list and fold multiple headers into one.
	if prior, ok := header["X-Forwarded-For"]; ok {
		host = strings.Join(prior, ", ") + ", " + host
	}
	header.Set("X-Forwarded-For", host)
}

// redactURL returns u as a string with the token query parameter masked, so
// the auth token used by /token/store never ends up in the logs. A query that
// does not parse cleanly is dropped entirely: url.Query silently skips
// malformed pairs, so a token inside one would otherwise be logged as is.
func redactURL(u *url.URL) string {
	redacted := *u
	q, err := url.ParseQuery(u.RawQuery)
	switch {
	case err != nil:
		redacted.RawQuery = "REDACTED"
	case q.Has("token"):
		q.Set("token", "REDACTED")
		redacted.RawQuery = q.Encode()
	}
	return redacted.String()
}

func handleWsMessage(conn *websocket.Conn) {
	for {
		// read in a message
		messageType, p, err := conn.ReadMessage()
		if err != nil {
			log.Println(err)
			return
		}
		// print out that message for clarity
		fmt.Println(string(p))
		if err := conn.WriteMessage(messageType, p); err != nil {
			log.Println(err)
			return
		}

	}
}

func (p *Proxy) ServeHTTP(wr http.ResponseWriter, req *http.Request) {
	log.Println(req.RemoteAddr, " ", req.Method, " ", redactURL(req.URL))

	wr.Header().Set("Cache-Control", "no-store")

	// The service is published on 127.0.0.1 only. A Host that is not
	// loopback means the request arrived through a rebound DNS name.
	if !isLoopbackHost(req.Host) {
		http.Error(wr, "unexpected host", http.StatusForbidden)
		return
	}

	if req.Method == http.MethodOptions {
		handleOptions(wr, req)
		return
	}
	setCORS(wr, req)

	switch req.URL.Path {
	case "/secret":
		p.handleSecret(wr, req)
	case "/token":
		p.handleToken(wr, req)
	case "/token/store":
		p.handleTokenStore(wr, req)
	case "/ws":
		if !p.requireSecret(wr, req) {
			return
		}
		p.handleWS(wr, req)
	case "/token/launch":
		if !p.requireSecret(wr, req) {
			return
		}
		p.handleLaunchTicket(wr, req)
	default:
		if strings.HasPrefix(req.URL.Path, "/token/launch/") {
			p.handleLaunch(wr, req)
			return
		}
		if !p.requireSecret(wr, req) {
			return
		}
		p.proxy(wr, req)
	}
}

// handleSecret hands the per-install secret to the extension UI. ServeHTTP
// already refused a non-loopback Host, so only a caller on this machine can
// reach it, and CORS keeps other web origins from reading the response.
func (p *Proxy) handleSecret(wr http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet {
		wr.Header().Set("Allow", http.MethodGet)
		http.Error(wr, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if origin := req.Header.Get("Origin"); origin != "" && !isExtensionOrigin(origin) {
		http.Error(wr, "origin not allowed", http.StatusForbidden)
		return
	}
	wr.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprint(wr, p.secret)
}

// handleToken reports only whether a token is stored. It never returns the
// token itself.
func (p *Proxy) handleToken(wr http.ResponseWriter, req *http.Request) {
	switch req.Method {
	case http.MethodGet:
		wr.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(wr).Encode(map[string]bool{"stored": p.getToken() != ""}); err != nil {
			log.Println(err)
		}
	case http.MethodDelete:
		if !p.requireSecret(wr, req) {
			return
		}
		p.setToken("")
		log.Println("Deleted the existing token")
		wr.WriteHeader(http.StatusNoContent)
	default:
		wr.Header().Set("Allow", "GET, DELETE")
		http.Error(wr, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleTokenStore stores a token. GET keeps the browser login flow working:
// the provider redirects the browser to this route and a top-level navigation
// cannot carry a custom header. That flow is only accepted as a navigation
// from a loopback Host, and the page never shows the token. Programmatic
// writes (GET with the secret, or POST) require the secret.
func (p *Proxy) handleTokenStore(wr http.ResponseWriter, req *http.Request) {
	switch req.Method {
	case http.MethodGet:
		if !p.hasSecret(req) && !isBrowserNavigation(req) {
			http.Error(wr, "missing or invalid extension secret", http.StatusForbidden)
			return
		}
		if token := req.URL.Query().Get("token"); token != "" {
			p.setToken(token)
			log.Println("Stored a new auth token")
		}
		if p.getToken() == "" {
			wr.WriteHeader(http.StatusUnauthorized)
			return
		}
		wr.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(wr, authSuccessPage)
	case http.MethodPost:
		if !p.requireSecret(wr, req) {
			return
		}
		token := req.URL.Query().Get("token")
		if token == "" {
			token = req.FormValue("token")
		}
		if token != "" {
			p.setToken(token)
			log.Println("Stored a new auth token")
		}
		wr.WriteHeader(http.StatusNoContent)
	default:
		wr.Header().Set("Allow", "GET, POST")
		http.Error(wr, "method not allowed", http.StatusMethodNotAllowed)
	}
}

const authSuccessPage = `<html>

<head>
  <title>Meshery | Docker Desktop</title>
</head>

<body>
  <script type="text/javascript">
    window.open('docker-desktop://dashboard/open', '_self')
  </script>
  <p>You have been authenticated successfully, you can safely close this window.</p>

</body>

</html>`

func (p *Proxy) handleWS(wr http.ResponseWriter, req *http.Request) {
	ws, err := upgrader.Upgrade(wr, req, nil)
	if err != nil {
		log.Println(err)
		return
	}

	// Each connection gets its own channel, and only the newest connection
	// receives auth notifications. Closing the previous channel stops that
	// connection's listener, so two connections never split notifications
	// between them.
	authWsChan := make(chan bool, 1)
	p.mu.Lock()
	if p.authWsChan != nil {
		close(p.authWsChan)
	}
	p.authWsChan = authWsChan
	// Queue the current state for the new connection. A login that
	// happened after the UI last read /token but before this channel was
	// installed would otherwise never reach it.
	if p.token != "" {
		authWsChan <- true
	}
	p.mu.Unlock()

	ws.SetCloseHandler(func(code int, text string) error {
		p.mu.Lock()
		if p.authWsChan == authWsChan {
			close(p.authWsChan)
			p.authWsChan = nil
		}
		p.mu.Unlock()
		err := ws.Close()
		if err != nil {
			return err
		}
		return nil
	})
	go handleWsMessage(ws)
	// Send the handshake before starting the listener: a gorilla websocket
	// allows only one concurrent writer, and the listener may already have
	// a queued auth state to write.
	err = ws.WriteMessage(1, []byte(InitiationSuccessful))
	log.Println("Sent message to ws client: ", InitiationSuccessful)
	if err != nil {
		log.Println(err)
	}
	go func() {
		for res := range authWsChan {
			log.Println("Got msg from authChan: ", res)
			if res == true {
				if werr := ws.WriteMessage(1, []byte(AuthenticatedMsg)); werr != nil {
					log.Println(werr)
				}
				log.Println("Sent message to ws client: ", AuthenticatedMsg)
			} else {
				if werr := ws.WriteMessage(1, []byte(UnauthenticatedMsg)); werr != nil {
					log.Println(werr)
				}
				log.Println("Sent message to ws client: ", UnauthenticatedMsg)
			}
		}
	}()
}

// handleLaunchTicket mints a single-use, short-lived ticket for launching
// Meshery. The ticket URL can be opened as a plain navigation, so the token
// never has to be handed to the extension UI or put in a page URL.
func (p *Proxy) handleLaunchTicket(wr http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet {
		wr.Header().Set("Allow", http.MethodGet)
		http.Error(wr, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if p.getToken() == "" {
		http.Error(wr, "no stored token", http.StatusUnauthorized)
		return
	}
	nonce, err := randomHex(16)
	if err != nil {
		http.Error(wr, "could not create launch ticket", http.StatusInternalServerError)
		return
	}

	now := time.Now()
	p.mu.Lock()
	if p.launches == nil {
		p.launches = make(map[string]launchTicket)
	}
	for k, v := range p.launches {
		if now.After(v.expires) {
			delete(p.launches, k)
		}
	}
	p.launches[nonce] = launchTicket{
		provider: req.URL.Query().Get("provider"),
		expires:  now.Add(launchTTL),
	}
	p.mu.Unlock()

	wr.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(wr).Encode(map[string]string{"url": "/token/launch/" + nonce}); err != nil {
		log.Println(err)
	}
}

// handleLaunch redeems a launch ticket and redirects the browser to the
// Meshery login callback. The ticket is deleted on first use.
func (p *Proxy) handleLaunch(wr http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodGet {
		wr.Header().Set("Allow", http.MethodGet)
		http.Error(wr, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	nonce := strings.TrimPrefix(req.URL.Path, "/token/launch/")
	p.mu.Lock()
	ticket, ok := p.launches[nonce]
	delete(p.launches, nonce)
	p.mu.Unlock()
	if !ok || time.Now().After(ticket.expires) {
		http.Error(wr, "invalid or expired launch ticket", http.StatusForbidden)
		return
	}
	token := p.getToken()
	if token == "" {
		http.Error(wr, "no stored token", http.StatusUnauthorized)
		return
	}
	target := MesheryServerURL + "/api/user/token?token=" + url.QueryEscape(token)
	if ticket.provider != "" {
		target += "&provider=" + url.QueryEscape(ticket.provider)
	}
	http.Redirect(wr, req, target, http.StatusFound)
}

func (p *Proxy) proxy(wr http.ResponseWriter, req *http.Request) {
	//http: Request.RequestURI can't be set in client requests.
	//http://golang.org/src/pkg/net/http/client.go
	req.RequestURI = ""
	req.URL.Scheme = "http"

	delHopHeaders(req.Header)

	req.URL.Host = MesheryServerHost

	if clientIP, _, err := net.SplitHostPort(req.RemoteAddr); err == nil {
		appendHostToXForwardHeader(req.Header, clientIP)
	}

	token := p.getToken()
	if token == "" {
		log.Println("Sending request without auth token")
	} else {
		log.Println("Setting token cookie to the request")
		req.AddCookie(&http.Cookie{
			Name:     "token",
			Value:    token,
			Path:     "/",
			HttpOnly: true,
		})
		req.AddCookie(&http.Cookie{
			Name:     "meshery-provider",
			Value:    "Meshery",
			Path:     "/",
			HttpOnly: true,
		})
		req.AddCookie(&http.Cookie{
			Name:     "cloud.meshery.io_ref",
			Value:    "/",
			Path:     "/",
			HttpOnly: true,
		})
	}
	log.Println("proxy: forwarding", req.Method, redactURL(req.URL))

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		http.Error(wr, "Server Error", http.StatusInternalServerError)
		// err is a *url.Error that embeds the full request URL, which can
		// carry a token query parameter, so log the redacted URL and only
		// the underlying cause.
		var uerr *url.Error
		if errors.As(err, &uerr) {
			err = uerr.Err
		}
		log.Println("proxy: backend request failed:", req.Method, redactURL(req.URL), err)
		return
	}
	defer resp.Body.Close()

	log.Println(req.RemoteAddr, " ", resp.Status)

	delHopHeaders(resp.Header)
	// The backend's CORS headers would otherwise be added next to ours and
	// reintroduce a wildcard origin.
	delCORSHeaders(resp.Header)

	copyHeader(wr.Header(), resp.Header)
	wr.WriteHeader(resp.StatusCode)
	io.Copy(wr, resp.Body)
}
