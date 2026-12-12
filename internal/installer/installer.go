package installer

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
)

// Options controls install and uninstall behavior.
type Options struct {
	AmbBinary  string   // Path to the amb executable to register
	DryRun     bool     // Preview changes without modifying files or calling CLIs
	PreferCLI  bool     // Try official `<agent> mcp add` if binary is in PATH
	Agents     []string // Specific agents to target; empty means all detected (or all supported with --all)
	IncludeAll bool     // Register in all supported agents even if binary is not detected in PATH
}

// Result reports what happened for a single agent.
type Result struct {
	Agent      string `json:"agent"`
	Detected   bool   `json:"detected"`
	ConfigPath string `json:"config_path"`
	BackupPath string `json:"backup_path,omitempty"`
	Method     string `json:"method"` // "cli", "config-merge", "dry-run", "skipped"
	Action     string `json:"action"` // "installed", "uninstalled", "unchanged", "dry-run", "skipped"
	Message    string `json:"message,omitempty"`
}

// AgentAdapter knows how to detect, install, and uninstall amb for one coding agent.
type AgentAdapter interface {
	Name() string
	Detect(p platform.Adapter) (bool, string)
	ConfigPath(p platform.Adapter) (string, error)
	Install(p platform.Adapter, opts Options) (Result, error)
	Uninstall(p platform.Adapter, opts Options) (Result, error)
}

// AllAdapters returns adapters for Claude Code, Codex CLI, Gemini CLI, OpenCode, and Hermes Agent.
func AllAdapters() []AgentAdapter {
	return []AgentAdapter{
		&ClaudeAdapter{},
		&CodexAdapter{},
		&GeminiAdapter{},
		&OpenCodeAdapter{},
		&HermesAdapter{},
	}
}

// Install registers amb in selected or detected agents.
func Install(p platform.Adapter, opts Options) ([]Result, error) {
	return InstallWithCustom(p, nil, opts)
}

// Uninstall removes amb from selected or detected agents without touching other entries.
func Uninstall(p platform.Adapter, opts Options) ([]Result, error) {
	return UninstallWithCustom(p, nil, opts)
}

func installAdapters(p platform.Adapter, adapters []AgentAdapter, opts Options) ([]Result, error) {
	if opts.AmbBinary == "" {
		exe, err := os.Executable()
		if err != nil {
			opts.AmbBinary = "amb"
		} else {
			opts.AmbBinary = exe
		}
	}
	selected := filterAdapters(adapters, opts.Agents)
	results := make([]Result, 0, len(selected))

	for _, ag := range selected {
		detected, _ := ag.Detect(p)
		cfgPath, err := ag.ConfigPath(p)
		if err != nil {
			return results, err
		}
		if !detected && !opts.IncludeAll && len(opts.Agents) == 0 {
			results = append(results, Result{
				Agent:      ag.Name(),
				Detected:   false,
				ConfigPath: cfgPath,
				Method:     "skipped",
				Action:     "skipped",
				Message:    "agent not detected on this machine (use --all to register anyway)",
			})
			continue
		}
		res, err := ag.Install(p, opts)
		if err != nil {
			return results, fmt.Errorf("%s install: %w", ag.Name(), err)
		}
		res.Detected = detected
		results = append(results, res)
	}
	return results, nil
}

func uninstallAdapters(p platform.Adapter, adapters []AgentAdapter, opts Options) ([]Result, error) {
	selected := filterAdapters(adapters, opts.Agents)
	results := make([]Result, 0, len(selected))

	for _, ag := range selected {
		detected, _ := ag.Detect(p)
		res, err := ag.Uninstall(p, opts)
		if err != nil {
			return results, fmt.Errorf("%s uninstall: %w", ag.Name(), err)
		}
		res.Detected = detected
		results = append(results, res)
	}
	return results, nil
}

func filterAdapters(all []AgentAdapter, names []string) []AgentAdapter {
	if len(names) == 0 {
		return all
	}
	want := make(map[string]bool, len(names))
	for _, n := range names {
		if canon := normalizeAgentAlias(n); canon != "" {
			want[canon] = true
		}
	}
	out := make([]AgentAdapter, 0, len(all))
	for _, a := range all {
		if want[a.Name()] {
			out = append(out, a)
		}
	}
	return out
}

