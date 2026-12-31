package root

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/utils/kubernetes/cloudauth"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	authv1 "k8s.io/client-go/pkg/apis/clientauthentication/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/rest/fake"
	"k8s.io/client-go/tools/clientcmd"
)

// Re-enter the real CLI in a fresh process, including its initialization hooks.
func TestEKSExec(t *testing.T) {
	const child = "MESHERYCTL_TEST_EKS_CONFIG"
	if path := os.Getenv(child); path != "" {
		// Act as a credential_process that selects its identity from the environment.
		if flag.Arg(0) == "credential-process" {
			profile, hasProfile := os.LookupEnv("AWS_PROFILE")
			fallback, hasFallback := os.LookupEnv("AWS_DEFAULT_PROFILE")
			key := "OTHER"
			switch {
			case profile == "build" && !hasFallback:
				key = "PRIMARY"
			case !hasProfile && fallback == "build":
				key = "FALLBACK"
			case profile == "build" && fallback == "other":
				key = "CONFLICT"
			case profile == "build" && fallback == "build":
				key = "BOTH"
			case profile == "" && hasProfile && fallback == "build":
				key = "EMPTY"
			}
			_, _ = fmt.Printf(`{"Version":1,"AccessKeyId":%q,"SecretAccessKey":"sensitive"}`, key)
			os.Exit(0)
		}
		os.Args = append([]string{"mesheryctl"}, flag.Args()...)
		cobra.OnInitialize(func() { utils.ConfigPath = path })
		if Execute() != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}

	dir := t.TempDir()
	write := func(name, contents string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, []byte(contents), 0600))
		return path
	}
	for _, env := range os.Environ() {
		if key, _, _ := strings.Cut(env, "="); strings.HasPrefix(key, "AWS_") {
			t.Setenv(key, "")
		}
	}
	path := filepath.Join(dir, "kubeconfig")
	t.Setenv(child, path)
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	originalPath := os.Getenv("PATH")
	t.Setenv("PATH", dir)
	t.Setenv("MESHERYCTL_EKS_AUTH_MODE", "")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_PROFILE", "team")
	t.Setenv("AWS_DEFAULT_PROFILE", "missing")
	t.Setenv("AWS_CONFIG_FILE", write("config", ""))
	credentials := func(key string) string {
		return write("credentials", "[team]\naws_access_key_id = "+key+"\naws_secret_access_key = sensitive\n")
	}
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", credentials("FIRST"))

	const endpoint = "https://ABCDEF.gr7.us-west-2.eks.amazonaws.com"
	const arn = "arn:aws:eks:us-west-2:123456789012:cluster/demo"
	api := httptest.NewTLSServer(nil)
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: api.Certificate().Raw})
	api.Close()
	var discoveryKey atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/clusters/demo":
			_, credential, _ := strings.Cut(r.Header.Get("Authorization"), "Credential=")
			key, _, _ := strings.Cut(credential, "/")
			discoveryKey.Store(key)
			_, _ = fmt.Fprintf(w, `{"cluster":{"name":"demo","arn":%q,"endpoint":%q,"status":"ACTIVE","certificateAuthority":{"data":%q}}}`,
				arn, endpoint, base64.StdEncoding.EncodeToString(ca))
		case "/api/system/kubernetes/contexts":
			_, _ = fmt.Fprint(w, `[{"id":"unrelated-id","name":"unrelated"}]`)
		default:
			t.Errorf("unexpected request to %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	t.Setenv("AWS_ENDPOINT_URL_EKS", server.URL)
	meshconfig := write("mesh.yaml", "current-context: test\ncontexts:\n  test:\n    endpoint: "+server.URL+"\n")
	auth := write("auth.json", `{"token":"test"}`)
	prefix := []string{"-test.run=^TestEKSExec$", "--", "--verbose"}
	for _, args := range [][]string{{"connection", "create", "--type", "eks"}, {"system", "config", "eks"}} {
		cmd := exec.CommandContext(t.Context(), os.Args[0], append(append(prefix, args...), "--config", meshconfig, "--token", auth)...)
		cmd.Stdin = strings.NewReader("us-west-2\ndemo\n")
		out, err := cmd.CombinedOutput()
		require.Error(t, err)
		require.Contains(t, string(out), "uploaded exec-auth contexts may be skipped")
	}
	cfg, err := clientcmd.BuildConfigFromFlags("", path)
	require.NoError(t, err)
	require.NotNil(t, cfg.ExecProvider)
	require.Equal(t, "mesheryctl", cfg.ExecProvider.Command)
	t.Setenv("AWS_PROFILE", "missing") // the provisioned profile must win
	request := authv1.ExecCredential{
		TypeMeta: metav1.TypeMeta{APIVersion: authv1.SchemeGroupVersion.String(), Kind: "ExecCredential"},
		Spec:     authv1.ExecCredentialSpec{Cluster: &authv1.Cluster{Server: endpoint, CertificateAuthorityData: ca}},
	}
	run := func(t *testing.T, info, stdin string, success bool) (*authv1.ExecCredentialStatus, string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), os.Args[0], append(prefix, cfg.ExecProvider.Args...)...)
		cmd.Env = append(os.Environ(), "KUBERNETES_EXEC_INFO="+info)
		cmd.Stdin = strings.NewReader(stdin)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if strings.Contains(stderr.String(), "sensitive") || strings.Contains(stderr.String(), "k8s-aws-v1.") {
			t.Fatal("credential material on stderr")
		}
		if !success {
			var exitErr *exec.ExitError
			require.ErrorAs(t, err, &exitErr)
			require.Equal(t, 1, exitErr.ExitCode(), stderr.String())
			require.Zero(t, len(out))
			return nil, stderr.String()
		}
		require.NoError(t, err, stderr.String())
		var response authv1.ExecCredential
		require.NoError(t, json.Unmarshal(out, &response))
		require.Equal(t, request.TypeMeta, response.TypeMeta)
		require.Nil(t, response.Spec.Cluster)
		require.NotNil(t, response.Status)
		require.NotNil(t, response.Status.ExpirationTimestamp)
		return response.Status, stderr.String()
	}
	info := func() string {
		b, err := json.Marshal(request)
		require.NoError(t, err)
		return string(b)
	}
	status, stderr := run(t, info(), "", true)
	require.Empty(t, stderr)
	require.Equal(t, "FIRST", eksSigningKey(t, status.Token))
	require.True(t, status.ExpirationTimestamp.After(time.Now()))
	require.False(t, status.ExpirationTimestamp.After(time.Now().Add(14*time.Minute)))
	require.NoDirExists(t, filepath.Join(dir, ".meshery"))
	for _, malformed := range []string{
		"", "sensitive",
		`{"kind":"ExecCredential","apiVersion":"client.authentication.k8s.io/v1","spec":{}}`,
		`{"kind":"ExecCredential","apiVersion":"client.authentication.k8s.io/v1","spec":{"cluster":null}}`,
	} {
		_, message := run(t, malformed, "", false)
		require.Contains(t, message, "KUBERNETES_EXEC_INFO")
		require.Equal(t, 1, strings.Count(message, "Error code: "+utils.ErrInvalidArgumentCode))
	}
	for _, bad := range []string{
		strings.Replace(info(), "ABCDEF", "sensitive", 1),
		strings.Replace(info(), "v1", "v1beta1", 1),
		strings.Replace(info(), `"cluster":{`, `"cluster":{"insecure-skip-tls-verify":true,`, 1),
		strings.Replace(info(), `"cluster":{`, `"cluster":{"proxy-url":"https://sensitive.invalid",`, 1),
		strings.Replace(info(), `"cluster":{`, `"cluster":{"tls-server-name":"sensitive",`, 1),
	} {
		run(t, bad, "", false)
	}

	t.Run("explicit credential files without a home directory", func(t *testing.T) {
		t.Setenv("HOME", "")
		t.Setenv("USERPROFILE", "")
		status, stderr := run(t, info(), "", true)
		require.Empty(t, stderr)
		require.Equal(t, "FIRST", eksSigningKey(t, status.Token))
	})

	signingKeyAfterProfileChange := func(t *testing.T) string {
		t.Helper()
		kubeconfig := filepath.Join(t.TempDir(), "kubeconfig")
		_, err := utils.ProvisionEKSCluster(t.Context(), "us-west-2", "demo", kubeconfig)
		require.NoError(t, err)
		local, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
		require.NoError(t, err)
		require.NotNil(t, local.ExecProvider)
		t.Setenv("AWS_PROFILE", "later")
		t.Setenv("AWS_DEFAULT_PROFILE", "later")
		local.ExecProvider.Command = os.Args[0]
		local.ExecProvider.Args = append(prefix, local.ExecProvider.Args...)
		var key string
		apiClient := fake.CreateHTTPClient(func(r *http.Request) (*http.Response, error) {
			key = eksSigningKey(t, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
			return &http.Response{StatusCode: http.StatusOK}, nil
		})
		rt, err := rest.HTTPWrappersForConfig(local, apiClient.Transport)
		require.NoError(t, err)
		_, err = rt.RoundTrip(httptest.NewRequestWithContext(t.Context(), http.MethodGet, local.Host, nil))
		require.NoError(t, err)
		return key
	}

	t.Run("profile set only after provisioning", func(t *testing.T) {
		t.Setenv("AWS_PROFILE", "")
		t.Setenv("AWS_DEFAULT_PROFILE", "")
		t.Setenv("AWS_SHARED_CREDENTIALS_FILE", write("profiles", `[default]
aws_access_key_id = ORIGINAL
aws_secret_access_key = sensitive
[later]
aws_access_key_id = OTHER
aws_secret_access_key = sensitive
`))
		require.Equal(t, "ORIGINAL", signingKeyAfterProfileChange(t))
	})

	t.Run("credential_process keeps the provisioned profile", func(t *testing.T) {
		t.Setenv("PATH", originalPath) // The SDK launches the helper through a shell.
		t.Setenv("AWS_SHARED_CREDENTIALS_FILE", write("empty-credentials", ""))
		exe, err := os.Executable()
		require.NoError(t, err)
		t.Setenv("AWS_CONFIG_FILE", write("process-config", fmt.Sprintf(`[profile build]
credential_process = "%s" -test.run=TestEKSExec -- credential-process
`, exe)))
		const unset = "<unset>"
		for _, tc := range []struct{ profile, fallback, want string }{
			{"build", "build", "BOTH"},
			{"build", unset, "PRIMARY"},
			{unset, "build", "FALLBACK"},
			{"build", "other", "CONFLICT"},
			{"", "build", "EMPTY"},
		} {
			t.Run(tc.want, func(t *testing.T) {
				for name, value := range map[string]string{"AWS_PROFILE": tc.profile, "AWS_DEFAULT_PROFILE": tc.fallback} {
					t.Setenv(name, value)
					if value == unset {
						require.NoError(t, os.Unsetenv(name))
					}
				}
				tokenKey := signingKeyAfterProfileChange(t)
				require.Equal(t, tc.want, discoveryKey.Load())
				require.Equal(t, tc.want, tokenKey)
			})
		}
	})

	t.Run("MFA", func(t *testing.T) {
		expiry := time.Now().UTC().Add(2 * time.Minute).Truncate(time.Second)
		sts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.FormValue("Action") != "AssumeRole" || r.FormValue("TokenCode") != "123456" {
				t.Error("expected AssumeRole with MFA")
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_, _ = fmt.Fprintf(w, `<AssumeRoleResponse><AssumeRoleResult><Credentials>
				<AccessKeyId>ROLE</AccessKeyId><SecretAccessKey>sensitive</SecretAccessKey>
				<SessionToken>sensitive</SessionToken><Expiration>%s</Expiration>
				</Credentials></AssumeRoleResult></AssumeRoleResponse>`, expiry.Format(time.RFC3339))
		}))
		defer sts.Close()
		t.Setenv("AWS_ENDPOINT_URL_STS", sts.URL)
		t.Setenv("AWS_CONFIG_FILE", write("role", `[profile team]
role_arn = arn:aws:iam::123456789012:role/team
source_profile = source
mfa_serial = arn:aws:iam::123456789012:mfa/test
`))
		t.Setenv("AWS_SHARED_CREDENTIALS_FILE", write("source", "[source]\naws_access_key_id = SOURCE\naws_secret_access_key = sensitive\n"))
		_, stderr := run(t, info(), "123456\n", false)
		require.Contains(t, stderr, "MFA requires interactive input")
		request.Spec.Interactive = true
		defer func() { request.Spec.Interactive = false }()
		_, stderr = run(t, info(), "", false)
		require.Contains(t, stderr, "unable to read AWS MFA code")
		status, stderr := run(t, info(), "123456\n", true)
		require.Equal(t, "Assume Role MFA token code: ", stderr)
		require.Equal(t, "ROLE", eksSigningKey(t, status.Token))
		require.True(t, status.ExpirationTimestamp.Time.Equal(expiry))
	})

	t.Run("missing credentials", func(t *testing.T) {
		t.Setenv("AWS_SHARED_CREDENTIALS_FILE", write("empty", ""))
		run(t, info(), "", false)
	})
	t.Run("environment credentials", func(t *testing.T) {
		t.Setenv("AWS_ACCESS_KEY_ID", "sensitive")
		t.Setenv("AWS_SECRET_KEY", "sensitive")
		run(t, info(), "", false)
	})

	// Use client-go's actual exec transport and force renewal with a 401.
	var keys []string
	apiClient := fake.CreateHTTPClient(func(r *http.Request) (*http.Response, error) {
		keys = append(keys, eksSigningKey(t, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")))
		if len(keys) == 1 {
			credentials("SECOND")
			return &http.Response{StatusCode: http.StatusUnauthorized}, nil
		}
		return &http.Response{StatusCode: http.StatusOK}, nil
	})
	cfg.ExecProvider.Command = os.Args[0]
	cfg.ExecProvider.Args = append(prefix, cfg.ExecProvider.Args...)
	rt, err := rest.HTTPWrappersForConfig(cfg, apiClient.Transport)
	require.NoError(t, err)
	for range 2 {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, cfg.Host, nil)
		_, err := rt.RoundTrip(req)
		require.NoError(t, err)
	}
	require.Equal(t, []string{"FIRST", "SECOND"}, keys)
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	for _, file := range files {
		data, err := os.ReadFile(filepath.Join(dir, file.Name()))
		require.NoError(t, err)
		require.False(t, bytes.Contains(data, []byte("k8s-aws-v1.")))
	}
}

func eksSigningKey(t *testing.T, token string) string {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(token, "k8s-aws-v1."))
	require.NoError(t, err)
	u, err := url.Parse(string(raw))
	require.NoError(t, err)
	id, _, _ := strings.Cut(u.Query().Get("X-Amz-Credential"), "/")
	return id
}

func TestEKSCredentialError(t *testing.T) {
	err := eksCredentialError(context.DeadlineExceeded)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Equal(t, cloudauth.ErrAWSCredentialsUnavailableCode, meshkiterrors.GetCode(err))
	existing := utils.ErrInvalidArgument(context.Canceled)
	require.Same(t, existing, eksCredentialError(existing))
	require.Same(t, err, eksCredentialError(err))
}
