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
	"crypto/rand"
	stderrors "errors"
	"fmt"
	"io"
	"net"
	"net/mail"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/manifoldco/promptui"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitErrors "github.com/meshery/meshkit/errors"
	"github.com/pkg/errors"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

type cmdSystemSignupFlags struct {
	Provider  string `json:"provider" validate:"omitempty"`
	Email     string `json:"email" validate:"omitempty,email,max=254"`
	FirstName string `json:"first-name" validate:"omitempty,max=64"`
	LastName  string `json:"last-name" validate:"omitempty,max=64"`
}

var systemSignupFlags cmdSystemSignupFlags

var signupCmd = &cobra.Command{
	Use:   "signup",
	Short: "Create a Layer5 Cloud account",
	Long: `
Create an account on a remote provider (Layer5 Cloud) without a browser.

The command asks the provider for a proof-of-work challenge, solves it, and
registers the account. The provider emails a six-digit verification code to
the address you gave; enter it at the prompt (type 'r' to have the code sent
again). When the address is verified, an API token is saved for the current
context, exactly as 'mesheryctl system login' saves one, so you are signed in.

The password is always read from the terminal at a masked prompt and has to be
confirmed; there is no password flag. Missing --email, --first-name and
--last-name values are asked for interactively. Sign-up needs an interactive
terminal, a running Meshery Server, and a remote provider with the account
sign-up API enabled. The Local provider has no accounts.`,
	Args: cobra.NoArgs,
	Example: `
// Create an account, choosing the remote provider interactively.
mesheryctl system signup

// Create an account on a named provider, supplying the details as flags.
mesheryctl system signup -p Meshery --email jane@example.com --first-name Jane --last-name Doe
	`,
	PreRunE: func(cmd *cobra.Command, args []string) error {
		// Trim before validating, as collectInput does: a flag value with
		// surrounding spaces is the same value, not an invalid one.
		systemSignupFlags.Provider = strings.TrimSpace(systemSignupFlags.Provider)
		systemSignupFlags.Email = strings.TrimSpace(systemSignupFlags.Email)
		systemSignupFlags.FirstName = strings.TrimSpace(systemSignupFlags.FirstName)
		systemSignupFlags.LastName = strings.TrimSpace(systemSignupFlags.LastName)
		return mesheryctlflags.ValidateCmdFlags(cmd, &systemSignupFlags)
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		if !utils.IsInteractiveTerminal() {
			err := ErrSignupTerminalRequired()
			utils.Log.Error(err)
			return err
		}

		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return reportSignupError(err)
		}

		// if a temp context is set using the -c flag, use it as the current context
		if err := mctlCfg.SetCurrentContext(tempContext); err != nil {
			return reportSignupError(ErrGetCurrentContext(err))
		}

		currCtx, err := mctlCfg.GetCurrentContext()
		if err != nil {
			return reportSignupError(ErrGetCurrentContext(err))
		}

		parent := cmd.Context()
		if parent == nil {
			parent = context.Background()
		}
		ctx, stop := signal.NotifyContext(parent, os.Interrupt)
		defer stop()

		// Bound the startup requests: a Meshery endpoint that accepts a
		// connection but never answers must not hang the command before
		// the sign-up client's own timeout applies.
		startupCtx, cancelStartup := context.WithTimeout(ctx, signupHTTPTimeout)
		defer cancelStartup()

		isRunning, err := utils.IsMesheryRunningContext(startupCtx, currCtx)
		if err != nil {
			return reportSignupError(utils.ErrMesheryCheckRunningStatus(err))
		}
		if !isRunning {
			return reportSignupError(utils.ErrMesheryServerNotRunning(currCtx.GetPlatform()))
		}

		provider, providerKey, err := utils.SelectProviderContext(startupCtx, mctlCfg, systemSignupFlags.Provider)
		if err != nil {
			// A structured error (for example an unknown --provider) already
			// names its cause and remediation; anything else is a failure to
			// reach the Meshery Server, as in `system login`.
			var structured *meshkitErrors.Error
			if stderrors.As(err, &structured) {
				return reportSignupError(err)
			}
			return errors.Wrap(err, "unable to list providers: Unable to reach Meshery Server. Verify system readiness with `mesheryctl system check`.")
		}
		baseURL, err := signupBaseURL(provider)
		if err != nil {
			return reportSignupError(err)
		}

		// Resolve where the token goes before anything is created: the minted
		// token is shown once and the PKCE verifier lives only in this
		// process, so a failure here after sign-up could not be recovered.
		token, err := utils.EnsureContextToken(mctlCfg, mctlCfg.GetCurrentContextName())
		if err != nil {
			return reportSignupError(utils.ErrAttachAuthToken(err))
		}

		flow := newSignupFlow(newSignupAPI(baseURL), newSignupPrompter(), cmd.OutOrStdout())
		in, err := flow.collectInput(systemSignupFlags)
		if err != nil {
			return reportSignupError(err)
		}
		accessToken, err := flow.run(ctx, in)
		if err != nil {
			return reportSignupError(err)
		}

		// Persist the registration key the selection resolved to, on both
		// the --provider and interactive paths: the server resolves the
		// meshery-provider cookie by registration key first, so a display
		// name that equals another registration's key would route later
		// requests to that other provider.
		persistedProvider := provider.ProviderName
		if providerKey != "" {
			persistedProvider = providerKey
		}
		if err := writeSignupToken(token.GetLocation(), persistedProvider, accessToken); err != nil {
			// The token was shown once and is lost, but the account exists.
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Your account was created and verified, but the token could not be saved. Sign in with `mesheryctl system login`.")
			return reportSignupError(err)
		}

		utils.Log.Info("Account created and verified. You are signed in.")
		return nil
	},
}

