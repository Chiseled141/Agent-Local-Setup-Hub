package installer

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
)

var (
	customAgentIDPattern  = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	customMCPKeyPattern   = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
	customIconPathPattern = regexp.MustCompile(`^/icons/[a-zA-Z0-9._-]+\.svg$`)
)

// ValidateCustomAgent normalizes and validates a user-defined or platform-adopted agent configuration.
func ValidateCustomAgent(cfg registry.CustomAgentConfig) (registry.CustomAgentConfig, error) {
	cfg.ID = strings.ToLower(strings.TrimSpace(cfg.ID))
	if !customAgentIDPattern.MatchString(cfg.ID) {
		return cfg, fmt.Errorf("invalid agent id %q: must match ^[a-z0-9][a-z0-9_-]{0,63}$", cfg.ID)
	}
	switch normalizeAgentAlias(cfg.ID) {
	case "claude", "codex", "gemini", "opencode", "hermes":
		return cfg, fmt.Errorf("agent id %q is reserved for a built-in agent", cfg.ID)
	}

	cfg.Name = strings.TrimSpace(cfg.Name)
	if cfg.Name == "" {
		cfg.Name = cfg.ID
	}

	cfg.Format = strings.ToLower(strings.TrimSpace(cfg.Format))
	if cfg.Format == "" {
		cfg.Format = "json"
	}
	switch cfg.Format {
	case "json", "toml", "yaml":
	default:
		return cfg, fmt.Errorf("unsupported config format %q (expected json, toml, or yaml)", cfg.Format)
	}

	cfg.ConfigPath = strings.TrimSpace(cfg.ConfigPath)
	if cfg.ConfigPath == "" {
		return cfg, fmt.Errorf("config_path is required")
	}

	cfg.MCPKey = strings.TrimSpace(cfg.MCPKey)
	if cfg.MCPKey == "" {
		if cfg.Format == "json" {
			cfg.MCPKey = "mcpServers"
		} else {
			cfg.MCPKey = "mcp_servers"
		}
	}
	if !customMCPKeyPattern.MatchString(cfg.MCPKey) {
		return cfg, fmt.Errorf("invalid mcp_key %q: must match ^[A-Za-z0-9_.-]{1,64}$", cfg.MCPKey)
	}

	cfg.Binary = strings.TrimSpace(cfg.Binary)
	cfg.SkillsDir = strings.TrimSpace(cfg.SkillsDir)
	cfg.Icon = strings.TrimSpace(cfg.Icon)
	if cfg.Icon != "" && (!customIconPathPattern.MatchString(cfg.Icon) || strings.Contains(cfg.Icon, "..")) {
		cfg.Icon = ""
	}
	return cfg, nil
}

// CustomAdapter manages merge-only amb registration for a user-defined or adopted coding harness.
type CustomAdapter struct {
	Cfg registry.CustomAgentConfig
}

func (c *CustomAdapter) Name() string {
	return strings.ToLower(strings.TrimSpace(c.Cfg.ID))
}

func (c *CustomAdapter) ConfigPath(p platform.Adapter) (string, error) {
	return expandHomePath(p, c.Cfg.ConfigPath)
}

func (c *CustomAdapter) Detect(p platform.Adapter) (bool, string) {
	if bin := strings.TrimSpace(c.Cfg.Binary); bin != "" {
		if binPath, ok := p.LookPath(bin); ok {
			return true, binPath
		}
	}
	if cfgPath, err := c.ConfigPath(p); err == nil && cfgPath != "" {
		if _, err := os.Stat(cfgPath); err == nil {
			return true, cfgPath
		}
		dir := filepath.Dir(cfgPath)
		if _, err := os.Stat(dir); err == nil {
			return true, dir
		}
	}
	return false, ""
}

func (c *CustomAdapter) Install(p platform.Adapter, opts Options) (Result, error) {
	valid, err := ValidateCustomAgent(c.Cfg)
	if err != nil {
		return Result{}, err
	}
	cfgPath, err := expandHomePath(p, valid.ConfigPath)
	if err != nil {
		return Result{}, err
	}

	switch valid.Format {
	case "json":
		return mergeCustomJSONMCPConfig(p, valid.ID, cfgPath, valid.MCPKey, opts.AmbBinary, opts.DryRun)
	case "toml":
		return mergeCustomTOMLMCPConfig(p, valid.ID, cfgPath, valid.MCPKey, opts.AmbBinary, opts.DryRun)
	case "yaml":
		return mergeCustomYAMLMCPConfig(p, valid.ID, cfgPath, valid.MCPKey, opts.AmbBinary, opts.DryRun)
	default:
		return Result{}, fmt.Errorf("unsupported config format %q", valid.Format)
	}
}

