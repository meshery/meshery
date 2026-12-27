package resolver

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/meshery/meshery/server/internal/graphql/model"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/utils/kubernetes/describe"
)

func (r *Resolver) getAvailableNamespaces(ctx context.Context, provider models.Provider, k8sClusterIDs []string) ([]*model.NameSpace, error) {
	var cids []string
	if len(k8sClusterIDs) != 0 {
		cids = k8sClusterIDs
	} else {
		r.Log.Error(ErrEmptyCurrentK8sContext)
		return nil, ErrEmptyCurrentK8sContext
	}
	// resourceobjects := make([]meshsyncmodel.ResourceObjectMeta, 0)
	namespaces, err := model.SelectivelyFetchNamespaces(cids, provider)
	if err != nil {
		r.Log.Error(ErrGettingNamespace(err))
		return nil, err
	}

	modelnamespaces := make([]*model.NameSpace, 0)

	for _, ns := range namespaces {
		modelnamespaces = append(modelnamespaces, &model.NameSpace{
			Namespace: ns,
		})
	}
	return modelnamespaces, nil
}

// errMultipleK8sContexts is returned when no k8scontextID is given and more than
// one Kubernetes context is available, so the target cluster is ambiguous.
var errMultipleK8sContexts = errors.New("multiple Kubernetes contexts are available, k8scontextID must be specified")

func resolveKubectlDescribeContext(ctx context.Context, k8scontextID *string) (models.K8sContext, error) {
	var ctxID string
	if k8scontextID != nil {
		ctxID = strings.TrimSpace(*k8scontextID)
	}

	if ctxID != "" {
		allContexts, _ := ctx.Value(models.AllKubeClusterKey).([]*models.K8sContext)
		for _, kctx := range allContexts {
			if kctx != nil && kctx.ID == ctxID {
				return *kctx, nil
			}
		}
		return models.K8sContext{}, fmt.Errorf("kubernetes context %q not found", ctxID)
	}

	if selected, ok := ctx.Value(models.KubeClustersKey).([]models.K8sContext); ok && len(selected) > 0 {
		if len(selected) > 1 {
			return models.K8sContext{}, errMultipleK8sContexts
		}
		return selected[0], nil
	}

	var available []models.K8sContext
	if allContexts, ok := ctx.Value(models.AllKubeClusterKey).([]*models.K8sContext); ok {
		for _, kctx := range allContexts {
			if kctx != nil {
				available = append(available, *kctx)
			}
		}
	}
	switch len(available) {
	case 0:
		return models.K8sContext{}, ErrEmptyCurrentK8sContext
	case 1:
		return available[0], nil
	default:
		return models.K8sContext{}, errMultipleK8sContexts
	}
}

func (r *Resolver) getKubectlDescribe(ctx context.Context, name, kind, namespace string, k8scontextID *string) (*model.KctlDescribeDetails, error) {
	var ResourceMap = map[string]describe.DescribeType{
		"pod":                       describe.Pod,
		"deployment":                describe.Deployment,
		"job":                       describe.Job,
		"cronjob":                   describe.CronJob,
		"statefulset":               describe.StatefulSet,
		"daemonset":                 describe.DaemonSet,
		"replicaset":                describe.ReplicaSet,
		"secret":                    describe.Secret,
		"service":                   describe.Service,
		"serviceaccount":            describe.ServiceAccount,
		"node":                      describe.Node,
		"limitrange":                describe.LimitRange,
		"resourcequota":             describe.ResourceQuota,
		"persistentvolume":          describe.PersistentVolume,
		"persistentvolumeclaim":     describe.PersistentVolumeClaim,
		"namespace":                 describe.Namespace,
		"endpoints":                 describe.Endpoints,
		"configmap":                 describe.ConfigMap,
		"priorityclass":             describe.PriorityClass,
		"ingress":                   describe.Ingress,
		"role":                      describe.Role,
		"clusterrole":               describe.ClusterRole,
		"rolebinding":               describe.RoleBinding,
		"clusterrolebinding":        describe.ClusterRoleBinding,
		"networkpolicy":             describe.NetworkPolicy,
		"replicationcontroller":     describe.ReplicationController,
		"certificatesigningrequest": describe.CertificateSigningRequest,
		"endpointslice":             describe.EndpointSlice,
	}

	// A missing kind would otherwise fall back to the zero DescribeType, which
	// is describe.Service, and describe a Service that shares the name.
	describeType, ok := ResourceMap[strings.ToLower(kind)]
	if !ok {
		err := ErrUnsupportedDescribeKind(kind)
		if r.Log != nil {
			r.Log.Error(err)
		}
		return nil, err
	}

	options := describe.DescriberOptions{
		Name:      name,
		Namespace: namespace,
		Type:      describeType,
	}

	k8scontext, err := resolveKubectlDescribeContext(ctx, k8scontextID)
	if err != nil {
		if r.Log != nil {
			r.Log.Error(err)
		}
		return nil, err
	}

	client, err := k8scontext.GenerateKubeHandler()
	if err != nil {
		if r.Log != nil {
			r.Log.Error(model.ErrMesheryClient(err))
		}
		return nil, err
	}
	if client == nil || client.KubeClient == nil {
		if r.Log != nil {
			r.Log.Error(ErrNilClient)
		}
		return nil, ErrNilClient
	}

	details, err := describe.Describe(client, options)
	if err != nil {
		if r.Log != nil {
			r.Log.Error(ErrKubectlDescribe(err))
		}
		return nil, err
	}

	return &model.KctlDescribeDetails{
		Describe: &details,
	}, nil
}
