package config

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/pkg/errors"
	"github.com/spf13/viper"

	mesheryctllogger "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/logger"
	"github.com/meshery/meshery/mesheryctl/pkg/constants"

	"net/http"
	"time"
)

// legacyProviderConfigWarnOnce gates the one-shot deprecation warning emitted
// when GetMesheryCtl rewrites a legacy "None" provider entry to "Local".
var legacyProviderConfigWarnOnce sync.Once
var writeMeshConfig = viper.WriteConfig

func WriteConfigWithContextRollback(cfg *MesheryCtlConfig, mutate func()) error {
	configCurrentContext := viper.Get("current-context")
	var snapshot MesheryCtlConfig
	if err := viper.Unmarshal(&snapshot); err != nil {
		return err
	}
	currentContext := snapshot.CurrentContext

	mutate()
	if err := writeMeshConfig(); err != nil {
		if cfg != nil {
			cfg.Contexts = snapshot.Contexts
			cfg.CurrentContext = currentContext
		}
		viper.Set("contexts", snapshot.Contexts)
		viper.Set("current-context", configCurrentContext)
		return err
	}
	return nil
}

// Version unmarshals the json response from the server's version api
type Version struct {
	Build          string `json:"build,omitempty"`
	CommitSHA      string `json:"commitsha,omitempty"`
	ReleaseChannel string `json:"release_channel,omitempty"`
}

// MesheryCtlConfig is configuration structure of mesheryctl with contexts
type MesheryCtlConfig struct {
	Contexts       map[string]Context `yaml:"contexts" mapstructure:"contexts"`
	CurrentContext string             `yaml:"current-context" mapstructure:"current-context"`
	Tokens         []Token            `yaml:"tokens" mapstructure:"tokens"`
}

// Token defines the structure of Token stored in mesheryctl
type Token struct {
	Name     string `yaml:"name" mapstructure:"name"`
	Location string `yaml:"location" mapstructure:"location"`
}

// Context defines a meshery environment
type Context struct {
	Endpoint   string         `yaml:"endpoint,omitempty" mapstructure:"endpoint,omitempty"`
	Token      string         `yaml:"token,omitempty" mapstructure:"token,omitempty"`
	Platform   string         `yaml:"platform" mapstructure:"platform"`
	Components []string       `yaml:"components,omitempty" mapstructure:"components,omitempty"`
	Channel    string         `yaml:"channel,omitempty" mapstructure:"channel,omitempty"`
	Version    string         `yaml:"version,omitempty" mapstructure:"version,omitempty"`
	Provider   string         `yaml:"provider,omitempty" mapstructure:"provider,omitempty"`
	Operator   string         `yaml:"operator,omitempty" mapstructure:"operator,omitempty"`
	EnvVars    map[string]any `yaml:"env,omitempty" mapstructure:"env,omitempty"`
}

// GetMesheryCtl returns a reference to the mesheryctl configuration object
func GetMesheryCtl(v *viper.Viper) (*MesheryCtlConfig, error) {
	c := &MesheryCtlConfig{}
	// Load the config data into the object
	err := v.Unmarshal(&c)
	if err != nil {
		return nil, ErrInvalidMeshConfig(err)
	}
	// In-memory migration: the built-in local provider was renamed
	// "None" -> "Local". Rewrite legacy values so commands behave consistently
	// against post-rename servers. The on-disk config is only updated the next
	// time something else calls viper.WriteConfig. A one-shot Warn is emitted
	// so users see the deprecation when running any mesheryctl command against
	// a legacy meshconfig — visible without --verbose, but only once per
	// process to avoid spam.
	for name, ctx := range c.Contexts {
		if strings.EqualFold(ctx.Provider, "None") {
			ctx.Provider = "Local"
			c.Contexts[name] = ctx
			legacyProviderConfigWarnOnce.Do(func() {
				if mesheryctllogger.Log != nil {
					mesheryctllogger.Log.Warnf("DEPRECATION: provider %q in ~/.meshery/config.yaml is the legacy alias for %q and will be removed in a future Meshery release. Run 'mesheryctl system context view' and update affected contexts. This warning is logged once per process.", "None", "Local")
				}
			})
		}
	}
	return c, nil
}

// UpdateContextInConfig write the given context in meshconfig
func UpdateContextInConfig(context *Context, name string) error {
	cfg, err := GetMesheryCtl(viper.GetViper())
	if err != nil {
		return ErrUpdateConfig(err)
	}
	if err := WriteConfigWithContextRollback(cfg, func() {
		viper.Set("contexts."+name, context)
	}); err != nil {
		return ErrUpdateConfig(err)
	}

	return nil
}

