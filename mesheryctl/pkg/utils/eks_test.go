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

package utils

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	"github.com/aws/aws-sdk-go-v2/service/eks/types"
	"github.com/gofrs/flock"
	"github.com/stretchr/testify/require"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

const (
	testEKSRegion     = "us-west-2"
	testEKSCluster    = "meshery-test"
	testEKSClusterARN = "arn:aws:eks:us-west-2:123456789012:cluster/meshery-test"
	testEKSEndpoint   = "https://ABCD123456.gr7.us-west-2.eks.amazonaws.com"
)

type mockEKSDescribeClient struct {
	output *eks.DescribeClusterOutput
	err    error
	input  *eks.DescribeClusterInput
}

func (m *mockEKSDescribeClient) DescribeCluster(_ context.Context, input *eks.DescribeClusterInput, _ ...func(*eks.Options)) (*eks.DescribeClusterOutput, error) {
	m.input = input
	return m.output, m.err
}

func TestProvisionEKSCluster(t *testing.T) {
	caData := createTestCAData(t)
	tests := []struct {
		name        string
		output      *eks.DescribeClusterOutput
		apiErr      error
		profile     string
		wantErr     string
		checkConfig func(*testing.T, string, *mockEKSDescribeClient)
	}{
		{
			name:    "writes a valid kubeconfig using the selected profile",
			output:  &eks.DescribeClusterOutput{Cluster: validEKSCluster(caData)},
			profile: "meshery-profile",
			checkConfig: func(t *testing.T, path string, client *mockEKSDescribeClient) {
				t.Helper()
				got, err := clientcmd.LoadFromFile(path)
				if err != nil {
					t.Fatalf("load generated kubeconfig: %v", err)
				}
				if client.input == nil || aws.ToString(client.input.Name) != testEKSCluster {
					t.Fatalf("DescribeCluster called with unexpected cluster name")
				}
				cluster, ok := got.Clusters[testEKSClusterARN]
				if !ok {
					t.Fatalf("cluster entry %q was not generated", testEKSClusterARN)
				}
				wantCAData, err := base64.StdEncoding.DecodeString(caData)
				if err != nil {
					t.Fatalf("decode test CA data: %v", err)
				}
				if cluster.Server != testEKSEndpoint || !bytes.Equal(cluster.CertificateAuthorityData, wantCAData) {
					t.Fatalf("generated cluster endpoint or CA did not match the DescribeCluster response")
				}
				authInfo, ok := got.AuthInfos[testEKSClusterARN]
				if !ok || authInfo.Exec == nil {
					t.Fatalf("exec auth entry %q was not generated", testEKSClusterARN)
				}
				execConfig := authInfo.Exec
				if execConfig.APIVersion != "client.authentication.k8s.io/v1" ||
					execConfig.Command != "mesheryctl" || !execConfig.ProvideClusterInfo ||
					execConfig.InteractiveMode != clientcmdapi.IfAvailableExecInteractiveMode {
					t.Fatalf("generated exec configuration does not satisfy the expected AWS ExecCredential contract")
				}
				wantArgs := []string{
					"eks", "get-token", "--region", testEKSRegion,
					"--cluster-name", testEKSCluster,
					"--cluster-sha256", eksClusterHash(testEKSRegion, testEKSCluster, testEKSEndpoint, wantCAData),
					"--profile", "meshery-profile",
				}
				if !slices.Equal(execConfig.Args, wantArgs) {
					t.Fatalf("generated exec arguments = %v, want %v", execConfig.Args, wantArgs)
				}

				if authInfo.Token != "" {
					t.Fatalf("generated kubeconfig unexpectedly contains credentials")
				}
				contextEntry, ok := got.Contexts[testEKSClusterARN]
				if !ok || contextEntry.Cluster != testEKSClusterARN || contextEntry.AuthInfo != testEKSClusterARN {
					t.Fatalf("generated context does not reference the ARN-named cluster and user")
				}
				if got.CurrentContext != testEKSClusterARN {
					t.Fatalf("current context is %q, want %q", got.CurrentContext, testEKSClusterARN)
				}
				assertKubeconfigPermissions(t, path, 0o600)
			},
		},
		{
			name:   "uses the cluster ID for an Outposts cluster",
			output: &eks.DescribeClusterOutput{Cluster: validOutpostsEKSCluster(caData)},
			checkConfig: func(t *testing.T, path string, _ *mockEKSDescribeClient) {
				t.Helper()
				got, err := clientcmd.LoadFromFile(path)
				if err != nil {
					t.Fatalf("load generated kubeconfig: %v", err)
				}
				args := got.AuthInfos[testEKSClusterARN].Exec.Args
				want := []string{"eks", "get-token", "--region", testEKSRegion, "--cluster-id", "local-cluster-id",
					"--cluster-sha256", eksClusterHash(testEKSRegion, "local-cluster-id", testEKSEndpoint, got.Clusters[testEKSClusterARN].CertificateAuthorityData)}
				if !slices.Equal(args, want) {
					t.Fatalf("Outposts exec arguments do not use the cluster ID")
				}
			},
		},
		{
			name: "updating cluster is supported",
			output: &eks.DescribeClusterOutput{Cluster: func() *types.Cluster {
				cluster := validEKSCluster(caData)
				cluster.Status = types.ClusterStatusUpdating
				return cluster
			}()},
			checkConfig: func(t *testing.T, path string, _ *mockEKSDescribeClient) {
				t.Helper()
				got, err := clientcmd.LoadFromFile(path)
				if err != nil {
					t.Fatalf("load generated kubeconfig: %v", err)
				}
				assertEKSConfigEntries(t, got, testEKSEndpoint)
			},
		},
		{
			name:    "cluster not found",
			output:  &eks.DescribeClusterOutput{},
			wantErr: "not found",
		},
		{
			name:    "nil DescribeCluster response",
			output:  nil,
			wantErr: "not found",
		},
		{
			name:    "access denied",
			apiErr:  errors.New("AccessDeniedException"),
			wantErr: "AccessDeniedException",
		},
		{
			name:    "credential retrieval error",
			apiErr:  errors.New("failed to retrieve AWS credentials"),
			wantErr: "failed to retrieve AWS credentials",
		},
		{
			name: "inactive cluster",
			output: &eks.DescribeClusterOutput{Cluster: func() *types.Cluster {
				cluster := validEKSCluster(caData)
				cluster.Status = types.ClusterStatusCreating
				return cluster
			}()},
			wantErr: "is not ACTIVE or UPDATING",
		},
		{
			name: "response cluster name mismatch",
			output: &eks.DescribeClusterOutput{Cluster: func() *types.Cluster {
				cluster := validEKSCluster(caData)
				cluster.Name = aws.String("different-cluster")
				return cluster
			}()},
			wantErr: "does not match requested cluster",
		},
		{
			name: "missing endpoint",
			output: &eks.DescribeClusterOutput{Cluster: func() *types.Cluster {
				cluster := validEKSCluster(caData)
				cluster.Endpoint = nil
				return cluster
			}()},
			wantErr: "has no endpoint",
		},
		{
			name: "invalid endpoint",
			output: &eks.DescribeClusterOutput{Cluster: func() *types.Cluster {
				cluster := validEKSCluster(caData)
				cluster.Endpoint = aws.String("http://not-an-eks-endpoint")
				return cluster
			}()},
			wantErr: "has invalid endpoint",
		},
		{
			name: "missing certificate authority data",
			output: &eks.DescribeClusterOutput{Cluster: func() *types.Cluster {
				cluster := validEKSCluster(caData)
				cluster.CertificateAuthority = nil
				return cluster
			}()},
			wantErr: "has no certificate authority data",
		},
		{
			name: "invalid base64 certificate authority data",
			output: &eks.DescribeClusterOutput{Cluster: func() *types.Cluster {
				cluster := validEKSCluster(caData)
				cluster.CertificateAuthority.Data = aws.String("not-base64")
				return cluster
			}()},
			wantErr: "decode certificate authority data",
		},
		{
			name: "invalid PEM certificate authority data",
			output: &eks.DescribeClusterOutput{Cluster: func() *types.Cluster {
				cluster := validEKSCluster(caData)
				cluster.CertificateAuthority.Data = aws.String(base64.StdEncoding.EncodeToString([]byte("not a certificate")))
				return cluster
			}()},
			wantErr: "invalid certificate authority data",
		},
		{
			name: "missing cluster ARN",
			output: &eks.DescribeClusterOutput{Cluster: func() *types.Cluster {
				cluster := validEKSCluster(caData)
				cluster.Arn = nil
				return cluster
			}()},
			wantErr: "has invalid cluster ARN",
		},
		{
			name: "invalid cluster ARN",
			output: &eks.DescribeClusterOutput{Cluster: func() *types.Cluster {
				cluster := validEKSCluster(caData)
				cluster.Arn = aws.String("not-an-arn")
				return cluster
			}()},
			wantErr: "has invalid cluster ARN",
		},
		{
			name: "cluster ARN name mismatch",
			output: &eks.DescribeClusterOutput{Cluster: func() *types.Cluster {
				cluster := validEKSCluster(caData)
				cluster.Arn = aws.String("arn:aws:eks:us-west-2:123456789012:cluster/different-cluster")
				return cluster
			}()},
			wantErr: "does not match requested cluster",
		},
		{
			name: "invalid local cluster ID",
			output: &eks.DescribeClusterOutput{Cluster: func() *types.Cluster {
				cluster := validOutpostsEKSCluster(caData)
				cluster.Id = nil
				return cluster
			}()},
			wantErr: "has no cluster ID",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config", "kubeconfig")
			client := &mockEKSDescribeClient{output: tt.output, err: tt.apiErr}

			contextName, err := provisionEKSCluster(t.Context(), testEKSRegion, testEKSCluster, path, tt.profile, false, client)
			if err == nil {
				cfg, loadErr := clientcmd.LoadFromFile(path)
				if loadErr != nil {
					t.Fatal(loadErr)
				}
				if contextName == "" || contextName != cfg.CurrentContext {
					t.Fatalf("returned context %q, expected %q", contextName, cfg.CurrentContext)
				}
			} else if contextName != "" {
				t.Fatalf("unexpected context %q after provisioning failure", contextName)
			}
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
				}
				if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
					t.Fatalf("kubeconfig was written despite provisioning failure")
				}
				return
			}
			if err != nil {
				t.Fatalf("provisionEKSCluster() error = %v", err)
			}
			if tt.checkConfig != nil {
				tt.checkConfig(t, path, client)
			}
		})
	}
}

