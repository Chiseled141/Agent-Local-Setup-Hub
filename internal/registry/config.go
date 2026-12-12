package registry

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

const ConfigFileName = "config.yaml"

// Config is the private, user-local configuration for amb.
// It lives in the OS config directory, outside the code repo.
type Config struct {
	ActiveHub    *HubPolicy          `yaml:"active_hub,omitempty" json:"active_hub,omitempty"`
	Version      int                 `yaml:"version" json:"version"`
	HTTP         HTTPConfig          `yaml:"http,omitempty" json:"http,omitempty"`
	Servers      []ServerConfig      `yaml:"servers,omitempty" json:"servers,omitempty"`
	Wrappers     WrappersConfig      `yaml:"wrappers,omitempty" json:"wrappers,omitempty"`
	Permissions  PermissionsConfig   `yaml:"permissions,omitempty" json:"permissions,omitempty"`
	Rules        RulesConfig         `yaml:"rules,omitempty" json:"rules,omitempty"`
	Fallbacks    map[string][]string `yaml:"fallbacks,omitempty" json:"fallbacks,omitempty"`
	Memory       MemoryConfig        `yaml:"memory,omitempty" json:"memory,omitempty"`
	CustomAgents []CustomAgentConfig `yaml:"custom_agents,omitempty" json:"custom_agents,omitempty"`
}

// CustomAgentConfig defines a user-added or platform-adopted coding harness managed by amb.
type CustomAgentConfig struct {
	ID         string `yaml:"id" json:"id"`
	Name       string `yaml:"name" json:"name"`
	Format     string `yaml:"format,omitempty" json:"format,omitempty"` // "json" (default), "toml", "yaml"
	ConfigPath string `yaml:"config_path" json:"config_path"`
	MCPKey     string `yaml:"mcp_key,omitempty" json:"mcp_key,omitempty"` // default: "mcpServers" (json), "mcp_servers" (toml/yaml)
	Binary     string `yaml:"binary,omitempty" json:"binary,omitempty"`
	SkillsDir  string `yaml:"skills_dir,omitempty" json:"skills_dir,omitempty"`
	Icon       string `yaml:"icon,omitempty" json:"icon,omitempty"`
	Mono       bool   `yaml:"mono,omitempty" json:"mono,omitempty"`
}

// HTTPConfig configures the optional localhost-only HTTP/UI listener.
type HTTPConfig struct {
	Host  string `yaml:"host,omitempty" json:"host,omitempty"`
	Port  int    `yaml:"port,omitempty" json:"port,omitempty"`
	Token string `yaml:"token,omitempty" json:"token,omitempty"`
}

// SandboxConfig configures optional OS process confinement for command wrappers and stdio MCP servers.
type SandboxConfig struct {
	Mode         string   `yaml:"mode,omitempty" json:"mode,omitempty"` // "", "unconfined", "read-only", "workspace-write"
	WorkDir      string   `yaml:"workdir,omitempty" json:"workdir,omitempty"`
	WritePaths   []string `yaml:"write_paths,omitempty" json:"write_paths,omitempty"`
	AllowNetwork bool     `yaml:"allow_network,omitempty" json:"allow_network,omitempty"`
}

// ServerConfig describes an upstream MCP server pooled by amb.
type ServerConfig struct {
	Name           string            `yaml:"name" json:"name"`
	Enabled        bool              `yaml:"enabled" json:"enabled"`
	Transport      string            `yaml:"transport,omitempty" json:"transport,omitempty"` // "stdio" (default) or "http"
	Command        string            `yaml:"command,omitempty" json:"command,omitempty"`
	Args           []string          `yaml:"args,omitempty" json:"args,omitempty"`
	URL            string            `yaml:"url,omitempty" json:"url,omitempty"`
	Env            map[string]string `yaml:"env,omitempty" json:"env,omitempty"`
	Headers        map[string]string `yaml:"headers,omitempty" json:"headers,omitempty"`
	TimeoutSeconds int               `yaml:"timeout_seconds,omitempty" json:"timeout_seconds,omitempty"`
	Sandbox        SandboxConfig     `yaml:"sandbox,omitempty" json:"sandbox,omitempty"`
}

