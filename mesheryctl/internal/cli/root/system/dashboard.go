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
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitutils "github.com/meshery/meshkit/utils"
	meshkitkube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// cmdDashboardFlags holds the flag values for the dashboard command.
type cmdDashboardFlags struct {
	PortForward bool `json:"port-forward" validate:"boolean"`
	Port        int  `json:"port" validate:"omitempty"`
	SkipBrowser bool `json:"skip-browser" validate:"boolean"`
}

var dashboardCmdFlags cmdDashboardFlags

// dashboardOptions holds values for command line flags that apply to the dashboard
// command.
type dashboardOptions struct {
	host    string // Host on which server is running inside the pod
	port    int    // The default port on which Meshery service is listening
	podPort int    // Port on which server is running inside the pod
}

// newDashboardOptions initializes dashboard options with default
// values for host, port, and which dashboard to show. Also, set
// max wait time duration for 300 seconds for the dashboard to
// become available
//
// These options may be overridden on the CLI at run-time
func newDashboardOptions() *dashboardOptions {
	return &dashboardOptions{
		host:    utils.MesheryDefaultHost,
		port:    utils.MesheryDefaultPort,
		podPort: 8080,
	}
}

var dashboardUsageMsg = "Usage: mesheryctl system dashboard [flags]\nRun 'mesheryctl system dashboard --help' to see detailed help message"