func TestProvisionEKSEndpointOrigins(t *testing.T) {
	cluster := validEKSCluster(createTestCAData(t))
	client := &mockEKSDescribeClient{output: &eks.DescribeClusterOutput{Cluster: cluster}}
	path := filepath.Join(t.TempDir(), "config")
	for _, suffix := range []string{":", ":80", ":8443", ":443:443", "/path", "//", "/%2f", "?", "?key=value", "#", "#fragment"} {
		cluster.Endpoint = aws.String(testEKSEndpoint + suffix)
		_, err := provisionEKSCluster(t.Context(), testEKSRegion, testEKSCluster, path, "", false, client)
		require.ErrorContains(t, err, "invalid endpoint", suffix)
	}
	require.NoFileExists(t, path)
	require.True(t, validEKSOrigin(testEKSEndpoint+":443/"))
	require.False(t, validEKSOrigin("https://user@host"))
}

func TestEKSInteractiveMFABudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reader, writer := io.Pipe()
		defer func() { require.NoError(t, reader.Close()) }()
		defer func() { require.NoError(t, writer.Close()) }()
		go func() {
			time.Sleep(35 * time.Second)
			_, _ = io.WriteString(writer, "123456\n")
		}()
		code, err := readEKSMFACode(t.Context(), reader)
		require.NoError(t, err)
		require.Equal(t, "123456", code)

		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		_, err = readEKSMFACode(ctx, reader)
		require.ErrorIs(t, err, context.DeadlineExceeded)
	})
}

