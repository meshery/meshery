package models

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"github.com/meshery/schemas/models/core"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/helpers/utils"
	"github.com/meshery/meshery/server/internal/sql"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/meshkit/utils/kubernetes"
	meshsyncmodel "github.com/meshery/meshsync/pkg/model"
	"gopkg.in/yaml.v2"
	"gorm.io/gorm"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/version"
)

// DefaultK8sDiscoveryTimeout bounds remote Kubernetes API calls during context
// discovery, server ID assignment, and ping probes to prevent hanging on
// unreachable or partitioned clusters.
const DefaultK8sDiscoveryTimeout = 5 * time.Second

type K8sContext struct {
	ID                 string     `json:"id,omitempty" yaml:"id,omitempty"`
	Name               string     `json:"name,omitempty" yaml:"name,omitempty"`
	Auth               sql.Map    `json:"auth,omitempty" yaml:"auth,omitempty"`
	Cluster            sql.Map    `json:"cluster,omitempty" yaml:"cluster,omitempty"`
	Server             string     `json:"server,omitempty" yaml:"server,omitempty"`
	Owner              *core.Uuid `json:"owner,omitempty" gorm:"-" yaml:"owner,omitempty"`
	CreatedBy          *core.Uuid `json:"createdBy,omitempty" gorm:"-" yaml:"createdBy,omitempty"`
	MesheryInstanceID  *core.Uuid `json:"mesheryInstanceId,omitempty" yaml:"mesheryInstanceId,omitempty"`
	KubernetesServerID *core.Uuid `json:"kubernetesServerId,omitempty" yaml:"kubernetesServerId,omitempty"`
	DeploymentType     string     `json:"deploymentType,omitempty" yaml:"deploymentType,omitempty" default:"out_cluster"`
	Version            string     `json:"version,omitempty" yaml:"version,omitempty"`
	UpdatedAt          *time.Time `json:"updatedAt,omitempty" yaml:"updatedAt,omitempty"`
	CreatedAt          *time.Time `json:"createdAt,omitempty" yaml:"createdAt,omitempty"`
	ConnectionID       string     `json:"connectionId,omitempty" yaml:"connectionId,omitempty"`
	// Reachable reports whether the cluster's API server responded while the
	// context was being processed. It is transient (never persisted): it is set
	// during discovery so callers can surface reachability and gate the
	// transition to the connected state. An unreachable context can still be
	// registered as a (discovered) connection.
	Reachable bool `json:"reachable" yaml:"-" gorm:"-"`

	// ImportError is a human-readable reason set when this context was not
	// imported (the save failed, or the connection is ignored). It is not persisted.
	ImportError string `json:"error,omitempty" yaml:"-" gorm:"-"`
}

// KubeconfigSource says who supplied a kubeconfig, which decides whether
// discovery may let client-go run the authentication it names.
type KubeconfigSource int

const (
	// KubeconfigFromUpload is a kubeconfig a user sent to the API (the
	// connection wizard, the kubeconfig upload and registration endpoints).
	// Discovery skips its exec-plugin and auth-provider contexts before any
	// client is built, so an uploaded file cannot make Meshery Server run a
	// command named in it. It is the zero value, so a caller that does not
	// say where a kubeconfig came from fails closed.
	KubeconfigFromUpload KubeconfigSource = iota
	// KubeconfigFromServer is the Meshery Server operator's own kubeconfig
	// (KUBECONFIG_FOLDER), or a context Meshery already registered from one.
	// The operator controls that file and the host it runs on, so its exec
	// plugins and auth-provider blocks run as configured (for example
	// `aws eks get-token` on a natively run server).
	KubeconfigFromServer
)

// KubeconfigDiscoveryOptions controls DiscoverKubeconfigContexts.
type KubeconfigDiscoveryOptions struct {
	// IncludeUnreachable returns contexts whose API server did not answer,
	// flagged Reachable=false, instead of dropping them.
	IncludeUnreachable bool
	// Source says who supplied the kubeconfig; see KubeconfigSource.
	Source KubeconfigSource
}

// SkippedKubeContext is a kubeconfig context discovery could not turn into a
// connection candidate, with the reason a caller can show.
type SkippedKubeContext struct {
	Name   string `json:"name"`
	Server string `json:"server,omitempty"`
	Reason string `json:"reason"`
}

// KubeconfigDiscovery is the parsed kubeconfig: contexts Meshery can register,
// and contexts it skipped (unsupported auth, unreadable credentials) with reasons.
type KubeconfigDiscovery struct {
	Contexts        []*K8sContext        `json:"contexts"`
	SkippedContexts []SkippedKubeContext `json:"skippedContexts"`
}

// K8sContextFromConnection converts a kubernetes connection into a K8sContext.
// Remote providers now return connections directly, but Meshery still expects K8sContext shapes in a few APIs.
// token is the user auth token
func K8sContextFromConnection(provider Provider, token string, connection *connections.Connection) (K8sContext, error) {
	return K8sContextFromConnectionWithCredentials(provider, token, connection, true)
}

