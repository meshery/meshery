package model_test

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meshery/meshery/server/internal/graphql/model"
	"github.com/meshery/meshkit/broker/nats"
	"github.com/meshery/meshkit/utils"
	mesherykube "github.com/meshery/meshkit/utils/kubernetes"
	"k8s.io/client-go/rest"
)

// fakeNATS accepts a NATS client connection and records the SUB and PUB
// subjects it sees. It is just enough of the protocol for nats.Connect to
// succeed and for the client to publish.
type fakeNATS struct {
	ln         net.Listener
	maxPayload int
	mu         sync.Mutex
	subs       []string
	pubs       []string
	openConns  atomic.Int32
}

func newFakeNATS(t *testing.T) *fakeNATS {
	t.Helper()
	return newFakeNATSWithMaxPayload(t, 1048576)
}

func newFakeNATSWithMaxPayload(t *testing.T, maxPayload int) *fakeNATS {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	f := &fakeNATS{ln: ln, maxPayload: maxPayload}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(conn)
		}
	}()

	return f
}

func (f *fakeNATS) addr() string { return f.ln.Addr().String() }

func (f *fakeNATS) serve(conn net.Conn) {
	isNatsClient := false
	defer func() {
		_ = conn.Close()
		if isNatsClient {
			f.openConns.Add(-1)
		}
	}()

	port := f.ln.Addr().(*net.TCPAddr).Port
	_, _ = fmt.Fprintf(conn, "INFO {\"server_id\":\"fake\",\"version\":\"2.10.0\",\"host\":\"127.0.0.1\",\"port\":%d,\"max_payload\":%d,\"proto\":1}\r\n", port, f.maxPayload)

	r := bufio.NewReader(conn)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}

		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}

		switch strings.ToUpper(fields[0]) {
		case "CONNECT":
			if !isNatsClient {
				isNatsClient = true
				f.openConns.Add(1)
			}
		case "PING":
			_, _ = conn.Write([]byte("PONG\r\n"))
		case "SUB":
			f.record(&f.subs, fields[1])
		case "PUB":
			size, _ := strconv.Atoi(fields[len(fields)-1])
			// payload plus the trailing CRLF
			if _, err := io.ReadFull(r, make([]byte, size+2)); err != nil {
				return
			}
			f.record(&f.pubs, fields[1])
		}
	}
}

func (f *fakeNATS) record(dst *[]string, subject string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	*dst = append(*dst, subject)
}

func (f *fakeNATS) seen() (subs, pubs []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.subs...), append([]string(nil), f.pubs...)
}

// fakeBrokerAPI serves the meshery-broker resource with both endpoints
// pointing at the fake NATS server.
func fakeBrokerAPI(t *testing.T, endpoint string) *httptest.Server {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/apis/meshery.io/v1alpha1/namespaces/meshery/brokers/meshery-broker" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"apiVersion":"meshery.io/v1alpha1","kind":"Broker","metadata":{"name":"meshery-broker","namespace":"meshery"},"status":{"endpoint":{"internal":%q,"external":%q}}}`, endpoint, endpoint)
	}))
	t.Cleanup(srv.Close)

	return srv
}

// SubscribeToBroker used to queue subscribe meshery.meshsync.core into a
// channel that was never created or read, so the first MeshSync message
// blocked that subscription forever. It must only connect and ask MeshSync
// to resync.
func TestSubscribeToBroker_RequestsResyncWithoutSubscribing(t *testing.T) {
	natsSrv := newFakeNATS(t)
	api := fakeBrokerAPI(t, natsSrv.addr())

	kubeClient := &mesherykube.Client{RestConfig: rest.Config{Host: api.URL}}
	brokerConn := &nats.Nats{}
	t.Cleanup(brokerConn.CloseConnection)

	endpoint, err := model.SubscribeToBroker(nil, kubeClient, brokerConn, model.NewK8sConnctionTracker())
	if err != nil {
		t.Fatalf("SubscribeToBroker returned error: %v", err)
	}
	if endpoint != natsSrv.addr() {
		t.Fatalf("endpoint = %q, want %q", endpoint, natsSrv.addr())
	}

	// Both frames come from one connection and the client writes them in
	// order, so a subscription queued before the publish has arrived here by
	// the time the publish is visible.
	deadline := time.Now().Add(5 * time.Second)
	var subs, pubs []string
	for time.Now().Before(deadline) {
		subs, pubs = natsSrv.seen()
		if len(pubs) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	if len(pubs) != 1 || pubs[0] != model.RequestSubject {
		t.Errorf("published subjects = %v, want [%s]", pubs, model.RequestSubject)
	}
	if len(subs) != 0 {
		t.Errorf("expected no subscriptions, got %v", subs)
	}
}

func waitForOpenConns(f *fakeNATS, want int32, timeout time.Duration) int32 {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if got := f.openConns.Load(); got == want {
			return got
		}
		time.Sleep(10 * time.Millisecond)
	}
	return f.openConns.Load()
}