// WrappersConfig holds non-MCP wrappers exposed through amb's tool pool.
type WrappersConfig struct {
	Commands []CommandWrapperConfig `yaml:"commands,omitempty" json:"commands,omitempty"`
	OpenAPI  []OpenAPIWrapperConfig `yaml:"openapi,omitempty" json:"openapi,omitempty"`
}

// CommandWrapperConfig defines an allowlisted local CLI command wrapper.
// amb never exposes a general "run anything" shell tool.
type CommandWrapperConfig struct {
	Name           string        `yaml:"name" json:"name"`
	Description    string        `yaml:"description,omitempty" json:"description,omitempty"`
	Binary         string        `yaml:"binary" json:"binary"`
	FixedArgs      []string      `yaml:"fixed_args,omitempty" json:"fixed_args,omitempty"`
	AllowExtraArgs bool          `yaml:"allow_extra_args,omitempty" json:"allow_extra_args,omitempty"`
	AllowedFlags   []string      `yaml:"allowed_flags,omitempty" json:"allowed_flags,omitempty"`
	Risky          bool          `yaml:"risky,omitempty" json:"risky,omitempty"`
	TimeoutSeconds int           `yaml:"timeout_seconds,omitempty" json:"timeout_seconds,omitempty"`
	FallbackTo     string        `yaml:"fallback_to,omitempty" json:"fallback_to,omitempty"`
	Sandbox        SandboxConfig `yaml:"sandbox,omitempty" json:"sandbox,omitempty"`
}

// OpenAPIWrapperConfig turns a local OpenAPI JSON/YAML spec into callable tools.
type OpenAPIWrapperConfig struct {
	Name           string            `yaml:"name" json:"name"`
	Description    string            `yaml:"description,omitempty" json:"description,omitempty"`
	SpecPath       string            `yaml:"spec_path" json:"spec_path"`
	BaseURL        string            `yaml:"base_url,omitempty" json:"base_url,omitempty"`
	Headers        map[string]string `yaml:"headers,omitempty" json:"headers,omitempty"`
	RiskyMethods   []string          `yaml:"risky_methods,omitempty" json:"risky_methods,omitempty"`
	TimeoutSeconds int               `yaml:"timeout_seconds,omitempty" json:"timeout_seconds,omitempty"`
}

// ArgRule evaluates tool call arguments against glob/substring patterns.
type ArgRule struct {
	Tool     string   `yaml:"tool" json:"tool"`
	Patterns []string `yaml:"patterns" json:"patterns"`
	Action   string   `yaml:"action,omitempty" json:"action,omitempty"` // "deny" or "require_approval"
	Reason   string   `yaml:"reason,omitempty" json:"reason,omitempty"`
}

// PermissionsConfig controls allowlist, argument rules, and host-enforced risky-tool approvals.
type PermissionsConfig struct {
	ReadOnlyGit     bool      `yaml:"-" json:"-"`                           // Runtime restriction inherited from the active hub.
	Mode            string    `yaml:"mode,omitempty" json:"mode,omitempty"` // "allowlist" or "permissive"
	Allow           []string  `yaml:"allow,omitempty" json:"allow,omitempty"`
	Deny            []string  `yaml:"deny,omitempty" json:"deny,omitempty"`
	RequireApproval []string  `yaml:"require_approval,omitempty" json:"require_approval,omitempty"`
	HostApproval    bool      `yaml:"host_approval,omitempty" json:"host_approval,omitempty"`
	ArgRules        []ArgRule `yaml:"arg_rules,omitempty" json:"arg_rules,omitempty"`
}

// HubPolicy only narrows global access. Older profiles without a policy
// retain the shared note library and the global permissions.
type HubPolicy struct {
	ReadOnlyGit     bool     `yaml:"read_only_git,omitempty" json:"read_only_git,omitempty"`
	SelectedOnly    bool     `yaml:"selected_only,omitempty" json:"selected_only,omitempty"`
	MemoryIDs       []string `yaml:"memory_ids,omitempty" json:"memory_ids,omitempty"`
	Deny            []string `yaml:"deny,omitempty" json:"deny,omitempty"`
	RequireApproval []string `yaml:"require_approval,omitempty" json:"require_approval,omitempty"`
}

