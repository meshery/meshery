// not in use
package utils

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/meshery/meshery/server/helpers"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
)

const defaultK8sRequestTimeout = 30 * time.Second

func withDefaultK8sTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, defaultK8sRequestTimeout)
}

// CreateK8sResource takes a dynamic client and resource info and tries to create
// that resource. If ctx has no deadline, a 30s default timeout is applied.
//
// If a resource already exists and has the label controller set to "meshery"
// then it will try to update the resource.
//
// If a resource exists but does not have the label then the function will return an error
// however if force parameter is set to true then it will replace that resource with a new
// resource with the appropriate labels
//
// It will add labels to the resources:
//
//	"controller": "meshery"
//	"source" : "pattern"
func CreateK8sResource(
	ctx context.Context,
	client dynamic.Interface,
	group,
	version,
	resource string,
	object interface{},
	force bool,
	log logger.Handler,
) error {
	ctx, cancel := withDefaultK8sTimeout(ctx)
	defer cancel()

	resourceByt, err := json.Marshal(object)
	if err != nil {
		return fmt.Errorf("failed to convert given resource into json object")
	}

	resourceMap := map[string]interface{}{}
	if err := json.Unmarshal(resourceByt, &resourceMap); err != nil {
		return fmt.Errorf("failed to convert given resource into json object")
	}

	obj := &unstructured.Unstructured{Object: resourceMap}

	obj.SetLabels(helpers.MergeStringMaps(obj.GetLabels(), map[string]string{
		"controller": "meshery",
		"source":     "pattern",
	}))

	gvr := schema.GroupVersionResource{
		Group:    group,
		Version:  version,
		Resource: resource,
	}

	// Create namespace (skip for cluster-scoped resources)
	if namespace := obj.GetNamespace(); namespace != "" {
		if err := CreateNamespace(ctx, client, namespace); err != nil {
			return err
		}
	}

	if _, err := client.
		Resource(gvr).
		Namespace(obj.GetNamespace()).
		Create(ctx, obj, metav1.CreateOptions{
			FieldManager: "meshery",
		}); err != nil {
		if !errors.IsAlreadyExists(err) {
			err = models.ErrCreateResourceEntry(err)
			log.Error(err)
			return err
		}

		// If the resource already exists then check if it maintained by meshery
		// If the resource is maintained by meshery then update the resource
		// else replace the existing resource with new iff "force" is set to true
		prevObj, err := client.
			Resource(gvr).
			Namespace(obj.GetNamespace()).
			Get(ctx, obj.GetName(), metav1.GetOptions{})
		if err != nil {
			err = models.ErrGetResource(err, obj.GetName(), obj.GetNamespace())
			log.Error(err)
			return err
		}

		prevObjLables := prevObj.GetLabels()
		if prevObjLables["controller"] != "meshery" {
			if force {
				log.Info("resource not maintained by \"meshery\" - force recreating")
				if err := client.
					Resource(gvr).
					Namespace(obj.GetNamespace()).
					Delete(ctx, obj.GetName(), metav1.DeleteOptions{}); err != nil {
					err = models.ErrDeleteResource(err, obj.GetName(), obj.GetNamespace())
					log.Error(err)
					return err
				}

				if _, err := client.
					Resource(gvr).
					Namespace(obj.GetNamespace()).
					Create(ctx, obj, metav1.CreateOptions{
						FieldManager: "meshery",
					}); err != nil {
					err = models.ErrRecreateResource(err, obj.GetName(), obj.GetNamespace())
					log.Error(err)
					return err
				}

				// Force recreate succeeded - return success instead of falling through to error
				return nil
			}

			err = models.ErrCreateResourceEntry(fmt.Errorf("failed to create resource: %s - resource already exists and is not maintained by \"meshery\"", obj.GetName()))
			log.Error(err)
			return err
		}

		if _, err := client.
			Resource(gvr).
			Namespace(obj.GetNamespace()).
			Patch(ctx, obj.GetName(), types.MergePatchType, resourceByt, metav1.PatchOptions{
				FieldManager: "meshery",
			}); err != nil {
			err = models.ErrUpdateResource(obj.GetName(), obj.GetNamespace())
			log.Error(err)
			return err
		}
	}

	return nil
}

// DeleteK8sResource deletes the given kubernetes resource.
// If ctx has no deadline, a 30s default timeout is applied.
func DeleteK8sResource(
	ctx context.Context,
	client dynamic.Interface,
	group,
	version,
	resource,
	namespace,
	name string,
) error {
	ctx, cancel := withDefaultK8sTimeout(ctx)
	defer cancel()

	return client.
		Resource(schema.GroupVersionResource{
			Group:    group,
			Version:  version,
			Resource: resource,
		}).
		Namespace(namespace).
		Delete(ctx, name, metav1.DeleteOptions{})
}

// CreateNamespace creates a new Kubernetes namespace with the given name.
// If ctx has no deadline, a 30s default timeout is applied.
// It uses the dynamic client to create the namespace and returns an error if the creation fails.
func CreateNamespace(ctx context.Context, client dynamic.Interface, namespace string) error {
	ctx, cancel := withDefaultK8sTimeout(ctx)
	defer cancel()
	ns := v1.Namespace{
		TypeMeta: metav1.TypeMeta{
			APIVersion: "v1",
			Kind:       "Namespace",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name: namespace,
		},
	}

	data, err := json.Marshal(ns)
	if err != nil {
		return err
	}

	if _, err := client.Resource(schema.GroupVersionResource{
		Group:    "",
		Version:  "v1",
		Resource: "namespaces",
	}).Patch(ctx, namespace, types.ApplyPatchType, data, metav1.PatchOptions{
		FieldManager: "meshery",
	}); err != nil {
		return err
	}

	return nil
}
