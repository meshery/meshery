package utils

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	"github.com/aws/aws-sdk-go-v2/service/eks/types"
	"github.com/gofrs/flock"
	"github.com/pkg/errors"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

type eksDescribeClusterAPI interface {
	DescribeCluster(
		context.Context,
		*eks.DescribeClusterInput,
		...func(*eks.Options),
	) (*eks.DescribeClusterOutput, error)
}

// ProvisionEKSCluster loads AWS configuration using the SDK's default
// credential chain, describes the requested EKS cluster, and merges its
// connection details into the specified kubeconfig.
func ProvisionEKSCluster(ctx context.Context, region string, clusterName string, kubeconfigPath string) (string, error) {
	result, err := ProvisionEKSForRegistration(ctx, region, clusterName, kubeconfigPath)
	return result.ContextName, err
}

// EKSProvisionResult records which authentication mode wrote the context.
type EKSProvisionResult struct {
	ContextName string
	Legacy      bool
}

// ProvisionEKSForRegistration returns the mode used by this invocation, even
// if another process replaces the kubeconfig before registration.
func ProvisionEKSForRegistration(ctx context.Context, region, clusterName, kubeconfigPath string) (EKSProvisionResult, error) {
	return provisionEKSClusterWithOptions(ctx, region, clusterName, kubeconfigPath)
}

func provisionEKSClusterWithOptions(ctx context.Context, region string, clusterName string, kubeconfigPath string, options ...func(*config.LoadOptions) error) (EKSProvisionResult, error) {
	mode := os.Getenv("MESHERYCTL_EKS_AUTH_MODE")
	switch mode {
	case "", "native":
	case "aws":
		if _, err := exec.LookPath("aws"); err != nil {
			return EKSProvisionResult{}, err
		}
	default:
		return EKSProvisionResult{}, errors.New("MESHERYCTL_EKS_AUTH_MODE must be native or aws")
	}

	profile := eksProfile()
	cfg, err := loadEKSConfig(ctx, region, profile, options...)
	if err != nil {
		return EKSProvisionResult{}, errors.Wrap(err, "failed to load AWS SDK configuration")
	}

	legacy := mode == "aws"
	name, err := provisionEKSCluster(
		ctx,
		region,
		clusterName,
		kubeconfigPath,
		profile,
		legacy,
		eks.NewFromConfig(cfg),
	)
	if err != nil {
		return EKSProvisionResult{}, err
	}
	return EKSProvisionResult{ContextName: name, Legacy: legacy}, nil
}

func eksProfile() string {
	if profile := os.Getenv("AWS_PROFILE"); profile != "" {
		return profile
	}
	return os.Getenv("AWS_DEFAULT_PROFILE")
}

func loadEKSConfig(ctx context.Context, region string, profile string, options ...func(*config.LoadOptions) error) (aws.Config, error) {
	loadOptions := []func(*config.LoadOptions) error{
		config.WithRegion(region),
		config.WithAssumeRoleCredentialOptions(func(o *stscreds.AssumeRoleOptions) {
			o.TokenProvider = stscreds.StdinTokenProvider
		}),
	}
	hasCanonicalAccessKey := os.Getenv("AWS_ACCESS_KEY_ID") != ""
	hasCanonicalSecretKey := os.Getenv("AWS_SECRET_ACCESS_KEY") != ""

	// The AWS SDK also recognizes legacy credential aliases.
	hasAccessKey := hasCanonicalAccessKey || os.Getenv("AWS_ACCESS_KEY") != ""
	hasSecretKey := hasCanonicalSecretKey || os.Getenv("AWS_SECRET_KEY") != ""

	completeEnvironmentCredentials := hasAccessKey && hasSecretKey
	if completeEnvironmentCredentials {
		return aws.Config{}, fmt.Errorf(
			"complete AWS environment credentials cannot be used for EKS provisioning; configure a shared AWS profile with AWS_PROFILE or AWS_DEFAULT_PROFILE",
		)
	}
	// Without an explicit profile, the AWS CLI can fail on incomplete
	// canonical environment credentials even when SDK discovery succeeds.
	if profile == "" && (hasCanonicalAccessKey || hasCanonicalSecretKey) {
		return aws.Config{}, fmt.Errorf(
			"incomplete AWS environment credentials cannot be used for EKS provisioning without a shared AWS profile; configure AWS_PROFILE or AWS_DEFAULT_PROFILE",
		)
	}

	if profile != "" {
		loadOptions = append(loadOptions, config.WithSharedConfigProfile(profile))
	}

	return config.LoadDefaultConfig(ctx, append(loadOptions, options...)...)
}

