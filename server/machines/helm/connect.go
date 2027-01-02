package helm

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/meshery/meshery/server/machines"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/utils"
	"gopkg.in/yaml.v3"
)

const (
	helmIndexTimeout  = 15 * time.Second
	helmIndexMaxBytes = 16 << 20 // 16 MiB
)

type helmRepoIndex struct {
	Entries map[string]any `yaml:"entries"`
}

// CheckHealth verifies that the Helm repository at metadata["url"] serves a
// valid index.yaml using the optional credential secret, and records the
// discovered chart names in metadata["charts"].
func CheckHealth(ctx context.Context, metadata map[string]interface{}, secret map[string]interface{}) error {
	helmConn, err := utils.MarshalAndUnmarshal[map[string]interface{}, connections.HelmConn](metadata)
	if err != nil {
		return err
	}

	charts, err := FetchRepoCharts(ctx, helmConn.URL, models.CredentialAuthSecret(secret))
	if err != nil {
		return machines.ErrConnectionHealthCheck(helmConn.URL)
	}

	metadata["charts"] = charts
	return nil
}

// FetchRepoCharts fetches <repoURL>/index.yaml and returns sorted chart names.
// secret may be empty (anonymous), "username:password" (Basic), or a bearer token.
func FetchRepoCharts(ctx context.Context, repoURL, secret string) ([]string, error) {
	indexURL, err := buildIndexURL(repoURL)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, indexURL, nil)
	if err != nil {
		return nil, err
	}
	if secret != "" {
		if strings.Contains(secret, ":") {
			req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(secret)))
		} else {
			req.Header.Set("Authorization", "Bearer "+secret)
		}
	}

	client := &http.Client{Timeout: helmIndexTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("helm repo index returned HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, helmIndexMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > helmIndexMaxBytes {
		return nil, fmt.Errorf("helm repo index.yaml exceeds %d bytes", helmIndexMaxBytes)
	}

	var index helmRepoIndex
	if err := yaml.Unmarshal(body, &index); err != nil {
		return nil, fmt.Errorf("invalid helm repo index.yaml: %w", err)
	}
	if index.Entries == nil {
		return nil, errors.New("helm repo index.yaml missing entries field")
	}

	charts := make([]string, 0, len(index.Entries))
	for name := range index.Entries {
		charts = append(charts, name)
	}
	sort.Strings(charts)
	return charts, nil
}

func buildIndexURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("helm repo URL is required")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid helm repo URL: %w", err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("helm repo URL must use http or https with a host: %q", raw)
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/index.yaml"
	return u.String(), nil
}
