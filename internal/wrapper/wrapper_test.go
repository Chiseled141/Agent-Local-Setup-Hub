package wrapper

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCommandWrapperUnavailableAndAllowlist(t *testing.T) {
	adapter := platform.NewWithBase(t.TempDir(), t.TempDir())
	tools := BuildCommandTools(adapter, []registry.CommandWrapperConfig{
		{
			Name:   "missing_bin",
			Binary: "amb_definitely_nonexistent_binary_12345",
		},
		{
			Name:           "go_version",
			Binary:         "go",
			FixedArgs:      []string{"version"},
			AllowExtraArgs: false,
		},
	})
	if len(tools) != 2 {
		t.Fatalf("expected 2 tools, got %d", len(tools))
	}
	if tools[0].Available || !strings.Contains(tools[0].Unavailable, "unavailable here") {
		t.Fatalf("expected unavailable here for missing binary, got %+v", tools[0])
	}
	if !tools[1].Available {
		t.Fatalf("expected go binary to be available")
	}

	out, err := tools[1].Execute(context.Background(), nil)
	if err != nil || !strings.Contains(out, "go version") {
		t.Fatalf("go_version execute failed: out=%q err=%v", out, err)
	}

	// Extra args rejected when AllowExtraArgs is false.
	if _, err := tools[1].Execute(context.Background(), map[string]any{"args": []string{"extra"}}); err == nil {
		t.Fatalf("expected error when passing extra args to locked wrapper")
	}
}

func TestOpenAPIWrapperWithSecretHeader(t *testing.T) {
	mockClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.Header.Get("Authorization") != "Bearer top-secret" {
				return &http.Response{
					StatusCode: http.StatusUnauthorized,
					Body:       io.NopCloser(strings.NewReader("unauthorized")),
				}, nil
			}
			body := `{"status":"ok","item":"` + r.URL.Path + `"}`
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(body)),
			}, nil
		}),
	}

	specPath := filepath.Join(t.TempDir(), "spec.yaml")
	spec := `openapi: 3.0.0
paths:
  /items/{id}:
    get:
      operationId: getItem
      summary: Fetch an item
`
	_ = os.WriteFile(specPath, []byte(spec), 0o600)

	secrets := platform.NewMemorySecretStore()
	_ = secrets.Set("API_TOKEN", "top-secret")

	tools := BuildOpenAPIToolsWithClient([]registry.OpenAPIWrapperConfig{
		{
			Name:     "demo",
			SpecPath: specPath,
			BaseURL:  "http://127.0.0.1:9999",
			Headers:  map[string]string{"Authorization": "Bearer ${secret:API_TOKEN}"},
		},
	}, secrets, mockClient)

	if len(tools) != 1 || tools[0].Name != "openapi:demo:getItem" {
		t.Fatalf("unexpected tools: %+v", tools)
	}
	out, err := tools[0].Execute(context.Background(), map[string]any{
		"path_params": map[string]any{"id": "42"},
	})
	if err != nil || !strings.Contains(out, "/items/42") {
		t.Fatalf("openapi call failed: out=%q err=%v", out, err)
	}
}
