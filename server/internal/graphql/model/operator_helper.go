package model

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	operatorv1alpha1 "github.com/meshery/meshery-operator/api/v1alpha1"
	operatorClient "github.com/meshery/meshery-operator/pkg/client"
	"github.com/meshery/meshery/server/models"
	brokerpkg "github.com/meshery/meshkit/broker"
	"github.com/meshery/meshkit/broker/nats"
	"github.com/meshery/meshkit/logger"

	"github.com/meshery/meshkit/models/controllers"
	"github.com/meshery/meshkit/utils"
	mesherykube "github.com/meshery/meshkit/utils/kubernetes"
	kubeerror "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/client-go/rest"
)

const (
	Namespace                = "meshery"
	RequestSubject           = "meshery.meshsync.request"
	MeshSyncBrokerConnection = "meshsync"
)

var tcpCheck = func(hp *utils.HostPort, mock *utils.MockOptions) bool {
	if mock != nil {
		return utils.TcpCheck(hp, mock)
	}
	if hp == nil {
		return false
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(hp.Address, strconv.Itoa(int(hp.Port))), 5*time.Second)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}
var brokerPollInterval = 1 * time.Second

func parseBrokerEndpoint(raw string) (string, int, bool) {
	host, portStr, err := net.SplitHostPort(raw)
	if err != nil || host == "" {
		return "", 0, false
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > 65535 {
		return "", 0, false
	}
	return host, port, true
}

type Connections struct {
	Connections []connection `json:"connections"`
}

type connection struct {
	Name string `json:"name"`
}

// extractImageVersion returns the tag portion of a container image reference,
// ignoring any @digest suffix and registry port numbers (e.g. localhost:5000/...).
// It returns an empty string when no tag is present.
func extractImageVersion(image string) string {
	image = strings.TrimSpace(image)
	if at := strings.Index(image, "@"); at >= 0 {
		image = image[:at]
	}
	lastSlash := strings.LastIndex(image, "/")
	lastColon := strings.LastIndex(image, ":")
	if lastColon > lastSlash {
		return image[lastColon+1:]
	}
	return ""
}

func GetOperator(kubeclient *mesherykube.Client) (string, string, error) {
	if kubeclient == nil || kubeclient.KubeClient == nil {
		return "", "", ErrMesheryClientNil
	}

	dep, err := kubeclient.KubeClient.AppsV1().Deployments("meshery").Get(context.TODO(), "meshery-operator", metav1.GetOptions{})
	if err != nil {
		if kubeerror.IsNotFound(err) {
			return "", "", nil
		}
		return "", "", ErrMesheryClient(err)
	}
	if dep == nil {
		return "", "", nil
	}

	version := ""
	for _, container := range dep.Spec.Template.Spec.Containers {
		if container.Name == "manager" {
			version = extractImageVersion(container.Image)
		}
	}

	return dep.Name, version, nil
}

func GetBrokerInfo(broker controllers.IMesheryController, log logger.Handler) OperatorControllerStatus {
	brokerStatus := broker.GetStatus().String()
	monitorEndpoint, err := broker.GetEndpointForPort("monitor")
	log.Debug("broker monitor endpoint", monitorEndpoint, err)

	if brokerStatus == controllers.Connected.String() {
		brokerEndpoint, _ := broker.GetPublicEndpoint()
		brokerStatus = fmt.Sprintf("%s %s", brokerStatus, brokerEndpoint)
	}
	// change the type of IMesheryController GetName() to to models.MesheryController
	// and use MesheryControllersStatusListItem instead of OperatorControllerStatus
	brokerControllerStatus := OperatorControllerStatus{
		Name:   broker.GetName(),
		Status: Status(brokerStatus),
	}

	brokerControllerStatus.Version, _ = broker.GetVersion()

	return brokerControllerStatus
}

func GetMeshSyncInfo(meshsync controllers.IMesheryController, broker controllers.IMesheryController, log logger.Handler) OperatorControllerStatus {
	if meshsync == nil {
		log.Warn(fmt.Errorf("operator_helper::GetMeshSyncInfo: meshsync controller is nil"))
		return OperatorControllerStatus{
			Status: StatusUnknown,
		}
	}
	meshsyncStatus := meshsync.GetStatus().String()

	// change the type of IMesheryController GetName() to to models.MesheryController
	// and use MesheryControllersStatusListItem instead of OperatorControllerStatus
	if broker == nil {
		meshsyncStatus = controllers.Unknown.String()
	} else {
		// Debug block
		monitorEndpoint, err := broker.GetEndpointForPort("monitor")
		log.Debug("broker monitor endpoint", monitorEndpoint, err)

		if meshsyncStatus == controllers.Connected.String() {
			brokerEndpoint, err := broker.GetPublicEndpoint()
			if err != nil {
				log.Warn(err) // Log the original error
			} else if brokerEndpoint == "" {
				log.Warn(fmt.Errorf("broker public endpoint is empty")) // Log a new error
			} else {
				meshsyncStatus = fmt.Sprintf("%s %s", meshsyncStatus, brokerEndpoint)
			}
		}
	}
	version, _ := meshsync.GetVersion()
	meshsyncControllerStatus := OperatorControllerStatus{
		Name:    meshsync.GetName(),
		Version: version,
		Status:  Status(meshsyncStatus),
	}

	return meshsyncControllerStatus
}

var (
	// brokerParamCodec is initialized once from operatorClient.Scheme so
	// concurrent SubscribeToBroker calls do not race on meshery-operator's
	// package-global v1alpha1.ParameterCodec (which operatorClient.New
	// overwrites unsynchronized on every invocation).
	brokerParamCodec = runtime.NewParameterCodec(operatorClient.Scheme)

	// brokerConnMu serializes broker endpoint snapshotting, NATS connection
	// replacement (including closing the prior connection before DeepCopyInto),
	// K8sConnectionTracker reconciliation, and resync publishing so concurrent
	// operator activations cannot race on the shared brokerConn or evict each
	// other's tracked endpoints.
	brokerConnMu sync.Mutex
)

func newBrokerRESTClient(cfg rest.Config) (rest.Interface, error) {
	cfg.GroupVersion = &operatorClient.SchemeGroupVersion
	cfg.APIPath = "/apis"
	cfg.ContentType = runtime.ContentTypeJSON
	cfg.NegotiatedSerializer = serializer.NewCodecFactory(operatorClient.Scheme).WithoutConversion()
	return rest.RESTClientFor(&cfg)
}

func pollBroker(brokerClient rest.Interface, attempts int, interval time.Duration) (*operatorv1alpha1.Broker, error) {
	var broker *operatorv1alpha1.Broker
	var lastErr error
	for i := 0; i < attempts; i++ {
		b := &operatorv1alpha1.Broker{}
		err := brokerClient.Get().
			Namespace(Namespace).
			Resource("brokers").
			Name("meshery-broker").
			VersionedParams(&metav1.GetOptions{}, brokerParamCodec).
			Do(context.Background()).
			Into(b)
		if err == nil {
			broker = b
			if broker.Status.Endpoint.External != "" {
				return broker, nil
			}
		} else {
			lastErr = err
		}
		if interval > 0 {
			time.Sleep(interval)
		}
	}
	if broker == nil {
		if lastErr == nil {
			lastErr = fmt.Errorf("meshery-broker not found")
		}
		return nil, lastErr
	}
	return broker, nil
}

func SubscribeToBroker(p models.Provider, mesheryKubeClient *mesherykube.Client, brokerConn brokerpkg.Handler, ct *K8sConnectionTracker) (string, error) {
	return SubscribeToBrokerForContext(p, mesheryKubeClient, brokerConn, ct, "")
}

func SubscribeToBrokerForContext(_ models.Provider, mesheryKubeClient *mesherykube.Client, brokerConn brokerpkg.Handler, ct *K8sConnectionTracker, ctxID string) (string, error) {
	brokerClient, err := newBrokerRESTClient(mesheryKubeClient.RestConfig)
	if err != nil {
		return "", ErrMesheryClient(err)
	}

	broker, err := pollBroker(brokerClient, 60, brokerPollInterval)
	if err != nil {
		return "", ErrMesheryClient(fmt.Errorf("failed to get meshery-broker: %w", err))
	}

	endpoint := broker.Status.Endpoint.Internal
	internalHost, internalPort, internalValid := parseBrokerEndpoint(broker.Status.Endpoint.Internal)
	internalReachable := internalValid && tcpCheck(&utils.HostPort{
		Address: internalHost,
		Port:    int32(internalPort),
	}, nil)
	if !internalReachable {
		port := internalPort
		externalReachable := false
		if externalHost, externalPort, externalValid := parseBrokerEndpoint(broker.Status.Endpoint.External); externalValid {
			endpoint = broker.Status.Endpoint.External
			port = externalPort
			externalReachable = tcpCheck(&utils.HostPort{
				Address: externalHost,
				Port:    int32(port),
			}, nil)
		}
		if !externalReachable && port > 0 {
			if !tcpCheck(&utils.HostPort{
				Address: "host.docker.internal",
				Port:    int32(port),
			}, nil) {
				if u, parseErr := url.Parse(mesheryKubeClient.RestConfig.Host); parseErr == nil && u != nil && u.Hostname() != "" {
					if tcpCheck(&utils.HostPort{
						Address: u.Hostname(),
						Port:    int32(port),
					}, nil) {
						endpoint = net.JoinHostPort(u.Hostname(), strconv.Itoa(port))
					}
				}
			} else {
				endpoint = fmt.Sprintf("host.docker.internal:%d", port)
			}
		}
	}
	brokerConnMu.Lock()
	defer brokerConnMu.Unlock()

	var endpoints []string
	if ct != nil {
		endpoints = ct.ListBrokerEndpoints()
	}
	alreadyTracked := false
	for _, ep := range endpoints {
		if ep == endpoint {
			alreadyTracked = true
			break
		}
	}
	if !alreadyTracked {
		endpoints = append(endpoints, endpoint)
	}

	// subscribing to nats
	conn, err := nats.New(nats.Options{
		URLS:           endpoints,
		ConnectionName: "meshery",
		Username:       "",
		Password:       "",
		ReconnectWait:  2 * time.Second,
		// Keep retrying to reconnect indefinitely. This subscription is only set up
		// once per operator subscribe (there is no re-subscribe loop), so a bounded
		// cap here means a broker restart longer than ReconnectWait*MaxReconnect
		// permanently severs MeshSync until the user intervenes. See #20465.
		MaxReconnect: -1,
	})
	// Hack for minikube based clusters
	if err != nil && conn == nil {
		return endpoint, err
	}
	published := false
	defer func() {
		if conn == nil || ct == nil {
			return
		}
		available := make(map[string]bool)
		for _, server := range conn.ConnectedEndpoints() {
			available[server] = true
		}
		ct.ResetEndpoints(available)
		if published && ctxID != "" && available[endpoint] {
			ct.Set(ctxID, endpoint)
		}
	}()

	if !brokerConn.IsEmpty() {
		brokerConn.CloseConnection()
	}
	conn.DeepCopyInto(brokerConn)

	err = brokerConn.Publish(RequestSubject, &brokerpkg.Message{
		Request: &brokerpkg.RequestObject{
			Entity: brokerpkg.ReSyncDiscoveryEntity,
		},
	})

	if err != nil {
		return endpoint, ErrPublishBroker(err)
	}
	published = true

	return endpoint, nil
}
