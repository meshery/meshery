//go:build linux

package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	osuser "os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/models/events"
)

type ociDownloadTestProvider struct {
	models.Provider
	pattern   []byte
	onFailure func()
}

func (p *ociDownloadTestProvider) GetProviderToken(*http.Request) (string, error) {
	return "test-token", nil
}

func (p *ociDownloadTestProvider) GetMesheryPattern(*http.Request, string, string) ([]byte, error) {
	return p.pattern, nil
}

func (p *ociDownloadTestProvider) PersistEvent(event events.Event, _ string) error {
	if strings.HasPrefix(event.Description, "Unable to create artifacthub pkg") {
		p.onFailure()
	}
	return nil
}

func TestDownloadMesheryPatternOCIArtifactHubCreateFailure(t *testing.T) {
	// Use a subprocess because the test changes the process-wide file descriptor limit.
	if os.Getenv("MESHERY_TEST_OCI_ARTIFACTHUB_SUBPROCESS") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestDownloadMesheryPatternOCIArtifactHubCreateFailure$", "-test.v")
		cmd.Env = append(os.Environ(), "MESHERY_TEST_OCI_ARTIFACTHUB_SUBPROCESS=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("subprocess failed: %v\n%s", err, out)
		}
		t.Logf("%s", out)
		if strings.Contains(string(out), "--- SKIP:") {
			t.Skip("subprocess skipped this test")
		}
		return
	}

	id := uuid.Must(uuid.NewV4())
	pattern, err := json.Marshal(&models.MesheryPattern{
		ID:          &id,
		Name:        "test-design",
		PatternFile: "name: test-design\nschemaVersion: designs.meshery.io/v1beta3\n",
	})
	if err != nil {
		t.Fatal(err)
	}

	h := newTestHandler(t, nil, "")
	h.SystemID = &id
	h.config.EventBroadcaster = models.NewBroadcaster("Events")

	current, err := osuser.Current()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(current.HomeDir, ".meshery")
	content := filepath.Join(root, "content")
	for _, dir := range []string{root, content} {
		if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
			if err := os.Mkdir(dir, 0755); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Remove(dir) })
		} else if err != nil {
			t.Fatal(err)
		}
	}

	var original syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &original); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	// Choose a limit above any descriptor that is currently open.
	limit := uint64(len(entries) + 128)
	for _, e := range entries {
		fd, err := strconv.ParseUint(e.Name(), 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		if fd+32 > limit {
			limit = fd + 32
		}
	}
	if original.Cur <= limit {
		t.Skip("existing file descriptor limit is too low for this test")
	}

	var fds []int
	restored := false
	var designContent []byte
	restore := func() {
		if restored {
			return
		}
		restored = true
		for _, fd := range fds {
			_ = syscall.Close(fd)
		}
		if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &original); err != nil {
			t.Errorf("restore file descriptor limit: %v", err)
		}
	}
	defer restore()

	limited := original
	limited.Cur = limit
	if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &limited); err != nil {
		t.Fatal(err)
	}
	for {
		fd, err := syscall.Open(os.DevNull, syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
		if errors.Is(err, syscall.EMFILE) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		fds = append(fds, fd)
	}
	if len(fds) == 0 {
		t.Fatal("no file descriptors available to reserve")
	}
	// Leave room for design.yml only; creating artifacthub-pkg.yml must then fail.
	_ = syscall.Close(fds[len(fds)-1])
	fds = fds[:len(fds)-1]

	failed := false
	provider := &ociDownloadTestProvider{
		pattern: pattern,
		onFailure: func() {
			restore()
			failed = true
			files, _ := filepath.Glob(filepath.Join(content, "oci*", "design.yml"))
			for _, f := range files {
				designContent, _ = os.ReadFile(f)
			}
		},
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/pattern/"+id.String()+"/download?oci=true", nil)
	h.DownloadMesheryPatternHandler(rec, req, nil, &models.User{ID: id}, provider)
	restore()

	t.Logf("status=%d content-type=%s body=%s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	if !failed {
		t.Fatalf("expected artifacthub-pkg.yml creation to fail; status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(string(designContent), "test-design") {
		t.Errorf("expected design.yml to be written before the failure, got %q", designContent)
	}
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
	body := rec.Body.String()
	if !json.Valid(rec.Body.Bytes()) || !strings.Contains(body, "Could not create file") || !strings.Contains(body, "artifacthub-pkg.yml") {
		t.Errorf("expected a structured artifacthub-pkg.yml error, got %q", body)
	}
}