var dashboardCmd = &cobra.Command{
	Use:   "dashboard",
	Short: "Open Meshery UI in browser.",
	Long: `Open Meshery UI in browser.
	Find more information at: https://docs.meshery.io/reference/mesheryctl/system/dashboard`,
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("unexpected argument(s)\n\n%s", dashboardUsageMsg))
		}
		return nil
	},
	Example: `
// Open Meshery UI in browser
mesheryctl system dashboard

// Open Meshery UI in browser and use port-forwarding (if default port is taken already)
mesheryctl system dashboard --port-forward

// Open Meshery UI in browser and use port-forwarding, listen on port 9081 locally, forwarding traffic to meshery server in the pod
mesheryctl system dashboard --port-forward -p 9081

// (optional) skip opening of MesheryUI in browser.
mesheryctl system dashboard --skip-browser

Note: Meshery's web-based user interface is embedded in Meshery Server and is available as soon as Meshery starts. The location and port that Meshery UI is exposed varies depending upon your mode of deployment. See accessing \"Meshery UI\" for additional deployment-specific options: https://docs.meshery.io/installation/accessing-meshery-ui.`,

	PreRunE: func(cmd *cobra.Command, args []string) error {
		// validate flags
		if err := mesheryctlflags.ValidateCmdFlags(cmd, &dashboardCmdFlags); err != nil {
			return err
		}
		// check if meshery is running or not
		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}
		// if a temp context is set using the -c flag, use it as the current context
		if err := mctlCfg.SetCurrentContext(tempContext); err != nil {
			return ErrGetCurrentContext(err)
		}
		currCtx, err := mctlCfg.GetCurrentContext()
		if err != nil {
			return ErrGetCurrentContext(err)
		}
		running, err := utils.IsMesheryRunning(currCtx)
		if err != nil {
			return err
		}
		if !running {
			return utils.ErrMesheryServerNotRunning(currCtx.GetPlatform())
		}

		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}
		// if a temp context is set using the -c flag, use it as the current context
		if err := mctlCfg.SetCurrentContext(tempContext); err != nil {
			return ErrGetCurrentContext(err)
		}
		currCtx, err := mctlCfg.GetCurrentContext()
		if err != nil {
			return ErrGetCurrentContext(err)
		}
		utils.Log.Debugf("Fetching Meshery-UI endpoint for platform: %s", currCtx.GetPlatform())
		switch currCtx.GetPlatform() {
		case platformDocker:
			if dashboardCmdFlags.PortForward {
				utils.Log.Warn(fmt.Errorf("--port-forward is not supported using Docker as Meshery's deployment platform"))
			}
		case platformKubernetes:
			client, err := meshkitkube.New([]byte(""))
			if err != nil {
				return err
			}

			// Run port forwarding for accessing Meshery UI
			if dashboardCmdFlags.PortForward {
				options := newDashboardOptions()

				signals := make(chan os.Signal, 1)
				signal.Notify(signals, os.Interrupt)
				defer signal.Stop(signals)

				portforward, err := utils.NewPortForward(
					commandContext(cmd),
					client,
					utils.MesheryNamespace,
					"meshery",
					options.host,
					dashboardCmdFlags.Port,
					options.podPort,
					false,
				)
				if err != nil {
					return ErrInitPortForward(err)
				}

				if err = portforward.Init(); err != nil {
					if !utils.IsPortBusyError(err) || cmd.Flags().Changed("port") {
						return ErrRunPortForward(err)
					}
					requestedPort := dashboardCmdFlags.Port
					utils.Log.Warnf("Default port %d is already in use. Falling back to an available port...", requestedPort)
					utils.Log.Debugf("Port-forward listener error: %v", err)
					portforward, err = utils.NewPortForward(
						commandContext(cmd), client, utils.MesheryNamespace, "meshery",
						options.host, 0, options.podPort, false,
					)
					if err != nil {
						return ErrInitPortForward(err)
					}
					if err = portforward.Init(); err != nil {
						return ErrRunPortForward(err)
					}
					utils.Log.Infof("Using ephemeral port %d instead of requested port %d", portforward.LocalPort(), requestedPort)
				}
				utils.Log.Info("Port-forwarding for Meshery UI...")

				mesheryURL := portforward.URLFor("")

				// ticker for keeping connection alive with pod each 10 seconds
				ticker := time.NewTicker(10 * time.Second)
				go func() {
					for {
						select {
						case <-signals:
							portforward.Stop()
							ticker.Stop()
							return
						case <-ticker.C:
							keepConnectionAlive(mesheryURL)
						}
					}
				}()
				utils.Log.Infof("Forwarding port %v -> %v", options.podPort, portforward.LocalPort())
				openMesheryUI(mesheryURL, "")

				<-portforward.GetStop()
				return nil
			}

			var mesheryEndpoint string
			endpoint, err := utils.GetMesheryEndpoint(commandContext(cmd), client)
			if err != nil {
				utils.Log.Debugf("Error while GetMesheryEndpoint\n- Endpoint: %v\n- Error: %v", endpoint, err)
				return err //the func return a meshkit error
			}

			mesheryEndpoint, err = resolveMesheryEndpoint(endpoint, client.RestConfig.Host)
			if err != nil {
				return err
			}
			utils.Log.Debugf("Set Meshery Endpoint: %s", mesheryEndpoint)
			currCtx.SetEndpoint(mesheryEndpoint)

			err = config.UpdateContextInConfig(currCtx, mctlCfg.GetCurrentContextName())
			if err != nil {
				return err
			}

		}

		openMesheryUI(currCtx.GetEndpoint(), "\n\nOr run `mesheryctl system dashboard --port-forward` to access Meshery UI via port-forwarding.")

		return nil
	},
}

// commandContext returns cmd.Context() when available, falling back to
// context.Background() for internal callers such as `system start` that
// invoke RunE without a Cobra command or initialized context.
func commandContext(cmd *cobra.Command) context.Context {
	if cmd != nil && cmd.Context() != nil {
		return cmd.Context()
	}
	return context.Background()
}

const (
	keepAliveTimeout       = 5 * time.Second
	keepAliveMaxDrainBytes = 64 * 1024
)

// keepAliveClient bounds keepConnectionAlive requests with an explicit timeout
// while delegating to http.DefaultTransport when Transport is nil.
var keepAliveClient = &http.Client{Timeout: keepAliveTimeout}

// keepConnectionAlive sends a periodic HTTP GET request to prevent port-forwarding timeouts and ensures the response body is drained and safely closed.
func keepConnectionAlive(url string) {
	resp, err := keepAliveClient.Get(url)
	if err != nil {
		if utils.Log != nil {
			utils.Log.Debugf("connection request failed %v", err)
		}
		return
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, keepAliveMaxDrainBytes))
		utils.SafeClose(resp.Body)
	}()
	if utils.Log != nil {
		utils.Log.Debug("connection request success")
	}
}

