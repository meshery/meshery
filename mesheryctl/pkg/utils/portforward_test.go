package utils

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	meshkitkube "github.com/meshery/meshkit/utils/kubernetes"
	log "github.com/sirupsen/logrus"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/httpstream"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

type stubDialer struct{}

func (stubDialer) Dial(...string) (httpstream.Connection, string, error) {
	return stubConnection{make(chan bool)}, "portforward.k8s.io", nil
}

type stubConnection struct{ closed chan bool }

func (c stubConnection) CreateStream(http.Header) (httpstream.Stream, error) {
	return nil, fmt.Errorf("unexpected stream")
}
func (c stubConnection) Close() error                       { return nil }
func (c stubConnection) CloseChan() <-chan bool             { return c.closed }
func (c stubConnection) SetIdleTimeout(time.Duration)       {}
func (c stubConnection) RemoveStreams(...httpstream.Stream) {}

func TestPortForwardListeners(t *testing.T) {
	newForward := func(port int) *PortForward {
		return &PortForward{host: "localhost", namespace: "meshery", podName: "meshery-test", localPort: port, remotePort: 8080, stopCh: make(chan struct{}), readyCh: make(chan struct{}), dialer: stubDialer{}}
	}
	t.Run("occupied port", func(t *testing.T) {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ln.Close() }()
		forward := newForward(ln.Addr().(*net.TCPAddr).Port)
		forward.host = "127.0.0.1"
		if err := forward.Init(); !IsPortBusyError(err) {
			forward.Stop()
			t.Fatalf("Init() error = %v, want busy port", err)
		}
	})
	t.Run("ephemeral port", func(t *testing.T) {
		forward := newForward(0)
		if err := forward.Init(); err != nil {
			t.Fatal(err)
		}
		defer forward.Stop()
		if forward.LocalPort() == 0 {
			t.Fatal("Init did not resolve ephemeral port")
		}
		if got, want := forward.URLFor(""), fmt.Sprintf("http://localhost:%d", forward.LocalPort()); got != want {
			t.Fatalf("URLFor = %q, want %q", got, want)
		}
	})
}

func TestIsPortBusyError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil"},
		{name: "unix address in use", err: errors.New("bind: address already in use"), want: true},
		{name: "windows address in use", err: errors.New("Only one usage of each socket address is normally permitted"), want: true},
		{name: "client-go listener detail", err: errors.New("unable to listen on any of the requested ports: [{9081 8080}]: Unable to listen on port 9081: Listeners failed to create with the following errors: [unable to create listener: Error listen tcp4 127.0.0.1:9081: bind: address already in use] for meshery/meshery-abc"), want: true},
		{name: "generic listener failure", err: errors.New("unable to listen on any of the requested ports: [{9081 8080}]"), want: false},
		{name: "permission denied", err: errors.New("unable to create listener: Error listen tcp4 127.0.0.1:9081: bind: permission denied")},
		{name: "connection refused", err: errors.New("connection refused")},
		{name: "no running pods", err: errors.New("no running pods found for meshery")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsPortBusyError(tt.err); got != tt.want {
				t.Fatalf("IsPortBusyError(%v) = %t, want %t", tt.err, got, tt.want)
			}
		})
	}
}

func TestPortForwardAddressAndURL(t *testing.T) {
	tests := []struct {
		name     string
		host     string
		port     int
		path     string
		wantAddr string
		wantURL  string
	}{
		{
			name:     "localhost without path",
			host:     "localhost",
			port:     9081,
			path:     "",
			wantAddr: "localhost:9081",
			wantURL:  "http://localhost:9081",
		},
		{
			name:     "ipv4 with path",
			host:     "127.0.0.1",
			port:     9081,
			path:     "/api/system/version",
			wantAddr: "127.0.0.1:9081",
			wantURL:  "http://127.0.0.1:9081/api/system/version",
		},
		{
			name:     "unbracketed ipv6 loopback",
			host:     "::1",
			port:     9081,
			path:     "",
			wantAddr: "[::1]:9081",
			wantURL:  "http://[::1]:9081",
		},
		{
			name:     "unbracketed ipv6 with path",
			host:     "fd00::1",
			port:     9081,
			path:     "/api/system/version",
			wantAddr: "[fd00::1]:9081",
			wantURL:  "http://[fd00::1]:9081/api/system/version",
		},
		{
			name:     "pre-bracketed ipv6",
			host:     "[::1]",
			port:     9081,
			path:     "/healthz",
			wantAddr: "[::1]:9081",
			wantURL:  "http://[::1]:9081/healthz",
		},
		{
			name:     "ipv6 with surrounding whitespace",
			host:     " ::1 ",
			port:     8080,
			path:     "",
			wantAddr: "[::1]:8080",
			wantURL:  "http://[::1]:8080",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pf := &PortForward{host: tt.host, localPort: tt.port}

			gotAddr := pf.AddressAndPort()
			if gotAddr != tt.wantAddr {
				t.Fatalf("AddressAndPort() = %q, want %q", gotAddr, tt.wantAddr)
			}

			gotURL := pf.URLFor(tt.path)
			if gotURL != tt.wantURL {
				t.Fatalf("URLFor(%q) = %q, want %q", tt.path, gotURL, tt.wantURL)
			}

			parsed, err := url.Parse(gotURL)
			if err != nil {
				t.Fatalf("url.Parse(%q) unexpected error: %v", gotURL, err)
			}
			if parsed.Host != gotAddr {
				t.Fatalf("parsed URL host = %q, want %q", parsed.Host, gotAddr)
			}
		})
	}
}