// provisionEKSCluster describes and validates the cluster, builds its
// kubeconfig entries, and merges them into the existing kubeconfig.
func provisionEKSCluster(ctx context.Context, region string, clusterName string, kubeconfigPath string, profile string, legacy bool, eksClient eksDescribeClusterAPI) (string, error) {
	describeOutput, err := eksClient.DescribeCluster(
		ctx,
		&eks.DescribeClusterInput{
			Name: aws.String(clusterName),
		},
	)
	if err != nil {
		return "", errors.Wrap(
			err,
			fmt.Sprintf("failed to describe EKS cluster %q", clusterName),
		)
	}

	if describeOutput == nil || describeOutput.Cluster == nil {
		return "", fmt.Errorf("EKS cluster %q not found", clusterName)
	}

	cluster := describeOutput.Cluster
	if aws.ToString(cluster.Name) != clusterName {
		return "", fmt.Errorf(
			"EKS response cluster name %q does not match requested cluster %q",
			aws.ToString(cluster.Name),
			clusterName,
		)
	}
	if cluster.Status != types.ClusterStatusActive &&
		cluster.Status != types.ClusterStatusUpdating {
		return "", fmt.Errorf(
			"EKS cluster %q is not ACTIVE or UPDATING (current status: %s)",
			clusterName,
			cluster.Status,
		)
	}

	endpoint := aws.ToString(cluster.Endpoint)
	if endpoint == "" {
		return "", fmt.Errorf("EKS cluster %q has no endpoint", clusterName)
	}

	if !validEKSOrigin(endpoint) {
		return "", fmt.Errorf("EKS cluster %q has invalid endpoint", clusterName)
	}

	if cluster.CertificateAuthority == nil ||
		cluster.CertificateAuthority.Data == nil {
		return "", fmt.Errorf(
			"EKS cluster %q has no certificate authority data",
			clusterName,
		)
	}

	caData, err := base64.StdEncoding.DecodeString(
		aws.ToString(cluster.CertificateAuthority.Data),
	)
	if err != nil {
		return "", errors.Wrap(err, "failed to decode certificate authority data")
	}

	if len(caData) == 0 ||
		!x509.NewCertPool().AppendCertsFromPEM(caData) {
		return "", fmt.Errorf(
			"EKS cluster %q has invalid certificate authority data",
			clusterName,
		)
	}

	clusterARN := aws.ToString(cluster.Arn)
	parsedARN, err := arn.Parse(clusterARN)
	if err != nil ||
		parsedARN.Service != "eks" ||
		parsedARN.Region != region ||
		parsedARN.AccountID == "" ||
		!strings.HasPrefix(parsedARN.Resource, "cluster/") ||
		strings.TrimPrefix(parsedARN.Resource, "cluster/") == "" {
		return "", fmt.Errorf(
			"EKS cluster %q has invalid cluster ARN %q",
			clusterName,
			clusterARN,
		)
	}
	if arnClusterName := strings.TrimPrefix(parsedARN.Resource, "cluster/"); arnClusterName != clusterName {
		return "", fmt.Errorf(
			"EKS cluster ARN %q does not match requested cluster %q",
			clusterARN,
			clusterName,
		)
	}

	// Use the cluster ARN consistently for cluster, user, and context names.
	eksConfig := clientcmdapi.NewConfig()

	eksCluster := clientcmdapi.NewCluster()
	eksCluster.Server = endpoint
	eksCluster.CertificateAuthorityData = caData
	eksConfig.Clusters[clusterARN] = eksCluster

	clusterFlag := "--cluster-name"
	clusterIdentifier := clusterName

	// EKS local clusters on Outposts require --cluster-id.
	if cluster.OutpostConfig != nil {
		clusterIdentifier = aws.ToString(cluster.Id)
		if clusterIdentifier == "" {
			return "", fmt.Errorf(
				"local EKS cluster %q has no cluster ID",
				clusterName,
			)
		}
		clusterFlag = "--cluster-id"
	}

	plugin := &clientcmdapi.ExecConfig{APIVersion: "client.authentication.k8s.io/v1"}
	if legacy {
		plugin.Command = "aws"
		plugin.Args = []string{"--region", region, "eks", "get-token", clusterFlag, clusterIdentifier, "--output", "json"}
		plugin.InteractiveMode = clientcmdapi.NeverExecInteractiveMode
	} else {
		plugin.Command = "mesheryctl"
		plugin.Args = []string{
			"eks", "get-token", "--region", region, clusterFlag, clusterIdentifier,
			"--cluster-sha256", eksClusterHash(region, clusterIdentifier, endpoint, caData),
		}
		plugin.ProvideClusterInfo = true
		plugin.InteractiveMode = clientcmdapi.IfAvailableExecInteractiveMode
	}
	if profile != "" {
		plugin.Args = append(plugin.Args, "--profile", profile)
	}
	if !legacy {
		// credential_process can inspect either variable, even when --profile
		// selects the SDK profile. ExecEnvVar cannot express an unset variable.
		var unset []string
		for _, name := range []string{"AWS_PROFILE", "AWS_DEFAULT_PROFILE"} {
			value, ok := os.LookupEnv(name)
			plugin.Env = append(plugin.Env, clientcmdapi.ExecEnvVar{Name: name, Value: value})
			if !ok {
				unset = append(unset, name)
			}
		}
		plugin.Env = append(plugin.Env, clientcmdapi.ExecEnvVar{
			Name: "MESHERYCTL_EKS_UNSET_PROFILES", Value: strings.Join(unset, ","),
		})
	}
	authInfo := clientcmdapi.NewAuthInfo()
	authInfo.Exec = plugin
	eksConfig.AuthInfos[clusterARN] = authInfo

	eksContext := clientcmdapi.NewContext()
	eksContext.Cluster = clusterARN
	eksContext.AuthInfo = clusterARN
	eksConfig.Contexts[clusterARN] = eksContext
	eksConfig.CurrentContext = clusterARN

	if err := mergeEKSKubeConfig(ctx, kubeconfigPath, eksConfig); err != nil {
		return "", err
	}
	return clusterARN, nil
}