func TestEKSExecWorkloadCredentials(t *testing.T) {
	for _, env := range os.Environ() {
		if key, _, _ := strings.Cut(env, "="); strings.HasPrefix(key, "AWS_") {
			t.Setenv(key, "")
		}
	}
	dir := t.TempDir()
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(dir, "config"))
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(dir, "credentials"))
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	ca := createTestCAData(t)
	data, err := base64.StdEncoding.DecodeString(ca)
	require.NoError(t, err)
	const id = "local-cluster-id"
	hash := eksClusterHash(testEKSRegion, id, testEKSEndpoint, data)
	mint := func(ctx context.Context, server, cert, identifier, fingerprint string) error {
		t.Helper()
		t.Setenv("KUBERNETES_EXEC_INFO", fmt.Sprintf(`{"kind":"ExecCredential","apiVersion":"client.authentication.k8s.io/v1","spec":{"interactive":false,"cluster":{"server":%q,"certificate-authority-data":%q}}}`, server, cert))
		result, err := EKSExecCredential(ctx, testEKSRegion, identifier, "", fingerprint, nil, io.Discard)
		if err != nil {
			require.Nil(t, result)
			return err
		}
		require.True(t, result.Status.ExpirationTimestamp.After(time.Now()))
		require.False(t, result.Status.ExpirationTimestamp.After(time.Now().Add(14*time.Minute)))
		return nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, mint(ctx, testEKSEndpoint, ca, id, hash), context.Canceled)
	for _, key := range []string{"AWS_PROFILE", "AWS_DEFAULT_PROFILE"} {
		t.Run("unexpected "+key, func(t *testing.T) {
			t.Setenv(key, "later")
			require.ErrorContains(t, mint(t.Context(), testEKSEndpoint, ca, id, hash), "configured without a profile")
		})
	}
	for _, lifetime := range []time.Duration{time.Hour, 10 * time.Minute, -time.Minute} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = fmt.Fprintf(w, `{"AccessKeyId":"WORKLOAD","SecretAccessKey":"sensitive","Token":"sensitive","Expiration":%q}`, time.Now().Add(lifetime).UTC().Format(time.RFC3339))
		}))
		defer server.Close()
		t.Setenv("AWS_CONTAINER_CREDENTIALS_FULL_URI", server.URL)
		err := mint(t.Context(), testEKSEndpoint, ca, id, hash)
		if lifetime < 0 {
			require.Error(t, err)
			require.NotContains(t, err.Error(), "sensitive")
			continue
		}
		require.NoError(t, err)
		require.Error(t, mint(t.Context(), testEKSEndpoint, createTestCAData(t), id, hash))
		require.Error(t, mint(t.Context(), testEKSEndpoint, ca, "different", hash))
		for _, host := range []string{"https://other.invalid", "https://abc.us-east-1.eks.amazonaws.com"} {
			require.Error(t, mint(t.Context(), host, ca, id, eksClusterHash(testEKSRegion, id, host, data)))
		}
	}
}

func TestProvisionEKSClusterLiveLocalSDK(t *testing.T) {
	caData := createTestCAData(t)
	requestCount := 0
	clusterStatus := "ACTIVE"
	responseClusterName := testEKSCluster
	responseClusterARN := testEKSClusterARN
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount++
		if r.Method != http.MethodGet || r.URL.Path != "/clusters/"+testEKSCluster {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			if _, err := fmt.Fprint(w, `{"message":"unexpected request"}`); err != nil {
				t.Errorf("write error response: %v", err)
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if _, err := fmt.Fprintf(w, `{"cluster":{"name":%q,"arn":%q,"endpoint":%q,"certificateAuthority":{"data":%q},"status":%q}}`,
			responseClusterName, responseClusterARN, testEKSEndpoint, caData, clusterStatus); err != nil {
			t.Errorf("write cluster response: %v", err)
		}
	}))
	defer server.Close()

	dir := t.TempDir()
	credentialsPath := filepath.Join(dir, "credentials")
	if err := os.WriteFile(credentialsPath, []byte("[team]\naws_access_key_id = TEAM\naws_secret_access_key = team-secret\n"), 0o600); err != nil {
		t.Fatalf("write AWS credentials: %v", err)
	}
	configPath := filepath.Join(dir, "config")
	if err := os.WriteFile(configPath, []byte("[profile team]\nregion = us-west-2\n"), 0o600); err != nil {
		t.Fatalf("write AWS config: %v", err)
	}

	fakeBin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(fakeBin, 0o755); err != nil {
		t.Fatalf("create fake AWS bin: %v", err)
	}
	awsExecutable := "aws"
	awsScript := "#!/bin/sh\nexit 0\n"

	if runtime.GOOS == "windows" {
		awsExecutable = "aws.cmd"
		awsScript = "@echo off\r\nexit /b 0\r\n"
		t.Setenv("PATHEXT", ".CMD")
	}

	if err := os.WriteFile(filepath.Join(fakeBin, awsExecutable), []byte(awsScript), 0o755); err != nil {
		t.Fatalf("write fake AWS executable: %v", err)
	}

	t.Setenv("MESHERYCTL_EKS_AUTH_MODE", "")
	t.Setenv("PATH", t.TempDir())
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", credentialsPath)
	t.Setenv("AWS_CONFIG_FILE", configPath)
	t.Setenv("AWS_PROFILE", "team")
	t.Setenv("AWS_DEFAULT_PROFILE", "")
	t.Setenv("AWS_ACCESS_KEY_ID", "")
	t.Setenv("AWS_ACCESS_KEY", "")
	t.Setenv("AWS_SECRET_KEY", "")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "")
	t.Setenv("AWS_SESSION_TOKEN", "")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_ENDPOINT_URL_EKS", server.URL)
	t.Setenv("AWS_IGNORE_CONFIGURED_ENDPOINT_URLS", "false")

	localAddr := server.Listener.Addr().String()
	client := server.Client()
	client.Transport = &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if addr != localAddr {
				return nil, fmt.Errorf("unexpected EKS test destination %q", addr)
			}
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
	}
	defer client.CloseIdleConnections()

	provision := func(ctx context.Context, path string) error {
		result, err := provisionEKSClusterWithOptions(
			ctx, testEKSRegion, testEKSCluster, path,
			awsconfig.WithHTTPClient(client),
		)
		if err == nil {
			require.Equal(t, testEKSClusterARN, result.ContextName)
			require.Equal(t, os.Getenv("MESHERYCTL_EKS_AUTH_MODE") == "aws", result.Legacy)
		}
		return err
	}

	kubeconfigPath := filepath.Join(dir, "kubeconfig")
	existing := clientcmdapi.NewConfig()
	existing.Clusters["unrelated-cluster"] = &clientcmdapi.Cluster{Server: "https://unrelated.example"}
	existing.AuthInfos["unrelated-user"] = &clientcmdapi.AuthInfo{Token: "unrelated-test-token"}
	existing.Contexts["unrelated-context"] = &clientcmdapi.Context{Cluster: "unrelated-cluster", AuthInfo: "unrelated-user"}
	existing.CurrentContext = "unrelated-context"
	if err := clientcmd.WriteToFile(*existing, kubeconfigPath); err != nil {
		t.Fatalf("write existing kubeconfig: %v", err)
	}

	if err := provision(t.Context(), kubeconfigPath); err != nil {
		t.Fatalf("provision() live local SDK error = %v", err)
	}

	got, err := clientcmd.LoadFromFile(kubeconfigPath)
	if err != nil {
		t.Fatalf("load generated kubeconfig: %v", err)
	}
	if requestCount != 1 {
		t.Fatalf("DescribeCluster request count = %d, want 1", requestCount)
	}
	if got.CurrentContext != testEKSClusterARN {
		t.Fatalf("current context = %q, want %q", got.CurrentContext, testEKSClusterARN)
	}
	if got.Clusters["unrelated-cluster"] == nil || got.AuthInfos["unrelated-user"] == nil || got.Contexts["unrelated-context"] == nil {
		t.Fatal("live SDK provisioning removed unrelated kubeconfig entries")
	}
	assertEKSConfigEntries(t, got, testEKSEndpoint)
	assertKubeconfigPermissions(t, kubeconfigPath, 0o600)

	t.Run("legacy mode requires aws and preserves the selected profile", func(t *testing.T) {
		t.Setenv("MESHERYCTL_EKS_AUTH_MODE", "aws")
		t.Setenv("AWS_PROFILE", "")
		t.Setenv("AWS_DEFAULT_PROFILE", "team")
		path := filepath.Join(dir, "legacy")
		require.ErrorIs(t, provision(t.Context(), path), exec.ErrNotFound)
		t.Setenv("PATH", fakeBin)
		require.NoError(t, provision(t.Context(), path))
		cfg, err := clientcmd.LoadFromFile(path)
		require.NoError(t, err)
		plugin := cfg.AuthInfos[testEKSClusterARN].Exec
		want := []string{"--region", testEKSRegion, "eks", "get-token", "--cluster-name", testEKSCluster, "--output", "json", "--profile", "team"}
		if plugin.Command != "aws" || plugin.ProvideClusterInfo || plugin.InteractiveMode != clientcmdapi.NeverExecInteractiveMode || !slices.Equal(plugin.Args, want) {
			t.Fatal("legacy exec configuration changed")
		}
	})

	t.Run("rejects complete environment credentials", func(t *testing.T) {
		t.Setenv("AWS_ACCESS_KEY_ID", "ENVIRONMENT")
		t.Setenv("AWS_SECRET_ACCESS_KEY", "environment-secret")
		rejectedPath := filepath.Join(dir, "environment-credentials-kubeconfig")
		err := provision(t.Context(), rejectedPath)
		if err == nil || !strings.Contains(err.Error(), "cannot be used for EKS provisioning") {
			t.Fatalf("provision() environment credential error = %v", err)
		}
		if _, err := os.Stat(rejectedPath); !os.IsNotExist(err) {
			t.Fatalf("environment credential provisioning created kubeconfig: stat error = %v", err)
		}
	})

	t.Run("rejects inactive cluster without creating kubeconfig", func(t *testing.T) {
		t.Setenv("AWS_ACCESS_KEY_ID", "")
		t.Setenv("AWS_SECRET_ACCESS_KEY", "")
		clusterStatus = "DELETING"
		rejectedPath := filepath.Join(dir, "inactive-kubeconfig")
		err := provision(t.Context(), rejectedPath)
		if err == nil || !strings.Contains(err.Error(), "not ACTIVE or UPDATING") {
			t.Fatalf("provision() inactive cluster error = %v", err)
		}
		if _, err := os.Stat(rejectedPath); !os.IsNotExist(err) {
			t.Fatalf("inactive cluster provisioning created kubeconfig: stat error = %v", err)
		}
	})

	t.Run("rejects mismatched cluster identity without creating kubeconfig", func(t *testing.T) {
		t.Setenv("AWS_ACCESS_KEY_ID", "")
		t.Setenv("AWS_SECRET_ACCESS_KEY", "")
		clusterStatus = "ACTIVE"
		responseClusterName = "different-cluster"
		rejectedPath := filepath.Join(dir, "mismatched-cluster-kubeconfig")
		err := provision(t.Context(), rejectedPath)
		if err == nil || !strings.Contains(err.Error(), "does not match requested cluster") {
			t.Fatalf("provision() mismatched cluster error = %v", err)
		}
		if _, err := os.Stat(rejectedPath); !os.IsNotExist(err) {
			t.Fatalf("mismatched cluster provisioning created kubeconfig: stat error = %v", err)
		}
	})
}