func TestNewPortForwardResolvesMesheryPort(t *testing.T) {
	named := []corev1.ContainerPort{{Name: "http", Protocol: corev1.ProtocolTCP, ContainerPort: 7070}}
	configPort := corev1.EnvVar{Name: "PORT", ValueFrom: &corev1.EnvVarSource{ConfigMapKeyRef: &corev1.ConfigMapKeySelector{Key: "port"}}}
	secretPort := corev1.EnvVar{Name: "PORT", ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{Key: "port"}}}
	earlier := corev1.EnvVar{Name: "PORT", Value: "9090"}
	for _, tc := range []struct {
		name     string
		env      []corev1.EnvVar
		ports    []corev1.ContainerPort
		explicit int
		warn     bool
		want     int
	}{
		{name: "named HTTP listener", ports: []corev1.ContainerPort{{Name: "http", Protocol: corev1.ProtocolTCP, ContainerPort: 9090}}, want: 9090},
		{name: "unnamed listener configured by PORT", env: []corev1.EnvVar{{Name: "PORT", Value: "9090"}}, ports: []corev1.ContainerPort{{Protocol: corev1.ProtocolTCP, ContainerPort: 9090}}, want: 9090},
		{name: "PORT overrides the named declaration", env: []corev1.EnvVar{{Name: "PORT", Value: "9090"}}, ports: []corev1.ContainerPort{{Name: "http", Protocol: corev1.ProtocolTCP, ContainerPort: 8080}}, want: 9090},
		{name: "leading zero PORT follows server octal parsing", env: []corev1.EnvVar{{Name: "PORT", Value: "010000"}}, ports: named, want: 4096},
		{name: "last PORT wins", env: []corev1.EnvVar{earlier, {Name: "PORT", Value: "8080"}}, ports: named, want: 8080},
		{name: "invalid final PORT", env: []corev1.EnvVar{earlier, {Name: "PORT", Value: "invalid"}}, ports: named, want: 7070},
		{name: "final ConfigMap reference", env: []corev1.EnvVar{earlier, configPort}, ports: named, want: 7070, warn: true},
		{name: "Secret reference without declared port", env: []corev1.EnvVar{secretPort}, want: 8080, warn: true},
		{name: "superseded reference", env: []corev1.EnvVar{configPort, earlier}, want: 9090},
		{name: "explicit target with reference", env: []corev1.EnvVar{configPort}, explicit: 8888, want: 8888},
		{name: "legacy listener", want: 8080},
		{name: "UDP is not HTTP", ports: []corev1.ContainerPort{{Name: "http", Protocol: corev1.ProtocolUDP, ContainerPort: 9090}}, want: 8080},
		{name: "explicit remote port", env: []corev1.EnvVar{{Name: "PORT", Value: "9090"}}, explicit: 8888, want: 8888},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pod := corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{Name: "meshery-79bc88f9d6-abcde"},
				Status:     corev1.PodStatus{Phase: corev1.PodRunning},
				Spec: corev1.PodSpec{Containers: []corev1.Container{
					{Name: "sidecar", Ports: []corev1.ContainerPort{{Name: "http", Protocol: corev1.ProtocolTCP, ContainerPort: 15000}}},
					{Name: "meshery", Env: tc.env, Ports: tc.ports},
				}},
			}
			var podLists atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/api/v1/namespaces/meshery/pods" {
					t.Errorf("unexpected Kubernetes request %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
					return
				}
				podLists.Add(1)
				w.Header().Set("Content-Type", "application/json")
				if err := json.NewEncoder(w).Encode(corev1.PodList{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "PodList"}, Items: []corev1.Pod{pod}}); err != nil {
					t.Error(err)
				}
			}))
			defer server.Close()
			cfg := rest.Config{Host: server.URL}
			cs, err := kubernetes.NewForConfig(&cfg)
			if err != nil {
				t.Fatal(err)
			}
			var diagnostic bytes.Buffer
			savedOutput := log.StandardLogger().Out
			log.SetOutput(&diagnostic)
			t.Cleanup(func() { log.SetOutput(savedOutput) })
			pf, err := NewPortForward(t.Context(), &meshkitkube.Client{KubeClient: cs, RestConfig: cfg}, "meshery", "meshery", "localhost", 9081, tc.explicit, false)
			if err != nil {
				t.Fatal(err)
			}
			if got := podLists.Load(); got != 1 {
				t.Fatalf("Pod list requests = %d, want 1", got)
			}
			if warned := strings.Contains(diagnostic.String(), "PORT is set via valueFrom"); warned != tc.warn || (tc.warn && !strings.Contains(diagnostic.String(), fmt.Sprintf("Forwarding to %d as a fallback", tc.want))) {
				t.Fatalf("unexpected diagnostic: %q", diagnostic.String())
			}
			if pf.RemotePort() != tc.want {
				t.Fatalf("remote port = %d, want %d", pf.RemotePort(), tc.want)
			}
		})
	}
}
