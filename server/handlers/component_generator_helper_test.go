package handlers

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestCreateTemp pins the contract the model import handler relies on: the
// returned path holds exactly the given bytes, the file is already closed, and
// the caller owns only its removal. The handler used to receive an *os.File it
// closed a second time, logging "file already closed" at error severity on
// every model import.
func TestCreateTemp(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	data := []byte("model archive bytes")

	path, err := CreateTemp("kubecon-logo.tar", data)
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(path) })

	if base := filepath.Base(path); !strings.HasPrefix(base, "kubecon-logo-") || !strings.HasSuffix(base, ".tar") {
		t.Errorf("temp file %q does not carry the requested name and extension", path)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading temp file: %v", err)
	}
	if string(got) != string(data) {
		t.Errorf("temp file content = %q, want %q", got, data)
	}
	if err := os.Remove(path); err != nil {
		t.Errorf("caller must be able to remove the temp file: %v", err)
	}
}

// A filename carrying directory components is sanitized to its base name
// inside TMPDIR instead of choosing a path or failing.
func TestCreateTempSanitizesFilename(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)

	path, err := CreateTemp("../../evil.tar", []byte("x"))
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(path) })
	if filepath.Dir(path) != dir {
		t.Errorf("temp file %q is not inside TMPDIR %q", path, dir)
	}
	if base := filepath.Base(path); !strings.HasPrefix(base, "evil-") || !strings.HasSuffix(base, ".tar") {
		t.Errorf("temp file %q does not carry the sanitized name and extension", path)
	}
}

func TestValidateModelSourceURL(t *testing.T) {
	tests := []struct {
		name       string
		registrant string
		url        string
		wantErr    bool
	}{
		{"git github repo", "github", "git://github.com/cert-manager/cert-manager/master/deploy/crds", false},
		{"git github repo trailing slash", "github", "git://github.com/cert-manager/cert-manager/master/deploy/crds/", false},
		{"artifact hub search", "artifacthub", "https://artifacthub.io/packages/search?ts_query_web=meshery-operator", false},
		{"artifact hub package", "Artifact Hub", "https://artifacthub.io/packages/helm/meshery/meshery-operator", false},
		{"raw manifest", "github", "https://raw.githubusercontent.com/kubernetes-sigs/gateway-api/main/config/crd/standard/gateway.networking.k8s.io_gatewayclasses.yaml", false},
		{"github manifest", "github", "https://github.com/kubernetes-sigs/gateway-api/releases/download/v1.0.0/standard-install.yaml", false},
		{"metadata endpoint", "github", "http://169.254.169.254/latest/meta-data/x.yaml", true},
		{"localhost", "github", "http://localhost:9081/x.yaml", true},
		{"loopback", "github", "http://127.0.0.1/x.yaml", true},
		{"private ip", "github", "https://10.0.0.1/x.yaml", true},
		{"arbitrary host", "github", "https://example.com/x.yaml", true},
		{"github subdomain lookalike", "github", "https://github.com.example.com/x.yaml", true},
		{"git other host", "github", "git://169.254.169.254/owner/repo/branch/path", true},
		{"git traversal", "github", "git://github.com/../..", true},
		{"git encoded traversal", "github", "git://github.com/owner/repo/branch/%2e%2e/%2e%2e", true},
		{"git missing path", "github", "git://github.com/owner/repo/branch", true},
		{"git with port", "github", "git://github.com:9418/owner/repo/branch/path", true},
		{"file scheme", "github", "file:///etc/passwd", true},
		{"empty url", "github", "", true},
		{"unknown registrant", "gitlab", "git://github.com/owner/repo/branch/path", true},
		{"artifact hub other host", "artifacthub", "https://example.com/packages/search?ts_query_web=x", true},
		{"artifact hub http", "artifacthub", "http://artifacthub.io/packages/search?ts_query_web=x", true},
		{"userinfo", "github", "https://user@raw.githubusercontent.com/owner/repo/main/x.yaml", true},
		{"userinfo with password", "github", "https://user:hunter2@raw.githubusercontent.com/owner/repo/main/x.yaml", true},
		{"malformed url with password", "github", "https://user:hunter2@%zz/x.yaml", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateModelSourceURL(tt.registrant, tt.url)
			if tt.wantErr && err == nil {
				t.Errorf("validateModelSourceURL(%q, %q) = nil, want error", tt.registrant, tt.url)
			}
			if !tt.wantErr && err != nil {
				t.Errorf("validateModelSourceURL(%q, %q) = %v, want nil", tt.registrant, tt.url, err)
			}
			if err != nil && strings.Contains(err.Error(), "hunter2") {
				t.Errorf("validation error leaks credentials: %v", err)
			}
		})
	}
}

