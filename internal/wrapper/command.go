package wrapper

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
)

// Tool represents a callable wrapped tool (command or OpenAPI operation).
type Tool struct {
	Name        string
	Source      string
	Description string
	Risky       bool
	Available   bool
	Unavailable string
	Schema      map[string]any
	Execute     func(ctx context.Context, args map[string]any) (string, error)
}

// BuildCommandTools constructs allowlisted command/script wrapper tools.
// If a binary is missing on the current computer, the tool is still registered
// with Available=false ("unavailable here") instead of failing startup.
func BuildCommandTools(adapter platform.Adapter, configs []registry.CommandWrapperConfig) []Tool {
	tools := make([]Tool, 0, len(configs))
	for _, c := range configs {
		cfg := c
		toolName := "cmd:" + cfg.Name
		desc := cfg.Description
		if desc == "" {
			desc = fmt.Sprintf("Allowlisted command wrapper for %s", cfg.Binary)
		}

		binPath, ok := adapter.LookPath(cfg.Binary)
		t := Tool{
			Name:        toolName,
			Source:      "wrapper:command",
			Description: desc,
			Risky:       cfg.Risky,
			Available:   ok,
			Schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"args": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Optional extra arguments (only accepted if allow_extra_args is enabled).",
					},
					"stdin": map[string]any{
						"type":        "string",
						"description": "Optional standard input passed to the command.",
					},
				},
			},
		}
		if !ok {
			t.Unavailable = fmt.Sprintf("unavailable here: binary %q not found in PATH", cfg.Binary)
			t.Execute = func(ctx context.Context, args map[string]any) (string, error) {
				return "", fmt.Errorf("%s", t.Unavailable)
			}
		} else {
			t.Execute = func(ctx context.Context, args map[string]any) (string, error) {
				return runCommandWrapper(ctx, binPath, cfg, args)
			}
		}
		tools = append(tools, t)
	}
	return tools
}

func runCommandWrapper(ctx context.Context, binPath string, cfg registry.CommandWrapperConfig, args map[string]any) (string, error) {
	finalArgs := append([]string{}, cfg.FixedArgs...)

	if rawExtra, exists := args["args"]; exists && rawExtra != nil {
		if !cfg.AllowExtraArgs {
			return "", fmt.Errorf("wrapper %q does not allow extra arguments", cfg.Name)
		}
		extra, err := toStringSlice(rawExtra)
		if err != nil {
			return "", err
		}
		if len(cfg.AllowedFlags) > 0 {
			allowed := make(map[string]struct{}, len(cfg.AllowedFlags))
			for _, f := range cfg.AllowedFlags {
				allowed[f] = struct{}{}
			}
			for _, arg := range extra {
				if strings.HasPrefix(arg, "-") {
					flagName := strings.SplitN(arg, "=", 2)[0]
					if _, ok := allowed[flagName]; !ok {
						return "", fmt.Errorf("flag %q is not allowlisted for wrapper %q", flagName, cfg.Name)
					}
				}
			}
		}
		finalArgs = append(finalArgs, extra...)
	}

	timeout := time.Duration(cfg.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	sandboxMode, err := platform.ParseSandboxMode(cfg.Sandbox.Mode)
	if err != nil {
		return "", err
	}
	policy := platform.SandboxPolicy{
		Mode:         sandboxMode,
		WorkDir:      cfg.Sandbox.WorkDir,
		WritePaths:   cfg.Sandbox.WritePaths,
		AllowNetwork: cfg.Sandbox.AllowNetwork,
	}

	// Execute binary directly without a shell to prevent command injection.
	cmd, err := platform.ConfineCommand(runCtx, policy, binPath, finalArgs...)
	if err != nil {
		return "", err
	}
	if stdin, ok := args["stdin"].(string); ok && stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err = cmd.Run()
	combined := strings.TrimSpace(stdout.String())
	if stderr.Len() > 0 {
		if combined != "" {
			combined += "\n"
		}
		combined += "[stderr]\n" + strings.TrimSpace(stderr.String())
	}
	if err != nil {
		return combined, fmt.Errorf("command %q failed: %w (%s)", cfg.Name, err, combined)
	}
	return combined, nil
}

func toStringSlice(v any) ([]string, error) {
	switch s := v.(type) {
	case []string:
		return s, nil
	case []any:
		out := make([]string, 0, len(s))
		for _, item := range s {
			str, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("args entries must be strings")
			}
			out = append(out, str)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("args must be an array of strings")
	}
}