func TestLoadEKSConfigUsesSelectedProfile(t *testing.T) {
	dir := t.TempDir()
	credentialsPath := filepath.Join(dir, "credentials")
	credentials := "[default]\naws_access_key_id = DEFAULT\naws_secret_access_key = default-secret\n\n[team]\naws_access_key_id = TEAM\naws_secret_access_key = team-secret\n"
	if err := os.WriteFile(credentialsPath, []byte(credentials), 0o600); err != nil {
		t.Fatalf("write AWS credentials: %v", err)
	}
	configPath := filepath.Join(dir, "config")
	if err := os.WriteFile(configPath, nil, 0o600); err != nil {
		t.Fatalf("write AWS config: %v", err)
	}

	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", credentialsPath)
	t.Setenv("AWS_CONFIG_FILE", configPath)
	t.Setenv("AWS_PROFILE", "")
	t.Setenv("AWS_ACCESS_KEY_ID", "")
	t.Setenv("AWS_ACCESS_KEY", "")
	t.Setenv("AWS_SECRET_KEY", "")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "")
	t.Setenv("AWS_SESSION_TOKEN", "")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")

	cfg, err := loadEKSConfig(t.Context(), testEKSRegion, "team")
	if err != nil {
		t.Fatalf("load AWS config: %v", err)
	}
	got, err := cfg.Credentials.Retrieve(t.Context())
	if err != nil {
		t.Fatalf("retrieve selected profile credentials: %v", err)
	}
	if got.AccessKeyID != "TEAM" {
		t.Fatalf("resolved access key ID = %q, want credentials from the selected team profile", got.AccessKeyID)
	}
}

func TestLoadEKSConfigRejectsEnvironmentCredentials(t *testing.T) {
	dir := t.TempDir()
	credentialsPath := filepath.Join(dir, "credentials")
	credentials := "[team]\naws_access_key_id = TEAM\naws_secret_access_key = team-secret\n"
	if err := os.WriteFile(credentialsPath, []byte(credentials), 0o600); err != nil {
		t.Fatalf("write AWS credentials: %v", err)
	}
	configPath := filepath.Join(dir, "config")
	if err := os.WriteFile(configPath, nil, 0o600); err != nil {
		t.Fatalf("write AWS config: %v", err)
	}

	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", credentialsPath)
	t.Setenv("AWS_CONFIG_FILE", configPath)
	t.Setenv("AWS_PROFILE", "team")
	t.Setenv("AWS_ACCESS_KEY_ID", "ENVIRONMENT")
	t.Setenv("AWS_ACCESS_KEY", "")
	t.Setenv("AWS_SECRET_KEY", "")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "environment-secret")
	t.Setenv("AWS_SESSION_TOKEN", "")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")

	cfg, err := loadEKSConfig(t.Context(), testEKSRegion, "team")
	if err == nil {
		t.Fatalf("loadEKSConfig() returned config with access key %q, want environment credential rejection", cfg.Credentials)
	}
	if !strings.Contains(err.Error(), "cannot be used for EKS provisioning") {
		t.Fatalf("loadEKSConfig() error = %q, want environment credential rejection", err)
	}
}