// reportSignupError prints a structured error with its cause and remediation
// (cobra's default print shows only the message) and returns it for the exit path.
func reportSignupError(err error) error {
	var structured *meshkitErrors.Error
	if stderrors.As(err, &structured) {
		utils.Log.Error(err)
	}
	return err
}

// writeSignupToken saves the minted token in the file shape login writes
// ({"meshery-provider": ..., "token": ...}), readable only by its owner. The
// token is never printed.
func writeSignupToken(location, provider, accessToken string) error {
	data, err := utils.MarshalTokenFile(provider, accessToken)
	if err != nil {
		return err
	}
	if err := utils.WriteTokenFile(location, data); err != nil {
		return utils.ErrCreateFile(location, err)
	}
	return nil
}

// signupBaseURL returns the Cloud base URL of a provider. A provider without
// a URL, such as the Local provider, has no accounts to create. Sign-up sends
// the password, verification code and verifier and receives the access token,
// so a remote provider must use HTTPS; plain HTTP is accepted only for a
// loopback URL, for local development.
func signupBaseURL(p utils.Provider) (string, error) {
	base := strings.TrimSpace(p.ProviderURL)
	if base == "" {
		return "", ErrSignupLocalProvider(p.ProviderName)
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return "", ErrSignupInvalidInput(fmt.Sprintf("Provider %q has an unusable URL %q.", p.ProviderName, base))
	}
	if u.Scheme == "https" {
		return base, nil
	}
	if u.Scheme == "http" && isLoopbackHost(u.Hostname()) {
		return base, nil
	}
	return "", ErrSignupInvalidInput(fmt.Sprintf("Provider %q URL %q does not use HTTPS, so sign-up would send the password without TLS. Choose a remote provider with an HTTPS URL.", p.ProviderName, base))
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// newSignupPrompter returns the prompter the command reads from; tests replace it.
var newSignupPrompter = func() signupPrompter { return terminalSignupPrompter{} }

func newSignupFlow(api *signupAPI, p signupPrompter, out io.Writer) *signupFlow {
	f := &signupFlow{
		api:              api,
		prompt:           p,
		out:              out,
		sleep:            sleepContext,
		now:              time.Now,
		rand:             rand.Reader,
		maxProvisionWait: signupMaxProvisionWait,
	}
	if utils.IsInteractiveTerminal() {
		f.spinner = func(label string) func() {
			s := utils.CreateDefaultSpinner(label, "")
			s.FinalMSG = ""
			s.Start()
			return s.Stop
		}
	}
	return f
}

// collectInput fills in whatever the flags did not provide, then asks for the
// password. Flag values were validated by ValidateCmdFlags; prompted ones are
// validated as they are typed.
func (f *signupFlow) collectInput(flags cmdSystemSignupFlags) (signupInput, error) {
	var in signupInput
	var err error
	ask := func(label, preset string, validate func(string) error) (string, error) {
		if preset = strings.TrimSpace(preset); preset != "" {
			return preset, nil
		}
		return f.prompt.Text(label, validate)
	}
	if in.Email, err = ask("Email address", flags.Email, validateSignupEmail); err != nil {
		return in, err
	}
	if in.FirstName, err = ask("First name", flags.FirstName, validateSignupName); err != nil {
		return in, err
	}
	if in.LastName, err = ask("Last name", flags.LastName, validateSignupName); err != nil {
		return in, err
	}
	in.Email = strings.TrimSpace(in.Email)
	if err := validateSignupEmail(in.Email); err != nil {
		return in, ErrSignupInvalidInput(err.Error())
	}
	if err := validateSignupName(in.FirstName); err != nil {
		return in, ErrSignupInvalidInput("first name: " + err.Error())
	}
	if err := validateSignupName(in.LastName); err != nil {
		return in, ErrSignupInvalidInput("last name: " + err.Error())
	}
	in.Password, err = f.promptNewPassword()
	return in, err
}

func validateSignupEmail(s string) error {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > 254 {
		return stderrors.New("the email address is too long")
	}
	addr, err := mail.ParseAddress(s)
	if err != nil || addr.Address != s {
		return stderrors.New("enter a valid email address such as jane@example.com")
	}
	return nil
}

func validateSignupName(s string) error {
	s = strings.TrimSpace(s)
	if n := utf8.RuneCountInString(s); n == 0 || n > 64 {
		return stderrors.New("must be 1 to 64 characters")
	}
	return nil
}

// terminalSignupPrompter reads from the terminal. Passwords are masked.
type terminalSignupPrompter struct{}

func (terminalSignupPrompter) Text(label string, validate func(string) error) (string, error) {
	p := promptui.Prompt{Label: label}
	if validate != nil {
		p.Validate = func(s string) error { return validate(s) }
	}
	v, err := p.Run()
	if err != nil {
		return "", utils.ErrPromptCancelled()
	}
	return strings.TrimSpace(v), nil
}

func (terminalSignupPrompter) Password(label string) (string, error) {
	v, err := (&promptui.Prompt{Label: label, Mask: '*'}).Run()
	if err != nil {
		return "", utils.ErrPromptCancelled()
	}
	return v, nil
}

func init() {
	signupCmd.Flags().StringVarP(&systemSignupFlags.Provider, "provider", "p", "", "create the account on the specified provider (run 'mesheryctl system provider list' to see options)")
	signupCmd.Flags().StringVar(&systemSignupFlags.Email, "email", "", "email address of the account (asked for when omitted)")
	signupCmd.Flags().StringVar(&systemSignupFlags.FirstName, "first-name", "", "first name (asked for when omitted)")
	signupCmd.Flags().StringVar(&systemSignupFlags.LastName, "last-name", "", "last name (asked for when omitted)")
}