// K8sContextFromConnectionWithCredentials converts a kubernetes connection into a K8sContext.
// When withCredentials is false, only connection metadata is converted and credentials
// are neither fetched nor validated.
func K8sContextFromConnectionWithCredentials(provider Provider, token string, connection *connections.Connection, withCredentials bool) (K8sContext, error) {
	ctx := K8sContext{}
	if connection == nil {
		return ctx, fmt.Errorf("failed to convert connection to k8s context: connection is nil")
	}

	data, err := json.Marshal(connection.Metadata)
	if err != nil {
		return ctx, fmt.Errorf("failed to convert connection to k8s context: %w", err)
	}
	if err := json.Unmarshal(data, &ctx); err != nil {
		return ctx, fmt.Errorf("failed to convert connection to k8s context: %w", err)
	}

	ctx.ConnectionID = connection.ID.String()
	ctx.CreatedAt = &connection.CreatedAt
	ctx.UpdatedAt = &connection.UpdatedAt

	// Metadata-only callers (context deletion snapshot) must not depend on the
	// credential: a missing or unsafe one cannot block unrelated work.
	if !withCredentials {
		return ctx, nil
	}

	if connection.CredentialID == nil {
		return ctx, fmt.Errorf("failed to convert connection to k8s context: missing credential_id")
	}

	credential, _, err := provider.GetCredentialByID(token, *connection.CredentialID)
	if err != nil {
		return ctx, fmt.Errorf("failed to convert connection to k8s context: failed to fetch credential: %w", err)
	}

	// Kubernetes credentials are persisted with the secret map as the payload
	// ({auth, cluster}), while the credential form writes a double-nested wrapper
	// one level up. CredentialPayload unwraps both to the payload. The form's
	// payload then names the cluster with clusterName/clusterServerURL rather
	// than a `cluster` block, so it yields auth but no cluster - see
	// https://github.com/meshery/meshery/issues/21336.
	credentialPayload := CredentialPayload(credential.Secret)
	ctx.Auth, _ = credentialPayload["auth"].(map[string]interface{})
	ctx.Cluster, _ = credentialPayload["cluster"].(map[string]interface{})
	// The credential is user-editable, and building a client runs an exec
	// plugin or reads files on this host. Refuse one that carries either unless
	// it is the server's own (issue #24218). Callers that build a client from the
	// returned context (ping, the state machine, graphql) get this error instead.
	if fields := UntrustedKubeCredentialFields(ctx.Auth, ctx.Cluster); len(fields) > 0 {
		return K8sContext{}, ErrUnsafeKubeCredential(fields)
	}

	return ctx, nil
}

type InternalKubeConfig struct {
	Kind           string                   `json:"kind,omitempty" yaml:"kind,omitempty"`
	Clusters       []map[string]interface{} `json:"clusters,omitempty" yaml:"clusters,omitempty"`
	Contexts       []map[string]interface{} `json:"contexts,omitempty" yaml:"contexts,omitempty"`
	CurrentContext string                   `json:"current-context,omitempty" yaml:"current-context,omitempty"`
	Preferences    map[string]interface{}   `json:"preferences,omitempty" yaml:"preferences,omitempty"`
	Users          []map[string]interface{} `json:"users,omitempty" yaml:"users,omitempty"`
}

func (kcfg InternalKubeConfig) K8sContext(name string, instanceID *core.Uuid, log logger.Handler) (K8sContext, string) {
	cluster := map[string]interface{}{}
	user := map[string]interface{}{}
	context := map[string]interface{}{}

	// Find context data
	for _, ctx := range kcfg.Contexts {
		ctx = utils.RecursiveCastMapStringInterfaceToMapStringInterface(ctx)
		if ctx["name"] == name {
			context = ctx
			break
		}
	}

	ctxInfo, _ := context["context"].(map[string]interface{})

	// Find cluster data associated with the context
	clusterName := ctxInfo["cluster"]
	for _, cl := range kcfg.Clusters {
		cl = utils.RecursiveCastMapStringInterfaceToMapStringInterface(cl)
		if cl["name"] == clusterName {
			cluster = cl
			break
		}
	}

	clusterInfo, _ := cluster["cluster"].(map[string]interface{})
	server, _ := clusterInfo["server"].(string)

	// Find Auth data associated with the context
	userName := ctxInfo["user"]
	for _, u := range kcfg.Users {
		u = utils.RecursiveCastMapStringInterfaceToMapStringInterface(u)
		if u["name"] == userName {
			user = u
			break
		}
	}

	return NewK8sContext(
		name,
		cluster,
		user,
		server,
		instanceID,
		log,
	)
}

func NewK8sContextWithServerID(
	contextName string,
	clusters map[string]interface{},
	users map[string]interface{},
	server string,
	instanceID *core.Uuid,
	log logger.Handler,
) (*K8sContext, error) {
	ctx, _ := NewK8sContext(contextName, clusters, users, server, instanceID, log)

	// Perform Ping test on the cluster
	if err := ctx.PingTest(); err != nil {
		return nil, err
	}

	// Get a kubernetes handler
	handler, err := ctx.GenerateKubeHandler()
	if err != nil {
		return nil, err
	}

	callCtx, cancel := context.WithTimeout(context.Background(), DefaultK8sDiscoveryTimeout)
	defer cancel()

	err = ctx.AssignVersion(callCtx, handler)
	if err != nil {
		return nil, err
	}

	// Get Kubernetes API server ID by querying the "kube-system" namespace uuid
	ksns, err := handler.KubeClient.CoreV1().Namespaces().Get(callCtx, "kube-system", v1.GetOptions{})
	if err != nil {
		return nil, err
	}
	uid := ksns.GetUID()
	ksUUID := uuid.FromStringOrNil(string(uid))

	ctx.KubernetesServerID = &ksUUID

	return &ctx, nil
}

// K8sContextsFromKubeconfig takes in a kubeconfig and meshery instance ID and generates
// kubernetes contexts from it. It treats the kubeconfig as uploaded
// (KubeconfigFromUpload) and drops unreachable contexts; callers holding the
// server's own kubeconfig use K8sContextsFromKubeconfigWithOptions.
func K8sContextsFromKubeconfig(provider Provider, userID string, broadcast *Broadcast, kubeconfig []byte, instanceID *core.Uuid, eventMetadata map[string]interface{}, log logger.Handler) []*K8sContext {
	return K8sContextsFromKubeconfigWithOptions(provider, userID, broadcast, kubeconfig, instanceID, eventMetadata, log, KubeconfigDiscoveryOptions{})
}

// K8sContextsFromKubeconfigWithOptions parses the kubeconfig into per-context
// K8sContexts. When opts.IncludeUnreachable is false (the default behaviour used by
// component registration and startup discovery) contexts whose API server is
// unreachable are skipped. When it is true, unreachable contexts are still
// returned with Reachable=false so callers (the connection wizard's discover &
// import flow) can register them as discovered connections and let the user
// decide; reachability only gates the transition to the connected state.
func K8sContextsFromKubeconfigWithOptions(provider Provider, userID string, broadcast *Broadcast, kubeconfig []byte, instanceID *core.Uuid, eventMetadata map[string]interface{}, log logger.Handler, opts KubeconfigDiscoveryOptions) []*K8sContext {
	return K8sContextsFromKubeconfigWithContext(context.Background(), provider, userID, broadcast, kubeconfig, instanceID, eventMetadata, log, opts)
}