func TestLoadEKSConfigIncompleteEnvironmentCredentialsUseSelectedProfile(t *testing.T) {
	dir := t.TempDir()
	credentialsPath := filepath.Join(dir, "credentials")
	credentials := "[wrong]\naws_access_key_id = WRONG\naws_secret_access_key = wrong-secret\n\n[team]\naws_access_key_id = TEAM\naws_secret_access_key = team-secret\n"
	if err := os.WriteFile(credentialsPath, []byte(credentials), 0o600); err != nil {
		t.Fatalf("write AWS credentials: %v", err)
	}
	configPath := filepath.Join(dir, "config")
	if err := os.WriteFile(configPath, nil, 0o600); err != nil {
		t.Fatalf("write AWS config: %v", err)
	}

	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", credentialsPath)
	t.Setenv("AWS_CONFIG_FILE", configPath)
	t.Setenv("AWS_PROFILE", "wrong")
	t.Setenv("AWS_ACCESS_KEY_ID", "INCOMPLETE")
	t.Setenv("AWS_ACCESS_KEY", "")
	t.Setenv("AWS_SECRET_KEY", "")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "")
	t.Setenv("AWS_SESSION_TOKEN", "")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")

	cfg, err := loadEKSConfig(t.Context(), testEKSRegion, "team")
	if err != nil {
		t.Fatalf("load AWS config: %v", err)
	}
	got, err := cfg.Credentials.Retrieve(t.Context())
	if err != nil {
		t.Fatalf("retrieve selected profile credentials: %v", err)
	}
	if got.AccessKeyID != "TEAM" {
		t.Fatalf("resolved access key ID = %q, want selected team profile credentials", got.AccessKeyID)
	}
}

func TestLoadEKSConfigRejectsEnvironmentSessionTokenCredentials(t *testing.T) {
	dir := t.TempDir()
	credentialsPath := filepath.Join(dir, "credentials")
	credentials := "[team]\naws_access_key_id = TEAM\naws_secret_access_key = team-secret\naws_session_token = team-token\n"
	if err := os.WriteFile(credentialsPath, []byte(credentials), 0o600); err != nil {
		t.Fatalf("write AWS credentials: %v", err)
	}
	configPath := filepath.Join(dir, "config")
	if err := os.WriteFile(configPath, nil, 0o600); err != nil {
		t.Fatalf("write AWS config: %v", err)
	}

	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", credentialsPath)
	t.Setenv("AWS_CONFIG_FILE", configPath)
	t.Setenv("AWS_PROFILE", "team")
	t.Setenv("AWS_ACCESS_KEY_ID", "ENVIRONMENT")
	t.Setenv("AWS_ACCESS_KEY", "")
	t.Setenv("AWS_SECRET_KEY", "")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "environment-secret")
	t.Setenv("AWS_SESSION_TOKEN", "environment-session-token")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")

	cfg, err := loadEKSConfig(t.Context(), testEKSRegion, "team")
	if err == nil {
		t.Fatalf("loadEKSConfig() returned config with session credentials %q, want environment credential rejection", cfg.Credentials)
	}
	if !strings.Contains(err.Error(), "cannot be used for EKS provisioning") {
		t.Fatalf("loadEKSConfig() error = %q, want environment credential rejection", err)
	}
}

