package utils

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestGKEConfigValidation(t *testing.T) {
	tests := []struct {
		name      string
		config    GKEConfig
		wantError bool
	}{
		{
			name: "valid config",
			config: GKEConfig{
				ConfigPath: "/tmp/config",
				SAName:     "test",
				Namespace:  "default",
			},
			wantError: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.config.validate()
			if (err != nil) != tt.wantError {
				t.Errorf("validate() error = %v, wantError %v", err, tt.wantError)
			}
		})
	}
}

func TestPrerequisiteChecking(t *testing.T) {
	// Temporarily disable stdout
	old := os.Stdout
	os.Stdout = nil
	defer func() { os.Stdout = old }()

	cfg := &GKEConfig{
		ConfigPath: "/tmp/config",
		SAName:     "test-sa",
		Namespace:  "default",
	}

	err := cfg.checkPrerequisites()
	if err != nil {
		t.Logf("Prerequisites check failed: %v", err)
	}
}

func TestScriptGeneration(t *testing.T) {
	cfg := &GKEConfig{
		ConfigPath: "/tmp/test-config",
		SAName:     "test-service-account",
		Namespace:  "test-namespace",
	}

	script := cfg.generateScript()
	if script == "" {
		t.Error("Script generation failed: empty script")
	}
}

func TestInvalidConfigurations(t *testing.T) {
	invalidCfg := &GKEConfig{
		ConfigPath: "",
		SAName:     "",
		Namespace:  "",
	}

	if err := invalidCfg.validate(); err == nil {
		t.Error("Expected validation to fail for empty config")
	}
}

func TestFullConfiguration(t *testing.T) {
	// Temporarily disable stdout
	old := os.Stdout
	os.Stdout = nil
	defer func() { os.Stdout = old }()

	err := GenerateConfigGKE("/tmp/test-config", "test-sa", "default")
	if err == nil {
		t.Error("Expected error in non-k8s environment")
	}
}

// fakeKubectlScript stands in for kubectl so the generated GKE script can run
// end to end without a cluster. FAKE_KUBECTL_FAIL=ca|token makes the matching
// secret lookup fail, which the generated script must surface as an error.
// FAKE_KUBECTL_FAIL=ca-invalid returns non-base64 ca data instead.
// under every shell, including a POSIX sh without pipefail (dash).
const fakeKubectlScript = `#!/bin/sh
case "$*" in
  "create sa "*|"create clusterrolebinding "*)
    exit 0
    ;;
  "apply -f -")
    cat > /dev/null
    exit 0
    ;;
  "get secret "*"ca"*"crt"*)
    if [ "$FAKE_KUBECTL_FAIL" = "ca" ]; then
      echo "fake kubectl: ca lookup failed" >&2
      exit 1
    fi
    if [ "$FAKE_KUBECTL_FAIL" = "ca-invalid" ]; then
      printf '%s' '!!!not-base64!!!'
      exit 0
    fi
    printf '%s' 'ZmFrZS1jYQ=='
    ;;
  "get secret "*" -o json")
    if [ "$FAKE_KUBECTL_FAIL" = "token" ]; then
      echo "fake kubectl: token lookup failed" >&2
      exit 1
    fi
    printf '%s' '{"data":{"token":"ZmFrZS10b2tlbg=="}}'
    ;;
  "config current-context")
    echo "fake-context"
    ;;
  "config get-contexts "*)
    echo "CURRENT NAME CLUSTER AUTHINFO NAMESPACE"
    echo "* fake-context fake-cluster fake-user default"
    ;;
  "config view "*)
    printf '%s' 'https://fake.example.invalid'
    ;;
  "config set-credentials "*)
    printf '%s\n' "$*" >> "$FAKE_KUBECTL_LOG"
    ;;
  "config "*)
    exit 0
    ;;
  *)
    echo "fake kubectl: unexpected arguments: $*" >&2
    exit 1
    ;;
esac
`

func gkeTestShells(t *testing.T) []string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("generated GKE script targets POSIX shells")
	}
	var shells []string
	for _, shell := range []string{"sh", "dash", "bash"} {
		if path, err := exec.LookPath(shell); err == nil {
			shells = append(shells, path)
		}
	}
	if len(shells) == 0 {
		t.Skip("no POSIX shell available")
	}
	return shells
}

