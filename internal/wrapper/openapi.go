package wrapper

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
)

type openAPISpec struct {
	Servers []struct {
		URL string `yaml:"url" json:"url"`
	} `yaml:"servers" json:"servers"`
	Paths map[string]map[string]openAPIOperation `yaml:"paths" json:"paths"`
}

type openAPIOperation struct {
	OperationID string `yaml:"operationId" json:"operationId"`
	Summary     string `yaml:"summary" json:"summary"`
	Description string `yaml:"description" json:"description"`
}

// BuildOpenAPITools parses configured OpenAPI specs into callable tools using http.DefaultClient.
// If a spec file is missing on this machine, a placeholder tool marked "unavailable here" is returned.
func BuildOpenAPITools(configs []registry.OpenAPIWrapperConfig, secrets platform.SecretStore) []Tool {
	return BuildOpenAPIToolsWithClient(configs, secrets, http.DefaultClient)
}

// BuildOpenAPIToolsWithClient parses configured OpenAPI specs into callable tools using the provided HTTP client.
func BuildOpenAPIToolsWithClient(configs []registry.OpenAPIWrapperConfig, secrets platform.SecretStore, client *http.Client) []Tool {
	if client == nil {
		client = http.DefaultClient
	}
	var tools []Tool
	for _, c := range configs {
		cfg := c
		data, err := os.ReadFile(cfg.SpecPath)
		if err != nil {
			unavail := fmt.Sprintf("unavailable here: cannot read OpenAPI spec %q: %v", cfg.SpecPath, err)
			tools = append(tools, Tool{
				Name:        "openapi:" + cfg.Name,
				Source:      "wrapper:openapi",
				Description: cfg.Description,
				Available:   false,
				Unavailable: unavail,
				Execute: func(ctx context.Context, args map[string]any) (string, error) {
					return "", fmt.Errorf("%s", unavail)
				},
			})
			continue
		}

		var spec openAPISpec
		if err := yaml.Unmarshal(data, &spec); err != nil {
			unavail := fmt.Sprintf("unavailable here: invalid OpenAPI spec %q: %v", cfg.SpecPath, err)
			tools = append(tools, Tool{
				Name:        "openapi:" + cfg.Name,
				Source:      "wrapper:openapi",
				Description: cfg.Description,
				Available:   false,
				Unavailable: unavail,
				Execute: func(ctx context.Context, args map[string]any) (string, error) {
					return "", fmt.Errorf("%s", unavail)
				},
			})
			continue
		}

		baseURL := strings.TrimRight(cfg.BaseURL, "/")
		if baseURL == "" && len(spec.Servers) > 0 {
			baseURL = strings.TrimRight(spec.Servers[0].URL, "/")
		}

		riskySet := map[string]bool{"DELETE": true, "PUT": true, "PATCH": true, "POST": true}
		if len(cfg.RiskyMethods) > 0 {
			riskySet = map[string]bool{}
			for _, m := range cfg.RiskyMethods {
				riskySet[strings.ToUpper(strings.TrimSpace(m))] = true
			}
		}

		for pathTemplate, methods := range spec.Paths {
			for method, op := range methods {
				upperMethod := strings.ToUpper(method)
				if !isHTTPMethod(upperMethod) {
					continue
				}
				opID := op.OperationID
				if opID == "" {
					opID = sanitizeOpID(upperMethod, pathTemplate)
				}
				desc := op.Summary
				if desc == "" {
					desc = op.Description
				}
				if desc == "" {
					desc = fmt.Sprintf("%s %s", upperMethod, pathTemplate)
				}

				capturedPath := pathTemplate
				capturedMethod := upperMethod
				capturedBase := baseURL
				capturedCfg := cfg

				tools = append(tools, Tool{
					Name:        fmt.Sprintf("openapi:%s:%s", cfg.Name, opID),
					Source:      "wrapper:openapi",
					Description: desc,
					Risky:       riskySet[upperMethod],
					Available:   true,
					Schema: map[string]any{
						"type": "object",
						"properties": map[string]any{
							"path_params": map[string]any{"type": "object", "description": "Values for {param} placeholders in the path."},
							"query":       map[string]any{"type": "object", "description": "Query string parameters."},
							"body":        map[string]any{"type": "object", "description": "JSON request body."},
						},
					},
					Execute: func(ctx context.Context, args map[string]any) (string, error) {
						return callOpenAPI(ctx, client, capturedBase, capturedMethod, capturedPath, capturedCfg, secrets, args)
					},
				})
			}
		}
	}
	return tools
}

func callOpenAPI(
	ctx context.Context,
	client *http.Client,
	baseURL, method, pathTemplate string,
	cfg registry.OpenAPIWrapperConfig,
	secrets platform.SecretStore,
	args map[string]any,
) (string, error) {
	if baseURL == "" {
		return "", fmt.Errorf("openapi wrapper %q has no base_url", cfg.Name)
	}
	resolvedPath := pathTemplate
	if pp, ok := args["path_params"].(map[string]any); ok {
		for k, v := range pp {
			resolvedPath = strings.ReplaceAll(resolvedPath, "{"+k+"}", url.PathEscape(fmt.Sprint(v)))
		}
	}
	fullURL := baseURL + resolvedPath
	if qm, ok := args["query"].(map[string]any); ok && len(qm) > 0 {
		q := url.Values{}
		for k, v := range qm {
			q.Set(k, fmt.Sprint(v))
		}
		fullURL += "?" + q.Encode()
	}

	var bodyReader io.Reader
	if body, ok := args["body"]; ok && body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return "", fmt.Errorf("marshal request body: %w", err)
		}
		bodyReader = bytes.NewReader(b)
	}

	timeout := time.Duration(cfg.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, method, fullURL, bodyReader)
	if err != nil {
		return "", err
	}
	if bodyReader != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range cfg.Headers {
		resolved, err := platform.ResolveSecretRefs(v, secrets)
		if err != nil {
			return "", fmt.Errorf("header %q: %w", k, err)
		}
		req.Header.Set(k, resolved)
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode >= 400 {
		return string(respBytes), fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}
	return string(respBytes), nil
}

func isHTTPMethod(m string) bool {
	switch m {
	case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD":
		return true
	default:
		return false
	}
}

func sanitizeOpID(method, path string) string {
	clean := strings.Trim(path, "/")
	replacer := strings.NewReplacer("/", "_", "{", "", "}", "", "-", "_")
	return strings.ToLower(method) + "_" + replacer.Replace(clean)
}
