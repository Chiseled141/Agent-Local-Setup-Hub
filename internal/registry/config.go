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
	Version     int                 `yaml:"version" json:"version"`
	HTTP        HTTPConfig          `yaml:"http,omitempty" json:"http,omitempty"`
	Servers     []ServerConfig      `yaml:"servers,omitempty" json:"servers,omitempty"`
	Wrappers    WrappersConfig      `yaml:"wrappers,omitempty" json:"wrappers,omitempty"`
	Permissions PermissionsConfig   `yaml:"permissions,omitempty" json:"permissions,omitempty"`
	Rules       RulesConfig         `yaml:"rules,omitempty" json:"rules,omitempty"`
	Fallbacks   map[string][]string `yaml:"fallbacks,omitempty" json:"fallbacks,omitempty"`
	Memory      MemoryConfig        `yaml:"memory,omitempty" json:"memory,omitempty"`
}

// HTTPConfig configures the optional localhost-only HTTP/UI listener.
type HTTPConfig struct {
	Host  string `yaml:"host,omitempty" json:"host,omitempty"`
	Port  int    `yaml:"port,omitempty" json:"port,omitempty"`
	Token string `yaml:"token,omitempty" json:"token,omitempty"`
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
}

// WrappersConfig holds non-MCP wrappers exposed through amb's tool pool.
type WrappersConfig struct {
	Commands []CommandWrapperConfig `yaml:"commands,omitempty" json:"commands,omitempty"`
	OpenAPI  []OpenAPIWrapperConfig `yaml:"openapi,omitempty" json:"openapi,omitempty"`
}

// CommandWrapperConfig defines an allowlisted local CLI command wrapper.
// amb never exposes a general "run anything" shell tool.
type CommandWrapperConfig struct {
	Name           string   `yaml:"name" json:"name"`
	Description    string   `yaml:"description,omitempty" json:"description,omitempty"`
	Binary         string   `yaml:"binary" json:"binary"`
	FixedArgs      []string `yaml:"fixed_args,omitempty" json:"fixed_args,omitempty"`
	AllowExtraArgs bool     `yaml:"allow_extra_args,omitempty" json:"allow_extra_args,omitempty"`
	AllowedFlags   []string `yaml:"allowed_flags,omitempty" json:"allowed_flags,omitempty"`
	Risky          bool     `yaml:"risky,omitempty" json:"risky,omitempty"`
	TimeoutSeconds int      `yaml:"timeout_seconds,omitempty" json:"timeout_seconds,omitempty"`
	FallbackTo     string   `yaml:"fallback_to,omitempty" json:"fallback_to,omitempty"`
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

// PermissionsConfig controls allowlist and risky-tool approval checks.
type PermissionsConfig struct {
	Mode            string   `yaml:"mode,omitempty" json:"mode,omitempty"` // "allowlist" or "permissive"
	Allow           []string `yaml:"allow,omitempty" json:"allow,omitempty"`
	Deny            []string `yaml:"deny,omitempty" json:"deny,omitempty"`
	RequireApproval []string `yaml:"require_approval,omitempty" json:"require_approval,omitempty"`
}

// RulesConfig defines the single shared preferences/rules synced across agents.
type RulesConfig struct {
	Preferences string   `yaml:"preferences,omitempty" json:"preferences,omitempty"`
	Targets     []string `yaml:"targets,omitempty" json:"targets,omitempty"` // claude, codex, gemini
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
			Targets:     []string{"claude", "codex", "gemini"},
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
}
