package utils

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"

	meshkitkube "github.com/meshery/meshkit/utils/kubernetes"
	log "github.com/sirupsen/logrus"
	"github.com/spf13/cast"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/httpstream"
	"k8s.io/client-go/rest"

	"k8s.io/client-go/tools/portforward"
	"k8s.io/client-go/transport/spdy"
)

// PortForward provides a port-forward connection into a Kubernetes cluster.
type PortForward struct {
	method         string
	url            *url.URL
	host           string
	namespace      string
	podName        string
	localPort      int
	remotePort     int
	emitLogs       bool
	stopCh         chan struct{}
	stopOnce       sync.Once
	readyCh        chan struct{}
	forwarder      *portforward.PortForwarder
	dialer         httpstream.Dialer
	config         *rest.Config
	listenerErrors bytes.Buffer
}

// NewPortForward returns an instance of the PortForward struct that can be used
// to establish a port-forward connection to a pod in the deployment that's
// specified by namespace and deployName. If localPort is 0, it will use a
// random ephemeral port. A zero remotePort resolves the target from the selected
// pod's Meshery container. A nonzero remotePort is used as supplied.
// Note that the connection remains open for the life of the process, as this
// function is typically called by the CLI.
func NewPortForward(
	ctx context.Context,
	client *meshkitkube.Client,
	namespace, deployName string,
	host string, localPort, remotePort int,
	emitLogs bool,
) (*PortForward, error) {
	timeoutSeconds := int64(30)
	podList, err := client.KubeClient.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{TimeoutSeconds: &timeoutSeconds})
	if err != nil {
		return nil, err
	}

	podName := ""
	for _, pod := range podList.Items {
		if pod.Status.Phase == corev1.PodRunning {
			if deployName == GetCleanPodName(pod.Name) {
				podName = pod.Name
				if remotePort == 0 {
					var fromReference bool
					remotePort, fromReference = mesheryHTTPPort(pod.Spec.Containers)
					if fromReference {
						log.Warnf("Meshery PORT is set via valueFrom in pod %s/%s. Forwarding to %d as a fallback; verify that the server listens on this port.", namespace, pod.Name, remotePort)
					}
				}
				break
			}
		}
	}

	if podName == "" {
		return nil, fmt.Errorf("no running pods found for %s", deployName)
	}

	return newPortForward(client, namespace, podName, host, localPort, remotePort, emitLogs)
}

func mesheryHTTPPort(containers []corev1.Container) (port int, fromReference bool) {
	for _, container := range containers {
		if container.Name != "meshery" {
			continue
		}
		// Kubernetes applies environment entries in order; only the final PORT is effective.
		for _, env := range slices.Backward(container.Env) {
			if env.Name == "PORT" {
				fromReference = env.ValueFrom != nil
				if port, err := cast.ToIntE(env.Value); !fromReference && err == nil && port > 0 && port <= 65535 {
					return port, false
				}
				break
			}
		}
		for _, port := range container.Ports {
			if port.Name == "http" && port.Protocol == corev1.ProtocolTCP {
				return int(port.ContainerPort), fromReference
			}
		}
	}
	return 8080, fromReference
}

func newPortForward(
	client *meshkitkube.Client,
	namespace, podName string,
	host string, localPort, remotePort int,
	emitLogs bool,
) (*PortForward, error) {
	restClient := client.KubeClient.CoreV1().RESTClient()

	req := restClient.Post().
		Resource("pods").
		Namespace(namespace).
		Name(podName).
		SubResource("portforward")

	if localPort == 0 && host != "localhost" {
		return nil, fmt.Errorf("local port must be specified when host is not localhost")
	}

	return &PortForward{
		method:     "POST",
		url:        req.URL(),
		host:       host,
		namespace:  namespace,
		podName:    podName,
		localPort:  localPort,
		remotePort: remotePort,
		emitLogs:   emitLogs,
		stopCh:     make(chan struct{}, 1),
		readyCh:    make(chan struct{}),
		config:     &client.RestConfig,
	}, nil
}

