// Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package system

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/pkg/errors"
	apiextension "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	meshkitkube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	controllerConfig "sigs.k8s.io/controller-runtime/pkg/client/config"

	"github.com/meshery/meshery-operator/api/v1alpha1"
)

var (
	// forceDelete used to clean-up meshery resources forcefully
	forceDelete bool
)

var stopUsageMsg = "Usage: mesheryctl system stop [flags]\nRun 'mesheryctl system stop --help' to see detailed help message."

// stopCmd represents the stop command
var stopCmd = &cobra.Command{
	Use:   "stop",
	Short: "Stop Meshery",
	Long: `Stop all Meshery containers / remove all Meshery resources.
	Find more information at: https://docs.meshery.io/reference/mesheryctl/system/stop`,
	Example: `
// Stop Meshery
mesheryctl system stop

// Reset Meshery's configuration file to default settings.
mesheryctl system stop --reset

// (optional) keep the Meshery namespace during uninstallation
mesheryctl system stop --keep-namespace

// Stop Meshery forcefully (use it when system stop doesn't work)
mesheryctl system stop --force
	`,
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", stopUsageMsg))
		}
		return nil
	},
	PreRunE: func(cmd *cobra.Command, args []string) error {
		if ctx := cmd.Context(); ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		//Check prerequisite
		hcOptions := &HealthCheckOptions{
			IsPreRunE:  true,
			PrintLogs:  false,
			Subcommand: cmd.Use,
		}
		hc, err := NewHealthChecker(hcOptions)
		if err != nil {
			return ErrHealthCheckFailed(err)
		}
		return hc.RunPreflightHealthChecks()
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := stopContext(cmd.Context()); err != nil {
			return errors.Wrap(err, utils.SystemError("failed to stop Meshery"))
		}
		return nil
	},
}

var userResponse bool

// stop stops Meshery without a caller-supplied context.
func stop() error {
	return stopContext(context.Background())
}

// interruptibleContext returns a context that is canceled when ctx is done or
// on the first interrupt. Once canceled, default interrupt handling is
// restored so a further interrupt still terminates the process while a step
// that does not observe the context is running.
func interruptibleContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := signal.NotifyContext(ctx, os.Interrupt)
	context.AfterFunc(ctx, cancel)
	return ctx, cancel
}