// K8sContextsFromKubeconfigWithContext parses the kubeconfig into per-context
// K8sContexts using the caller's context to support request cancellation and
// deadline propagation across multi-cluster discovery loops.
// Callers that only want the context slice (import, component registration)
// keep today's behavior: an unreadable file yields no contexts, and skipped
// contexts stay omitted. The discovery endpoint uses DiscoverKubeconfigContexts
// so it can tell those cases apart.
func K8sContextsFromKubeconfigWithContext(ctx context.Context, provider Provider, userID string, broadcast *Broadcast, kubeconfig []byte, instanceID *core.Uuid, eventMetadata map[string]interface{}, log logger.Handler, opts KubeconfigDiscoveryOptions) []*K8sContext {
	discovery, err := DiscoverKubeconfigContexts(ctx, provider, userID, broadcast, kubeconfig, instanceID, eventMetadata, log, opts)
	if err != nil {
		return []*K8sContext{}
	}
	return discovery.Contexts
}

// DiscoverKubeconfigContexts parses kubeconfig into contexts the caller can
// register and contexts that were skipped, with a reason. It returns
// ErrKubeconfigUnreadable when the bytes are not a kubeconfig. A kubeconfig
// that parses and lists no contexts returns an empty result and a nil error.
// An uploaded kubeconfig (opts.Source == KubeconfigFromUpload) has its
// exec-plugin and auth-provider contexts skipped before any client is built.
func DiscoverKubeconfigContexts(ctx context.Context, _ Provider, _ string, _ *Broadcast, kubeconfig []byte, instanceID *core.Uuid, eventMetadata map[string]interface{}, log logger.Handler, opts KubeconfigDiscoveryOptions) (KubeconfigDiscovery, error) {
	result := KubeconfigDiscovery{
		Contexts:        []*K8sContext{},
		SkippedContexts: []SkippedKubeContext{},
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if eventMetadata == nil {
		eventMetadata = map[string]interface{}{}
	}
	if len(bytes.TrimSpace(kubeconfig)) == 0 {
		return result, ErrKubeconfigUnreadable
	}

	// Enumerate contexts from the raw kubeconfig rather than via
	// kubernetes.ProcessConfig: ProcessConfig runs clientcmd MinifyConfig, which
	// prunes every context except current-context. Driving the loop from its
	// output therefore discovered only the current context and dropped the rest.
	// The import wizard needs *every* context in the file, so enumerate them from
	// the un-minified config here; each context is still validated individually
	// below when its kube handler is built (unreachable ones are surfaced or
	// skipped per opts.IncludeUnreachable).
	kcfg := InternalKubeConfig{}
	if err := yaml.Unmarshal(kubeconfig, &kcfg); err != nil {
		return result, ErrKubeconfigUnreadable
	}
	if !looksLikeKubeconfig(kcfg) {
		return result, ErrKubeconfigUnreadable
	}

	seenContextNames := map[string]struct{}{}
	for _, ctxEntry := range kcfg.Contexts {
		if ctx.Err() != nil {
			if log != nil {
				log.Warn(fmt.Errorf("context discovery cancelled: %w", ctx.Err()))
			}
			break
		}

		ctxEntry = utils.RecursiveCastMapStringInterfaceToMapStringInterface(ctxEntry)
		name, _ := ctxEntry["name"].(string)
		// A context without a name cannot be looked up or registered. Report
		// it instead of dropping it, so a kubeconfig whose only entry is
		// unnamed is not presented as one that lists no contexts.
		if name == "" {
			result.SkippedContexts = append(result.SkippedContexts, SkippedKubeContext{
				Reason: kubeconfigUnnamedContextReason,
			})
			continue
		}
		// Contexts are resolved by name, so a later entry with the same name
		// would resolve to the first entry's cluster and user and be offered
		// as an identical copy of it. Keep the first and report the rest.
		// eventMetadata is keyed by name, so a duplicate deliberately writes
		// no entry: it would overwrite the first context's receipt metadata.
		if _, duplicate := seenContextNames[name]; duplicate {
			result.SkippedContexts = append(result.SkippedContexts, SkippedKubeContext{
				Name:   name,
				Reason: kubeconfigDuplicateContextReason,
			})
			continue
		}
		seenContextNames[name] = struct{}{}

		metadata := map[string]interface{}{}
		kc, _ := kcfg.K8sContext(name, instanceID, log)

		metadata["context"] = RedactCredentialsForContext(&kc)

		if reason := kubeconfigMissingReferenceReason(kcfg, ctxEntry); reason != "" {
			// A missing cluster leaves kc.Server empty, so name the server
			// only when the context resolved one.
			if kc.Server != "" {
				metadata["description"] = fmt.Sprintf("Skipped context \"%s\" at %s: %s", kc.Name, kc.Server, reason)
			} else {
				metadata["description"] = fmt.Sprintf("Skipped context \"%s\": %s", kc.Name, reason)
			}
			eventMetadata[name] = metadata
			result.SkippedContexts = append(result.SkippedContexts, SkippedKubeContext{
				Name:   name,
				Server: kc.Server,
				Reason: reason,
			})
			continue
		}

		// Skip exec and auth-provider contexts of an uploaded kubeconfig before
		// building a client. client-go stores an exec plugin without running
		// it until the API probe, so a well-formed exec kubeconfig would
		// otherwise be offered as importable (Reachable or Unreachable).
		// Uploaded kubeconfigs must not cause Meshery Server to execute a
		// command named in the file. The server's own kubeconfig keeps its
		// authentication.
		if kind := unsupportedKubeconfigAuth(kc); kind != "" && opts.Source == KubeconfigFromUpload {
			reason := kubeconfigUnsupportedAuthReason(kind)
			if log != nil {
				log.Warn(ErrGenerateK8sHandler(stderrors.New(reason), kc.Name))
			}
			// Record the skip in the receipt event without an "error" key:
			// k8sEventMetadataHasError scans every eventMetadata entry, so an
			// error key would raise the whole import receipt to Error
			// severity even when every selected context succeeded.
			metadata["description"] = fmt.Sprintf("Skipped context \"%s\" at %s: %s", kc.Name, kc.Server, reason)
			eventMetadata[name] = metadata
			result.SkippedContexts = append(result.SkippedContexts, SkippedKubeContext{
				Name:   kc.Name,
				Server: kc.Server,
				Reason: reason,
			})
			continue
		}

		handler, err := kc.GenerateKubeHandler()
		if err != nil {
			reason := kubeconfigUnreadableReason
			if log != nil {
				log.Warn(ErrGenerateK8sHandler(err, kc.Name))
			}
			metadata["error"] = ErrUnreachableKubeAPI(stderrors.New(strings.TrimRight(reason, ".")), kc.Server)
			metadata["description"] = fmt.Sprintf("Unable to establish connection with context \"%s\" at %s", kc.Name, kc.Server)
			eventMetadata[name] = metadata

			// 	// Preventing the publishing of event as the event details would be present in the reciept.
			// 	// Publishing again would lead to duplicate events and confusion to the user.
			// 	// _ = provider.PersistEvent(token,*event)
			// 	// eventChan.Publish(userUUID, event)
			// The kube handler could not even be constructed from the context's
			// credentials, so there is nothing reachable to register; skip it
			// regardless of opts.IncludeUnreachable and record why.
			result.SkippedContexts = append(result.SkippedContexts, SkippedKubeContext{
				Name:   kc.Name,
				Server: kc.Server,
				Reason: reason,
			})
			continue
		}

		if err := kc.AssignServerID(ctx, handler); err != nil {

			metadata["error"] = err
			metadata["description"] = fmt.Sprintf("Unable to establish connection with context \"%s\" at %s", kc.Name, kc.Server)
			eventMetadata[name] = metadata

			// 	// Preventing the publishing of event as the event details would be present in the reciept.
			// 	// Publishing again would lead to duplicate events and confusion to the user.
			// 	// _ = provider.PersistEvent(token,*event)
			// 	// eventChan.Publish(userUUID, event)
			if log != nil {
				log.Warn(ErrRetrieveK8sClusterID(err, kc.Name))
			}
			// Failing to read the kube-system namespace UID means the API server
			// is unreachable. Historically the context was dropped; when the
			// caller opts in we instead return it flagged unreachable so it can be
			// registered as a discovered connection (without a server ID/version).
			if opts.IncludeUnreachable {
				kc.Reachable = false
				result.Contexts = append(result.Contexts, &kc)
			}
			continue
		}

		// The API server responded to the kube-system namespace lookup, so the
		// context is reachable even if a later (non-fatal) version lookup fails.
		kc.Reachable = true

		err = kc.AssignVersion(ctx, handler)
		if err != nil {

			// Preventing the publishing of event as the event details would be present in the reciept.
			// Publishing again would lead to duplicate events and confusion to the user.
			// _ = provider.PersistEvent(token,*event)
			// eventChan.Publish(userUUID, event)
			metadata["error"] = err
			metadata["description"] = fmt.Sprintf("Unable to establish connection with context \"%s\" at %s", kc.Name, kc.Server)
			eventMetadata[name] = metadata
			if log != nil {
				log.Warn(ErrRetrieveK8sClusterID(err, kc.Name))
			}
			result.Contexts = append(result.Contexts, &kc)
			continue
		}

		result.Contexts = append(result.Contexts, &kc)
	}

	return result, nil
}

// looksLikeKubeconfig reports whether the unmarshaled document is a kubeconfig
// rather than arbitrary YAML. An empty Config document counts: it is a
// kubeconfig that happens to list no contexts.
func looksLikeKubeconfig(kcfg InternalKubeConfig) bool {
	if strings.EqualFold(strings.TrimSpace(kcfg.Kind), "Config") {
		return true
	}
	if len(kcfg.Contexts) > 0 || len(kcfg.Clusters) > 0 || len(kcfg.Users) > 0 {
		return true
	}
	return strings.TrimSpace(kcfg.CurrentContext) != ""
}

func asStringKeyMap(value interface{}) map[string]interface{} {
	switch typed := value.(type) {
	case map[string]interface{}:
		return typed
	case sql.Map:
		return map[string]interface{}(typed)
	default:
		return nil
	}
}

// unsupportedKubeconfigAuth names the authentication a context's user would
// make client-go run on the Meshery Server host ("exec plugin" or
// "auth-provider"), or returns "" when it has neither.
func unsupportedKubeconfigAuth(kc K8sContext) string {
	var user map[string]interface{}
	if auth := asStringKeyMap(kc.Auth); auth != nil {
		user = asStringKeyMap(auth["user"])
	}
	if user == nil {
		return ""
	}
	if _, ok := user["exec"]; ok {
		return "exec plugin"
	}
	if _, ok := user["auth-provider"]; ok {
		return "auth-provider"
	}
	return ""
}

func kubeconfigUnsupportedAuthReason(kind string) string {
	return fmt.Sprintf("Authentication method is not supported (%s). Meshery does not run this method from an imported kubeconfig, because it would execute on the Meshery Server host.", kind)
}

const kubeconfigUnreadableReason = "The context's credentials could not be read from the kubeconfig. Check that its certificate, key and token entries are embedded and valid."

const kubeconfigUnnamedContextReason = "The context has no name. Give it a name in the kubeconfig to import it."

const kubeconfigDuplicateContextReason = "Another context with the same name appears earlier in the kubeconfig. Rename this context to import it."

// kubeconfigMissingReferenceReason reports a context that names a cluster or a
// user the kubeconfig does not define. Without this check the context fails
// later, when its client is built, with the generic credentials reason, which
// points the user at the wrong entry. A context that names no user at all is
// left alone: that is anonymous access, not a dangling reference.
func kubeconfigMissingReferenceReason(kcfg InternalKubeConfig, ctxEntry map[string]interface{}) string {
	ctxInfo, _ := ctxEntry["context"].(map[string]interface{})
	clusterName, _ := ctxInfo["cluster"].(string)
	if clusterName == "" {
		return "The context does not name a cluster."
	}
	if !kubeconfigDefinesEntry(kcfg.Clusters, clusterName) {
		return fmt.Sprintf("The context refers to cluster %q, which the kubeconfig does not define.", clusterName)
	}
	userName, _ := ctxInfo["user"].(string)
	if userName != "" && !kubeconfigDefinesEntry(kcfg.Users, userName) {
		return fmt.Sprintf("The context refers to user %q, which the kubeconfig does not define.", userName)
	}
	return ""
}

func kubeconfigDefinesEntry(entries []map[string]interface{}, name string) bool {
	for _, entry := range entries {
		if entryName, _ := entry["name"].(string); entryName == name {
			return true
		}
	}
	return false
}

func NewK8sContextFromInClusterConfig(contextName string, instanceID *core.Uuid, log logger.Handler) (*K8sContext, error) {
	const (
		tokenFile  = "/var/run/secrets/kubernetes.io/serviceaccount/token"
		rootCAFile = "/var/run/secrets/kubernetes.io/serviceaccount/ca.crt"
	)
	host, port := os.Getenv("KUBERNETES_SERVICE_HOST"), os.Getenv("KUBERNETES_SERVICE_PORT")
	if len(host) == 0 || len(port) == 0 {
		return nil, ErrMesheryNotInCluster
	}

	token, err := os.ReadFile(tokenFile)
	if err != nil {
		return nil, err
	}

	server := "https://" + net.JoinHostPort(host, port)

	caData, err := os.ReadFile(rootCAFile)
	if err != nil {
		return nil, err
	}

	return NewK8sContextWithServerID(
		contextName,
		map[string]interface{}{
			"cluster": map[string]interface{}{
				"certificate-authority-data": base64.StdEncoding.EncodeToString(caData),
				"server":                     server,
			},
			"name": contextName,
		},
		map[string]interface{}{
			"user": map[string]interface{}{
				"token": string(token),
			},
			"name": contextName,
		},
		server,
		instanceID,
		log,
	)
}

// NewK8sContext takes in name of the context, cluster info of the contexts,
// auth info, server address and meshery instance ID and will return a K8sContext from it
//
// This function does NOT assigns kubernetes server ID to the context, either the ID
// can be assigned manually by invoking `AssignServerID` method or instead use
// `NewK8sContextWithServerID` to create a context
func NewK8sContext(
	contextName string,
	cluster map[string]interface{},
	user map[string]interface{},
	server string,
	instanceID *core.Uuid,
	log logger.Handler,
) (K8sContext, string) {
	ctx := K8sContext{
		Name:              contextName,
		Cluster:           cluster,
		Auth:              user,
		Server:            server,
		MesheryInstanceID: instanceID,
	}

	ID, err := K8sContextGenerateID(ctx)
	if err != nil {
		return ctx, ""
	}

	ctx.ID = ID
	msg := fmt.Sprintf("Generated context: %s\n", ctx.Name)

	log.Info(msg)

	return ctx, msg
}

// K8sContextGenerateID takes in a kubernetes context and generates an ID for it
//
// If the context remains the same, it is guaranteed that the ID will be same
func K8sContextGenerateID(kc K8sContext) (string, error) {
	// MesheryInstanceID is optional (e.g., redacted contexts or direct callers
	// may leave it nil), so guard before formatting rather than panicking.
	var mesheryInstanceID string
	if kc.MesheryInstanceID != nil {
		mesheryInstanceID = kc.MesheryInstanceID.String()
	}

	data := map[string]interface{}{
		"cluster": kc.Cluster,
		"auth":    kc.Auth,
		"meshery": mesheryInstanceID,
		"name":    kc.Name,
	}

	byt, err := json.Marshal(data)
	if err != nil {
		return "", err
	}

	hash := md5.Sum(byt)

	return hex.EncodeToString(hash[:]), nil
}

// GenerateKubeConfig will generate a kubeconfig from the context object
// and will set the "current-context" to the current context's name
func (kc K8sContext) GenerateKubeConfig() ([]byte, error) {
	cfg := map[string]interface{}{
		"apiVersion": "v1",
		"clusters": []map[string]interface{}{
			kc.Cluster,
		},
		"contexts": []map[string]interface{}{
			{
				"context": map[string]interface{}{
					"cluster": kc.Cluster["name"],
					"user":    kc.Auth["name"],
				},
				"name": kc.Name,
			},
		},
		"current-context": kc.Name,
		"kind":            "Config",
		"users": []map[string]interface{}{
			kc.Auth,
		},
	}

	data, err := yaml.Marshal(cfg)
	if err != nil {
		return []byte{}, ErrMarshal(err, "kube config")
	}
	return data, nil
}

func (kc *K8sContext) GenerateKubeHandler() (*kubernetes.Client, error) {
	cfg, err := kc.GenerateKubeConfig()
	if err != nil {
		return nil, err
	}

	return kubernetes.New(cfg)
}

func (kc *K8sContext) AssignVersion(ctx context.Context, handler *kubernetes.Client) error {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, DefaultK8sDiscoveryTimeout)
		defer cancel()
	}

	body, err := handler.KubeClient.Discovery().RESTClient().Get().AbsPath("/version").Do(ctx).Raw()
	if err != nil {
		return ErrUnreachableKubeAPI(err, kc.Server)
	}
	var res version.Info
	if err := json.Unmarshal(body, &res); err != nil {
		return ErrUnreachableKubeAPI(fmt.Errorf("unable to parse the server version: %w", err), kc.Server)
	}

	kc.Version = res.GitVersion
	return nil
}