func (c *CustomAdapter) Uninstall(p platform.Adapter, opts Options) (Result, error) {
	valid, err := ValidateCustomAgent(c.Cfg)
	if err != nil {
		return Result{}, err
	}
	cfgPath, err := expandHomePath(p, valid.ConfigPath)
	if err != nil {
		return Result{}, err
	}

	switch valid.Format {
	case "json":
		return removeCustomJSONMCPConfig(p, valid.ID, cfgPath, valid.MCPKey, opts.DryRun)
	case "toml":
		return removeCustomTOMLMCPConfig(p, valid.ID, cfgPath, valid.MCPKey, opts.DryRun)
	case "yaml":
		return removeCustomYAMLMCPConfig(p, valid.ID, cfgPath, valid.MCPKey, opts.DryRun)
	default:
		return Result{}, fmt.Errorf("unsupported config format %q", valid.Format)
	}
}

// AllAdaptersWithCustom returns the 5 built-in core adapters followed by validated custom adapters.
func AllAdaptersWithCustom(custom []registry.CustomAgentConfig) []AgentAdapter {
	core := AllAdapters()
	out := make([]AgentAdapter, 0, len(core)+len(custom))
	out = append(out, core...)
	seen := make(map[string]bool, len(core)+len(custom))
	for _, a := range core {
		seen[a.Name()] = true
	}
	for _, item := range custom {
		valid, err := ValidateCustomAgent(item)
		if err != nil || seen[valid.ID] {
			continue
		}
		seen[valid.ID] = true
		out = append(out, &CustomAdapter{Cfg: valid})
	}
	return out
}

// InstallWithCustom registers amb across built-in and custom agent adapters.
func InstallWithCustom(p platform.Adapter, custom []registry.CustomAgentConfig, opts Options) ([]Result, error) {
	return installAdapters(p, AllAdaptersWithCustom(custom), opts)
}

// UninstallWithCustom removes amb from built-in and custom agent adapters.
func UninstallWithCustom(p platform.Adapter, custom []registry.CustomAgentConfig, opts Options) ([]Result, error) {
	return uninstallAdapters(p, AllAdaptersWithCustom(custom), opts)
}

// ProbeToCustomAgent builds a pre-filled CustomAgentConfig from a known extraHarnessProbes ID.
func ProbeToCustomAgent(p platform.Adapter, probeID string) (registry.CustomAgentConfig, bool) {
	probeID = strings.ToLower(strings.TrimSpace(probeID))
	if probeID == "" {
		return registry.CustomAgentConfig{}, false
	}
	for _, probe := range extraHarnessProbes {
		if probe.id != probeID {
			continue
		}
		if len(probe.cfgPaths) == 0 {
			return registry.CustomAgentConfig{}, false
		}
		relCfg := probe.cfgPaths[0]
		if home, err := p.HomeDir(); err == nil && home != "" {
			for _, candRel := range probe.cfgPaths {
				if _, err := os.Stat(filepath.Join(home, candRel)); err == nil {
					relCfg = candRel
					break
				}
			}
		}
		cfgPath := "~/" + filepath.ToSlash(relCfg)
		format := inferFormatFromPath(relCfg)
		mcpKey := inferMCPKeyForProbe(probe.id, relCfg, format)
		bin, _ := probe.binary(p, platform.LookupAgentCLI(p, probe.id))
		skillsDir := inferSkillsDirForProbe(probe.id)

		return registry.CustomAgentConfig{
			ID:         probe.id,
			Name:       probe.name,
			Format:     format,
			ConfigPath: cfgPath,
			MCPKey:     mcpKey,
			Binary:     bin,
			SkillsDir:  skillsDir,
			Icon:       probe.icon,
			Mono:       probe.mono,
		}, true
	}
	return registry.CustomAgentConfig{}, false
}

func expandHomePath(p platform.Adapter, rawPath string) (string, error) {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" {
		return "", fmt.Errorf("config_path is empty")
	}
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") || strings.HasPrefix(trimmed, `~\`) {
		home, err := p.HomeDir()
		if err != nil || home == "" {
			return "", fmt.Errorf("resolve home directory: %w", err)
		}
		if trimmed == "~" {
			return home, nil
		}
		return filepath.Join(home, filepath.FromSlash(trimmed[2:])), nil
	}
	return filepath.Clean(trimmed), nil
}

func inferFormatFromPath(p string) string {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(p))) {
	case ".toml":
		return "toml"
	case ".yaml", ".yml":
		return "yaml"
	default:
		return "json"
	}
}

func inferMCPKeyForProbe(probeID, cfgPath, format string) string {
	if format != "json" {
		return "mcp_servers"
	}
	if probeID == "zed" {
		return "context_servers"
	}
	slash := filepath.ToSlash(cfgPath)
	if strings.HasSuffix(slash, "/Code/User/mcp.json") {
		return "servers"
	}
	return "mcpServers"
}

