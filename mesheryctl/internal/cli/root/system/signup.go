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
	"encoding/json"
	stderrors "errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gofrs/uuid"
	"github.com/manifoldco/promptui"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitErrors "github.com/meshery/meshkit/errors"
	signupmodel "github.com/meshery/schemas/models/v1beta3/account_signup"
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

type cmdSystemSignupStartFlags struct {
	cmdSystemSignupFlags
	PasswordFile  string `json:"password-file" validate:"omitempty"`
	PasswordStdin bool   `json:"password-stdin" validate:"boolean"`
	OutputFormat  string `json:"output-format" validate:"omitempty,oneof=json"`
}

type cmdSystemSignupVerifyFlags struct {
	SignupID     string `json:"signup-id" validate:"omitempty,uuid"`
	Code         string `json:"code" validate:"omitempty"`
	OutputFormat string `json:"output-format" validate:"omitempty,oneof=json"`
}

type cmdSystemSignupResendFlags struct {
	SignupID     string `json:"signup-id" validate:"omitempty,uuid"`
	OutputFormat string `json:"output-format" validate:"omitempty,oneof=json"`
}

var (
	systemSignupFlags       cmdSystemSignupFlags
	systemSignupStartFlags  cmdSystemSignupStartFlags
	systemSignupVerifyFlags cmdSystemSignupVerifyFlags
	systemSignupResendFlags cmdSystemSignupResendFlags
)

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
sign-up API enabled. The Local provider has no accounts.

For non-interactive scripts or automation, use the split-step subcommands:
'start', 'verify', and 'resend'.`,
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
		trimSignupInputFlags(&systemSignupFlags)
		return mesheryctlflags.ValidateCmdFlags(cmd, &systemSignupFlags)
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		if !utils.IsInteractiveTerminal() {
			err := ErrSignupTerminalRequired()
			utils.Log.Error(err)
			return err
		}

		parent := cmd.Context()
		if parent == nil {
			parent = context.Background()
		}
		ctx, stop := signal.NotifyContext(parent, os.Interrupt)
		defer stop()

		target, err := resolveSignupTarget(ctx, systemSignupFlags.Provider, true)
		if err != nil {
			return reportSignupError(err)
		}

		flow := newSignupFlow(newSignupAPI(target.baseURL), newSignupPrompter(), cmd.OutOrStdout())
		in, err := flow.collectInput(systemSignupFlags)
		if err != nil {
			return reportSignupError(err)
		}
		accessToken, err := flow.run(ctx, in)
		if err != nil {
			return reportSignupError(err)
		}

		if err := writeSignupToken(target.tokenLocation, target.providerKey, accessToken); err != nil {
			// The token was shown once and is lost, but the account exists.
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Your account was created and verified, but the token could not be saved. Sign in with `mesheryctl system login`.")
			return reportSignupError(err)
		}

		utils.Log.Info("Account created and verified. You are signed in.")
		return nil
	},
}

const (
	signupStatusCodeSent     = "code_sent"
	signupStatusVerified     = "verified"
	signupStatusProvisioning = "provisioning"
	signupStatusRateLimited  = "rate_limited"
	signupMaxPasswordBytes   = 4096
)

type signupStepOutput struct {
	Status            string `json:"status"`
	SignupID          string `json:"signupId,omitempty"`
	Email             string `json:"email,omitempty"`
	RetryAfterSeconds int    `json:"retryAfterSeconds,omitempty"`
}

type pendingSignupState struct {
	SignupID          string    `json:"signupId"`
	Email             string    `json:"email"`
	ContextName       string    `json:"contextName"`
	TokenLocation     string    `json:"tokenLocation"`
	ProviderKey       string    `json:"providerKey"`
	ProviderURL       string    `json:"providerUrl"`
	CodeVerifier      string    `json:"codeVerifier"`
	ExpiresAt         time.Time `json:"expiresAt,omitempty"`
	ResendsRemaining  int       `json:"resendsRemaining"`
	ResendAvailableAt time.Time `json:"resendAvailableAt"`
}

// SignupJSONOutputRequested reports whether any split-step signup subcommand was
// invoked with -o/--output-format json. Root logger setup uses it before PreRunE
// so verbose diagnostics stay on stderr rather than corrupting JSON stdout.
func SignupJSONOutputRequested() bool {
	return normalizeSignupOutputFormat(systemSignupStartFlags.OutputFormat) == "json" ||
		normalizeSignupOutputFormat(systemSignupVerifyFlags.OutputFormat) == "json" ||
		normalizeSignupOutputFormat(systemSignupResendFlags.OutputFormat) == "json"
}

type signupTarget struct {
	contextName   string
	baseURL       string
	providerKey   string
	tokenLocation string
}

var signupStartCmd = &cobra.Command{
	Use:   "start",
	Short: "Start account sign-up and save pending verification state",
	Long: `Start creating an account on a remote provider without entering an interactive verification loop.