// PingTest uses the k8scontext to to "ping" the kubernetes cluster
// if the return value is nil then the succeeds or else it has failed
func (kc K8sContext) PingTest() error {
	h, err := kc.GenerateKubeHandler()
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
	defer cancel()

	res := h.KubeClient.DiscoveryClient.RESTClient().Get().RequestURI("/livez").Timeout(1 * time.Second).Do(ctx)
	if res.Error() != nil {
		return ErrUnreachableKubeAPI(res.Error(), kc.Server)
	}

	return nil
}

// AssignServerID will attempt to assign kubernetes
// server ID to the kubernetes context. If the provided context has no deadline,
// DefaultK8sDiscoveryTimeout is applied as a guardrail.
func (kc *K8sContext) AssignServerID(ctx context.Context, handler *kubernetes.Client) error {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, DefaultK8sDiscoveryTimeout)
		defer cancel()
	}

	// Get Kubernetes API server ID by querying the "kube-system" namespace uuid
	ksns, err := handler.KubeClient.CoreV1().Namespaces().Get(ctx, "kube-system", v1.GetOptions{})
	if err != nil {
		return ErrUnreachableKubeAPI(err, kc.Server)
	}
	uid := ksns.GetUID()
	ksUUID := uuid.FromStringOrNil(string(uid))

	kc.KubernetesServerID = &ksUUID

	return nil
}