// runGeneratedGKEScript runs the full generated script under shell with a fake
// kubectl first on PATH and returns its combined output and error.
func runGeneratedGKEScript(t *testing.T, shell, fail string) (string, string, error) {
	t.Helper()

	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "kubectl"), []byte(fakeKubectlScript), 0o755); err != nil {
		t.Fatal(err)
	}
	// The generated script sleeps while the token secret is populated.
	if err := os.WriteFile(filepath.Join(binDir, "sleep"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	cfg := &GKEConfig{
		ConfigPath: filepath.Join(dir, "config"),
		SAName:     "test-service-account",
		Namespace:  "test-namespace",
	}

	cmd := exec.Command(shell, "-c", cfg.generateScript())
	cmd.Env = append(os.Environ(),
		"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"FAKE_KUBECTL_FAIL="+fail,
		"FAKE_KUBECTL_LOG="+filepath.Join(dir, "kubectl.log"),
	)
	out, err := cmd.CombinedOutput()
	return dir, string(out), err
}

// Regression test for #26940: executeScript runs the generated script with
// `sh -c`, so it must not use bash-only options unguarded. On Debian/Ubuntu
// sh is dash and `set -o pipefail` exits before any setup happens.
func TestGeneratedGKEScriptRunsUnderPOSIXSh(t *testing.T) {
	for _, shell := range gkeTestShells(t) {
		t.Run(filepath.Base(shell), func(t *testing.T) {
			dir, out, err := runGeneratedGKEScript(t, shell, "")
			if err != nil {
				t.Fatalf("generated script failed under %s: %v\n%s", shell, err, out)
			}
			if !strings.Contains(out, "Setup Complete") {
				t.Errorf("generated script did not finish under %s:\n%s", shell, out)
			}

			ca, err := os.ReadFile(filepath.Join(dir, "ca.crt"))
			if err != nil {
				t.Fatalf("reading generated ca.crt: %v\n%s", err, out)
			}
			if string(ca) != "fake-ca" {
				t.Errorf("ca.crt = %q, want %q", ca, "fake-ca")
			}

			log, err := os.ReadFile(filepath.Join(dir, "kubectl.log"))
			if err != nil {
				t.Fatalf("reading fake kubectl log: %v\n%s", err, out)
			}
			if !strings.Contains(string(log), "--token=fake-token") {
				t.Errorf("decoded token was not passed to set-credentials, log:\n%s", log)
			}
		})
	}
}

// Dropping pipefail for dash must not turn a failed kubectl lookup into a
// silently empty ca.crt or token: the script has to fail either way.
func TestGeneratedGKEScriptSurfacesKubectlFailure(t *testing.T) {
	for _, shell := range gkeTestShells(t) {
		for _, fail := range []string{"ca", "token"} {
			t.Run(filepath.Base(shell)+"/"+fail, func(t *testing.T) {
				_, out, err := runGeneratedGKEScript(t, shell, fail)
				if err == nil {
					t.Fatalf("generated script succeeded under %s despite %s lookup failure:\n%s", shell, fail, out)
				}
				if strings.Contains(out, "Setup Complete") {
					t.Errorf("generated script reported completion under %s despite %s lookup failure:\n%s", shell, fail, out)
				}
			})
		}
	}
}

// Invalid base64 must fail without leaving a partial ca.crt (or its temp
// file) behind: decoding goes to ca.crt.tmp and is moved into place only
// on success.
func TestGeneratedGKEScriptInvalidBase64LeavesNoCACert(t *testing.T) {
	for _, shell := range gkeTestShells(t) {
		t.Run(filepath.Base(shell), func(t *testing.T) {
			dir, out, err := runGeneratedGKEScript(t, shell, "ca-invalid")
			if err == nil {
				t.Fatalf("generated script succeeded under %s despite invalid base64 ca data:\n%s", shell, out)
			}
			for _, name := range []string{"ca.crt", "ca.crt.tmp"} {
				if _, statErr := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(statErr) {
					t.Errorf("%s exists after invalid base64 failure (stat err: %v)\n%s", name, statErr, out)
				}
			}
		})
	}
}