// Reproduces Bug 1: concurrent SubscribeToBroker calls on a shared brokerConn
// race on conn.DeepCopyInto(brokerConn) and brokerConn.Publish.
func TestSubscribeToBroker_ConcurrentCallsNoDataRace(t *testing.T) {
	natsA := newFakeNATS(t)
	natsB := newFakeNATS(t)
	apiA := fakeBrokerAPI(t, natsA.addr())
	apiB := fakeBrokerAPI(t, natsB.addr())

	kubeA := &mesherykube.Client{RestConfig: rest.Config{Host: apiA.URL}}
	kubeB := &mesherykube.Client{RestConfig: rest.Config{Host: apiB.URL}}
	brokerConn := &nats.Nats{}
	t.Cleanup(brokerConn.CloseConnection)
	ct := model.NewK8sConnctionTracker()

	start := make(chan struct{})
	errCh := make(chan error, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		_, err := model.SubscribeToBroker(nil, kubeA, brokerConn, ct)
		errCh <- err
	}()
	go func() {
		defer wg.Done()
		<-start
		_, err := model.SubscribeToBroker(nil, kubeB, brokerConn, ct)
		errCh <- err
	}()

	close(start)
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			t.Fatalf("SubscribeToBroker failed: %v", err)
		}
	}
}

// Reproduces Bug 2: overwriting brokerConn via DeepCopyInto without closing the
// prior connection permanently leaks the previous NATS TCP connection.
func TestSubscribeToBroker_ClosesPreviousConnectionOnReplace(t *testing.T) {
	natsSrv := newFakeNATS(t)
	api := fakeBrokerAPI(t, natsSrv.addr())

	kubeClient := &mesherykube.Client{RestConfig: rest.Config{Host: api.URL}}
	brokerConn := &nats.Nats{}
	t.Cleanup(brokerConn.CloseConnection)
	ct := model.NewK8sConnctionTracker()

	if _, err := model.SubscribeToBroker(nil, kubeClient, brokerConn, ct); err != nil {
		t.Fatalf("first SubscribeToBroker failed: %v", err)
	}
	if got := waitForOpenConns(natsSrv, 1, 2*time.Second); got != 1 {
		t.Fatalf("after first connect: openConns = %d, want 1", got)
	}

	if _, err := model.SubscribeToBroker(nil, kubeClient, brokerConn, ct); err != nil {
		t.Fatalf("second SubscribeToBroker failed: %v", err)
	}
	if got := waitForOpenConns(natsSrv, 1, 2*time.Second); got != 1 {
		t.Errorf("after second connect: openConns = %d, want 1 (prior NATS connection leaked)", got)
	}
}