// Accept only HTTPS origins here. MeshKit checks AWS domains and signing
// regions when the exec plugin requests a token.
func validEKSOrigin(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || strings.TrimSuffix(endpoint, "/") != "https://"+u.Host {
		return false
	}
	host := u.Hostname()
	return (u.Host == host || u.Host == host+":443") &&
		len(validation.IsDNS1123Subdomain(strings.ToLower(strings.TrimSuffix(host, ".")))) == 0
}

// Bind the exec arguments to the cluster details validated at discovery.
// Like any exec plugin, this requires a trusted kubeconfig.
func eksClusterHash(region, id, endpoint string, ca []byte) string {
	data := fmt.Sprintf("%s\x00%s\x00%s\x00%s", region, id, endpoint, ca)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(data)))
}

// resolveKubeconfigPath resolves a kubeconfig symlink without requiring
// its final target to exist. Relative symlink targets are resolved relative
// to the directory containing the symlink.
func resolveKubeconfigPath(path string) (string, error) {
	absolutePath, err := filepath.Abs(path)
	if err != nil {
		return "", errors.Wrap(err, "failed to resolve kubeconfig path")
	}

	seen := make(map[string]struct{})

	var resolve func(string) (string, error)
	resolve = func(candidate string) (string, error) {
		candidate = filepath.Clean(candidate)

		resolved, err := filepath.EvalSymlinks(candidate)
		if err == nil {
			return resolved, nil
		}

		linkInfo, lstatErr := os.Lstat(candidate)
		if lstatErr != nil {
			if !os.IsNotExist(lstatErr) {
				return "", errors.Wrap(lstatErr, "failed to inspect kubeconfig path")
			}

			// Resolve existing parent components while preserving any
			// directories that still need to be created.
			parent, parentErr := resolve(filepath.Dir(candidate))
			if parentErr != nil {
				return "", parentErr
			}
			return filepath.Join(parent, filepath.Base(candidate)), nil
		}

		if linkInfo.Mode()&os.ModeSymlink == 0 {
			return "", errors.Wrap(err, "failed to resolve kubeconfig path")
		}

		if _, exists := seen[candidate]; exists {
			return "", fmt.Errorf("symlink loop detected while resolving kubeconfig path %q", candidate)
		}
		seen[candidate] = struct{}{}

		target, readErr := os.Readlink(candidate)
		if readErr != nil {
			return "", errors.Wrap(readErr, "failed to read kubeconfig symlink")
		}

		if !filepath.IsAbs(target) {
			parent, parentErr := filepath.EvalSymlinks(filepath.Dir(candidate))
			if parentErr != nil {
				return "", errors.Wrap(parentErr, "failed to resolve kubeconfig symlink parent")
			}
			target = filepath.Join(parent, target)
		}

		return resolve(target)
	}

	return resolve(absolutePath)
}