func TestMergeEKSKubeConfig(t *testing.T) {
	eksConfig := kubeConfigForTest(testEKSClusterARN, testEKSClusterARN, testEKSClusterARN, testEKSEndpoint)

	t.Run("creates a kubeconfig and restricts permissions", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "nested", "config")
		if err := mergeEKSKubeConfig(context.Background(), path, eksConfig); err != nil {
			t.Fatalf("mergeEKSKubeConfig() error = %v", err)
		}
		got, err := clientcmd.LoadFromFile(path)
		if err != nil {
			t.Fatalf("load merged kubeconfig: %v", err)
		}
		assertEKSConfigEntries(t, got, testEKSEndpoint)
		assertKubeconfigPermissions(t, path, 0o600)
	})

	t.Run("preserves unrelated entries and selects the EKS context", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config")
		existing := clientcmdapi.NewConfig()
		existing.Clusters["unrelated-cluster"] = &clientcmdapi.Cluster{Server: "https://unrelated.example"}
		existing.AuthInfos["unrelated-user"] = &clientcmdapi.AuthInfo{Token: "unrelated-test-token"}
		existing.Contexts["unrelated-context"] = &clientcmdapi.Context{
			Cluster:  "unrelated-cluster",
			AuthInfo: "unrelated-user",
		}
		existing.Clusters[testEKSCluster] = &clientcmdapi.Cluster{Server: "https://same-short-name.example"}
		existing.AuthInfos[testEKSCluster] = &clientcmdapi.AuthInfo{Token: "short-name-test-token"}
		existing.Contexts[testEKSCluster] = &clientcmdapi.Context{
			Cluster:  testEKSCluster,
			AuthInfo: testEKSCluster,
		}
		existing.CurrentContext = "unrelated-context"
		if err := clientcmd.WriteToFile(*existing, path); err != nil {
			t.Fatalf("write existing kubeconfig: %v", err)
		}

		if err := mergeEKSKubeConfig(context.Background(), path, eksConfig); err != nil {
			t.Fatalf("mergeEKSKubeConfig() error = %v", err)
		}
		got, err := clientcmd.LoadFromFile(path)
		if err != nil {
			t.Fatalf("load merged kubeconfig: %v", err)
		}
		assertEKSConfigEntries(t, got, testEKSEndpoint)
		if got.Clusters["unrelated-cluster"] == nil ||
			got.Clusters["unrelated-cluster"].Server != "https://unrelated.example" {
			t.Fatalf("unrelated cluster was not preserved")
		}
		if got.AuthInfos["unrelated-user"] == nil ||
			got.AuthInfos["unrelated-user"].Token != "unrelated-test-token" {
			t.Fatalf("unrelated user was not preserved")
		}
		if got.Contexts["unrelated-context"] == nil ||
			got.Contexts["unrelated-context"].Cluster != "unrelated-cluster" {
			t.Fatalf("unrelated context was not preserved")
		}
		if got.Clusters[testEKSCluster] == nil ||
			got.Clusters[testEKSCluster].Server != "https://same-short-name.example" {
			t.Fatalf("short-name cluster was unexpectedly replaced")
		}
		if got.AuthInfos[testEKSCluster] == nil ||
			got.AuthInfos[testEKSCluster].Token != "short-name-test-token" {
			t.Fatalf("short-name user was unexpectedly replaced")
		}
		if got.Contexts[testEKSCluster] == nil ||
			got.Contexts[testEKSCluster].Cluster != testEKSCluster {
			t.Fatalf("short-name context was unexpectedly replaced")
		}
		if got.CurrentContext != testEKSClusterARN {
			t.Fatalf("current context is %q, want %q", got.CurrentContext, testEKSClusterARN)
		}
	})

	t.Run("updates matching EKS entries without duplicates", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config")
		existing := kubeConfigForTest(testEKSClusterARN, testEKSClusterARN, testEKSClusterARN, "https://old.example")
		if err := clientcmd.WriteToFile(*existing, path); err != nil {
			t.Fatalf("write existing kubeconfig: %v", err)
		}

		if err := mergeEKSKubeConfig(context.Background(), path, eksConfig); err != nil {
			t.Fatalf("mergeEKSKubeConfig() error = %v", err)
		}
		got, err := clientcmd.LoadFromFile(path)
		if err != nil {
			t.Fatalf("load merged kubeconfig: %v", err)
		}
		if len(got.Clusters) != 1 || len(got.AuthInfos) != 1 || len(got.Contexts) != 1 {
			t.Fatalf("matching EKS entries were duplicated")
		}
		assertEKSConfigEntries(t, got, testEKSEndpoint)
	})

	t.Run("preserves existing kubeconfig permissions", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config")
		if err := clientcmd.WriteToFile(*eksConfig, path); err != nil {
			t.Fatalf("write existing kubeconfig: %v", err)
		}
		if err := os.Chmod(path, 0o640); err != nil {
			t.Fatalf("chmod existing kubeconfig: %v", err)
		}

		if err := mergeEKSKubeConfig(context.Background(), path, eksConfig); err != nil {
			t.Fatalf("mergeEKSKubeConfig() error = %v", err)
		}

		assertKubeconfigPermissions(t, path, 0o640)
	})

	t.Run("preserves kubeconfig symlink", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "actual-config")
		link := filepath.Join(dir, "config")

		if err := clientcmd.WriteToFile(*eksConfig, target); err != nil {
			t.Fatalf("write target kubeconfig: %v", err)
		}

		if err := os.Symlink(target, link); err != nil {
			t.Skipf("symlinks are not supported: %v", err)
		}

		if err := mergeEKSKubeConfig(context.Background(), link, eksConfig); err != nil {
			t.Fatalf("mergeEKSKubeConfig() error = %v", err)
		}

		info, err := os.Lstat(link)
		if err != nil {
			t.Fatalf("lstat kubeconfig symlink: %v", err)
		}
		if info.Mode()&os.ModeSymlink == 0 {
			t.Fatal("kubeconfig symlink was replaced")
		}

		got, err := clientcmd.LoadFromFile(target)
		if err != nil {
			t.Fatalf("load target kubeconfig: %v", err)
		}
		assertEKSConfigEntries(t, got, testEKSEndpoint)
	})

	t.Run("resolves a dangling relative link through a directory alias", func(t *testing.T) {
		dir := t.TempDir()
		subdir := filepath.Join(dir, "real", "subdir")
		if err := os.MkdirAll(subdir, 0o700); err != nil {
			t.Fatal(err)
		}
		alias := filepath.Join(dir, "alias")
		if err := os.Symlink(subdir, alias); err != nil {
			t.Skipf("symlinks are not supported: %v", err)
		}
		link := filepath.Join(alias, "config")
		if err := os.Symlink(filepath.Join("..", "new-config"), link); err != nil {
			t.Fatal(err)
		}
		if err := mergeEKSKubeConfig(t.Context(), link, eksConfig); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{link, filepath.Join(dir, "real", "new-config")} {
			got, err := clientcmd.LoadFromFile(path)
			if err != nil {
				t.Fatal(err)
			}
			assertEKSConfigEntries(t, got, testEKSEndpoint)
		}
	})

	t.Run("preserves a multi-level dangling symlink chain", func(t *testing.T) {
		dir := t.TempDir()
		nestedDir := filepath.Join(dir, "nested")
		if err := os.MkdirAll(nestedDir, 0o755); err != nil {
			t.Fatalf("create target directory: %v", err)
		}

		target := filepath.Join(nestedDir, "actual-config")
		alias := filepath.Join(dir, "alias")
		link := filepath.Join(dir, "config")

		if err := os.Symlink(filepath.Join("nested", "actual-config"), alias); err != nil {
			t.Skipf("symlinks are not supported: %v", err)
		}
		if err := os.Symlink("alias", link); err != nil {
			t.Skipf("symlinks are not supported: %v", err)
		}

		if err := mergeEKSKubeConfig(context.Background(), link, eksConfig); err != nil {
			t.Fatalf("mergeEKSKubeConfig() error = %v", err)
		}

		for _, symlink := range []string{link, alias} {
			info, err := os.Lstat(symlink)
			if err != nil {
				t.Fatalf("lstat %q: %v", symlink, err)
			}
			if info.Mode()&os.ModeSymlink == 0 {
				t.Fatalf("%q was replaced instead of preserved as a symlink", symlink)
			}
		}

		got, err := clientcmd.LoadFromFile(target)
		if err != nil {
			t.Fatalf("load final target kubeconfig: %v", err)
		}
		assertEKSConfigEntries(t, got, testEKSEndpoint)
	})

	t.Run("does not merge when lock acquisition is cancelled", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config")
		lock := flock.New(path + ".meshery.lock")

		if err := lock.Lock(); err != nil {
			t.Fatalf("acquire test lock: %v", err)
		}
		defer func() {
			if err := lock.Unlock(); err != nil {
				t.Errorf("failed to unlock kubeconfig lock: %v", err)
			}
		}()

		ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
		defer cancel()

		err := mergeEKSKubeConfig(ctx, path, &clientcmdapi.Config{})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("mergeEKSKubeConfig() error = %v, want context deadline exceeded", err)
		}

		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("kubeconfig should not be written after lock cancellation; stat error = %v", err)
		}
	})

	t.Run("rejects malformed existing kubeconfig without changing it", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config")
		before := []byte("clusters: [")
		if err := os.WriteFile(path, before, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := mergeEKSKubeConfig(context.Background(), path, eksConfig); err == nil {
			t.Fatal("mergeEKSKubeConfig() accepted malformed kubeconfig")
		}
		after, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read original kubeconfig: %v", err)
		}
		if string(after) != string(before) {
			t.Fatal("malformed kubeconfig was modified")
		}
	})
}