// Reproduces Bug 3: snapshotting ct.ListBrokerEndpoints() before dialing and
// calling ct.ResetEndpoints() in defer silently evicts a cluster registered
// concurrently while another cluster's broker lookup is in flight.
func TestSubscribeToBroker_ConcurrentMultiClusterPreservesTrackedEndpoints(t *testing.T) {
	natsA := newFakeNATS(t)
	natsB := newFakeNATS(t)
	apiA := fakeBrokerAPI(t, natsA.addr())

	bInFlight := make(chan struct{})
	releaseB := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseB) }) }
	apiB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/apis/meshery.io/v1alpha1/namespaces/meshery/brokers/meshery-broker" {
			http.NotFound(w, r)
			return
		}
		select {
		case <-bInFlight:
		default:
			close(bInFlight)
		}
		select {
		case <-releaseB:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"apiVersion":"meshery.io/v1alpha1","kind":"Broker","metadata":{"name":"meshery-broker","namespace":"meshery"},"status":{"endpoint":{"internal":%q,"external":%q}}}`, natsB.addr(), natsB.addr())
	}))
	t.Cleanup(apiB.Close)
	t.Cleanup(release)

	kubeA := &mesherykube.Client{RestConfig: rest.Config{Host: apiA.URL}}
	kubeB := &mesherykube.Client{RestConfig: rest.Config{Host: apiB.URL}}
	brokerConn := &nats.Nats{}
	t.Cleanup(brokerConn.CloseConnection)
	ct := model.NewK8sConnctionTracker()

	errCh := make(chan error, 1)
	bDone := make(chan struct{})
	go func() {
		defer close(bDone)
		epB, err := model.SubscribeToBroker(nil, kubeB, brokerConn, ct)
		if err == nil {
			ct.Set("ctx-B", epB)
		}
		errCh <- err
	}()
	t.Cleanup(func() {
		release()
		<-bDone
	})

	// Wait until B has passed the entry point and is waiting on K8s API lookup.
	<-bInFlight

	// Meanwhile A completes its SubscribeToBroker and registers ctx-A.
	epA, err := model.SubscribeToBroker(nil, kubeA, brokerConn, ct)
	if err != nil {
		t.Fatalf("SubscribeToBroker(A) failed: %v", err)
	}
	ct.Set("ctx-A", epA)

	// Now let B finish.
	release()
	if err := <-errCh; err != nil {
		t.Fatalf("SubscribeToBroker(B) failed: %v", err)
	}

	if got := ct.Get("ctx-A"); got != natsA.addr() {
		t.Errorf("ctx-A was evicted from K8sConnectionTracker: got %q, want %q", got, natsA.addr())
	}
	if got := ct.Get("ctx-B"); got != natsB.addr() {
		t.Errorf("ctx-B missing from K8sConnectionTracker: got %q, want %q", got, natsB.addr())
	}
}

// Reproduces Bug 4: SubscribeToBroker checks `if ct != nil` at entry but panics
// in its defer calling ct.ResetEndpoints when ct is nil.
func TestSubscribeToBroker_NilConnectionTrackerDoesNotPanic(t *testing.T) {
	natsSrv := newFakeNATS(t)
	api := fakeBrokerAPI(t, natsSrv.addr())

	kubeClient := &mesherykube.Client{RestConfig: rest.Config{Host: api.URL}}
	brokerConn := &nats.Nats{}
	t.Cleanup(brokerConn.CloseConnection)

	endpoint, err := model.SubscribeToBroker(nil, kubeClient, brokerConn, nil)
	if err != nil {
		t.Fatalf("SubscribeToBroker with nil tracker returned error: %v", err)
	}
	if endpoint != natsSrv.addr() {
		t.Fatalf("endpoint = %q, want %q", endpoint, natsSrv.addr())
	}
}

// Verifies that concurrent SubscribeToBrokerForContext calls for two clusters
// atomically register both contexts without evicting either and leave only one
// active NATS client connection open.
func TestSubscribeToBrokerForContext_ConcurrentMultiClusterAtomicRegistration(t *testing.T) {
	natsA := newFakeNATS(t)
	natsB := newFakeNATS(t)
	apiA := fakeBrokerAPI(t, natsA.addr())
	apiB := fakeBrokerAPI(t, natsB.addr())

	kubeA := &mesherykube.Client{RestConfig: rest.Config{Host: apiA.URL}}
	kubeB := &mesherykube.Client{RestConfig: rest.Config{Host: apiB.URL}}
	brokerConn := &nats.Nats{}
	t.Cleanup(brokerConn.CloseConnection)
	ct := model.NewK8sConnctionTracker()

	start := make(chan struct{})
	errCh := make(chan error, 2)
	go func() {
		<-start
		_, err := model.SubscribeToBrokerForContext(nil, kubeA, brokerConn, ct, "ctx-A")
		errCh <- err
	}()
	go func() {
		<-start
		_, err := model.SubscribeToBrokerForContext(nil, kubeB, brokerConn, ct, "ctx-B")
		errCh <- err
	}()

	close(start)
	var firstErr error
	for i := 0; i < 2; i++ {
		if err := <-errCh; err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if firstErr != nil {
		t.Fatalf("SubscribeToBrokerForContext failed: %v", firstErr)
	}

	if got := ct.Get("ctx-A"); got != natsA.addr() {
		t.Errorf("ctx-A = %q, want %q", got, natsA.addr())
	}
	if got := ct.Get("ctx-B"); got != natsB.addr() {
		t.Errorf("ctx-B = %q, want %q", got, natsB.addr())
	}

	// Wait briefly for the replaced NATS connection to finish closing.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if natsA.openConns.Load()+natsB.openConns.Load() == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if total := natsA.openConns.Load() + natsB.openConns.Load(); total != 1 {
		t.Errorf("total live NATS client connections = %d, want 1", total)
	}
}

func TestSubscribeToBrokerForContext_DoesNotTrackContextOnPublishError(t *testing.T) {
	natsSrv := newFakeNATSWithMaxPayload(t, 1)
	api := fakeBrokerAPI(t, natsSrv.addr())

	kubeClient := &mesherykube.Client{RestConfig: rest.Config{Host: api.URL}}
	brokerConn := &nats.Nats{}
	t.Cleanup(brokerConn.CloseConnection)
	ct := model.NewK8sConnctionTracker()

	_, err := model.SubscribeToBrokerForContext(nil, kubeClient, brokerConn, ct, "ctx-publish-fail")
	if err == nil {
		t.Fatal("expected publish error when broker rejects payload exceeding max_payload, got nil")
	}
	if got := ct.Get("ctx-publish-fail"); got != "" {
		t.Errorf("ctx-publish-fail tracked despite publish error: got %q, want empty", got)
	}
}

func fakeBrokerAPIWithEndpoints(t *testing.T, internal, external string) *httptest.Server {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/apis/meshery.io/v1alpha1/namespaces/meshery/brokers/meshery-broker" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"apiVersion":"meshery.io/v1alpha1","kind":"Broker","metadata":{"name":"meshery-broker","namespace":"meshery"},"status":{"endpoint":{"internal":%q,"external":%q}}}`, internal, external)
	}))
	t.Cleanup(srv.Close)

	return srv
}