// ReconcileK8sContextServerID keeps an already-persisted kubernetes connection's
// metadata.kubernetesServerId in step with the server ID freshly resolved from
// the reachable cluster (its kube-system namespace UID, as assigned by
// AssignServerID). It self-heals a connection whose persisted server ID is empty
// or stale - one registered while its cluster was unreachable, or migrated from a
// Meshery build that predated storing it - which matters because the dashboard
// filters MeshSync resources by that persisted ID against each row's cluster_id.
// A mismatch there leaves a live stream invisible.
//
// The persisted record it reads is the schemas connection model
// (connections.Connection = github.com/meshery/schemas/.../v1beta1/connection.Connection).
// The write goes through the token-string provider API UpdateConnectionById - the
// same path the connection state machine's own status update uses - which takes
// the server's ConnectionPayload; there is no token-string, schemas-native
// connection writer (UpdateConnection is request-scoped, and an FSM action has no
// *http.Request).
//
// It is a no-op when the persisted value already matches, so the FSM re-running
// discovery on every request corrects a broken connection exactly once and adds
// no write on the steady state.
func ReconcileK8sContextServerID(provider Provider, token string, k8sContext K8sContext) error {
	if k8sContext.KubernetesServerID == nil || *k8sContext.KubernetesServerID == uuid.Nil {
		return nil
	}
	serverID := k8sContext.KubernetesServerID.String()

	connectionID := uuid.FromStringOrNil(k8sContext.ConnectionID)
	if connectionID == uuid.Nil {
		return nil
	}

	connection, _, err := provider.GetConnectionByID(token, connectionID)
	if err != nil {
		return ErrReconcileServerID(err)
	}
	if connection == nil {
		return nil
	}

	metadata := connection.Metadata
	if metadata == nil {
		metadata = map[string]interface{}{}
	}
	if persisted, _ := metadata["kubernetesServerId"].(string); persisted == serverID {
		// Already correct - nothing to write.
		return nil
	}
	metadata["kubernetesServerId"] = serverID

	payload := &connections.ConnectionPayload{
		ID:       connectionID,
		Kind:     connection.Kind,
		MetaData: metadata,
		Status:   connection.Status,
	}
	if _, err := provider.UpdateConnectionById(token, payload, connectionID.String()); err != nil {
		return ErrReconcileServerID(err)
	}
	return nil
}