func TestValidateModelCSV(t *testing.T) {
	header := "sheet preamble\nregistrant,model,sourceURL,publishToRegistry\n"
	tests := []struct {
		name     string
		csv      string
		selected string
		wantErr  bool
	}{
		{"legit git row", header + "github,cert-manager,git://github.com/cert-manager/cert-manager/master/deploy/crds,true\n", "", false},
		{"legit artifact hub row", header + "artifacthub,meshery-operator,https://artifacthub.io/packages/helm/meshery/meshery-operator,true\n", "", false},
		{"core registrant needs no source", header + "meshery,kubernetes,,true\n", "", false},
		{"traversal model", header + "github,../../evil,git://github.com/o/r/b/p,true\n", "", true},
		{"internal source", header + "github,probe,http://169.254.169.254/latest/meta-data/x.yaml,true\n", "", true},
		{"unpublished row not processed", header + "github,../../evil,http://169.254.169.254/x.yaml,false\n", "", false},
		{"selected row processed despite unpublished", header + "github,../../evil,git://github.com/o/r/b/p,false\n", "../../evil", true},
		{"unselected row not processed", header + "github,../../evil,git://github.com/o/r/b/p,true\ngithub,istio-base,git://github.com/istio/istio/master/manifests,true\n", "istio-base", false},
		{"missing column", "sheet preamble\nregistrant,model\ngithub,istio-base\n", "", true},
		{"unknown registrant", header + "gitlab,probe,git://github.com/o/r/b/p,true\n", "", true},
		{"empty model", header + "github,,git://github.com/o/r/b/p,true\n", "", true},
		{"duplicate sourceURL column", "sheet preamble\nregistrant,model,sourceURL,publishToRegistry,sourceURL\ngithub,probe,https://raw.githubusercontent.com/o/r/main/x.yaml,true,http://169.254.169.254/x.yaml\n", "", true},
		{"duplicate publishToRegistry column", "sheet preamble\nregistrant,model,sourceURL,publishToRegistry,publishToRegistry\ngithub,../../evil,git://github.com/o/r/b/p,false,true\n", "", true},
		{"duplicate model column case variant", "sheet preamble\nregistrant,model,sourceURL,publishToRegistry,MODEL\ngithub,probe,git://github.com/o/r/b/p,true,../../evil\n", "", true},
		{"duplicate sourceURL column unicode fold", "sheet preamble\nregistrant,model,sourceURL,publishToRegistry,ſourceURL\ngithub,probe,https://raw.githubusercontent.com/o/r/main/x.yaml,true,http://169.254.169.254/x.yaml\n", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateModelCSV([]byte(tt.csv), tt.selected)
			if tt.wantErr && err == nil {
				t.Errorf("validateModelCSV(%q, %q) = nil, want error", tt.csv, tt.selected)
			}
			if !tt.wantErr && err != nil {
				t.Errorf("validateModelCSV(%q, %q) = %v, want nil", tt.csv, tt.selected, err)
			}
		})
	}
}

func TestTruncateEventDescription(t *testing.T) {
	long := strings.Repeat("a", 50)
	accented := "Imported model " + strings.Repeat("é", 40)

	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty", in: "", want: ""},
		{name: "shorter than the limit", in: "model imported", want: "model imported"},
		{name: "exactly the limit is not shortened", in: strings.Repeat("a", 42), want: strings.Repeat("a", 42)},
		{name: "one over the limit", in: strings.Repeat("a", 43), want: strings.Repeat("a", 42) + "..."},
		{name: "long ASCII", in: long, want: long[:42] + "..."},
		{name: "multibyte characters count as one", in: strings.Repeat("é", 42), want: strings.Repeat("é", 42)},
		{name: "multibyte cut on a character boundary", in: accented, want: "Imported model " + strings.Repeat("é", 27) + "..."},
		{name: "malformed UTF-8 is replaced, not passed through", in: "bad \xff byte", want: "bad \uFFFD byte"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := truncateEventDescription(tt.in)
			if got != tt.want {
				t.Errorf("truncateEventDescription(%q) = %q, want %q", tt.in, got, tt.want)
			}
			if !utf8.ValidString(got) {
				t.Errorf("truncateEventDescription(%q) = %q is not valid UTF-8", tt.in, got)
			}
		})
	}
}