// CheckIfCurrentContextIsValid checks if current context is valid
func (mc *MesheryCtlConfig) CheckIfCurrentContextIsValid() (*Context, error) {
	if mc.CurrentContext == "" {
		return &Context{}, errors.New("Valid context is not available in meshconfig")
	}

	ctx, exists := mc.Contexts[mc.CurrentContext]
	if exists {
		return &ctx, nil
	}

	return &Context{}, errors.New("current context " + mc.CurrentContext + " does not exist")
}
func (mc *MesheryCtlConfig) CheckIfGivenContextIsValid(name string) (*Context, error) {
	ctx, exists := mc.Contexts[name]
	if exists {
		return &ctx, nil
	}

	return &Context{}, errors.New("context " + name + " does not exist")
}

// endpointPadding is the set of characters that cannot make up an endpoint on their own:
// GetEndpoint only trims trailing slashes, so a stored "/// " keeps its slashes and would
// otherwise pass a whitespace-only check while still building a URL without a scheme.
const endpointPadding = "/ \t\r\n\v\f"

// ValidateEndpoint reports a context that has no usable endpoint. Such a context is
// accepted by CheckIfCurrentContextIsValid, because commands that never talk to the
// server (such as `system stop`) still work from it, but every request built from it
// fails later with an opaque `unsupported protocol scheme ""`. The request path calls
// this before it builds a URL.
func (mc *MesheryCtlConfig) ValidateEndpoint(ctx *Context) error {
	if strings.Trim(ctx.GetEndpoint(), endpointPadding) == "" {
		return fmt.Errorf("current context %q has no endpoint; set one in the meshconfig for that context, or add one with `mesheryctl system context create <name> --url <url> --set`", mc.CurrentContext)
	}

	return nil
}

// GetBaseMesheryURL returns the base meshery server URL
func (mc *MesheryCtlConfig) GetBaseMesheryURL() string {
	currentContext, err := mc.CheckIfCurrentContextIsValid()
	if err != nil {
		mesheryctllogger.Log.Fatal(err)
	}

	return currentContext.GetEndpoint()
}

func (mc *MesheryCtlConfig) GetCurrentContextName() string {
	return mc.CurrentContext
}

// GetCurrentContext returns contents of the current context
func (mc *MesheryCtlConfig) GetCurrentContext() (*Context, error) {
	currentContext, err := mc.CheckIfCurrentContextIsValid()
	if err != nil {
		mesheryctllogger.Log.Fatal(err)
	}

	return currentContext, err
}

// GetContext validates and returns a pointer to the named context.
func (mc *MesheryCtlConfig) GetContext(name string) (*Context, error) {
	context, err := mc.CheckIfGivenContextIsValid(name)
	if err != nil {
		mesheryctllogger.Log.Fatal(err)
	}

	return context, err
}

// SetCurrentContext sets current context and returns contents of the current context
func (mc *MesheryCtlConfig) SetCurrentContext(contextName string) error {
	if contextName != "" {
		mc.CurrentContext = contextName
	}
	_, err := mc.CheckIfCurrentContextIsValid()
	return err
}

// GetTokenForContext takes in the contextName and returns the token name and path corresponding
// to the given current context
func (mc *MesheryCtlConfig) GetTokenForContext(contextName string) (Token, error) {
	ctx, ok := mc.Contexts[contextName]
	if !ok {
		return Token{}, fmt.Errorf("no token is associated with context: %s", contextName)
	}

	for _, t := range mc.Tokens {
		if t.Name == ctx.Token {
			return t, nil
		}
	}

	return Token{Name: ctx.Token}, fmt.Errorf("no token found for the given context")
}

// GetTokens returns the tokens present in the config file
func (mc *MesheryCtlConfig) GetTokens() *[]Token {
	return &mc.Tokens
}

// GetEndpoint returns the endpoint of the current context, without trailing slashes.
// Request paths are appended as "<endpoint>/api/...", so a stored endpoint ending in "/" (which
// `system context create --url` accepts) produced "//api/...". Meshery Server redirects that path, and
// Go's HTTP client re-sends a redirected DELETE, POST or PUT as a GET, so the request silently did
// something else. Trimming here covers existing configs as well as new ones.
func (ctx *Context) GetEndpoint() string {
	return strings.TrimRight(ctx.Endpoint, "/")
}

// SetEndpoint sets the endpoint of the current context
func (ctx *Context) SetEndpoint(endpoint string) {
	ctx.Endpoint = endpoint
}

// GetToken returns the token of the current context
func (ctx *Context) GetToken() string {
	return ctx.Token
}

