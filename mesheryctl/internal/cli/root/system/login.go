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
	"crypto/tls"
	stderrors "errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitErrors "github.com/meshery/meshkit/errors"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

type cmdSystemLoginFlags struct {
	Provider string `json:"provider" validate:"omitempty"`
}

var systemLoginFlags cmdSystemLoginFlags

var loginUsageMsg = "Usage: mesheryctl system login [flags]\nRun 'mesheryctl system login --help' to see detailed help message"

var loginCmd = &cobra.Command{
	Use:   "login",
	Short: "Authenticate to a Meshery Server",
	Long: `
Authenticate to the Local or a Remote Provider of a Meshery Server

The authentication mode is web-based browser flow`,
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("unexpected argument(s): %q\n\n%s", args, loginUsageMsg))
		}
		return nil
	},
	Example: `
// Login with the Meshery Provider of your choice: the Local Provider or a Remote Provider.
mesheryctl system login

// Login with the Meshery Provider by specifying it via -p or --provider flag.
mesheryctl system login -p Meshery
	`,
	PreRunE: func(cmd *cobra.Command, args []string) error {
		return mesheryctlflags.ValidateCmdFlags(cmd, &systemLoginFlags)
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

		var tokenData []byte
		if systemLoginFlags.Provider != "" {
			var provider = systemLoginFlags.Provider
			tokenData, err = utils.InitiateLogin(mctlCfg, provider)
		} else {
			tokenData, err = utils.InitiateLogin(mctlCfg, "")
		}

		if err != nil {
			// A structured MeshKit error (for example an unknown --provider or
			// an invalid /api/token response) already names its cause and
			// remediation; wrapping it as a connectivity failure would mislabel it.
			// It is returned without logging: the root command prints it once.
			var structured *meshkitErrors.Error
			if stderrors.As(err, &structured) {
				return err
			}
			var transportErr *url.Error
			if stderrors.As(err, &transportErr) {
				// A malformed endpoint or provider URL never reached the network.
				// Report only the cause, because the URL can hold a password.
				if transportErr.Op == "parse" {
					return utils.ErrParsingUrl(transportErr.Err)
				}
				// Only a failed connection means the server could not be reached.
				// Other request errors, such as a malformed redirect from a
				// reachable server, are returned as they are.
				if isConnectionFailure(transportErr.Err) {
					return ErrLoginEndpoint(err, currCtx.GetEndpoint())
				}
			}
			return err
		}

		token, err := utils.EnsureContextToken(mctlCfg, mctlCfg.GetCurrentContextName())
		if err != nil {
			return utils.ErrAttachAuthToken(err)
		}

		if err := utils.WriteTokenFile(token.GetLocation(), tokenData); err != nil {
			return utils.ErrCreateFile(token.GetLocation(), err)
		}

		utils.Log.Info("authenticated")
		return nil
	},
}

// isConnectionFailure reports whether a request error means no answer came back
// from the server: a network failure, a connection closed before the response,
// a failed TLS handshake, or an https endpoint served over plain HTTP.
func isConnectionFailure(err error) bool {
	var netErr net.Error
	var certErr *tls.CertificateVerificationError
	var recordErr tls.RecordHeaderError
	return stderrors.As(err, &netErr) ||
		stderrors.Is(err, io.EOF) ||
		stderrors.Is(err, io.ErrUnexpectedEOF) ||
		stderrors.Is(err, http.ErrSchemeMismatch) ||
		stderrors.As(err, &certErr) ||
		stderrors.As(err, &recordErr) ||
		// net/http returns this unexported sentinel when a server closes a
		// connection before answering the request on it. It is not a
		// net.Error and does not wrap io.EOF.
		strings.Contains(err.Error(), "http: server closed idle connection")
}

func init() {
	loginCmd.PersistentFlags().StringVarP(&systemLoginFlags.Provider, "provider", "p", "", "login Meshery with specified provider (run 'mesheryctl system provider list' to see options)")
}