func normalizeAgentAlias(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "claude", "claude-code":
		return "claude"
	case "codex", "codex-cli":
		return "codex"
	case "gemini", "gemini-cli":
		return "gemini"
	case "opencode", "open-code":
		return "opencode"
	case "hermes", "hermesagent", "hermes-agent":
		return "hermes"
	default:
		return strings.ToLower(strings.TrimSpace(name))
	}
}

// backupFile copies src into the amb backup directory with a timestamp if src exists.
func backupFile(p platform.Adapter, agentName, src string) (string, error) {
	data, err := os.ReadFile(src)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	backupDir, err := p.BackupDir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return "", err
	}
	ts := time.Now().UTC().Format("20060102-150405")
	dst := filepath.Join(backupDir, fmt.Sprintf("%s-%s%s", agentName, ts, filepath.Ext(src)))
	if err := os.WriteFile(dst, data, 0o600); err != nil {
		return "", err
	}
	return dst, nil
}

// mergeJSONMCPConfig safely merges mcpServers["amb"] into a JSON config file,
// preserving all other top-level keys and other MCP servers.
func mergeJSONMCPConfig(p platform.Adapter, agentName, cfgPath, ambBin string, dryRun bool) (Result, error) {
	root := map[string]any{}
	data, err := os.ReadFile(cfgPath)
	if err != nil && !os.IsNotExist(err) {
		return Result{}, err
	}
	if len(strings.TrimSpace(string(data))) > 0 {
		if err := json.Unmarshal(data, &root); err != nil {
			return Result{}, fmt.Errorf("parse existing JSON %s: %w", cfgPath, err)
		}
	}

	servers, ok := root["mcpServers"].(map[string]any)
	if !ok || servers == nil {
		servers = map[string]any{}
	}
	servers["amb"] = map[string]any{
		"command": ambBin,
		"args":    []string{"serve"},
	}
	root["mcpServers"] = servers

	if dryRun {
		return Result{
			Agent:      agentName,
			ConfigPath: cfgPath,
			Method:     "dry-run",
			Action:     "dry-run",
			Message:    fmt.Sprintf("would merge mcpServers.amb -> %s serve into %s", ambBin, cfgPath),
		}, nil
	}

	backupPath, err := backupFile(p, agentName, cfgPath)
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
		Agent:      agentName,
		ConfigPath: cfgPath,
		BackupPath: backupPath,
		Method:     "config-merge",
		Action:     "installed",
		Message:    "merged mcpServers.amb",
	}, nil
}

// removeJSONMCPConfig removes only mcpServers["amb"] from a JSON config file.
func removeJSONMCPConfig(p platform.Adapter, agentName, cfgPath string, dryRun bool) (Result, error) {
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		if os.IsNotExist(err) {
			return Result{Agent: agentName, ConfigPath: cfgPath, Method: "config-merge", Action: "unchanged"}, nil
		}
		return Result{}, err
	}
	root := map[string]any{}
	if err := json.Unmarshal(data, &root); err != nil {
		return Result{}, fmt.Errorf("parse existing JSON %s: %w", cfgPath, err)
	}
	servers, ok := root["mcpServers"].(map[string]any)
	if !ok || servers == nil {
		return Result{Agent: agentName, ConfigPath: cfgPath, Method: "config-merge", Action: "unchanged"}, nil
	}
	if _, exists := servers["amb"]; !exists {
		return Result{Agent: agentName, ConfigPath: cfgPath, Method: "config-merge", Action: "unchanged"}, nil
	}
	if dryRun {
		return Result{
			Agent:      agentName,
			ConfigPath: cfgPath,
			Method:     "dry-run",
			Action:     "dry-run",
			Message:    fmt.Sprintf("would remove mcpServers.amb from %s", cfgPath),
		}, nil
	}
	backupPath, err := backupFile(p, agentName, cfgPath)
	if err != nil {
		return Result{}, err
	}
	delete(servers, "amb")
	root["mcpServers"] = servers

	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return Result{}, err
	}
	out = append(out, '\n')
	if err := writeAtomic(cfgPath, out, 0o600); err != nil {
		return Result{}, err
	}
	return Result{
		Agent:      agentName,
		ConfigPath: cfgPath,
		BackupPath: backupPath,
		Method:     "config-merge",
		Action:     "uninstalled",
		Message:    "removed mcpServers.amb",
	}, nil
}

func writeAtomic(path string, data []byte, perm os.FileMode) error {
	tmp := path + ".amb.tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