// SetToken sets the token of the current context
func (ctx *Context) SetToken(token string) {
	ctx.Token = token
}

// GetPlatform returns the platform  of the current context
func (ctx *Context) GetPlatform() string {
	return ctx.Platform
}

// SetPlatform sets the platform of the current context
func (ctx *Context) SetPlatform(platform string) {
	ctx.Platform = platform
}

// GetComponents returns the components in the current context
func (ctx *Context) GetComponents() []string {
	return ctx.Components
}

// GetChannel returns the channel of the current context
func (ctx *Context) GetChannel() string {
	return ctx.Channel
}

// SetChannel sets the channel of the current context
func (ctx *Context) SetChannel(channel string) {
	ctx.Channel = channel
}

// GetVersion returns the version of the current context
func (ctx *Context) GetVersion() string {
	return ctx.Version
}

// SetVersion sets the version of the current context
func (ctx *Context) SetVersion(version string) {
	ctx.Version = version
}

// ValidateVersion checks if the version is valid, if empty sets it to default value latest. Returns an error if the version is invalid.
func (ctx *Context) ValidateVersion() error {
	if ctx.Version == "" {
		ctx.Version = "latest"
		return nil
	}

	if ctx.Version == "latest" {
		return nil
	}

	url := "https://github.com/" + constants.GetMesheryGitHubOrg() + "/" + constants.GetMesheryGitHubRepo() + "/releases/tag/" + ctx.Version
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return errors.Wrapf(err, "failed to make GET request to %s", url)
	}

	defer func() {
		if cerr := resp.Body.Close(); cerr != nil {
			mesheryctllogger.Log.Error(cerr)
		}
	}()

	if resp.StatusCode == 404 {
		mesheryctllogger.Log.Fatal(fmt.Errorf("version '%s' is not a valid Meshery release", ctx.Version))
	}

	if resp.StatusCode != http.StatusOK {
		mesheryctllogger.Log.Fatal(fmt.Errorf("failed to validate Meshery release version %s", ctx.Version))
	}

	return nil
}

// GetProvider returns the provider of the current context
func (ctx *Context) GetProvider() string {
	return ctx.Provider
}

// SetProvider sets the provider of the current context
func (ctx *Context) SetProvider(provider string) {
	ctx.Provider = provider
}

// GetOperatorStatus returns a string that denotes the operator status
func (ctx *Context) GetOperatorStatus() string {
	return ctx.Operator
}

// SetOperatorStatus can be used to set operator status
func (ctx *Context) SetOperatorStatus(status string) {
	ctx.Operator = status
}

// GetEnvs returns the environment variables from the context
func (ctx *Context) GetEnvs() map[string]any {
	return ctx.EnvVars
}

// SetEnvs sets the environment variables for the context
func (ctx *Context) SetEnvs(value map[string]any) {
	ctx.EnvVars = value
}

// GetName returns the token name
func (t *Token) GetName() string {
	return t.Name
}

// GetLocation returns the location of the token
func (t *Token) GetLocation() string {
	if filepath.IsAbs(t.Location) {
		return t.Location
	}

	// If file path is relative, then it has to be expanded
	if strings.HasPrefix(t.Location, "~/") {
		usr, err := os.UserHomeDir()
		if err != nil {
			mesheryctllogger.Log.Warn(fmt.Errorf("failed to get user home directory: %w", err))
		}
		return filepath.Join(usr, t.Location[2:])
	}

	// If file path is not absolute, then assume that the file
	// is in the .meshery directory
	home, err := os.UserHomeDir()
	if err != nil {
		mesheryctllogger.Log.Warn(fmt.Errorf("failed to get user home directory: %w", err))
	}

	return filepath.Join(home, ".meshery", t.Location)
}

// SetName sets the token name
func (t *Token) SetName(name string) {
	t.Name = name
}

// SetLocation sets the location of the token
func (t *Token) SetLocation(location string) {
	t.Location = location
}

// GetBuild returns the build number for the binary
func (v *Version) GetBuild() string {
	return v.Build
}

// GetCommitSHA returns the commit sha for the binary
func (v *Version) GetCommitSHA() string {
	return v.CommitSHA
}