// EffectivePermissions combines the active hub with the global rules without
// mutating the global slices or weakening host approval.
func (c *Config) EffectivePermissions() PermissionsConfig {
	p := c.Permissions
	if h := c.ActiveHub; h != nil {
		p.ReadOnlyGit = h.ReadOnlyGit
		p.Deny = append(append([]string(nil), p.Deny...), h.Deny...)
		p.RequireApproval = append(append([]string(nil), p.RequireApproval...), h.RequireApproval...)
	}
	return p
}

// RulesConfig defines the single shared preferences/rules synced across agents.
type RulesConfig struct {
	Preferences string   `yaml:"preferences,omitempty" json:"preferences,omitempty"`
	Targets     []string `yaml:"targets,omitempty" json:"targets,omitempty"` // claude, codex, gemini, opencode, hermes
}

// MemoryConfig enables the shared notes-only memory store.
type MemoryConfig struct {
	Enabled bool `yaml:"enabled" json:"enabled"`
}

// Default returns a safe starter configuration.
func Default() *Config {
	return &Config{
		Version: 1,
		HTTP: HTTPConfig{
			Host: "127.0.0.1",
			Port: 4317,
		},
		Permissions: PermissionsConfig{
			Mode: "allowlist",
			Allow: []string{
				"amb_*",
			},
			RequireApproval: []string{
				"*delete*",
				"*remove*",
				"*drop*",
			},
		},
		Rules: RulesConfig{
			Preferences: "- Prefer concise, well-tested changes.\n- Use amb tools (`amb_search`, `amb_call`) when local wrappers or pooled MCP servers are needed.\n",
			Targets:     []string{"claude", "codex", "gemini", "opencode", "hermes"},
		},
		Memory: MemoryConfig{
			Enabled: true,
		},
	}
}

// ConfigPath returns the path to config.yaml inside configDir.
func ConfigPath(configDir string) string {
	return filepath.Join(configDir, ConfigFileName)
}

// Load reads config.yaml from configDir, returning Default() if the file does not exist yet.
func Load(configDir string) (*Config, error) {
	p := ConfigPath(configDir)
	data, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Default(), nil
		}
		return nil, fmt.Errorf("read config %s: %w", p, err)
	}
	cfg := Default()
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", p, err)
	}
	cfg.normalize()
	return cfg, nil
}

// Save writes config.yaml atomically with restrictive 0600 permissions.
func Save(configDir string, cfg *Config) error {
	if cfg == nil {
		return fmt.Errorf("config is nil")
	}
	cfg.normalize()
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return fmt.Errorf("create config dir %s: %w", configDir, err)
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	p := ConfigPath(configDir)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := os.Rename(tmp, p); err != nil {
		return fmt.Errorf("replace config %s: %w", p, err)
	}
	return nil
}

// EnsureHTTPToken generates a random bearer token if none is configured yet.
func EnsureHTTPToken(cfg *Config) (string, error) {
	if cfg.HTTP.Token != "" {
		return cfg.HTTP.Token, nil
	}
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	cfg.HTTP.Token = hex.EncodeToString(buf)
	return cfg.HTTP.Token, nil
}

func (c *Config) normalize() {
	if c.Version == 0 {
		c.Version = 1
	}
	if c.HTTP.Host == "" {
		c.HTTP.Host = "127.0.0.1"
	}
	if c.HTTP.Port == 0 {
		c.HTTP.Port = 4317
	}
	if c.Permissions.Mode == "" {
		c.Permissions.Mode = "allowlist"
	}
	for i := range c.Servers {
		if c.Servers[i].Transport == "" {
			c.Servers[i].Transport = "stdio"
		}
	}
	for i := range c.CustomAgents {
		if c.CustomAgents[i].Format == "" {
			c.CustomAgents[i].Format = "json"
		}
		if c.CustomAgents[i].MCPKey == "" {
			if c.CustomAgents[i].Format == "json" {
				c.CustomAgents[i].MCPKey = "mcpServers"
			} else {
				c.CustomAgents[i].MCPKey = "mcp_servers"
			}
		}
	}
}