func validEKSCluster(caData string) *types.Cluster {
	return &types.Cluster{
		Arn:                  aws.String(testEKSClusterARN),
		CertificateAuthority: &types.Certificate{Data: aws.String(caData)},
		Endpoint:             aws.String(testEKSEndpoint),
		Name:                 aws.String(testEKSCluster),
		Status:               types.ClusterStatusActive,
	}
}

func validOutpostsEKSCluster(caData string) *types.Cluster {
	cluster := validEKSCluster(caData)
	cluster.Id = aws.String("local-cluster-id")
	cluster.OutpostConfig = &types.OutpostConfigResponse{}
	return cluster
}

func createTestCAData(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate test CA key: %v", err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Meshery test CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create test CA certificate: %v", err)
	}
	pemData := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return base64.StdEncoding.EncodeToString(pemData)
}

func kubeConfigForTest(clusterName, userName, contextName, endpoint string) *clientcmdapi.Config {
	config := clientcmdapi.NewConfig()
	config.Clusters[clusterName] = &clientcmdapi.Cluster{Server: endpoint}
	config.AuthInfos[userName] = &clientcmdapi.AuthInfo{
		Exec: &clientcmdapi.ExecConfig{
			APIVersion:      "client.authentication.k8s.io/v1",
			Command:         "aws",
			Args:            []string{"eks", "get-token"},
			InteractiveMode: clientcmdapi.NeverExecInteractiveMode,
		},
	}
	config.Contexts[contextName] = &clientcmdapi.Context{Cluster: clusterName, AuthInfo: userName}
	config.CurrentContext = contextName
	return config
}

func assertEKSConfigEntries(t *testing.T, config *clientcmdapi.Config, endpoint string) {
	t.Helper()
	cluster := config.Clusters[testEKSClusterARN]
	if cluster == nil || cluster.Server != endpoint {
		t.Fatalf("EKS cluster entry was not present with expected endpoint")
	}
	if config.AuthInfos[testEKSClusterARN] == nil {
		t.Fatalf("EKS user entry %q was not present", testEKSClusterARN)
	}
	if config.Contexts[testEKSClusterARN] == nil ||
		config.Contexts[testEKSClusterARN].Cluster != testEKSClusterARN ||
		config.Contexts[testEKSClusterARN].AuthInfo != testEKSClusterARN {
		t.Fatalf("EKS context %q was not present with expected references", testEKSClusterARN)
	}
	if config.CurrentContext != testEKSClusterARN {
		t.Fatalf("current context is %q, want %q", config.CurrentContext, testEKSClusterARN)
	}
}

func TestLoadEKSConfigCredentialGuard(t *testing.T) {
	const complete = "complete AWS environment credentials"
	const incomplete = "incomplete AWS environment credentials"

	tests := []struct {
		name    string
		env     map[string]string
		profile string
		want    string
	}{
		{
			name: "complete canonical credentials",
			env: map[string]string{
				"AWS_ACCESS_KEY_ID":     "key",
				"AWS_SECRET_ACCESS_KEY": "secret",
			},
			want: complete,
		},
		{
			name: "complete legacy alias credentials",
			env: map[string]string{
				"AWS_ACCESS_KEY": "key",
				"AWS_SECRET_KEY": "secret",
			},
			want: complete,
		},
		{
			name: "complete aliases with named profile",
			env: map[string]string{
				"AWS_ACCESS_KEY": "key",
				"AWS_SECRET_KEY": "secret",
			},
			profile: "team",
			want:    complete,
		},
		{
			name: "canonical access key and alias secret",
			env: map[string]string{
				"AWS_ACCESS_KEY_ID": "key",
				"AWS_SECRET_KEY":    "secret",
			},
			want: complete,
		},
		{
			name: "alias access key and canonical secret",
			env: map[string]string{
				"AWS_ACCESS_KEY":        "key",
				"AWS_SECRET_ACCESS_KEY": "secret",
			},
			want: complete,
		},
		{
			name: "incomplete access key without profile",
			env: map[string]string{
				"AWS_ACCESS_KEY_ID": "key",
			},
			want: incomplete,
		},
		{
			name: "incomplete secret key without profile",
			env: map[string]string{
				"AWS_SECRET_ACCESS_KEY": "secret",
			},
			want: incomplete,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, key := range []string{
				"AWS_ACCESS_KEY_ID",
				"AWS_SECRET_ACCESS_KEY",
				"AWS_ACCESS_KEY",
				"AWS_SECRET_KEY",
				"AWS_SESSION_TOKEN",
				"AWS_PROFILE",
				"AWS_DEFAULT_PROFILE",
			} {
				t.Setenv(key, "")
			}

			t.Setenv("AWS_EC2_METADATA_DISABLED", "true")

			for key, value := range tt.env {
				t.Setenv(key, value)
			}

			_, err := loadEKSConfig(
				t.Context(),
				"us-east-1",
				tt.profile,
			)

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("expected error containing %q, got %v", tt.want, err)
			}
		})
	}
}

func TestLoadEKSConfigMFAProfile(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config")
	credentialsPath := filepath.Join(dir, "credentials")

	sharedConfig := `[profile team]
role_arn = arn:aws:iam::123456789012:role/team
source_profile = source
mfa_serial = arn:aws:iam::123456789012:mfa/test
`

	sharedCredentials := `[source]
aws_access_key_id = TESTKEY
aws_secret_access_key = test-secret
`

	if err := os.WriteFile(configPath, []byte(sharedConfig), 0600); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(credentialsPath, []byte(sharedCredentials), 0600); err != nil {
		t.Fatal(err)
	}

	for _, key := range []string{
		"AWS_ACCESS_KEY_ID",
		"AWS_SECRET_ACCESS_KEY",
		"AWS_ACCESS_KEY",
		"AWS_SECRET_KEY",
		"AWS_SESSION_TOKEN",
		"AWS_DEFAULT_PROFILE",
	} {
		t.Setenv(key, "")
	}

	t.Setenv("AWS_CONFIG_FILE", configPath)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", credentialsPath)
	t.Setenv("AWS_PROFILE", "team")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")

	cfg, err := loadEKSConfig(t.Context(), "us-east-1", "team")
	if err != nil {
		t.Fatalf("failed to load MFA role profile: %v", err)
	}

	if cfg.Credentials == nil {
		t.Fatal("expected an AWS credential provider")
	}
}