// UpdateK8sContextMetadataIfManaged persists observed kubernetesServerId and
// version onto an existing CONNECTED kubernetes connection (and local
// k8s_contexts row when backed by a local DB) without creating a new
// connection or overwriting status.
func UpdateK8sContextMetadataIfManaged(provider Provider, token string, k8sContext K8sContext) error {
	if provider == nil {
		return nil
	}
	connectionID := uuid.FromStringOrNil(k8sContext.ConnectionID)
	if connectionID == uuid.Nil {
		return nil
	}
	var serverID string
	if k8sContext.KubernetesServerID != nil && *k8sContext.KubernetesServerID != uuid.Nil {
		serverID = k8sContext.KubernetesServerID.String()
	}
	version := k8sContext.Version
	if serverID == "" && version == "" {
		return nil
	}

	if provider.GetProviderType() == LocalProviderType {
		db := provider.GetGenericPersister()
		if db == nil || db.DB == nil {
			return ErrReconcileServerID(ErrDBConnection)
		}

		var exprParts []string
		var exprArgs []interface{}
		k8sUpdates := map[string]interface{}{}
		if serverID != "" {
			exprParts = append(exprParts, "'$.kubernetesServerId', ?")
			exprArgs = append(exprArgs, serverID)
			k8sUpdates["kubernetes_server_id"] = k8sContext.KubernetesServerID
		}
		if version != "" {
			exprParts = append(exprParts, "'$.version', ?")
			exprArgs = append(exprArgs, version)
			k8sUpdates["version"] = version
		}
		jsonSetSQL := fmt.Sprintf(
			"json_set(CASE WHEN metadata IS NULL OR metadata = '' OR metadata = 'null' THEN '{}' ELSE metadata END, %s)",
			strings.Join(exprParts, ", "),
		)
		if err := db.Transaction(func(tx *gorm.DB) error {
			patch := tx.Model(&connections.Connection{}).
				Where("id = ? AND kind = ? AND deleted_at IS NULL AND status = ?", connectionID, "kubernetes", connections.CONNECTED).
				UpdateColumn("metadata", gorm.Expr(jsonSetSQL, exprArgs...))
			if patch.Error != nil || patch.RowsAffected == 0 {
				return patch.Error
			}
			return tx.Model(&K8sContext{}).
				Where("connection_id = ?", connectionID.String()).
				UpdateColumns(k8sUpdates).Error
		}); err != nil {
			return ErrReconcileServerID(err)
		}
		return nil
	}

	if serverID == "" {
		return nil
	}
	connection, _, err := provider.GetConnectionByID(token, connectionID)
	if err != nil {
		return ErrReconcileServerID(err)
	}
	if connection == nil || connection.Kind != "kubernetes" || connection.Status != connections.CONNECTED {
		return nil
	}
	metadata := connection.Metadata
	if metadata == nil {
		metadata = map[string]interface{}{}
	}
	if persisted, _ := metadata["kubernetesServerId"].(string); persisted == serverID {
		return nil
	}
	metadata["kubernetesServerId"] = serverID
	payload := &connections.ConnectionPayload{
		ID:       connectionID,
		Kind:     connection.Kind,
		MetaData: metadata,
		Status:   connection.Status,
	}
	if _, err := provider.UpdateConnectionById(token, payload, connectionID.String()); err != nil {
		return ErrReconcileServerID(err)
	}
	return nil
}