func TestSubscribeToBrokerForContext_EmptyOrMalformedExternalEndpointDoesNotPanic(t *testing.T) {
	natsSrv := newFakeNATS(t)
	_, portStr, err := net.SplitHostPort(natsSrv.addr())
	if err != nil {
		t.Fatalf("split nats addr: %v", err)
	}
	natsPortInt, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatalf("parse nats port: %v", err)
	}
	natsPort := int32(natsPortInt)
	otherPortInt := natsPortInt + 1
	if otherPortInt > 65535 {
		otherPortInt = natsPortInt - 1
	}
	otherPort := int32(otherPortInt)
	otherPortStr := strconv.Itoa(otherPortInt)

	type probedHostPort struct {
		address string
		port    int32
	}
	var checked []probedHostPort
	t.Cleanup(model.SetBrokerPollIntervalForTest(time.Millisecond))
	t.Cleanup(model.SetTCPCheckForTest(func(hp *utils.HostPort, _ *utils.MockOptions) bool {
		checked = append(checked, probedHostPort{address: hp.Address, port: hp.Port})
		return hp.Address == "127.0.0.1" && hp.Port == natsPort
	}))

	// Malformed External endpoints must not panic and must fall back using Internal's port.
	for _, external := range []string{"", "malformed-no-port", "host:", "host:notaport", "host:99999"} {
		t.Run(fmt.Sprintf("external=%q", external), func(t *testing.T) {
			checked = nil
			api := fakeBrokerAPIWithEndpoints(t, "[::1]:"+portStr, external)
			kubeClient := &mesherykube.Client{RestConfig: rest.Config{Host: api.URL}}
			brokerConn := &nats.Nats{}
			t.Cleanup(brokerConn.CloseConnection)

			endpoint, err := model.SubscribeToBrokerForContext(nil, kubeClient, brokerConn, model.NewK8sConnctionTracker(), "ctx-bad-external")
			if err != nil {
				t.Fatalf("SubscribeToBrokerForContext returned error: %v", err)
			}
			if endpoint != natsSrv.addr() {
				t.Errorf("endpoint = %q, want %q", endpoint, natsSrv.addr())
			}
			wantChecked := []probedHostPort{
				{address: "::1", port: natsPort},
				{address: "host.docker.internal", port: natsPort},
				{address: "127.0.0.1", port: natsPort},
			}
			if fmt.Sprint(checked) != fmt.Sprint(wantChecked) {
				t.Errorf("checked = %v, want %v", checked, wantChecked)
			}
		})
	}

	// Valid but unreachable External on a different port must pass External's port to Docker/RestConfig fallback.
	t.Run("unreachable external uses external port for fallback", func(t *testing.T) {
		checked = nil
		api := fakeBrokerAPIWithEndpoints(t, "[::1]:"+otherPortStr, "127.0.0.2:"+portStr)
		kubeClient := &mesherykube.Client{RestConfig: rest.Config{Host: api.URL}}
		brokerConn := &nats.Nats{}
		t.Cleanup(brokerConn.CloseConnection)

		endpoint, err := model.SubscribeToBrokerForContext(nil, kubeClient, brokerConn, model.NewK8sConnctionTracker(), "ctx-unreachable-external")
		if err != nil {
			t.Fatalf("SubscribeToBrokerForContext returned error: %v", err)
		}
		if endpoint != natsSrv.addr() {
			t.Errorf("endpoint = %q, want %q", endpoint, natsSrv.addr())
		}
		wantChecked := []probedHostPort{
			{address: "::1", port: otherPort},
			{address: "127.0.0.2", port: natsPort},
			{address: "host.docker.internal", port: natsPort},
			{address: "127.0.0.1", port: natsPort},
		}
		if fmt.Sprint(checked) != fmt.Sprint(wantChecked) {
			t.Errorf("checked = %v, want %v", checked, wantChecked)
		}
	})

	// Valid reachable External on a different port must select External directly without Docker fallback.
	t.Run("valid external fallback", func(t *testing.T) {
		checked = nil
		api := fakeBrokerAPIWithEndpoints(t, "[::1]:"+otherPortStr, natsSrv.addr())
		kubeClient := &mesherykube.Client{RestConfig: rest.Config{Host: api.URL}}
		brokerConn := &nats.Nats{}
		t.Cleanup(brokerConn.CloseConnection)

		endpoint, err := model.SubscribeToBrokerForContext(nil, kubeClient, brokerConn, model.NewK8sConnctionTracker(), "ctx-valid-external")
		if err != nil {
			t.Fatalf("SubscribeToBrokerForContext returned error: %v", err)
		}
		if endpoint != natsSrv.addr() {
			t.Errorf("endpoint = %q, want %q", endpoint, natsSrv.addr())
		}
		wantChecked := []probedHostPort{
			{address: "::1", port: otherPort},
			{address: "127.0.0.1", port: natsPort},
		}
		if fmt.Sprint(checked) != fmt.Sprint(wantChecked) {
			t.Errorf("checked = %v, want %v", checked, wantChecked)
		}
	})

	// Malformed Internal must still fall back to a valid reachable External endpoint.
	for _, internal := range []string{"127.0.0.1:notaport", "127.0.0.1:99999"} {
		t.Run(fmt.Sprintf("internal=%q_valid_external", internal), func(t *testing.T) {
			checked = nil
			api := fakeBrokerAPIWithEndpoints(t, internal, natsSrv.addr())
			kubeClient := &mesherykube.Client{RestConfig: rest.Config{Host: api.URL}}
			brokerConn := &nats.Nats{}
			t.Cleanup(brokerConn.CloseConnection)

			endpoint, err := model.SubscribeToBrokerForContext(nil, kubeClient, brokerConn, model.NewK8sConnctionTracker(), "ctx-bad-internal")
			if err != nil {
				t.Fatalf("SubscribeToBrokerForContext returned error: %v", err)
			}
			if endpoint != natsSrv.addr() {
				t.Errorf("endpoint = %q, want %q", endpoint, natsSrv.addr())
			}
			wantChecked := []probedHostPort{
				{address: "127.0.0.1", port: natsPort},
			}
			if fmt.Sprint(checked) != fmt.Sprint(wantChecked) {
				t.Errorf("checked = %v, want %v", checked, wantChecked)
			}
		})
	}
}