func inferSkillsDirForProbe(probeID string) string {
	switch probeID {
	case "antigravity":
		return "~/.gemini/antigravity/skills"
	case "cursor":
		return "~/.cursor/skills"
	case "windsurf":
		return "~/.codeium/windsurf/skills"
	case "kiro":
		return "~/.kiro/skills"
	case "githubcopilot":
		return "~/.copilot/skills"
	case "dsh":
		return "~/.dsh/skills"
	case "qwen-code":
		return "~/.qwen/skills"
	case "kimi-cli":
		return "~/.kimi/skills"
	case "amp":
		return "~/.config/amp/skills"
	case "goose":
		return "~/.config/goose/skills"
	case "kilocode":
		return "~/.kilocode/skills"
	case "openclaw":
		return "~/.openclaw/skills"
	case "openhands":
		return "~/.openhands/skills"
	case "trae":
		return "~/.trae/skills"
	case "qoder":
		return "~/.qoder/skills"
	case "junie":
		return "~/.junie/skills"
	case "roocode":
		return "~/.roo/skills"
	case "cline":
		return "~/.cline/skills"
	default:
		return ""
	}
}

func mergeCustomJSONMCPConfig(p platform.Adapter, agentName, cfgPath, mcpKey, ambBin string, dryRun bool) (Result, error) {
	data, err := os.ReadFile(cfgPath)
	if err != nil && !os.IsNotExist(err) {
		return Result{}, err
	}
	root, err := parseOpenCodeJSON(data, cfgPath)
	if err != nil {
		return Result{}, err
	}

	var servers map[string]any
	if rawMCP, exists := root[mcpKey]; exists && rawMCP != nil {
		var ok bool
		servers, ok = rawMCP.(map[string]any)
		if !ok {
			return Result{}, fmt.Errorf("parse existing JSON %s: %q must be an object", cfgPath, mcpKey)
		}
	} else {
		servers = map[string]any{}
	}

	servers["amb"] = map[string]any{
		"command": ambBin,
		"args":    []string{"serve"},
	}
	root[mcpKey] = servers

	if dryRun {
		return Result{
			Agent:      agentName,
			ConfigPath: cfgPath,
			Method:     "dry-run",
			Action:     "dry-run",
			Message:    fmt.Sprintf("would merge %s.amb -> %s serve into %s", mcpKey, ambBin, cfgPath),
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
		Message:    fmt.Sprintf("merged %s.amb", mcpKey),
	}, nil
}

func removeCustomJSONMCPConfig(p platform.Adapter, agentName, cfgPath, mcpKey string, dryRun bool) (Result, error) {
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		if os.IsNotExist(err) {
			return Result{Agent: agentName, ConfigPath: cfgPath, Method: "config-merge", Action: "unchanged"}, nil
		}
		return Result{}, err
	}
	root, err := parseOpenCodeJSON(data, cfgPath)
	if err != nil {
		return Result{}, err
	}
	servers, ok := root[mcpKey].(map[string]any)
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
			Message:    fmt.Sprintf("would remove %s.amb from %s", mcpKey, cfgPath),
		}, nil
	}
	backupPath, err := backupFile(p, agentName, cfgPath)
	if err != nil {
		return Result{}, err
	}
	delete(servers, "amb")
	root[mcpKey] = servers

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
		Message:    fmt.Sprintf("removed %s.amb", mcpKey),
	}, nil
}

func mergeCustomTOMLMCPConfig(p platform.Adapter, agentName, cfgPath, mcpKey, ambBin string, dryRun bool) (Result, error) {
	existingBytes, err := os.ReadFile(cfgPath)
	if err != nil && !os.IsNotExist(err) {
		return Result{}, err
	}
	existing := string(existingBytes)
	if strings.TrimSpace(existing) != "" {
		var check map[string]any
		if err := toml.Unmarshal(existingBytes, &check); err != nil {
			return Result{}, fmt.Errorf("parse existing TOML %s: %w", cfgPath, err)
		}
	}

	header := fmt.Sprintf("[%s.amb]", mcpKey)
	section := fmt.Sprintf("%s\ncommand = %s\nargs = [\"serve\"]\n", header, strconv.Quote(ambBin))
	updated := upsertTOMLSection(existing, header, section)

	var checkOut map[string]any
	if err := toml.Unmarshal([]byte(updated), &checkOut); err != nil {
		return Result{}, fmt.Errorf("generated invalid TOML: %w", err)
	}

	if dryRun {
		return Result{
			Agent:      agentName,
			ConfigPath: cfgPath,
			Method:     "dry-run",
			Action:     "dry-run",
			Message:    fmt.Sprintf("would merge %s -> %s serve into %s", header, ambBin, cfgPath),
		}, nil
	}

	backupPath, err := backupFile(p, agentName, cfgPath)
	if err != nil {
		return Result{}, err
	}
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		return Result{}, err
	}
	if err := writeAtomic(cfgPath, []byte(updated), 0o600); err != nil {
		return Result{}, err
	}
	return Result{
		Agent:      agentName,
		ConfigPath: cfgPath,
		BackupPath: backupPath,
		Method:     "config-merge",
		Action:     "installed",
		Message:    fmt.Sprintf("merged %s while preserving comments and other sections", header),
	}, nil
}