// AddTokenToConfig adds token passed to it to mesheryctl config file
func AddTokenToConfig(token Token, configPath string) error {
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		return err
	}

	viper.SetConfigFile(configPath)
	err := viper.ReadInConfig()
	if err != nil {
		return err
	}

	mctlCfg, err := GetMesheryCtl(viper.GetViper())
	if err != nil {
		return errors.Wrap(err, "error processing config")
	}

	if mctlCfg.Tokens == nil {
		mctlCfg.Tokens = []Token{}
	}

	for i := range mctlCfg.Tokens {
		if mctlCfg.Tokens[i].Name == token.Name {
			return errors.New("error adding token: a token with same name already exists")
		}
	}

	mctlCfg.Tokens = append(mctlCfg.Tokens, token)

	viper.Set("contexts", mctlCfg.Contexts)
	viper.Set("current-context", mctlCfg.CurrentContext)
	viper.Set("tokens", mctlCfg.Tokens)

	err = viper.WriteConfig()
	if err != nil {
		return err
	}

	return nil
}

// DeleteTokenFromConfig deletes a token passed to it to mesheryctl config file
func DeleteTokenFromConfig(tokenName string, configPath string) error {
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		return err
	}

	viper.SetConfigFile(configPath)
	err := viper.ReadInConfig()
	if err != nil {
		return err
	}

	mctlCfg, err := GetMesheryCtl(viper.GetViper())
	if err != nil {
		return errors.Wrap(err, "error processing config")
	}

	if mctlCfg.Tokens == nil {
		mctlCfg.Tokens = []Token{}
	}

	for i := range mctlCfg.Tokens {
		if mctlCfg.Tokens[i].Name == tokenName {
			// A context left naming a deleted token makes later requests fall
			// back to the default auth.json, so its token would be sent to
			// that context's server.
			var inUse []string
			for name, ctx := range mctlCfg.Contexts {
				if ctx.Token == tokenName {
					inUse = append(inUse, name)
				}
			}
			if len(inUse) > 0 {
				slices.Sort(inUse)
				return fmt.Errorf("token %q is still used by context(s) %s; set another token on them first with `mesheryctl system token set <token-name> -c <context>`", tokenName, strings.Join(inUse, ", "))
			}
			mctlCfg.Tokens = append(mctlCfg.Tokens[:i], mctlCfg.Tokens[i+1:]...)
			viper.Set("contexts", mctlCfg.Contexts)
			viper.Set("current-context", mctlCfg.CurrentContext)
			viper.Set("tokens", mctlCfg.Tokens)
			err = viper.WriteConfig()
			if err != nil {
				return err
			}
			return nil
		}
	}

	return errors.New("no such token exists")
}

func SetTokenToConfig(tokenName string, configPath string, ctxName string) error {
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		return err
	}

	viper.SetConfigFile(configPath)
	err := viper.ReadInConfig()
	if err != nil {
		return err
	}

	mctlCfg, err := GetMesheryCtl(viper.GetViper())
	if err != nil {
		return errors.Wrap(err, "error processing config")
	}
	context, err := mctlCfg.CheckIfGivenContextIsValid(ctxName)
	if err != nil {
		return err
	}
	// Without this check a mistyped name is saved, and requests made with the
	// context then fall back to the default auth.json instead of failing.
	if !slices.ContainsFunc(mctlCfg.Tokens, func(t Token) bool { return t.Name == tokenName }) {
		return fmt.Errorf("token %q does not exist in meshconfig", tokenName)
	}
	context.Token = tokenName
	err = UpdateContextInConfig(context, ctxName)
	if err != nil {
		return err
	}
	return nil
}

// AddContextToConfig adds context passed to it to mesheryctl config file. If overwrite is set to true, existing
// context with the contextName is overwritten
func AddContextToConfig(contextName string, context Context, configPath string, set bool, overwrite bool) error {
	if strings.Contains(contextName, ".") {
		return fmt.Errorf("context name cannot contain %q", ".")
	}

	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		return err
	}

	viper.SetConfigFile(configPath)
	err := viper.ReadInConfig()
	if err != nil {
		return ErrReadMesheryConfig(err)
	}

	mctlCfg, err := GetMesheryCtl(viper.GetViper())
	if err != nil {
		return err
	}

	if mctlCfg.Contexts == nil {
		mctlCfg.Contexts = map[string]Context{}
	}

	_, exists := mctlCfg.Contexts[contextName]
	if exists && !overwrite {
		return ErrDuplicateContext(errors.New("error adding context: a context with same name already exists"))
	}

	err = WriteConfigWithContextRollback(mctlCfg, func() {
		mctlCfg.Contexts[contextName] = context
		if set {
			mctlCfg.CurrentContext = contextName
		}
		viper.Set("contexts", mctlCfg.Contexts)
		viper.Set("current-context", mctlCfg.CurrentContext)
		viper.Set("tokens", mctlCfg.Tokens)
	})
	if err != nil {
		return ErrWriteMeshConfig(err)
	}

	return nil
}