The command solves the proof-of-work challenge, generates a PKCE pair, submits the sign-up request,
saves the pending sign-up state locally at 0600 (without storing the password) bound to the active
Meshery context, and exits so a subsequent 'mesheryctl system signup verify' or 'resend' call can
finish sign-up. Verification refuses to write a token into any other context.`,
	Args: cobra.NoArgs,
	Example: `
// Start non-interactive sign-up reading the password from a file and printing JSON output.
mesheryctl system signup start -p Meshery --email jane@example.com --first-name Jane --last-name Doe --password-file ./pw.txt -o json

// Start non-interactive sign-up reading the password from stdin.
printf '%s\n' "$PASS" | mesheryctl system signup start -p Meshery --email jane@example.com --first-name Jane --last-name Doe --password-stdin -o json
	`,
	PreRunE: func(cmd *cobra.Command, args []string) error {
		trimSignupInputFlags(&systemSignupStartFlags.cmdSystemSignupFlags)
		systemSignupStartFlags.PasswordFile = strings.TrimSpace(systemSignupStartFlags.PasswordFile)
		systemSignupStartFlags.OutputFormat = normalizeSignupOutputFormat(systemSignupStartFlags.OutputFormat)
		if err := mesheryctlflags.ValidateCmdFlags(cmd, &systemSignupStartFlags); err != nil {
			return err
		}
		if systemSignupStartFlags.PasswordFile != "" && systemSignupStartFlags.PasswordStdin {
			return reportSignupError(ErrSignupInvalidInput("Specify only one of --password-file or --password-stdin."))
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		jsonOut := systemSignupStartFlags.OutputFormat == "json"
		nonInteractive := !utils.IsInteractiveTerminal() || jsonOut || systemSignupStartFlags.PasswordFile != "" || systemSignupStartFlags.PasswordStdin

		var (
			in       signupInput
			prompter signupPrompter
		)
		if nonInteractive {
			if err := validateRequiredStartFlags(systemSignupStartFlags); err != nil {
				return reportSignupError(err)
			}
			pw, err := readSignupPassword(systemSignupStartFlags.PasswordFile, systemSignupStartFlags.PasswordStdin, cmd.InOrStdin())
			if err != nil {
				return reportSignupError(err)
			}
			in = signupInput{
				Email:     systemSignupStartFlags.Email,
				FirstName: systemSignupStartFlags.FirstName,
				LastName:  systemSignupStartFlags.LastName,
				Password:  pw,
			}
		} else {
			prompter = newSignupPrompter()
		}

		ctx, stop := signupCommandContext(cmd)
		defer stop()

		target, err := resolveSignupTarget(ctx, systemSignupStartFlags.Provider, !nonInteractive)
		if err != nil {
			return reportSignupError(err)
		}
		stateDir := signupStateDir()
		if err := ensureSignupStateDirWritable(stateDir); err != nil {
			return reportSignupError(err)
		}

		flowOut := cmd.OutOrStdout()
		if jsonOut {
			flowOut = io.Discard
		}
		api := newSignupAPI(target.baseURL)
		api.noRateLimitWait = nonInteractive
		flow := newSignupFlow(api, prompter, flowOut)
		if jsonOut {
			flow.spinner = nil
		}
		if !nonInteractive {
			in, err = flow.collectInput(systemSignupStartFlags.cmdSystemSignupFlags)
			if err != nil {
				return reportSignupError(err)
			}
		}

		su, verifier, serverNow, err := flow.createAccount(ctx, in)
		if err != nil {
			if werr := writeSignupRateLimitJSON(cmd.OutOrStdout(), jsonOut, err, "", in.Email); werr != nil {
				return reportSignupError(werr)
			}
			return reportSignupError(err)
		}

		email := string(su.Email)
		if email == "" {
			email = in.Email
		}
		localNow := flow.now()
		state := pendingSignupState{
			SignupID:          su.ID.String(),
			Email:             email,
			ContextName:       target.contextName,
			TokenLocation:     target.tokenLocation,
			ProviderKey:       target.providerKey,
			ProviderURL:       target.baseURL,
			CodeVerifier:      verifier,
			ExpiresAt:         translateServerTime(su.ExpiresAt, serverNow, localNow),
			ResendsRemaining:  su.Verification.ResendsRemaining,
			ResendAvailableAt: translateServerTime(su.Verification.ResendAvailableAt, serverNow, localNow),
		}
		if _, err := savePendingSignupState(stateDir, state); err != nil {
			const msg = "A verification code was sent, but the pending sign-up state could not be saved locally, so this sign-up cannot be completed locally. Finish verification through the link in the verification email and then sign in with `mesheryctl system login`."
			if !jsonOut {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), msg)
			}
			return reportSignupError(fmt.Errorf("%s: %w", msg, err))
		}

		if jsonOut {
			return writeSignupJSON(cmd.OutOrStdout(), signupStepOutput{
				Status:   signupStatusCodeSent,
				SignupID: state.SignupID,
				Email:    state.Email,
			})
		}
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "A six-digit verification code was sent to %s (signup ID: %s).\n", truncateForDisplay(state.Email), state.SignupID)
		return nil
	},
}

var signupVerifyCmd = &cobra.Command{
	Use:   "verify",
	Short: "Verify a pending account sign-up with a six-digit code",
	Long: `Verify a pending sign-up started with 'mesheryctl system signup start' and save the minted API token.