func removeCustomTOMLMCPConfig(p platform.Adapter, agentName, cfgPath, mcpKey string, dryRun bool) (Result, error) {
	existingBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		if os.IsNotExist(err) {
			return Result{Agent: agentName, ConfigPath: cfgPath, Method: "config-merge", Action: "unchanged"}, nil
		}
		return Result{}, err
	}
	header := fmt.Sprintf("[%s.amb]", mcpKey)
	updated, removed := removeTOMLSection(string(existingBytes), header)
	if !removed {
		return Result{Agent: agentName, ConfigPath: cfgPath, Method: "config-merge", Action: "unchanged"}, nil
	}
	if dryRun {
		return Result{
			Agent:      agentName,
			ConfigPath: cfgPath,
			Method:     "dry-run",
			Action:     "dry-run",
			Message:    fmt.Sprintf("would remove %s from %s", header, cfgPath),
		}, nil
	}
	backupPath, err := backupFile(p, agentName, cfgPath)
	if err != nil {
		return Result{}, err
	}
	if err := writeAtomic(cfgPath, []byte(updated), 0o600); err != nil {
		return Result{}, err
	}
	return Result{
		Agent:      agentName,
		ConfigPath: cfgPath,
		BackupPath: backupPath,
		Method:     "config-merge",
		Action:     "uninstalled",
		Message:    fmt.Sprintf("removed %s", header),
	}, nil
}

func mergeCustomYAMLMCPConfig(p platform.Adapter, agentName, cfgPath, mcpKey, ambBin string, dryRun bool) (Result, error) {
	existingBytes, err := os.ReadFile(cfgPath)
	if err != nil && !os.IsNotExist(err) {
		return Result{}, err
	}
	updated, err := upsertYAMLMCPConfig(existingBytes, cfgPath, mcpKey, ambBin)
	if err != nil {
		return Result{}, err
	}
	if dryRun {
		return Result{
			Agent:      agentName,
			ConfigPath: cfgPath,
			Method:     "dry-run",
			Action:     "dry-run",
			Message:    fmt.Sprintf("would merge %s.amb -> %s serve into %s", mcpKey, ambBin, cfgPath),
		}, nil
	}
	backupPath, err := backupFile(p, agentName, cfgPath)
	if err != nil {
		return Result{}, fmt.Errorf("backup %s: %w", cfgPath, err)
	}
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		return Result{}, err
	}
	if err := writeAtomic(cfgPath, updated, 0o600); err != nil {
		return Result{}, err
	}
	return Result{
		Agent:      agentName,
		ConfigPath: cfgPath,
		BackupPath: backupPath,
		Method:     "config-merge",
		Action:     "installed",
		Message:    fmt.Sprintf("merged %s.amb while preserving comments and other sections", mcpKey),
	}, nil
}

func removeCustomYAMLMCPConfig(p platform.Adapter, agentName, cfgPath, mcpKey string, dryRun bool) (Result, error) {
	existingBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		if os.IsNotExist(err) {
			return Result{Agent: agentName, ConfigPath: cfgPath, Method: "config-merge", Action: "unchanged"}, nil
		}
		return Result{}, err
	}
	updated, removed, err := removeYAMLMCPConfig(existingBytes, cfgPath, mcpKey)
	if err != nil {
		return Result{}, err
	}
	if !removed {
		return Result{Agent: agentName, ConfigPath: cfgPath, Method: "config-merge", Action: "unchanged"}, nil
	}
	if dryRun {
		return Result{
			Agent:      agentName,
			ConfigPath: cfgPath,
			Method:     "dry-run",
			Action:     "dry-run",
			Message:    fmt.Sprintf("would remove %s.amb from %s", mcpKey, cfgPath),
		}, nil
	}
	backupPath, err := backupFile(p, agentName, cfgPath)
	if err != nil {
		return Result{}, err
	}
	if err := writeAtomic(cfgPath, updated, 0o600); err != nil {
		return Result{}, err
	}
	return Result{
		Agent:      agentName,
		ConfigPath: cfgPath,
		BackupPath: backupPath,
		Method:     "config-merge",
		Action:     "uninstalled",
		Message:    fmt.Sprintf("removed %s.amb", mcpKey),
	}, nil
}