// FlushMeshSyncData will flush the meshsync data for the passed kubernetes contextID.
// Resource deletion proceeds even when no active user ID is present in context,
// preventing stale cluster resources from leaking on background or unauthenticated deletions.
func FlushMeshSyncData(ctx context.Context, k8sContext K8sContext, provider Provider, eventsChan *Broadcast, userID string, mesheryInstanceID *core.Uuid, log logger.Handler) {
	var mesheryInstanceUUID core.Uuid
	if mesheryInstanceID != nil {
		mesheryInstanceUUID = *mesheryInstanceID
	}
	ctxID := k8sContext.ID
	ctxUUID := uuid.FromStringOrNil(ctxID)
	var userUUID uuid.UUID
	if parsed, err := uuid.FromString(userID); err == nil {
		userUUID = parsed
	}
	// persistAndPublish records e and broadcasts it, as stored, to the user the
	// flush was requested by; with no user, it is only recorded.
	persistAndPublish := func(e *events.Event) {
		var persister SystemEventPersister
		if provider != nil {
			persister = provider
		}
		var broadcaster *Broadcast
		if userUUID != uuid.Nil {
			broadcaster = eventsChan
		}
		if perr := PersistAndPublishSystemEvent(persister, broadcaster, userUUID, e); perr != nil && log != nil {
			log.Error(ErrPersistEvent(perr))
		}
	}

	ctxName := k8sContext.Name
	serverURL := k8sContext.Server
	token, _ := ctx.Value(TokenCtxKey).(string)

	// Resolve the cluster server ID directly from k8sContext if populated.
	var sid string
	if k8sContext.KubernetesServerID != nil {
		sid = k8sContext.KubernetesServerID.String()
	}

	// Retrieve contexts from context; if missing (e.g. background context or connection deletion),
	// load from the provider so cluster reference counting remains accurate.
	k8sctxs, ok := ctx.Value(AllKubeClusterKey).([]*K8sContext)
	if (!ok || len(k8sctxs) == 0) && provider != nil {
		if loaded, err := provider.LoadAllK8sContext(token); err != nil {
			if log != nil {
				log.Error(err)
			}
			return
		} else if len(loaded) > 0 {
			k8sctxs = loaded
			ok = true
		}
	}

	if sid == "" && len(k8sctxs) > 0 {
		for _, k8ctx := range k8sctxs {
			if k8ctx == nil {
				continue
			}
			if k8ctx.ID == ctxID && k8ctx.KubernetesServerID != nil {
				sid = k8ctx.KubernetesServerID.String()
				break
			}
		}
	}

	if sid == "" && provider != nil {
		if storedCtx, err := provider.GetK8sContext(token, ctxID); err == nil && storedCtx.KubernetesServerID != nil {
			sid = storedCtx.KubernetesServerID.String()
		}
	}

	if sid == "" {
		if !ok || len(k8sctxs) == 0 {
			event := events.NewEvent().ActedUpon(ctxUUID).FromSystem(mesheryInstanceUUID).WithSeverity(events.Error).WithCategory("meshsync").WithAction("flush").WithDescription("No Kubernetes context specified, please choose a context from context switcher")
			if userUUID != uuid.Nil {
				event = event.FromOwner(userUUID)
			}
			builtEvent := event.Build()
			persistAndPublish(builtEvent)
		}
		return
	}

	// Counts the reference of the serverID across all active contexts other than the one being deleted.
	// As multiple contexts can refer to the same serverID, only flush if no other active context references it.
	otherRefCount := 0
	for _, k8ctx := range k8sctxs {
		if k8ctx == nil || k8ctx.ID == ctxID {
			continue
		}
		if k8ctx.KubernetesServerID != nil && k8ctx.KubernetesServerID.String() == sid {
			otherRefCount++
		}
	}

	// Flush only when no other active context references this Kubernetes server.
	if otherRefCount == 0 {
		if provider == nil || provider.GetGenericPersister() == nil {
			event := events.NewEvent().ActedUpon(ctxUUID).FromSystem(mesheryInstanceUUID).WithSeverity(events.Error).WithCategory("meshsync").WithAction("flush").WithDescription(fmt.Sprintf("Error flushing MeshSync data for %s", ctxName)).WithMetadata(map[string]interface{}{
				"error": ErrEmptyMeshSyncHandler(),
			})
			if userUUID != uuid.Nil {
				event = event.FromOwner(userUUID)
			}
			builtEvent := event.Build()
			persistAndPublish(builtEvent)
			return
		}

		dbHandler := provider.GetGenericPersister()
		unlock := lockDatabaseHandler(dbHandler)
		err := FlushMeshSyncResourcesForCluster(dbHandler, sid)
		unlock()
		if err != nil {
			event := events.NewEvent().ActedUpon(ctxUUID).FromSystem(mesheryInstanceUUID).WithSeverity(events.Error).WithCategory("meshsync").WithAction("flush").WithDescription(fmt.Sprintf("Error flushing MeshSync data for %s", ctxName)).WithMetadata(map[string]interface{}{
				"error": ErrFlushMeshSyncData(err, ctxName, serverURL),
			})
			if userUUID != uuid.Nil {
				event = event.FromOwner(userUUID)
			}
			builtEvent := event.Build()
			persistAndPublish(builtEvent)
			return
		}

		event := events.NewEvent().ActedUpon(ctxUUID).FromSystem(mesheryInstanceUUID).WithSeverity(events.Informational).WithCategory("meshsync").WithAction("flush").WithDescription(fmt.Sprintf("MeshSync data flushed for context %s", ctxName))
		if userUUID != uuid.Nil {
			event = event.FromOwner(userUUID)
		}
		builtEvent := event.Build()
		// Also add context name, as id is not helpful
		persistAndPublish(builtEvent)
	}
}

func lockDatabaseHandler(db *database.Handler) func() {
	if db != nil && db.Mutex != nil {
		db.Lock()
		return db.Unlock
	}
	return func() {}
}