Tokens are written only to the Meshery context and token file that started the sign-up; if another
context is active or its token assignment changed, switch back (or pass --context/-c / use
'mesheryctl system token set') before verifying.`,
	Args: cobra.NoArgs,
	Example: `
// Verify the only pending sign-up with its six-digit code and print JSON output.
mesheryctl system signup verify --code 123456 -o json

// Verify a specific pending sign-up by ID.
mesheryctl system signup verify --signup-id 00000000-0000-0000-0000-000000000000 --code 123456 -o json
	`,
	PreRunE: func(cmd *cobra.Command, args []string) error {
		systemSignupVerifyFlags.SignupID = strings.TrimSpace(systemSignupVerifyFlags.SignupID)
		systemSignupVerifyFlags.Code = strings.TrimSpace(systemSignupVerifyFlags.Code)
		systemSignupVerifyFlags.OutputFormat = normalizeSignupOutputFormat(systemSignupVerifyFlags.OutputFormat)
		if err := mesheryctlflags.ValidateCmdFlags(cmd, &systemSignupVerifyFlags); err != nil {
			return err
		}
		if !signupCodePattern.MatchString(systemSignupVerifyFlags.Code) {
			return reportSignupError(ErrSignupInvalidInput("Verification code must be six digits."))
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		jsonOut := systemSignupVerifyFlags.OutputFormat == "json"

		activeContext, tokenLocation, err := resolveSignupTokenTarget()
		if err != nil {
			return reportSignupError(err)
		}
		state, statePath, baseURL, err := loadAndValidatePendingState(systemSignupVerifyFlags.SignupID, time.Now())
		if err != nil {
			return reportSignupError(err)
		}
		if state.ContextName == "" {
			return reportSignupError(ErrSignupInvalidInput("Pending sign-up state is missing its originating context. Finish verification through the verification email link, then sign in with `mesheryctl system login`."))
		}
		if state.ContextName != activeContext {
			return reportSignupError(ErrSignupInvalidInput(fmt.Sprintf("Pending sign-up %s was started in context %q, not active context %q. Switch to %q or pass `--context %s` before running verify.", state.SignupID, state.ContextName, activeContext, state.ContextName, state.ContextName)))
		}
		if strings.TrimSpace(state.TokenLocation) == "" {
			return reportSignupError(ErrSignupInvalidInput("Pending sign-up state is missing its originating token file. Finish verification through the verification email link, then sign in with `mesheryctl system login`."))
		}
		if !sameTokenLocation(state.TokenLocation, tokenLocation) {
			return reportSignupError(ErrSignupInvalidInput(fmt.Sprintf("Pending sign-up %s was started for token file %q, not active token file %q. Restore the original token assignment with `mesheryctl system token set` before retrying verify.", state.SignupID, state.TokenLocation, tokenLocation)))
		}

		ctx, stop := signupCommandContext(cmd)
		defer stop()

		api := newSignupAPI(baseURL)
		api.noRateLimitWait = true
		completion, retryAfter, err := api.verify(ctx, state.SignupID, signupmodel.AccountSignupVerificationPayload{
			Code:         systemSignupVerifyFlags.Code,
			CodeVerifier: state.CodeVerifier,
		})
		if err != nil {
			var apiErr *signupAPIError
			if stderrors.As(err, &apiErr) {
				if apiErr.Code == signupmodel.AccountSignupErrorCodeSignupInProgress {
					return handleProvisioningResponse(cmd.OutOrStdout(), jsonOut, "verify", state, int(signupInProgressWait.Seconds()))
				}
				retirePendingStateIfTerminal(statePath, apiErr.Code)
			}
			if werr := writeSignupRateLimitJSON(cmd.OutOrStdout(), jsonOut, err, state.SignupID, state.Email); werr != nil {
				return reportSignupError(werr)
			}
			return reportSignupError(sanitizeSplitStepSignupError(err, state.CodeVerifier, systemSignupVerifyFlags.Code))
		}

		if completion == nil {
			return handleProvisioningResponse(cmd.OutOrStdout(), jsonOut, "verify", state, ceilSeconds(retryAfter))
		}
		if completion.Token.AccessToken == "" {
			return reportSignupError(ErrSignupUnexpectedResponse(opVerifySignup, http.StatusCreated, "no access token in the answer"))
		}

		if err := writeSignupToken(tokenLocation, state.ProviderKey, completion.Token.AccessToken); err != nil {
			// The server already verified the account and minted a one-time token,
			// so discard the pending state even though saving auth.json failed.
			_ = os.Remove(statePath)
			if !jsonOut {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Your account was created and verified, but the token could not be saved. Sign in with `mesheryctl system login`.")
			}
			return reportSignupError(wrapVerifyTokenSaveError(tokenLocation, err))
		}

		if rmErr := os.Remove(statePath); rmErr != nil && !os.IsNotExist(rmErr) {
			cleanupErr := fmt.Errorf("account verified and token was saved to %s, but local cleanup of pending state file %s failed (%w); remove that file locally (do not repeat verification)", tokenLocation, statePath, rmErr)
			if jsonOut {
				if werr := writeSignupJSON(cmd.OutOrStdout(), signupStepOutput{
					Status:   signupStatusVerified,
					SignupID: state.SignupID,
					Email:    state.Email,
				}); werr != nil {
					return reportSignupError(werr)
				}
			}
			return cleanupErr
		}

		if jsonOut {
			return writeSignupJSON(cmd.OutOrStdout(), signupStepOutput{
				Status:   signupStatusVerified,
				SignupID: state.SignupID,
				Email:    state.Email,
			})
		}
		utils.Log.Info("Account created and verified. You are signed in.")
		return nil
	},
}

var signupResendCmd = &cobra.Command{
	Use:   "resend",
	Short: "Resend the verification code for a pending sign-up",
	Long:  `Request a new six-digit verification code for a pending sign-up, respecting cooldown and resend limits.`,
	Args:  cobra.NoArgs,
	Example: `