// stopContext stops Meshery with the caller's context.
func stopContext(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// Get viper instance used for context
	mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
	if err != nil {
		return errors.Wrap(err, "error processing config")
	}

	// if a temp context is set using the -c flag, use it as the current context
	err = mctlCfg.SetCurrentContext(tempContext)
	if err != nil {
		return errors.Wrap(err, "failed to retrieve current-context")
	}

	currCtx, err := mctlCfg.GetCurrentContext()
	if err != nil {
		return err
	}

	// An unsupported platform would otherwise be reported as "not running".
	if err := validatePlatform(currCtx.GetPlatform()); err != nil {
		return err
	}

	ok, err := utils.AreMesheryComponentsRunning(currCtx.GetPlatform())
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// if --force passed possibly no deployments running but other stale resource present
	if !ok && !forceDelete {
		utils.Log.Info("Meshery resources are not running. Nothing to stop.")
		// --reset only rewrites the meshconfig, so it applies even when
		// nothing is running.
		return resetMeshconfigIfRequested()
	}

	switch currCtx.GetPlatform() {
	case platformDocker:
		// if the platform is docker, then stop all the running containers
		if _, err := os.Stat(utils.MesheryFolder); os.IsNotExist(err) {
			if err := os.Mkdir(utils.MesheryFolder, 0777); err != nil {
				return ErrCreateDir(err, utils.MesheryFolder)
			}
		}

		utils.Log.Info("Stopping Meshery resources...")

		ctx, cancel := interruptibleContext(ctx)
		defer cancel()

		// Use compose library instead of exec.Command
		composeClient, err := utils.NewComposeClient()
		if err != nil {
			return utils.ErrDockerComposeClient(err)
		}

		// Stop all Docker containers
		if err := composeClient.Stop(ctx, utils.DockerComposeFile); err != nil {
			return utils.ErrDockerComposeStop(err)
		}

		// Remove all Docker containers
		if err := composeClient.Remove(ctx, utils.DockerComposeFile); err != nil {
			return ErrStopMeshery(err)
		}
		utils.Log.Info("Meshery resources is stopped.")
	case platformKubernetes:
		client, err := meshkitkube.New([]byte(""))
		if err != nil {
			return err
		}
		if client == nil {
			return ErrStopMeshery(errors.New("client is nil"))
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		// if the platform is kubernetes, stop the deployment by uninstalling the helm charts
		userResponse = false
		if utils.SilentFlag {
			userResponse = true
		} else {
			// ask user for confirmation
			userResponse, err = utils.AskForConfirmationContext(ctx, "Meshery deployments will be deleted from your cluster. Are you sure you want to continue")
			if err != nil {
				return err
			}
		}

		if err := ctx.Err(); err != nil {
			return err
		}
		if !userResponse {
			utils.Log.Info("Stop aborted.")
			return nil
		}

		utils.Log.Info("Stopping Meshery resources...")

		// Delete the CR instances for brokers and meshsyncs
		// this needs to be executed before deleting the helm release, or the CR instances cannot be found for some reason
		crCtx, stopCRInterrupts := interruptibleContext(ctx)
		err = invokeDeleteCRs(crCtx, client)
		stopCRInterrupts()
		if err != nil {
			return err
		}

		// Keep default interrupt handling during Helm uninstall and force cleanup.
		if err := ctx.Err(); err != nil {
			return err
		}

		if forceDelete {
			if err = utils.ForceCleanupCluster(); err != nil {
				return err
			}
		} else {
			// DryRun helm release uninstallation with helm pkg
			// if err = client.ApplyHelmChart(meshkitkube.ApplyHelmChartConfig{
			// 	Namespace: utils.MesheryNamespace,
			// 	ChartLocation: meshkitkube.HelmChartLocation{
			// 		Repository: utils.HelmChartURL,
			// 		Chart:      utils.HelmChartName,
			// 	},
			// 	Action: meshkitkube.UNINSTALL,
			// 	DryRun: true,
			// }); err != nil {
			// 	// Dry run failed, in such case; fallback to force cleanup
			// 	if err = utils.ForceCleanupCluster(); err != nil {
			// 		return errors.Wrap(err, "cannot stop Meshery")
			// 	}
			// }

			// Dry run passed; now delete meshery components with the helm pkg
			err := applyHelmCharts(client, currCtx, currCtx.GetVersion(), false, meshkitkube.UNINSTALL, "", "")
			if err != nil {
				return errors.Wrap(err, "cannot stop Meshery")
			}
		}

		// Delete the CRDs for brokers and meshsyncs
		deleteCtx, stopDeleteInterrupts := interruptibleContext(ctx)
		defer stopDeleteInterrupts()
		if err = invokeDeleteCRDs(deleteCtx); err != nil {
			return err
		}

		if !utils.KeepNamespace {
			utils.Log.Info("Deleting Meshery Namespace...")
			if err = deleteNs(deleteCtx, utils.MesheryNamespace, client.KubeClient); err != nil {
				return err
			}
			// The namespace wait does not observe ctx; restore default
			// interrupt handling for it.
			stopDeleteInterrupts()
			// Wait for the namespace to be deleted
			deleted, err := utils.CheckMesheryNsDelete()
			if err != nil || !deleted {
				utils.Log.Info("Meshery is taking too long to stop.\nPlease check the status of the pods by executing “mesheryctl system status”.")
			} else {
				utils.Log.Info("Meshery resources are stopped.")
			}
		} else {
			utils.Log.Info("Meshery resources are stopped.")
		}
	}

	return resetMeshconfigIfRequested()
}

// resetMeshconfigIfRequested resets the meshconfig to default settings when
// --reset is set.
func resetMeshconfigIfRequested() error {
	if !utils.ResetFlag {
		return nil
	}
	if err := resetMesheryConfig(""); err != nil {
		return ErrResetMeshconfig(err)
	}
	return nil
}

// invokeDeleteCRs is a wrapper of deleteCR to delete CR instances (brokers and meshsyncs)
func invokeDeleteCRs(ctx context.Context, client *meshkitkube.Client) error {
	if client == nil {
		return ErrStopMeshery(errors.New("client is nil"))
	}
	const (
		brokerResourceName   = "brokers"
		brokerInstanceName   = "meshery-broker"
		meshsyncResourceName = "meshsyncs"
		meshsyncInstanceName = "meshery-meshsync"
	)

	if err := deleteCR(ctx, brokerResourceName, brokerInstanceName, client); err != nil {
		err = ErrStopMeshery(errors.Wrap(err, "cannot delete CR "+brokerInstanceName))
		if !forceDelete {
			return err
		}

		utils.Log.Debug(err)
	}

	if err := deleteCR(ctx, meshsyncResourceName, meshsyncInstanceName, client); err != nil {
		err = ErrStopMeshery(errors.Wrap(err, "cannot delete CR "+meshsyncInstanceName))
		if !forceDelete {
			return err
		}

		utils.Log.Debug(err)
	}

	return ctx.Err()
}

// deleteCR deletes the specified CR instance in the cluster
func deleteCR(ctx context.Context, resourceName, instanceName string, client *meshkitkube.Client) error {
	if client == nil {
		return errors.New("client is nil")
	}
	err := client.DynamicKubeClient.Resource(schema.GroupVersionResource{
		Group:    v1alpha1.GroupVersion.Group,
		Version:  v1alpha1.GroupVersion.Version,
		Resource: resourceName,
	}).Namespace(utils.MesheryNamespace).Delete(ctx, instanceName, metav1.DeleteOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

// invokeDeleteCRDs is a wrapper of deleteCRD to delete CRDs (brokers and meshsyncs)
func invokeDeleteCRDs(ctx context.Context) error {
	return invokeDeleteCRDsWith(ctx,
		controllerConfig.GetConfig,
		func(cfg *rest.Config) (apiextension.Interface, error) {
			return apiextension.NewForConfig(cfg)
		},
	)
}

func invokeDeleteCRDsWith(
	ctx context.Context,
	getConfig func() (*rest.Config, error),
	newClient func(*rest.Config) (apiextension.Interface, error),
) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	const (
		brokerCRDName   = "brokers.meshery.io"
		meshsyncCRDName = "meshsyncs.meshery.io"
	)

	// skip aborts the CRD cleanup: fatal unless --force is set.
	skip := func(err error) error {
		err = ErrStopMeshery(errors.Wrap(err, "cannot invoke delete CRDs"))
		if !forceDelete {
			return err
		}
		// The CRDs stay in the cluster, so make the skipped cleanup visible.
		utils.Log.Warn(err)
		return ctx.Err()
	}

	cfg, err := getConfig()
	if err != nil {
		return skip(err)
	}
	if cfg == nil {
		return skip(errors.New("kubeconfig is nil"))
	}

	client, err := newClient(cfg)
	if err != nil {
		return skip(err)
	}
	if client == nil {
		return skip(errors.New("apiextensions client is nil"))
	}

	for _, crdName := range []string{brokerCRDName, meshsyncCRDName} {
		if err = deleteCRD(ctx, crdName, client); err != nil {
			err = ErrStopMeshery(errors.Wrap(err, "cannot delete CRD "+crdName))
			if !forceDelete {
				return err
			}

			utils.Log.Debug(err)
		}
	}

	return ctx.Err()
}

// deleteCRD deletes the specified CRD in the cluster
func deleteCRD(ctx context.Context, name string, client apiextension.Interface) error {
	if client == nil {
		return errors.New("apiextensions client is nil")
	}
	err := client.ApiextensionsV1().CustomResourceDefinitions().Delete(ctx, name, metav1.DeleteOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

func deleteNs(ctx context.Context, ns string, client *kubernetes.Clientset) error {
	if client == nil {
		return ErrStopMeshery(errors.New("client is nil"))
	}
	return client.CoreV1().Namespaces().Delete(ctx, ns, metav1.DeleteOptions{})
}

func init() {
	stopCmd.Flags().BoolVarP(&utils.ResetFlag, "reset", "", false, "(optional) reset Meshery's configuration file to default settings.")
	stopCmd.Flags().BoolVar(&utils.KeepNamespace, "keep-namespace", false, "(optional) keep the Meshery namespace during uninstallation")
	stopCmd.Flags().BoolVar(&forceDelete, "force", false, "(optional) uninstall Meshery resources forcefully")
}