// tcpCheck checks TCP connectivity to a formatted host:port address (with IPv6
// hosts bracketed via net.JoinHostPort). Tests replace it.
var tcpCheck = func(addr string) bool {
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// formatHostPort formats a host and port using net.JoinHostPort so IPv6 hosts
// are properly bracketed (e.g. "[::1]:9081") without double-bracketing.
func formatHostPort(host string, port int32) string {
	return net.JoinHostPort(strings.Trim(host, "[]"), strconv.Itoa(int(port)))
}

// resolveMesheryEndpoint returns a reachable Meshery endpoint URL, preferring
// the internal endpoint and falling back to the external endpoint or the
// Kubernetes API host. Returns an error reporting the tried endpoints if none
// are reachable.
func resolveMesheryEndpoint(endpoint *meshkitutils.Endpoint, restConfigHost string) (string, error) {
	if endpoint == nil {
		return "", ErrMesheryEndpointUnreachable("Meshery endpoint is nil")
	}

	var tried []string

	if endpoint.Internal != nil && endpoint.Internal.Address != "" && endpoint.Internal.Port != 0 {
		addr := formatHostPort(endpoint.Internal.Address, endpoint.Internal.Port)
		if tcpCheck(addr) {
			return fmt.Sprintf("%s://%s", utils.EndpointProtocol, addr), nil
		}
		tried = append(tried, fmt.Sprintf("internal %s", addr))
	}

	if endpoint.External != nil && endpoint.External.Port != 0 {
		if endpoint.External.Address != "" {
			addr := formatHostPort(endpoint.External.Address, endpoint.External.Port)
			if tcpCheck(addr) {
				return fmt.Sprintf("%s://%s", utils.EndpointProtocol, addr), nil
			}
			tried = append(tried, fmt.Sprintf("external %s", addr))
		}

		if u, err := url.Parse(restConfigHost); err == nil && u.Hostname() != "" {
			addr := formatHostPort(u.Hostname(), endpoint.External.Port)
			if tcpCheck(addr) {
				return fmt.Sprintf("%s://%s", utils.EndpointProtocol, addr), nil
			}
			tried = append(tried, fmt.Sprintf("API host %s", addr))
		}
	}

	if len(tried) == 0 {
		return "", ErrMesheryEndpointUnreachable("No internal or external endpoint is available")
	}
	if len(tried) == 1 && strings.HasPrefix(tried[0], "internal ") {
		return "", ErrMesheryEndpointUnreachable(fmt.Sprintf("Tried %s (unreachable) and no external endpoint is available", tried[0]))
	}
	return "", ErrMesheryEndpointUnreachable(fmt.Sprintf("Tried endpoints are unreachable: %s", strings.Join(tried, ", ")))
}

// navigateToBrowser opens a URL in the default browser. Tests replace it.
var navigateToBrowser = utils.NavigateToBrowser

// openMesheryUI opens the Meshery UI at mesheryURL in the default browser,
// unless --skip-browser is set, and tells the user where to find it either
// way. hint is added to the message shown when the browser can't be opened.
func openMesheryUI(mesheryURL, hint string) {
	if dashboardCmdFlags.SkipBrowser {
		utils.Log.Infof("Meshery UI available at: %s", mesheryURL)
		return
	}

	utils.Log.Infof("Opening Meshery UI in browser at %s", mesheryURL)
	if err := navigateToBrowser(mesheryURL); err != nil {
		utils.Log.Warnf("Failed to open Meshery UI in your browser, please point your browser to %s to access Meshery UI.%s", mesheryURL, hint)
	}
}

func init() {
	dashboardCmd.Flags().BoolVarP(&dashboardCmdFlags.PortForward, "port-forward", "", false, "(optional) Use port forwarding to access Meshery UI")
	dashboardCmd.Flags().IntVarP(&dashboardCmdFlags.Port, "port", "p", 9081, "(optional) Local port for forwarding to the server in the Pod. If the default port is in use and --port is not specified, an available port is chosen.")

	dashboardCmd.Flags().BoolVarP(&dashboardCmdFlags.SkipBrowser, "skip-browser", "", false, "(optional) skip opening of MesheryUI in browser.")
}
