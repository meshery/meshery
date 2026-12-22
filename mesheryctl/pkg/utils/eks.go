package utils

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	"github.com/aws/aws-sdk-go-v2/service/eks/types"
	"github.com/gofrs/flock"
	"github.com/pkg/errors"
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
func ProvisionEKSCluster(ctx context.Context, region string, clusterName string, kubeconfigPath string) error {
	if _, err := exec.LookPath("aws"); err != nil {
		return errors.Wrap(err, "AWS CLI is required for EKS authentication; install aws and ensure it is available in PATH")
	}

	profile := os.Getenv("AWS_PROFILE")
	if profile == "" {
		profile = os.Getenv("AWS_DEFAULT_PROFILE")
	}

	loadOptions := []func(*config.LoadOptions) error{
		config.WithRegion(region),
	}

	cfg, err := config.LoadDefaultConfig(ctx, loadOptions...)
	if err != nil {
		return errors.Wrap(err, "failed to load AWS SDK configuration")
	}

	return provisionEKSCluster(
		ctx,
		region,
		clusterName,
		kubeconfigPath,
		profile,
		eks.NewFromConfig(cfg),
	)
}

// provisionEKSCluster describes and validates the cluster, builds its
// kubeconfig entries, and merges them into the existing kubeconfig.
func provisionEKSCluster(ctx context.Context, region string, clusterName string, kubeconfigPath string, profile string, eksClient eksDescribeClusterAPI) error {
	describeOutput, err := eksClient.DescribeCluster(
		ctx,
		&eks.DescribeClusterInput{
			Name: aws.String(clusterName),
		},
	)
	if err != nil {
		return errors.Wrap(
			err,
			fmt.Sprintf("failed to describe EKS cluster %q", clusterName),
		)
	}

	if describeOutput == nil || describeOutput.Cluster == nil {
		return fmt.Errorf("EKS cluster %q not found", clusterName)
	}

	cluster := describeOutput.Cluster
	if cluster.Status != types.ClusterStatusActive &&
		cluster.Status != types.ClusterStatusUpdating {
		return fmt.Errorf(
			"EKS cluster %q is not ACTIVE or UPDATING (current status: %s)",
			clusterName,
			cluster.Status,
		)
	}

	endpoint := aws.ToString(cluster.Endpoint)
	if endpoint == "" {
		return fmt.Errorf("EKS cluster %q has no endpoint", clusterName)
	}

	endpointURL, err := url.ParseRequestURI(endpoint)
	if err != nil ||
		endpointURL.Scheme != "https" ||
		endpointURL.Hostname() == "" ||
		endpointURL.User != nil ||
		endpointURL.RawQuery != "" ||
		endpointURL.Fragment != "" {
		return fmt.Errorf(
			"EKS cluster %q has invalid endpoint %q",
			clusterName,
			endpoint,
		)
	}

	if cluster.CertificateAuthority == nil ||
		cluster.CertificateAuthority.Data == nil {
		return fmt.Errorf(
			"EKS cluster %q has no certificate authority data",
			clusterName,
		)
	}

	caData, err := base64.StdEncoding.DecodeString(
		aws.ToString(cluster.CertificateAuthority.Data),
	)
	if err != nil {
		return errors.Wrap(err, "failed to decode certificate authority data")
	}

	if len(caData) == 0 ||
		!x509.NewCertPool().AppendCertsFromPEM(caData) {
		return fmt.Errorf(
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
		return fmt.Errorf(
			"EKS cluster %q has invalid cluster ARN %q",
			clusterName,
			clusterARN,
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
			return fmt.Errorf(
				"local EKS cluster %q has no cluster ID",
				clusterName,
			)
		}
		clusterFlag = "--cluster-id"
	}

	execArgs := []string{
		"--region", region,
		"eks", "get-token",
		clusterFlag, clusterIdentifier,
		"--output", "json",
	}

	authInfo := clientcmdapi.NewAuthInfo()
	authInfo.Exec = &clientcmdapi.ExecConfig{
		APIVersion:      "client.authentication.k8s.io/v1",
		Command:         "aws",
		Args:            execArgs,
		InteractiveMode: clientcmdapi.NeverExecInteractiveMode,
	}

	if profile != "" {
		authInfo.Exec.Env = []clientcmdapi.ExecEnvVar{
			{Name: "AWS_PROFILE", Value: profile},
			{Name: "AWS_DEFAULT_PROFILE", Value: profile},
		}
	}
	eksConfig.AuthInfos[clusterARN] = authInfo

	eksContext := clientcmdapi.NewContext()
	eksContext.Cluster = clusterARN
	eksContext.AuthInfo = clusterARN
	eksConfig.Contexts[clusterARN] = eksContext
	eksConfig.CurrentContext = clusterARN

	return mergeEKSKubeConfig(kubeconfigPath, eksConfig)
}

// resolveKubeconfigPath resolves a kubeconfig symlink without requiring
// its final target to exist. Relative symlink targets are resolved relative
// to the directory containing the symlink.
func resolveKubeconfigPath(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err == nil {
		return resolved, nil
	}

	linkInfo, lstatErr := os.Lstat(path)
	if lstatErr != nil {
		if os.IsNotExist(lstatErr) {
			return path, nil
		}
		return "", errors.Wrap(lstatErr, "failed to inspect kubeconfig path")
	}

	if linkInfo.Mode()&os.ModeSymlink == 0 {
		return path, nil
	}

	target, err := os.Readlink(path)
	if err != nil {
		return "", errors.Wrap(err, "failed to read kubeconfig symlink")
	}

	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(path), target)
	}
	target = filepath.Clean(target)

	parent, err := filepath.EvalSymlinks(filepath.Dir(target))
	if err != nil {
		return "", errors.Wrap(err, "failed to resolve kubeconfig symlink target directory")
	}

	return filepath.Join(parent, filepath.Base(target)), nil
}

// mergeEKSKubeConfig preserves unrelated kubeconfig entries, replaces
// matching EKS entries, and makes the new EKS context current. It writes
// through a temporary file and atomically renames it into place.
func mergeEKSKubeConfig(path string, eksConfig *clientcmdapi.Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return errors.Wrap(err, "failed to create kubeconfig directory")
	}

	// Keep the lock for the entire read/merge/write/rename operation.
	lock := flock.New(path + ".lock")
	if err := lock.Lock(); err != nil {
		return errors.Wrap(err, "failed to lock kubeconfig")
	}
	defer func() {
		_ = lock.Unlock()
	}()

	resolvedPath, err := resolveKubeconfigPath(path)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(resolvedPath), 0o755); err != nil {
		return errors.Wrap(err, "failed to create kubeconfig target directory")
	}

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

	tmpFile, err := os.CreateTemp(
		filepath.Dir(resolvedPath),
		".kubeconfig-*.tmp",
	)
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