func TestNativeEKSCommandForms(t *testing.T) {
	for _, tc := range []struct {
		command string
		args    []string
		want    bool
	}{
		{"mesheryctl", []string{"eks", "get-token"}, true},
		{"/opt/bin/mesheryctl", []string{"eks", "get-token"}, true},
		{"mesheryctl", []string{"--verbose", "eks", "get-token"}, true},
		{`C:\bin\mesheryctl.exe`, []string{"eks", "--verbose", "get-token"}, true},
		{"aws", []string{"eks", "get-token"}, false},
		{"mesheryctl", []string{"system", "config", "eks"}, false},
	} {
		auth := &clientcmdapi.AuthInfo{Exec: &clientcmdapi.ExecConfig{Command: tc.command, Args: tc.args}}
		require.Equal(t, tc.want, isNativeEKSAuth(auth), "%s %v", tc.command, tc.args)
	}
}

func TestNativeEKSUpload(t *testing.T) {
	originalToken := TokenFlag
	t.Cleanup(func() { TokenFlag = originalToken })
	TokenFlag = GetToken(t)
	path := filepath.Join(t.TempDir(), "kubeconfig")
	cfg := kubeConfigForTest("legacy", "legacy", "legacy", "https://legacy.example.org")
	cfg.Clusters["gke"] = &clientcmdapi.Cluster{Server: "https://gke.example.org"}
	cfg.AuthInfos["gke"] = &clientcmdapi.AuthInfo{Token: "gke-test-token"}
	cfg.Contexts["gke"] = &clientcmdapi.Context{Cluster: "gke", AuthInfo: "gke"}
	cfg.CurrentContext = ""
	kept, err := clientcmd.Write(*cfg)
	require.NoError(t, err)
	want, err := clientcmd.Load(kept)
	require.NoError(t, err)
	cfg.AuthInfos["private-user"] = &clientcmdapi.AuthInfo{Token: "excluded-bearer"}
	cfg.Contexts["private-alias"] = &clientcmdapi.Context{Cluster: testEKSClusterARN, AuthInfo: "private-user"}
	cfg.Contexts["shared-alias"] = &clientcmdapi.Context{Cluster: testEKSClusterARN, AuthInfo: "gke"}
	cfg.Clusters[testEKSClusterARN] = &clientcmdapi.Cluster{Server: testEKSEndpoint}
	cfg.AuthInfos[testEKSClusterARN] = &clientcmdapi.AuthInfo{Exec: &clientcmdapi.ExecConfig{
		Command: "/usr/bin/mesheryctl", Args: []string{"--verbose", "eks", "get-token", "--profile", "private-team"},
		Env: []clientcmdapi.ExecEnvVar{{Name: "AWS_DEFAULT_PROFILE", Value: "private-fallback"}},
	}}
	cfg.Contexts[testEKSClusterARN] = &clientcmdapi.Context{Cluster: testEKSClusterARN, AuthInfo: testEKSClusterARN}
	cfg.CurrentContext = testEKSClusterARN
	data, err := clientcmd.Write(*cfg)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, data, 0600))

	for _, params := range []map[string]string{nil, {"contextName": "gke"}, {"selectedContexts": `["id-gke"]`}} {
		req, err := UploadFileWithParams("http://localhost:9081/api/system/kubernetes", params, ParamName, path)
		require.NoError(t, err)
		body, err := io.ReadAll(req.Body)
		require.NoError(t, req.Body.Close())
		require.NoError(t, err)
		req.Body = io.NopCloser(bytes.NewReader(body))
		require.NoError(t, req.ParseMultipartForm(1<<20))
		require.Len(t, req.MultipartForm.Value, len(params))
		for key, value := range params {
			require.Equal(t, []string{value}, req.MultipartForm.Value[key])
		}
		file, _, err := req.FormFile("k8sfile")
		require.NoError(t, err)
		uploaded, err := io.ReadAll(file)
		require.NoError(t, file.Close())
		require.NoError(t, err)
		got, err := clientcmd.Load(uploaded)
		require.NoError(t, err)
		require.Equal(t, want, got)
		for _, value := range []string{testEKSClusterARN, testEKSEndpoint, "private-team", "private-fallback", "excluded-bearer"} {
			require.NotContains(t, string(body), value)
		}
	}
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, data, after)
}

func TestNativeEKSUploadContextNames(t *testing.T) {
	for _, deleted := range []bool{false, true} {
		t.Run(fmt.Sprintf("deleted=%t", deleted), func(t *testing.T) {
			cfg := kubeConfigForTest("dev", "aks-user", "dev", "https://aks.example.org")
			cfg.AuthInfos["aks-user"] = &clientcmdapi.AuthInfo{Token: "retained"}
			user, cluster := "dev", "eks-prod"
			if deleted {
				user, cluster = testEKSClusterARN, testEKSClusterARN
				cfg.CurrentContext = testEKSClusterARN
			} else {
				cfg.Contexts["eks-context"] = &clientcmdapi.Context{Cluster: cluster, AuthInfo: user}
			}
			cfg.AuthInfos[user] = &clientcmdapi.AuthInfo{Exec: &clientcmdapi.ExecConfig{
				Command: "mesheryctl", Args: []string{"eks", "get-token"},
			}}
			cfg.Clusters[cluster] = &clientcmdapi.Cluster{Server: testEKSEndpoint}
			data, err := clientcmd.Write(*cfg)
			require.NoError(t, err)
			filtered, err := withoutNativeEKS(data)
			require.NoError(t, err)
			require.NotContains(t, string(filtered), testEKSClusterARN)
			require.NotContains(t, string(filtered), testEKSEndpoint)
			got, err := clientcmd.Load(filtered)
			require.NoError(t, err)
			require.Len(t, got.Contexts, 1)
			require.Len(t, got.Clusters, 1)
			require.Len(t, got.AuthInfos, 1)
			require.Equal(t, "aks-user", got.Contexts["dev"].AuthInfo)
			require.Equal(t, "https://aks.example.org", got.Clusters["dev"].Server)
			require.Equal(t, "retained", got.AuthInfos["aks-user"].Token)
			if deleted {
				require.Empty(t, got.CurrentContext)
			} else {
				require.Equal(t, "dev", got.CurrentContext)
			}
		})
	}
}