// mergeEKSKubeConfig preserves unrelated kubeconfig entries, replaces
// matching EKS entries, and makes the new EKS context current. It writes
// through a temporary file and atomically renames it into place.
func mergeEKSKubeConfig(ctx context.Context, path string, eksConfig *clientcmdapi.Config) error {
	// Resolve symlinks before locking so aliases to the same kubeconfig
	// serialize on one canonical lock file.
	resolvedPath, err := resolveKubeconfigPath(path)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(resolvedPath), 0o755); err != nil {
		return errors.Wrap(err, "failed to create kubeconfig target directory")
	}

	// Keep the lock for the entire read/merge/write/rename operation.
	lock := flock.New(resolvedPath + ".meshery.lock")
	locked, err := lock.TryLockContext(ctx, 100*time.Millisecond)
	if err != nil {
		return errors.Wrap(err, "failed to lock kubeconfig")
	}
	if !locked {
		return fmt.Errorf("failed to acquire kubeconfig lock")
	}
	defer func() {
		_ = lock.Unlock()
	}()

	existing := clientcmdapi.NewConfig()
	fileMode := os.FileMode(0o600)
	var originalInfo os.FileInfo

	info, err := os.Stat(resolvedPath)
	if err == nil {
		originalInfo = info
		fileMode = info.Mode().Perm()

		loaded, err := clientcmd.LoadFromFile(resolvedPath)
		if err != nil {
			return errors.Wrap(err, "failed to load existing kubeconfig")
		}
		existing = loaded
	} else if !os.IsNotExist(err) {
		return errors.Wrap(err, "failed to stat kubeconfig path")
	}

	for name, cluster := range eksConfig.Clusters {
		existing.Clusters[name] = cluster
	}
	for name, authInfo := range eksConfig.AuthInfos {
		existing.AuthInfos[name] = authInfo
	}
	for name, context := range eksConfig.Contexts {
		existing.Contexts[name] = context
	}

	if eksConfig.CurrentContext != "" {
		existing.CurrentContext = eksConfig.CurrentContext
	}

	tmpFile, err := createPrivateKubeconfigFile(filepath.Dir(resolvedPath))
	if err != nil {
		return errors.Wrap(err, "failed to create temporary kubeconfig")
	}

	tmpPath := tmpFile.Name()
	defer func() {
		_ = os.Remove(tmpPath)
	}()

	if err := tmpFile.Close(); err != nil {
		return errors.Wrap(err, "failed to close temporary kubeconfig")
	}

	if err := clientcmd.WriteToFile(*existing, tmpPath); err != nil {
		return errors.Wrap(err, "failed to write kubeconfig")
	}

	if originalInfo != nil {
		if err := preserveKubeconfigGroup(originalInfo, tmpPath); err != nil {
			return errors.Wrap(err, "failed to preserve kubeconfig group ownership")
		}
	}

	if err := os.Chmod(tmpPath, fileMode); err != nil {
		return errors.Wrap(err, "failed to set kubeconfig file permissions")
	}

	if err := os.Rename(tmpPath, resolvedPath); err != nil {
		return errors.Wrap(err, "failed to install kubeconfig")
	}

	return nil
}

