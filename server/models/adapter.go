package models

import (
	"context"

	"github.com/meshery/meshery/server/meshes"
)

// Available Meshery adapters
var (
	Istio     = Adapter{Name: "meshery-istio", Location: "10000"}
	Linkerd   = Adapter{Name: "meshery-linkerd", Location: "10001"}
	Consul    = Adapter{Name: "meshery-consul", Location: "10002"}
	NSM       = Adapter{Name: "meshery-nsm", Location: "10004"}
	Traefik   = Adapter{Name: "meshery-traefik-mesh", Location: "10006"}
	Kuma      = Adapter{Name: "meshery-kuma", Location: "10007"}
	Cilium    = Adapter{Name: "meshery-cilium", Location: "10012"}
)

var ListAvailableAdapters = []Adapter{Istio, Linkerd, Consul, Kuma, NSM, Cilium, Traefik}

// AdapterImageChannel returns the Docker Hub channel for the named adapter.
// Consul and NSM do not publish stable-* tags on Docker Hub, so they always use edge.
func AdapterImageChannel(name, channel string) string {
	switch name {
	case Consul.Name, NSM.Name:
		return "edge"
	default:
		return channel
	}
}

// Adapter represents an adapter in Meshery
type Adapter struct {
	Location     string                       `json:"adapterLocation"`
	Name         string                       `json:"name"`
	Version      string                       `json:"version"`
	GitCommitSHA string                       `json:"gitCommitSha"`
	Ops          []*meshes.SupportedOperation `json:"ops"`
}

// AdaptersTrackerInterface defines the methods a type should implement to be an adapter tracker
type AdaptersTrackerInterface interface {
	AddAdapter(context.Context, Adapter)
	RemoveAdapter(context.Context, Adapter)
	GetAdapters(context.Context) []Adapter
	DeployAdapter(context.Context, Adapter) error
	UndeployAdapter(context.Context, Adapter) error
}