// FlushMeshSyncResourcesForCluster removes every MeshSync-discovered Kubernetes
// resource that belongs to the given cluster (Kubernetes server) ID, together with
// its child spec, status, object-meta, and key-value rows.
//
// Every child row shares its `id` primary key with the parent KubernetesResource.
// The spec, status, and key-value children carry no cluster_id column of their own
// (only the resource and its object-meta do), so all children are scoped uniformly
// by a single subquery over the resource IDs owned by the cluster. Children are
// deleted before the parent rows so that subquery still resolves to the IDs being
// removed.
//
// Every table name is derived from the GORM models (via Model/Delete) rather than
// hard-coded strings, so a future model rename or naming-strategy change cannot
// silently orphan child rows - the defect this function was extracted to fix, where
// the subqueries referenced a stale "objects" table that no longer existed and left
// child rows behind on every cluster deletion.
func FlushMeshSyncResourcesForCluster(db *database.Handler, clusterID string) error {
	// The embedded *gorm.DB can be nil even when the handler is not, in which case
	// the db.Transaction call below would panic; guard both.
	if db == nil || db.DB == nil {
		return ErrEmptyMeshSyncHandler()
	}

	// Run all deletes in one transaction so a mid-way failure rolls back rather than
	// leaving the cluster partially flushed (e.g. children gone but parents kept).
	return db.Transaction(func(tx *gorm.DB) error {
		// The IDs of the resources being removed; reused as the scoping subquery for
		// every child delete since each child row shares the parent resource's id.
		resourceIDs := tx.Model(&meshsyncmodel.KubernetesResource{}).
			Select("id").
			Where("cluster_id = ?", clusterID)

		// Child rows keyed by the parent resource's id, deleted before the parent so
		// the subquery still resolves.
		for _, child := range meshSyncResourceChildModels() {
			if err := tx.Where("id IN (?)", resourceIDs).Delete(child).Error; err != nil {
				return err
			}
		}

		// Finally remove the parent resources for the cluster.
		return tx.Where("cluster_id = ?", clusterID).Delete(&meshsyncmodel.KubernetesResource{}).Error
	})
}

// meshSyncResourceChildModels lists the MeshSync tables whose rows share their
// parent KubernetesResource's id: labels and annotations, spec, status and object
// meta. Their foreign keys do not cascade (SQLite runs without foreign keys
// enforced, and SET NULL cannot clear a primary key), so every delete of a
// resource must remove these rows itself.
func meshSyncResourceChildModels() []any {
	return []any{
		&meshsyncmodel.KubernetesKeyValue{},
		&meshsyncmodel.KubernetesResourceSpec{},
		&meshsyncmodel.KubernetesResourceStatus{},
		&meshsyncmodel.KubernetesResourceObjectMeta{},
	}
}

// DeleteMeshSyncResourceByID removes one MeshSync resource and every child row
// that shares its id, in a single transaction. It reports whether the resource
// was deleted. If the resource row is absent, child rows are left intact.
//
// The children are deleted before the parent, as in
// FlushMeshSyncResourcesForCluster: their foreign keys are ON DELETE SET NULL on
// their own primary key, so deleting the parent first fails on Postgres, which
// always enforces foreign keys, and nulls the child ids on SQLite when foreign
// keys are enabled.
func DeleteMeshSyncResourceByID(db *database.Handler, id string) (bool, error) {
	return deleteMeshSyncResourceByID(db, id, false)
}

func deleteMeshSyncResourceByID(db *database.Handler, id string, deleteOrphans bool) (bool, error) {
	return deleteMeshSyncResourceWithGuard(db, id, deleteOrphans, nil)
}

func deleteMeshSyncResourceWithGuard(db *database.Handler, id string, deleteOrphans bool, shouldDelete func(tx *gorm.DB) (bool, error)) (bool, error) {
	if db == nil || db.DB == nil {
		return false, ErrEmptyMeshSyncHandler()
	}

	parentDisappeared := stderrors.New("MeshSync resource disappeared during deletion")
	deleted := false
	err := db.Transaction(func(tx *gorm.DB) error {
		if shouldDelete != nil {
			ok, err := shouldDelete(tx)
			if err != nil {
				return err
			}
			if !ok {
				return nil
			}
		}
		if !deleteOrphans {
			var exists int64
			if err := tx.Model(&meshsyncmodel.KubernetesResource{}).Where("id = ?", id).Count(&exists).Error; err != nil {
				return err
			}
			if exists == 0 {
				return nil
			}
		}
		for _, child := range meshSyncResourceChildModels() {
			if err := tx.Where("id = ?", id).Delete(child).Error; err != nil {
				return err
			}
		}
		res := tx.Where("id = ?", id).Delete(&meshsyncmodel.KubernetesResource{})
		if res.Error != nil {
			return res.Error
		}
		deleted = res.RowsAffected > 0
		if !deleted && !deleteOrphans {
			return parentDisappeared
		}
		return nil
	})
	if err == parentDisappeared {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return deleted, nil
}

// RedactCredentials removes sensitive client authentication data and cluster
// secrets in-place, while preserving context identifiers and public endpoint metadata.
func (kc *K8sContext) RedactCredentials() {
	if kc == nil {
		return
	}
	kc.Auth = sql.Map{}
	kc.Cluster = sql.Map{}
}

// Redacted returns a shallow copy of the context with sensitive credentials
// redacted, preserving context identifiers and public endpoint metadata.
func (kc *K8sContext) Redacted() K8sContext {
	if kc == nil {
		return K8sContext{
			Auth:    sql.Map{},
			Cluster: sql.Map{},
		}
	}
	cp := *kc
	cp.RedactCredentials()
	return cp
}

// RedactCredentialsForContext returns a copy of the context with sensitive
// credentials redacted. It preserves backwards compatibility for event metadata
// callers by also clearing identifying fields, and guards against nil dereferences.
func RedactCredentialsForContext(ctx *K8sContext) (redactedContext K8sContext) {
	if ctx == nil {
		return K8sContext{
			Auth:    sql.Map{},
			Cluster: sql.Map{},
		}
	}
	redactedContext = *ctx
	redactedContext.RedactCredentials()
	redactedContext.DeploymentType = ""
	redactedContext.ID = ""
	redactedContext.Name = ""
	redactedContext.Server = ""
	redactedContext.ConnectionID = ""
	redactedContext.KubernetesServerID = nil
	redactedContext.MesheryInstanceID = nil
	return
}

func GenerateK8sClientSet(context *K8sContext, eb *events.EventBuilder, eventMetadata map[string]interface{}, log logger.Handler) (*kubernetes.Client, error) {
	metadata := map[string]interface{}{}

	handler, err := context.GenerateKubeHandler()
	if err != nil {
		eb.WithSeverity(events.Error).WithDescription(fmt.Sprintf("Error connecting with kubernetes context at %s, skipping %s", context.Server, context.Name)).WithMetadata(map[string]interface{}{
			"error": err,
		})
		log.Warn(ErrGenerateK8sHandler(err, context.Name))
		return nil, err
	}

	metadata["error"] = err
	metadata["description"] = fmt.Sprintf("Unable to establish connection with context \"%s\" at %s", context.Name, context.Server)

	eventMetadata[context.Name] = metadata

	return handler, nil
}