// isNativeEKSAuth matches the exec command written by native EKS provisioning.
func isNativeEKSAuth(auth *clientcmdapi.AuthInfo) bool {
	if auth == nil || auth.Exec == nil {
		return false
	}
	e := auth.Exec
	// Kubeconfigs can move between Windows and Unix. Global flags may
	// precede the command or appear between the two subcommands.
	name := filepath.Base(strings.ReplaceAll(e.Command, `\`, "/"))
	if !strings.EqualFold(name, "mesheryctl") && !strings.EqualFold(name, "mesheryctl.exe") {
		return false
	}
	seenEKS := false
	for _, arg := range e.Args {
		if arg == "eks" {
			seenEKS = true
		} else if seenEKS && arg == "get-token" {
			return true
		}
	}
	return false
}

// withoutNativeEKS filters the upload copy, leaving local credentials in place.
func withoutNativeEKS(data []byte) ([]byte, error) {
	cfg, err := clientcmd.Load(data)
	if err != nil {
		return nil, err
	}
	users, clusters := make(map[string]bool), make(map[string]bool)
	for name, auth := range cfg.AuthInfos {
		if isNativeEKSAuth(auth) {
			users[name] = true
			// Only generated EKS ARN keys link a user to a cluster after
			// its context has been deleted. Other names are independent.
			if id, err := arn.Parse(name); err == nil && id.Service == "eks" &&
				strings.HasPrefix(id.Resource, "cluster/") && id.Resource != "cluster/" {
				clusters[name] = true
			}
			delete(cfg.AuthInfos, name)
		}
	}
	if len(users) == 0 {
		return data, nil
	}
	// Include aliases, even if the local context or cluster was renamed.
	for _, ctx := range cfg.Contexts {
		if users[ctx.AuthInfo] && ctx.Cluster != "" {
			clusters[ctx.Cluster] = true
		}
	}
	for name := range clusters {
		delete(cfg.Clusters, name)
	}
	excludedUsers := make(map[string]bool)
	for name, ctx := range cfg.Contexts {
		if users[ctx.AuthInfo] || clusters[ctx.Cluster] {
			excludedUsers[ctx.AuthInfo] = true
			delete(cfg.Contexts, name)
		}
	}
	if _, ok := cfg.Contexts[cfg.CurrentContext]; !ok {
		cfg.CurrentContext = ""
	}
	// Keep credentials shared with a retained context.
	for _, ctx := range cfg.Contexts {
		delete(excludedUsers, ctx.AuthInfo)
	}
	for name := range excludedUsers {
		delete(cfg.AuthInfos, name)
	}
	return clientcmd.Write(*cfg)
}