// run creates and runs the port-forward connection.
// When the connection is established it blocks until Stop() is called.
func (pf *PortForward) run() error {
	dialer := pf.dialer
	if dialer == nil {
		transport, upgrader, err := spdy.RoundTripperFor(pf.config)
		if err != nil {
			return err
		}
		dialer = spdy.NewDialer(upgrader, &http.Client{Transport: transport}, pf.method, pf.url)
	}

	out := io.Discard
	var errOut io.Writer
	if pf.emitLogs {
		out = os.Stdout
		errOut = io.MultiWriter(&pf.listenerErrors, os.Stderr)
	} else {
		// client-go reports listener creation details to errOut, but returns a
		// generic error from ForwardPorts. Keep those details so callers can
		// distinguish a busy local port from other setup failures.
		errOut = &pf.listenerErrors
	}

	ports := []string{fmt.Sprintf("%d:%d", pf.localPort, pf.remotePort)}

	fw, err := portforward.NewOnAddresses(dialer, []string{pf.host}, ports, pf.stopCh, pf.readyCh, out, errOut)
	if err != nil {
		return err
	}
	pf.forwarder = fw

	err = fw.ForwardPorts()
	if err != nil {
		if pf.listenerErrors.Len() > 0 {
			err = fmt.Errorf("%w: %s", err, strings.TrimSpace(pf.listenerErrors.String()))
		}
		err = fmt.Errorf("%w for %s/%s", err, pf.namespace, pf.podName)
		return err
	}
	return nil
}

// Init creates and runs a port-forward connection.
// This function blocks until the connection is established, in which case it returns nil.
// It's the caller's responsibility to call Stop() to finish the connection.
func (pf *PortForward) Init() error {
	log.Debugf("Starting port forward to %s %d:%d", pf.url, pf.localPort, pf.remotePort)

	failure := make(chan error)

	go func() {
		if err := pf.run(); err != nil {
			failure <- err
		}
	}()

	// The `select` statement below depends on one of two outcomes from `pf.run()`:
	// 1) Succeed and block, causing a receive on `<-pf.readyCh`
	// 2) Return an err, causing a receive `<-failure`
	select {
	case <-pf.readyCh:
		log.Debug("Port forward initialized")
		ports, err := pf.forwarder.GetPorts()
		if err != nil {
			return err
		}
		if len(ports) != 1 {
			return fmt.Errorf("expected one forwarded port, got %d", len(ports))
		}
		pf.localPort = int(ports[0].Local)
	case err := <-failure:
		log.Debugf("Port forward failed: %v", err)
		return err
	}

	return nil
}

// Stop terminates the port-forward connection.
// It is the caller's responsibility to call Stop even in case of errors
func (pf *PortForward) Stop() {
	pf.stopOnce.Do(func() { close(pf.stopCh) })
}

// GetStop returns the stopCh.
// Receiving on stopCh will block until the port forwarding stops.
func (pf *PortForward) GetStop() <-chan struct{} {
	return pf.stopCh
}

// URLFor returns the URL for the port-forward connection.
func (pf *PortForward) URLFor(path string) string {
	return fmt.Sprintf("http://%s%s", pf.AddressAndPort(), path)
}

// LocalPort returns the local port the port-forward connection listens on.
func (pf *PortForward) LocalPort() int {
	return pf.localPort
}

// RemotePort returns the target port in the selected pod.
func (pf *PortForward) RemotePort() int {
	return pf.remotePort
}

// IsPortBusyError reports whether err indicates the requested local port is
// already in use.
func IsPortBusyError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, s := range []string{
		"address already in use",
		"only one usage of each socket",
	} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

// AddressAndPort returns the address and port for the port-forward connection.
func (pf *PortForward) AddressAndPort() string {
	host := strings.TrimPrefix(strings.TrimSuffix(strings.TrimSpace(pf.host), "]"), "[")
	return net.JoinHostPort(host, strconv.Itoa(pf.localPort))
}

// GetEphemeralPort selects a port for the port-forwarding. It binds to a free
// ephemeral port and returns the port number.
func GetEphemeralPort() (int, error) {
	ln, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		return 0, err
	}

	defer func() { _ = ln.Close() }()

	// get port
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		return 0, fmt.Errorf("invalid listen address: %s", ln.Addr())
	}

	return tcpAddr.Port, nil
}
