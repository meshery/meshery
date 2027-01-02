package proxy

import (
	"errors"
	"flag"
	"fmt"

	// "fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

var (
	MesheryServerHost = "host.docker.internal:9081"
	TestingServer     = "localhost:9081"
)

// upgrader is shared by every /ws request, so it is configured once here
// rather than per request, which would race when two clients connect at once.
var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	CheckOrigin:     func(r *http.Request) bool { return true },
}

// wsWriteTimeout bounds a single websocket write. A client that stays
// connected but stops reading would otherwise block the write forever while
// it holds writeMu, and with it every other writer on that connection.
var wsWriteTimeout = 10 * time.Second

const AuthenticatedMsg = "Authenticated"
const UnauthenticatedMsg = "Unauthenticated"
const InitiationSuccessful = "Initiated ws connection"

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

func enableCors(w *http.ResponseWriter) {
	(*w).Header().Set("Access-Control-Allow-Origin", "*")
	(*w).Header().Set("Access-Control-Allow-Headers", "Accept, Accept-Language,Content-Type, Access-Control-Request-Method")
	(*w).Header().Set("Access-Control-Allow-Methods", "POST, GET, OPTIONS, PUT, DELETE")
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

type Proxy struct {
	// mu guards token and authWsChan, which are shared by concurrent requests.
	mu         sync.Mutex
	token      string
	authWsChan chan bool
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

// redactURL returns u as a string with the token query parameter masked, so
// the auth token used by /token/store never ends up in the logs. A query that
// does not parse cleanly is dropped entirely: url.Query silently skips
// malformed pairs, so a token inside one would otherwise be logged as is.
//
// Anything after a '#' is masked too. A request never carries a fragment, but
// a client can still send a raw '#', and url.ParseRequestURI leaves it (and
// whatever follows) inside the path or the query rather than in Fragment.
func redactURL(u *url.URL) string {
	redacted := *u
	fragment := false
	if i := strings.IndexByte(redacted.Path, '#'); i >= 0 {
		redacted.Path, redacted.RawPath = redacted.Path[:i], ""
		fragment = true
	}
	if i := strings.IndexByte(redacted.RawQuery, '#'); i >= 0 {
		redacted.RawQuery = redacted.RawQuery[:i]
		fragment = true
	}
	if redacted.Fragment != "" || redacted.RawFragment != "" {
		redacted.Fragment, redacted.RawFragment = "", ""
		fragment = true
	}
	q, err := url.ParseQuery(redacted.RawQuery)
	switch {
	case err != nil:
		redacted.RawQuery = "REDACTED"
	case q.Has("token"):
		q.Set("token", "REDACTED")
		redacted.RawQuery = q.Encode()
	}
	if fragment {
		return redacted.String() + "#REDACTED"
	}
	return redacted.String()
}

// wsConn serializes writes to a websocket. Gorilla allows only one concurrent
// writer and panics otherwise, and three goroutines write to each connection:
// the handshake, the auth-state listener, and the echo loop.
type wsConn struct {
	*websocket.Conn
	writeMu sync.Mutex
}

func (c *wsConn) WriteMessage(messageType int, data []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if err := c.Conn.SetWriteDeadline(time.Now().Add(wsWriteTimeout)); err != nil {
		return err
	}
	return c.Conn.WriteMessage(messageType, data)
}

// urlQuery matches the query or fragment of a URL quoted in a string, such as
// an error message. A fragment is masked too, since a redirect can carry a
// token there (#token=...). Go quotes URLs in errors with %q, so the query runs until an
// unescaped double quote; escaped characters, apostrophes and spaces inside
// it are all consumed. Outside a quoted string it runs to the end, which only
// redacts more.
var urlQuery = regexp.MustCompile(`([?#])(?:\\.|[^"\\])*`)

// redactTokens masks the whole query and fragment of every URL quoted in s. It does not
// look for a "token" name, because a name can be percent-encoded (%74oken)
// and still be decoded by the receiver.
func redactTokens(s string) string {
	return urlQuery.ReplaceAllString(s, "${1}REDACTED")
}

// handleWsMessage echoes client messages until the connection fails, then
// calls onExit. ReadMessage is what notices a dead connection - a close frame,
// a reset, or EOF - so this is where the connection's cleanup starts.
func handleWsMessage(conn *wsConn, onExit func()) {
	defer onExit()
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

	client := &http.Client{}

	enableCors(&wr)

	switch req.URL.Path {
	case "/ws":
		upgraded, err := upgrader.Upgrade(wr, req, nil)
		if err != nil {
			log.Println(err)
			return
		}
		ws := &wsConn{Conn: upgraded}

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
		// Queue the current state for the new connection. A login or logout
		// that happened after the UI last read /token but before this channel
		// was installed would otherwise never reach it.
		authWsChan <- p.token != ""
		p.mu.Unlock()

		// detach stops this connection's auth listener by closing its channel,
		// unless a newer connection has already replaced (and closed) it.
		detach := func() {
			p.mu.Lock()
			if p.authWsChan == authWsChan {
				close(p.authWsChan)
				p.authWsChan = nil
			}
			p.mu.Unlock()
		}

		ws.SetCloseHandler(func(code int, text string) error {
			detach()
			return ws.Close()
		})
		// When the read loop ends the connection is gone, with or without a
		// close frame, so detach then too; otherwise the listener would keep
		// running and log a failed write on every auth change.
		go handleWsMessage(ws, func() {
			detach()
			_ = ws.Close()
		})
		// Send the handshake before starting the listener, so the client sees
		// it before the queued auth state.
		err = ws.WriteMessage(1, []byte(InitiationSuccessful))
		if err != nil {
			log.Println(err)
		} else {
			log.Println("Sent message to ws client: ", InitiationSuccessful)
		}
		go func() {
			for res := range authWsChan {
				log.Println("Got msg from authChan: ", res)
				msg := UnauthenticatedMsg
				if res {
					msg = AuthenticatedMsg
				}
				if werr := ws.WriteMessage(1, []byte(msg)); werr != nil {
					// The connection is broken. Closing it ends the read loop,
					// which detaches this channel and ends this loop.
					log.Println(werr)
					_ = ws.Close()
					continue
				}
				log.Println("Sent message to ws client: ", msg)
			}
		}()

	case "/token/store":
		if req.Method == http.MethodGet {
			values := req.URL.Query()
			var token string
			if values["token"] != nil {
				token = values["token"][0]
			}
			if token != "" {
				p.setToken(token)
				log.Println("Stored a new auth token")
			}
			if p.getToken() == "" {
				wr.WriteHeader(http.StatusUnauthorized)
				return
			} else {
				wr.Header().Set("Content-Type", "text/html; charset=utf-8")
				htmlTemplate := `<html>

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
				fmt.Fprint(wr, htmlTemplate)
				// http.ServeFile(wr, req, "../assets/auth.html")
				return
			}
		}

	case "/token":
		if req.Method == http.MethodGet {
			if token := p.getToken(); token != "" {
				fmt.Fprint(wr, token)
			} else {
				fmt.Fprint(wr, "null")
			}
			return
		}
		if req.Method == http.MethodDelete {
			p.setToken("")
			log.Println("Deleted the existing token")
			wr.Write([]byte(""))
			return
		}

	default:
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
			// The underlying error can still quote a URL, for example a
			// malformed redirect Location, so mask tokens in its text as well.
			log.Println("proxy: backend request failed:", req.Method, redactURL(req.URL), redactTokens(err.Error()))
			return
		}
		defer resp.Body.Close()

		log.Println(req.RemoteAddr, " ", resp.Status)

		delHopHeaders(resp.Header)

		copyHeader(wr.Header(), resp.Header)
		wr.WriteHeader(resp.StatusCode)
		io.Copy(wr, resp.Body)
	}
}

func main() {
	var addr = flag.String("addr", "127.0.0.1:8080", "The addr of the application.")
	flag.Parse()

	handler := &Proxy{}

	log.Println("Starting proxy server on", *addr)
	if err := http.ListenAndServe(*addr, handler); err != nil {
		log.Fatal("ListenAndServe:", err)
	}
}