func TestSubscribeToBrokerForContext_IPv6ProductionProbe(t *testing.T) {
	ln, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("IPv6 loopback unavailable: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			port := ln.Addr().(*net.TCPAddr).Port
			_, _ = fmt.Fprintf(conn, "INFO {\"server_id\":\"fake6\",\"version\":\"2.10.0\",\"host\":\"::1\",\"port\":%d,\"max_payload\":1048576,\"proto\":1}\r\n", port)
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				r := bufio.NewReader(c)
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					if strings.HasPrefix(line, "PING") {
						_, _ = io.WriteString(c, "PONG\r\n")
					}
				}
			}(conn)
		}
	}()

	ipv6Addr := ln.Addr().String()
	api := fakeBrokerAPIWithEndpoints(t, "127.0.0.1:notaport", ipv6Addr)
	kubeClient := &mesherykube.Client{RestConfig: rest.Config{Host: api.URL}}
	brokerConn := &nats.Nats{}
	t.Cleanup(brokerConn.CloseConnection)

	origProbe := model.CurrentTCPCheckForTest()
	probedIPv6 := false
	probeSucceeded := false
	t.Cleanup(model.SetTCPCheckForTest(func(hp *utils.HostPort, mock *utils.MockOptions) bool {
		ok := origProbe(hp, mock)
		if hp != nil && hp.Address == "::1" {
			probedIPv6 = true
			probeSucceeded = ok
		}
		return ok
	}))

	endpoint, err := model.SubscribeToBrokerForContext(nil, kubeClient, brokerConn, model.NewK8sConnctionTracker(), "ctx-ipv6")
	if err != nil {
		t.Fatalf("SubscribeToBrokerForContext IPv6 returned error: %v", err)
	}
	if !probedIPv6 || !probeSucceeded {
		t.Fatalf("expected production IPv6 tcpCheck to probe ::1 and succeed (probed=%v, ok=%v)", probedIPv6, probeSucceeded)
	}
	if endpoint != ipv6Addr {
		t.Errorf("endpoint = %q, want %q", endpoint, ipv6Addr)
	}
}