// Resend the verification code for the only pending sign-up.
mesheryctl system signup resend -o json

// Resend the verification code for a specific sign-up ID.
mesheryctl system signup resend --signup-id 00000000-0000-0000-0000-000000000000 -o json
	`,
	PreRunE: func(cmd *cobra.Command, args []string) error {
		systemSignupResendFlags.SignupID = strings.TrimSpace(systemSignupResendFlags.SignupID)
		systemSignupResendFlags.OutputFormat = normalizeSignupOutputFormat(systemSignupResendFlags.OutputFormat)
		return mesheryctlflags.ValidateCmdFlags(cmd, &systemSignupResendFlags)
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		jsonOut := systemSignupResendFlags.OutputFormat == "json"

		now := time.Now()
		state, statePath, baseURL, err := loadAndValidatePendingState(systemSignupResendFlags.SignupID, now)
		if err != nil {
			return reportSignupError(err)
		}

		if state.ResendsRemaining <= 0 {
			return reportSignupError(sanitizeSplitStepSignupError(errResendsExhausted(), state.CodeVerifier))
		}
		// Best-effort local cooldown preflight; the provider enforces the cooldown authoritatively.
		if wait := state.ResendAvailableAt.Sub(now); wait > 0 {
			secs := ceilSeconds(wait)
			rlErr := &signupRateLimitError{
				err:               ErrSignupRateLimited(strconv.Itoa(secs)),
				retryAfterSeconds: secs,
			}
			if werr := writeSignupRateLimitJSON(cmd.OutOrStdout(), jsonOut, rlErr, state.SignupID, state.Email); werr != nil {
				return reportSignupError(werr)
			}
			if !jsonOut {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "A new code can be requested in %d second(s).\n", secs)
			}
			return reportSignupError(rlErr)
		}

		ctx, stop := signupCommandContext(cmd)
		defer stop()

		api := newSignupAPI(baseURL)
		api.noRateLimitWait = true
		su, serverNow, err := api.resendCode(ctx, state.SignupID, state.CodeVerifier)
		if err != nil {
			var apiErr *signupAPIError
			if stderrors.As(err, &apiErr) {
				switch apiErr.Code {
				case signupmodel.AccountSignupErrorCodeSignupInProgress:
					state.ResendAvailableAt = time.Now().Add(signupInProgressWait)
					if _, serr := savePendingSignupState(signupStateDir(), state); serr != nil {
						return reportSignupError(serr)
					}
					return handleProvisioningResponse(cmd.OutOrStdout(), jsonOut, "resend", state, int(signupInProgressWait.Seconds()))
				case signupmodel.AccountSignupErrorCodeResendLimitReached:
					state.ResendsRemaining = 0
					if _, serr := savePendingSignupState(signupStateDir(), state); serr != nil {
						return reportSignupError(serr)
					}
				default:
					retirePendingStateIfTerminal(statePath, apiErr.Code)
				}
			}
			if werr := writeSignupRateLimitJSON(cmd.OutOrStdout(), jsonOut, err, state.SignupID, state.Email); werr != nil {
				return reportSignupError(werr)
			}
			return reportSignupError(sanitizeSplitStepSignupError(err, state.CodeVerifier))
		}

		updateNow := time.Now()
		state.ResendsRemaining = su.Verification.ResendsRemaining
		state.ResendAvailableAt = translateServerTime(su.Verification.ResendAvailableAt, serverNow, updateNow)
		if !su.ExpiresAt.IsZero() {
			state.ExpiresAt = translateServerTime(su.ExpiresAt, serverNow, updateNow)
		}
		if _, err := savePendingSignupState(signupStateDir(), state); err != nil {
			return reportSignupError(err)
		}

		if jsonOut {
			return writeSignupJSON(cmd.OutOrStdout(), signupStepOutput{
				Status:   signupStatusCodeSent,
				SignupID: state.SignupID,
				Email:    state.Email,
			})
		}
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "A new verification code was sent to %s. The previous code no longer works.\n", truncateForDisplay(state.Email))
		return nil
	},
}

func trimSignupInputFlags(flags *cmdSystemSignupFlags) {
	flags.Provider = strings.TrimSpace(flags.Provider)
	flags.Email = strings.TrimSpace(flags.Email)
	flags.FirstName = strings.TrimSpace(flags.FirstName)
	flags.LastName = strings.TrimSpace(flags.LastName)
}

func normalizeSignupOutputFormat(format string) string {
	return strings.ToLower(strings.TrimSpace(format))
}

func signupCommandContext(cmd *cobra.Command) (context.Context, context.CancelFunc) {
	parent := cmd.Context()
	if parent == nil {
		parent = context.Background()
	}
	return signal.NotifyContext(parent, os.Interrupt)
}

func resolveSignupMesheryCfg() (*config.MesheryCtlConfig, *config.Context, error) {
	mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
	if err != nil {
		return nil, nil, err
	}
	if err := mctlCfg.SetCurrentContext(tempContext); err != nil {
		return nil, nil, ErrGetCurrentContext(err)
	}
	currCtx, err := mctlCfg.GetCurrentContext()
	if err != nil {
		return nil, nil, ErrGetCurrentContext(err)
	}
	return mctlCfg, currCtx, nil
}

func resolveSignupTokenTarget() (string, string, error) {
	mctlCfg, _, err := resolveSignupMesheryCfg()
	if err != nil {
		return "", "", err
	}
	ctxName := mctlCfg.GetCurrentContextName()
	token, err := utils.EnsureContextToken(mctlCfg, ctxName)
	if err != nil {
		return "", "", utils.ErrAttachAuthToken(err)
	}
	return ctxName, token.GetLocation(), nil
}

func resolveSignupTarget(ctx context.Context, providerOption string, allowPrompt bool) (signupTarget, error) {
	mctlCfg, currCtx, err := resolveSignupMesheryCfg()
	if err != nil {
		return signupTarget{}, err
	}
	if strings.TrimSpace(providerOption) == "" && !allowPrompt {
		return signupTarget{}, ErrSignupInvalidInput("Specify a remote provider with -p/--provider when running non-interactively.")
	}

	// Bound the startup requests: a Meshery endpoint that accepts a
	// connection but never answers must not hang the command before
	// the sign-up client's own timeout applies.
	startupCtx, cancelStartup := context.WithTimeout(ctx, signupHTTPTimeout)
	defer cancelStartup()

	isRunning, err := utils.IsMesheryRunningContext(startupCtx, currCtx)
	if err != nil {
		return signupTarget{}, utils.ErrMesheryCheckRunningStatus(err)
	}
	if !isRunning {
		return signupTarget{}, utils.ErrMesheryServerNotRunning(currCtx.GetPlatform())
	}

	provider, providerKey, err := utils.SelectProviderContext(startupCtx, mctlCfg, providerOption)
	if err != nil {
		// A structured error (for example an unknown --provider) already
		// names its cause and remediation; anything else is a failure to
		// reach the Meshery Server, as in `system login`.
		var structured *meshkitErrors.Error
		if stderrors.As(err, &structured) {
			return signupTarget{}, err
		}
		return signupTarget{}, errors.Wrap(err, "unable to list providers: Unable to reach Meshery Server. Verify system readiness with `mesheryctl system check`.")
	}
	baseURL, err := signupBaseURL(provider)
	if err != nil {
		return signupTarget{}, err
	}

	// Resolve where the token goes before anything is created: the minted
	// token is shown once and the PKCE verifier lives only in this
	// process (or the local state file), so a failure here after sign-up could not be recovered.
	token, err := utils.EnsureContextToken(mctlCfg, mctlCfg.GetCurrentContextName())
	if err != nil {
		return signupTarget{}, utils.ErrAttachAuthToken(err)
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
	return signupTarget{
		contextName:   mctlCfg.GetCurrentContextName(),
		baseURL:       baseURL,
		providerKey:   persistedProvider,
		tokenLocation: token.GetLocation(),
	}, nil
}

func validateRequiredStartFlags(flags cmdSystemSignupStartFlags) error {
	if flags.Provider == "" {
		return ErrSignupInvalidInput("Specify a remote provider with -p/--provider.")
	}
	if err := validateSignupEmail(flags.Email); err != nil {
		return ErrSignupInvalidInput(err.Error())
	}
	if err := validateSignupName(flags.FirstName); err != nil {
		return ErrSignupInvalidInput("first name: " + err.Error())
	}
	if err := validateSignupName(flags.LastName); err != nil {
		return ErrSignupInvalidInput("last name: " + err.Error())
	}
	if flags.PasswordFile == "" && !flags.PasswordStdin {
		return ErrSignupInvalidInput("Provide a password using --password-file or --password-stdin.")
	}
	return nil
}

func readSignupPassword(passwordFile string, fromStdin bool, stdin io.Reader) (string, error) {
	var r io.Reader
	if passwordFile != "" {
		f, err := os.Open(passwordFile)
		if err != nil {
			return "", ErrSignupInvalidInput(fmt.Sprintf("Could not read password file: %v", err))
		}
		defer utils.SafeClose(f)
		r = f
	} else if fromStdin {
		if stdin == nil {
			stdin = os.Stdin
		}
		r = stdin
	} else {
		return "", ErrSignupInvalidInput("Provide a password using --password-file or --password-stdin.")
	}

	raw, err := io.ReadAll(io.LimitReader(r, signupMaxPasswordBytes+1))
	if err != nil {
		return "", ErrSignupInvalidInput(fmt.Sprintf("Could not read password: %v", err))
	}
	if len(raw) > signupMaxPasswordBytes {
		return "", ErrSignupInvalidInput("The password input exceeds the maximum allowed size.")
	}
	pw := strings.TrimRight(string(raw), "\r\n")
	if err := validateSignupPassword(pw); err != nil {
		return "", ErrSignupInvalidInput(err.Error())
	}
	return pw, nil
}

func signupStateDir() string {
	if cfgPath := strings.TrimSpace(utils.GetActiveConfigPath()); cfgPath != "" {
		return filepath.Join(filepath.Dir(cfgPath), "signup")
	}
	return filepath.Join(utils.MesheryFolder, "signup")
}

func ensureSignupStateDirWritable(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ErrCreateDir(err, dir)
	}
	probe, err := os.CreateTemp(dir, ".signup-preflight-*")
	if err != nil {
		return ErrCreateDir(err, dir)
	}
	probePath := probe.Name()
	_ = probe.Close()
	_ = os.Remove(probePath)
	return nil
}

func savePendingSignupState(dir string, state pendingSignupState) (string, error) {
	id, err := uuid.FromString(state.SignupID)
	if err != nil {
		return "", ErrSignupInvalidInput(fmt.Sprintf("Invalid sign-up ID %q.", state.SignupID))
	}
	state.SignupID = id.String()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", ErrCreateDir(err, dir)
	}
	data, err := json.Marshal(state)
	if err != nil {
		return "", utils.ErrMarshal(err)
	}
	path := filepath.Join(dir, state.SignupID+".json")
	if err := writePendingStateFile(dir, path, data); err != nil {
		return "", utils.ErrCreateFile(path, err)
	}
	return path, nil
}

func writePendingStateFile(dir, path string, data []byte) error {
	if runtime.GOOS == "windows" {
		return utils.WriteTokenFile(path, data)
	}
	return stagePendingStateFile(dir, path, data, nil)
}

func stagePendingStateFile(dir, path string, data []byte, writeFn func(*os.File, []byte) error) error {
	tmp, err := os.CreateTemp(dir, ".signup-state-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if writeFn == nil {
		if _, err := tmp.Write(data); err != nil {
			_ = tmp.Close()
			return err
		}
		err = tmp.Close()
	} else {
		err = writeFn(tmp, data)
	}
	if err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func readPendingSignupStateFile(path string, expectedID uuid.UUID) (pendingSignupState, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return pendingSignupState{}, ErrSignupInvalidInput("Pending sign-up state was not found. Start a new sign-up with `mesheryctl system signup start`.")
		}
		return pendingSignupState{}, utils.ErrFileRead(err)
	}
	var state pendingSignupState
	if err := json.Unmarshal(raw, &state); err != nil || strings.TrimSpace(state.CodeVerifier) == "" {
		return pendingSignupState{}, ErrSignupInvalidInput("Pending sign-up state is unreadable or incomplete.")
	}
	stateID, err := uuid.FromString(state.SignupID)
	if err != nil || stateID != expectedID {
		return pendingSignupState{}, ErrSignupInvalidInput("Pending sign-up state does not match the requested sign-up ID.")
	}
	state.SignupID = stateID.String()
	return state, nil
}

func resolvePendingSignupState(dir, signupID string, now time.Time) (pendingSignupState, string, error) {
	if signupID != "" {
		id, err := uuid.FromString(signupID)
		if err != nil {
			return pendingSignupState{}, "", ErrSignupInvalidInput(fmt.Sprintf("Invalid sign-up ID %q.", signupID))
		}
		path := filepath.Join(dir, id.String()+".json")
		state, err := readPendingSignupStateFile(path, id)
		return state, path, err
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return pendingSignupState{}, "", ErrSignupInvalidInput("No pending sign-up was found. Start one with `mesheryctl system signup start`.")
		}
		return pendingSignupState{}, "", utils.ErrFileRead(err)
	}

	type candidate struct {
		path  string
		state pendingSignupState
		err   error
	}
	var live []candidate
	expiredCount := 0
	for _, ent := range entries {
		name := ent.Name()
		if ent.IsDir() || strings.HasPrefix(name, ".") || filepath.Ext(name) != ".json" {
			continue
		}
		stem := strings.TrimSuffix(name, ".json")
		id, err := uuid.FromString(stem)
		if err != nil || id.String() != stem {
			continue
		}
		path := filepath.Join(dir, name)
		st, readErr := readPendingSignupStateFile(path, id)
		if readErr == nil && !st.ExpiresAt.IsZero() && !now.Before(st.ExpiresAt) {
			expiredCount++
			continue
		}
		live = append(live, candidate{path: path, state: st, err: readErr})
	}

	switch len(live) {
	case 0:
		if expiredCount > 0 {
			return pendingSignupState{}, "", ErrSignupInvalidInput("No active pending sign-up was found because existing pending sign-up(s) have expired. Start a new sign-up with `mesheryctl system signup start`.")
		}
		return pendingSignupState{}, "", ErrSignupInvalidInput("No pending sign-up was found. Start one with `mesheryctl system signup start`.")
	case 1:
		return live[0].state, live[0].path, live[0].err
	default:
		return pendingSignupState{}, "", ErrSignupInvalidInput("Multiple pending sign-ups found. Specify one with --signup-id.")
	}
}

func loadAndValidatePendingState(signupID string, now time.Time) (pendingSignupState, string, string, error) {
	state, path, err := resolvePendingSignupState(signupStateDir(), signupID, now)
	if err != nil {
		return pendingSignupState{}, "", "", err
	}
	baseURL, err := signupBaseURL(utils.Provider{ProviderName: state.ProviderKey, ProviderURL: state.ProviderURL})
	if err != nil {
		return pendingSignupState{}, "", "", err
	}
	return state, path, baseURL, nil
}

func sameTokenLocation(a, b string) bool {
	ca := filepath.Clean(strings.TrimSpace(a))
	cb := filepath.Clean(strings.TrimSpace(b))
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

func retirePendingStateIfTerminal(statePath string, code signupmodel.AccountSignupErrorCode) {
	switch code {
	case signupmodel.AccountSignupErrorCodeSignupVerifiedElsewhere,
		signupmodel.AccountSignupErrorCodeSignupCompleted,
		signupmodel.AccountSignupErrorCodeSignupExpired:
		_ = os.Remove(statePath)
	}
}

func wrapVerifyTokenSaveError(tokenLocation string, err error) error {
	const msg = "Your account was created and verified, but the token could not be saved. Sign in with `mesheryctl system login`."
	code := strings.TrimSpace(meshkitErrors.GetCode(err))
	if code == "" {
		code = utils.ErrCreateFileCode
	}
	return wrapMeshkitError(meshkitErrors.New(
		code,
		meshkitErrors.Alert,
		[]string{"Your account was created and verified, but the token could not be saved"},
		[]string{fmt.Sprintf("Your account is verified, but saving the token to %s failed: %v. Sign in with `mesheryctl system login`.", tokenLocation, err)},
		[]string{"The token file path could not be created or written locally"},
		[]string{msg},
	), err)
}

func handleProvisioningResponse(out io.Writer, jsonOut bool, op string, state pendingSignupState, retryAfterSecs int) error {
	if jsonOut {
		return writeSignupJSON(out, signupStepOutput{
			Status:            signupStatusProvisioning,
			SignupID:          state.SignupID,
			Email:             state.Email,
			RetryAfterSeconds: retryAfterSecs,
		})
	}
	if op == "resend" {
		_, _ = fmt.Fprintf(out, "Your account is still being provisioned. Retry in %d second(s) with `mesheryctl system signup resend --signup-id %s`.\n", retryAfterSecs, state.SignupID)
	} else {
		_, _ = fmt.Fprintf(out, "Your account is still being provisioned. Retry in %d second(s) with `mesheryctl system signup verify --signup-id %s --code <6-digit-code>`.\n", retryAfterSecs, state.SignupID)
	}
	return reportSignupError(ErrSignupTimeout(fmt.Sprintf("%ds", retryAfterSecs)))
}

func writeSignupJSON(out io.Writer, payload signupStepOutput) error {
	return display.NewJSONOutputFormatter(payload).WithOutput(out).Display()
}

// reportSignupError prints a structured error with its cause and remediation
// (cobra's default print shows only the message) and returns it for the exit path.
func reportSignupError(err error) error {
	var structured *meshkitErrors.Error
	if stderrors.As(err, &structured) {
		utils.Log.Error(structured)
	}
	return err
}

func writeSignupRateLimitJSON(out io.Writer, jsonOut bool, err error, signupID, email string) error {
	var rlErr *signupRateLimitError
	if !jsonOut || !stderrors.As(err, &rlErr) {
		return nil
	}
	return writeSignupJSON(out, signupStepOutput{
		Status:            signupStatusRateLimited,
		SignupID:          signupID,
		Email:             email,
		RetryAfterSeconds: rlErr.retryAfterSeconds,
	})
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

func addSignupIdentityFlags(cmd *cobra.Command, flags *cmdSystemSignupFlags) {
	cmd.Flags().StringVarP(&flags.Provider, "provider", "p", "", "create the account on the specified provider (run 'mesheryctl system provider list' to see options)")
	cmd.Flags().StringVar(&flags.Email, "email", "", "email address of the account (asked for when omitted)")
	cmd.Flags().StringVar(&flags.FirstName, "first-name", "", "first name (asked for when omitted)")
	cmd.Flags().StringVar(&flags.LastName, "last-name", "", "last name (asked for when omitted)")
}

func addSignupOutputFlag(cmd *cobra.Command, out *string) {
	cmd.Flags().StringVarP(out, "output-format", "o", "", "output format (json)")
}

func init() {
	addSignupIdentityFlags(signupCmd, &systemSignupFlags)

	addSignupIdentityFlags(signupStartCmd, &systemSignupStartFlags.cmdSystemSignupFlags)
	signupStartCmd.Flags().StringVar(&systemSignupStartFlags.PasswordFile, "password-file", "", "path to file containing the account password")
	signupStartCmd.Flags().BoolVar(&systemSignupStartFlags.PasswordStdin, "password-stdin", false, "read the account password from standard input")
	addSignupOutputFlag(signupStartCmd, &systemSignupStartFlags.OutputFormat)

	signupVerifyCmd.Flags().StringVar(&systemSignupVerifyFlags.SignupID, "signup-id", "", "sign-up ID returned by 'system signup start' (optional when only one sign-up is pending)")
	signupVerifyCmd.Flags().StringVar(&systemSignupVerifyFlags.Code, "code", "", "six-digit verification code sent to your email")
	addSignupOutputFlag(signupVerifyCmd, &systemSignupVerifyFlags.OutputFormat)

	signupResendCmd.Flags().StringVar(&systemSignupResendFlags.SignupID, "signup-id", "", "sign-up ID returned by 'system signup start' (optional when only one sign-up is pending)")
	addSignupOutputFlag(signupResendCmd, &systemSignupResendFlags.OutputFormat)

	signupCmd.AddCommand(signupStartCmd, signupVerifyCmd, signupResendCmd)
}
