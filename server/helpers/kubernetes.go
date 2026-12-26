package helpers

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/version"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

func getK8SClientSet(kubeconfig []byte, contextName string) (*kubernetes.Clientset, error) {
	var clientConfig *rest.Config
	var err error
	if len(kubeconfig) == 0 {
		clientConfig, err = rest.InClusterConfig()
		if err != nil {
			return nil, ErrInClusterConfig(err)
		}
	} else {
		config, err := clientcmd.Load(kubeconfig)
		if err != nil {
			return nil, ErrInvalidK8SConfig(err)
		}
		if contextName != "" {
			config.CurrentContext = contextName
		}
		clientConfig, err = clientcmd.NewDefaultClientConfig(*config, &clientcmd.ConfigOverrides{}).ClientConfig()
		if err != nil {
			return nil, ErrClientConfig(err)
		}
	}
	clientConfig.Timeout = 2 * time.Minute
	clientset, err := kubernetes.NewForConfig(clientConfig)
	if err != nil {
		return nil, ErrClientSet(err)
	}
	return clientset, nil
}

// kubeProxyVersionOf returns the kube-proxy version the node reports, which is
// not the kubelet version. Newer kubelets may leave it empty, and then it stays
// empty here.
func kubeProxyVersionOf(info corev1.NodeSystemInfo) string {
	return info.KubeProxyVersion //nolint:staticcheck // deprecated upstream, but it is the node's own kube-proxy version
}

// FetchKubernetesNodes - function used to fetch nodes metadata
func FetchKubernetesNodes(kubeconfig []byte, contextName string, log logger.Handler) ([]*models.K8SNode, error) {
	return FetchKubernetesNodesContext(context.Background(), kubeconfig, contextName, log)
}

// FetchKubernetesNodesContext fetches nodes metadata respecting ctx cancellation.
func FetchKubernetesNodesContext(ctx context.Context, kubeconfig []byte, contextName string, log logger.Handler) ([]*models.K8SNode, error) {
	clientset, err := getK8SClientSet(kubeconfig, contextName)
	if err != nil {
		return nil, ErrFetchKubernetesNodes(err)
	}
	var nodes []*models.K8SNode

	// nodes
	nodesClient := clientset.CoreV1().Nodes()
	log.Debug("Listing nodes")
	nodelist, err := nodesClient.List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, ErrFetchNodes(err)
	}
	for _, n := range nodelist.Items {
		// logrus.Debugf(" * %s (%d replicas)", n.Name, *d.Spec.Replicas)
		node := &models.K8SNode{}
		addresses := n.Status.Addresses
		for _, address := range addresses {
			log.Debug(fmt.Sprintf("Type: %s, Address: %s", address.Type, address.Address))
			switch address.Type {
			case "InternalIP":
				node.InternalIP = address.Address

			case "Hostname":
				node.HostName = address.Address
			}
		}

		log.Debug("Allocatable CPU: ", n.Status.Allocatable.Cpu())
		node.AllocatableCPU = n.Status.Allocatable.Cpu().String()
		log.Debug("Allocatable CPU: ", n.Status.Allocatable.Memory())
		node.AllocatableMemory = n.Status.Allocatable.Memory().String()
		log.Debug("Capacity CPU: ", n.Status.Capacity.Cpu())
		node.CapacityCPU = n.Status.Capacity.Cpu().String()
		log.Debug("Capacity CPU: ", n.Status.Capacity.Memory())
		node.CapacityMemory = n.Status.Capacity.Memory().String()

		nodeInfo := n.Status.NodeInfo
		log.Debug("OS Image: ", nodeInfo.OSImage)
		node.OSImage = nodeInfo.OSImage
		log.Debug("Operating system: ", nodeInfo.OperatingSystem)
		node.OperatingSystem = nodeInfo.OperatingSystem
		log.Debug("Kubelet version: ", nodeInfo.KubeletVersion)
		node.KubeletVersion = nodeInfo.KubeletVersion
		kubeProxyVersion := kubeProxyVersionOf(nodeInfo)
		log.Debug("Kubeproxy version: ", kubeProxyVersion)
		node.KubeProxyVersion = kubeProxyVersion
		log.Debug("Container runtime version: ", nodeInfo.ContainerRuntimeVersion)
		node.ContainerRuntimeVersion = nodeInfo.ContainerRuntimeVersion
		log.Debug("Architecture: ", nodeInfo.Architecture)
		node.Architecture = nodeInfo.Architecture

		nodes = append(nodes, node)
	}
	return nodes, nil
}

// FetchKubernetesVersion - function used to fetch kubernetes server version
func FetchKubernetesVersion(kubeconfig []byte, contextName string, log logger.Handler) (string, error) {
	return FetchKubernetesVersionContext(context.Background(), kubeconfig, contextName, log)
}

// FetchKubernetesVersionContext fetches the Kubernetes server version respecting ctx cancellation.
func FetchKubernetesVersionContext(ctx context.Context, kubeconfig []byte, contextName string, log logger.Handler) (string, error) {
	clientset, err := getK8SClientSet(kubeconfig, contextName)
	if err != nil {
		return "", ErrFetchKubernetesVersion(err)
	}

	body, err := clientset.Discovery().RESTClient().Get().AbsPath("/version").Do(ctx).Raw()
	if err != nil {
		return "", ErrFetchKubernetesVersion(err)
	}
	var serverVersion version.Info
	if err := json.Unmarshal(body, &serverVersion); err != nil {
		return "", ErrFetchKubernetesVersion(err)
	}
	log.Debug("Kubernetes API Server version: ", serverVersion.String())
	return serverVersion.String(), nil
}