func TestTCPCheck_IPv6ClosedListenerReturnsFalse(t *testing.T) {
	ln, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("IPv6 loopback unavailable: %v", err)
	}
	addr := ln.Addr().String()
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		_ = ln.Close()
		t.Fatalf("net.SplitHostPort(%q) failed: %v", addr, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		_ = ln.Close()
		t.Fatalf("strconv.Atoi(%q) failed: %v", portStr, err)
	}
	_ = ln.Close()

	if model.CurrentTCPCheckForTest()(&utils.HostPort{Address: host, Port: int32(port)}, nil) {
		t.Errorf("expected production tcpCheck to return false for closed IPv6 listener %s", addr)
	}
}

func TestTCPCheck_IPv4HostnameNilAndMock(t *testing.T) {
	probe := model.CurrentTCPCheckForTest()

	if probe(nil, nil) {
		t.Errorf("expected probe(nil, nil) to return false")
	}

	if !probe(&utils.HostPort{Address: "127.0.0.1", Port: 4222}, &utils.MockOptions{DesiredEndpoint: "127.0.0.1:4222"}) {
		t.Errorf("expected mock probe to return true on matching DesiredEndpoint")
	}
	if probe(&utils.HostPort{Address: "127.0.0.1", Port: 4222}, &utils.MockOptions{DesiredEndpoint: "127.0.0.1:9999"}) {
		t.Errorf("expected mock probe to return false on mismatched DesiredEndpoint")
	}

	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen tcp4 failed: %v", err)
	}
	port := int32(ln.Addr().(*net.TCPAddr).Port)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()

	if !probe(&utils.HostPort{Address: "127.0.0.1", Port: port}, nil) {
		_ = ln.Close()
		<-done
		t.Fatalf("expected IPv4 non-mock probe to return true for open listener 127.0.0.1:%d", port)
	}
	if !probe(&utils.HostPort{Address: "localhost", Port: port}, nil) {
		_ = ln.Close()
		<-done
		t.Fatalf("expected hostname non-mock probe to return true for localhost:%d", port)
	}

	_ = ln.Close()
	<-done

	if probe(&utils.HostPort{Address: "127.0.0.1", Port: port}, nil) {
		t.Errorf("expected IPv4 non-mock probe to return false for closed listener 127.0.0.1:%d", port)
	}
}

func TestTCPCheck_ClosesAcceptedConnection(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen tcp4 failed: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	accepted := make(chan net.Conn, 1)
	acceptErr := make(chan error, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			acceptErr <- err
			return
		}
		accepted <- c
	}()

	port := int32(ln.Addr().(*net.TCPAddr).Port)
	if !model.CurrentTCPCheckForTest()(&utils.HostPort{Address: "127.0.0.1", Port: port}, nil) {
		t.Fatalf("expected production tcpCheck to return true for open listener 127.0.0.1:%d", port)
	}

	var serverConn net.Conn
	select {
	case serverConn = <-accepted:
		t.Cleanup(func() { _ = serverConn.Close() })
	case err := <-acceptErr:
		t.Fatalf("Accept failed: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for probe connection")
	}

	if err := serverConn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatalf("SetReadDeadline failed: %v", err)
	}
	var buf [1]byte
	if _, err := serverConn.Read(buf[:]); err != io.EOF {
		t.Fatalf("expected peer closure (io.EOF) after tcpCheck returned, got %v", err)
	}
}
