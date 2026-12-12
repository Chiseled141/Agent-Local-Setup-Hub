package installer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
)

// OpenCodeAdapter manages MCP registration for OpenCode (CLI & Desktop).
type OpenCodeAdapter struct{}

func (o *OpenCodeAdapter) Name() string { return "opencode" }

func (o *OpenCodeAdapter) ConfigPath(p platform.Adapter) (string, error) {
	return p.OpenCodeConfigPath()
}

func (o *OpenCodeAdapter) Detect(p platform.Adapter) (bool, string) {
	if bin, ok := p.LookPath("opencode"); ok {
		return true, bin
	}
	if app, ok := p.AppInstalled("OpenCode"); ok {
		return true, app
	}
	if cfg, err := p.OpenCodeConfigPath(); err == nil {
		if _, err := os.Stat(cfg); err == nil {
			return true, cfg
		}
		dir := filepath.Dir(cfg)
		if _, err := os.Stat(dir); err == nil {
			return true, dir
		}
	}
	return false, ""
}

func (o *OpenCodeAdapter) Install(p platform.Adapter, opts Options) (Result, error) {
	cfgPath, err := p.OpenCodeConfigPath()
	if err != nil {
		return Result{}, err
	}

	data, err := os.ReadFile(cfgPath)
	if err != nil && !os.IsNotExist(err) {
		return Result{}, err
	}

	root, err := parseOpenCodeJSON(data, cfgPath)
	if err != nil {
		return Result{}, err
	}

	var servers map[string]any
	if rawMCP, exists := root["mcp"]; exists && rawMCP != nil {
		var ok bool
		servers, ok = rawMCP.(map[string]any)
		if !ok {
			return Result{}, fmt.Errorf("parse existing JSON %s: \"mcp\" must be an object", cfgPath)
		}
	} else {
		servers = map[string]any{}
	}

	servers["amb"] = map[string]any{
		"type":    "local",
		"command": []string{opts.AmbBinary, "serve"},
		"enabled": true,
	}
	root["mcp"] = servers

	if opts.DryRun {
		return Result{
			Agent:      o.Name(),
			ConfigPath: cfgPath,
			Method:     "dry-run",
			Action:     "dry-run",
			Message:    fmt.Sprintf("would merge mcp.amb -> [%s serve] into %s", opts.AmbBinary, cfgPath),
		}, nil
	}

	backupPath, err := backupFile(p, o.Name(), cfgPath)
	if err != nil {
		return Result{}, fmt.Errorf("backup %s: %w", cfgPath, err)
	}
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		return Result{}, err
	}

	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return Result{}, err
	}
	out = append(out, '\n')
	if err := writeAtomic(cfgPath, out, 0o600); err != nil {
		return Result{}, err
	}

	return Result{
		Agent:      o.Name(),
		ConfigPath: cfgPath,
		BackupPath: backupPath,
		Method:     "config-merge",
		Action:     "installed",
		Message:    "merged mcp.amb",
	}, nil
}

func (o *OpenCodeAdapter) Uninstall(p platform.Adapter, opts Options) (Result, error) {
	cfgPath, err := p.OpenCodeConfigPath()
	if err != nil {
		return Result{}, err
	}

	data, err := os.ReadFile(cfgPath)
	if err != nil {
		if os.IsNotExist(err) {
			return Result{Agent: o.Name(), ConfigPath: cfgPath, Method: "config-merge", Action: "unchanged"}, nil
		}
		return Result{}, err
	}

	root, err := parseOpenCodeJSON(data, cfgPath)
	if err != nil {
		return Result{}, err
	}

	servers, ok := root["mcp"].(map[string]any)
	if !ok || servers == nil {
		return Result{Agent: o.Name(), ConfigPath: cfgPath, Method: "config-merge", Action: "unchanged"}, nil
	}
	if _, exists := servers["amb"]; !exists {
		return Result{Agent: o.Name(), ConfigPath: cfgPath, Method: "config-merge", Action: "unchanged"}, nil
	}

	if opts.DryRun {
		return Result{
			Agent:      o.Name(),
			ConfigPath: cfgPath,
			Method:     "dry-run",
			Action:     "dry-run",
			Message:    fmt.Sprintf("would remove mcp.amb from %s", cfgPath),
		}, nil
	}

	backupPath, err := backupFile(p, o.Name(), cfgPath)
	if err != nil {
		return Result{}, err
	}

	delete(servers, "amb")
	root["mcp"] = servers

	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return Result{}, err
	}
	out = append(out, '\n')
	if err := writeAtomic(cfgPath, out, 0o600); err != nil {
		return Result{}, err
	}

	return Result{
		Agent:      o.Name(),
		ConfigPath: cfgPath,
		BackupPath: backupPath,
		Method:     "config-merge",
		Action:     "uninstalled",
		Message:    "removed mcp.amb",
	}, nil
}

func parseOpenCodeJSON(data []byte, cfgPath string) (map[string]any, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]any{}, nil
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err == nil {
		if root == nil {
			root = map[string]any{}
		}
		return root, nil
	}

	cleaned := stripJSONCommentsAndTrailingCommas(data)
	if len(bytes.TrimSpace(cleaned)) == 0 {
		return map[string]any{}, nil
	}
	if err := json.Unmarshal(cleaned, &root); err != nil {
		return nil, fmt.Errorf("parse existing JSON %s: %w", cfgPath, err)
	}
	if root == nil {
		root = map[string]any{}
	}
	return root, nil
}

// stripJSONCommentsAndTrailingCommas strips // line comments, /* */ block comments,
// and trailing commas outside JSON string literals without altering URLs inside strings.
func stripJSONCommentsAndTrailingCommas(src []byte) []byte {
	noComments := make([]byte, 0, len(src))
	inString := false
	escaped := false

	for i := 0; i < len(src); i++ {
		ch := src[i]
		if inString {
			noComments = append(noComments, ch)
			if escaped {
				escaped = false
			} else if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inString = false
			}
			continue
		}

		if ch == '"' {
			inString = true
			noComments = append(noComments, ch)
			continue
		}

		if ch == '/' && i+1 < len(src) {
			next := src[i+1]
			if next == '/' {
				i += 2
				for i < len(src) && src[i] != '\n' {
					i++
				}
				if i < len(src) && src[i] == '\n' {
					noComments = append(noComments, '\n')
				}
				continue
			}
			if next == '*' {
				i += 2
				for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
					if src[i] == '\n' {
						noComments = append(noComments, '\n')
					}
					i++
				}
				if i+1 < len(src) {
					i++
				}
				continue
			}
		}

		noComments = append(noComments, ch)
	}

	out := make([]byte, 0, len(noComments))
	inString = false
	escaped = false
	for i := 0; i < len(noComments); i++ {
		ch := noComments[i]
		if inString {
			out = append(out, ch)
			if escaped {
				escaped = false
			} else if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inString = false
			}
			continue
		}
		if ch == '"' {
			inString = true
			out = append(out, ch)
			continue
		}
		if ch == ',' {
			j := i + 1
			for j < len(noComments) && strings.ContainsRune(" \t\r\n", rune(noComments[j])) {
				j++
			}
			if j < len(noComments) && (noComments[j] == '}' || noComments[j] == ']') {
				continue
			}
		}
		out = append(out, ch)
	}
	return out
}
