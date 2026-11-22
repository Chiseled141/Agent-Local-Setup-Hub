package registry

import (
	"fmt"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

// ExportBundle is a portable transfer package for moving amb setup between computers.
// Secrets, HTTP tokens, and machine-local environment scans are intentionally excluded.
type ExportBundle struct {
	ExportedAt  time.Time           `yaml:"exported_at" json:"exported_at"`
	Version     int                 `yaml:"version" json:"version"`
	Servers     []ServerConfig      `yaml:"servers,omitempty" json:"servers,omitempty"`
	Wrappers    WrappersConfig      `yaml:"wrappers,omitempty" json:"wrappers,omitempty"`
	Permissions PermissionsConfig   `yaml:"permissions,omitempty" json:"permissions,omitempty"`
	Rules       RulesConfig         `yaml:"rules,omitempty" json:"rules,omitempty"`
	Fallbacks   map[string][]string `yaml:"fallbacks,omitempty" json:"fallbacks,omitempty"`
	MemoryNotes []ExportedNote      `yaml:"memory_notes,omitempty" json:"memory_notes,omitempty"`
}

// ExportedNote is an optional portable representation of a shared memory note.
type ExportedNote struct {
	ID        string    `yaml:"id" json:"id"`
	Title     string    `yaml:"title" json:"title"`
	Body      string    `yaml:"body" json:"body"`
	Tags      []string  `yaml:"tags,omitempty" json:"tags,omitempty"`
	UpdatedAt time.Time `yaml:"updated_at" json:"updated_at"`
}

// BuildExport creates a sanitized portable bundle from cfg.
func BuildExport(cfg *Config, notes []ExportedNote) *ExportBundle {
	return &ExportBundle{
		ExportedAt:  time.Now().UTC(),
		Version:     cfg.Version,
		Servers:     cfg.Servers,
		Wrappers:    cfg.Wrappers,
		Permissions: cfg.Permissions,
		Rules:       cfg.Rules,
		Fallbacks:   cfg.Fallbacks,
		MemoryNotes: notes,
	}
}

// WriteExport serializes an ExportBundle to outPath.
func WriteExport(outPath string, bundle *ExportBundle) error {
	data, err := yaml.Marshal(bundle)
	if err != nil {
		return fmt.Errorf("marshal export bundle: %w", err)
	}
	return os.WriteFile(outPath, data, 0o600)
}

// ReadExport loads an ExportBundle from inPath.
func ReadExport(inPath string) (*ExportBundle, error) {
	data, err := os.ReadFile(inPath)
	if err != nil {
		return nil, fmt.Errorf("read export bundle: %w", err)
	}
	var b ExportBundle
	if err := yaml.Unmarshal(data, &b); err != nil {
		return nil, fmt.Errorf("parse export bundle: %w", err)
	}
	if b.Version == 0 {
		b.Version = 1
	}
	return &b, nil
}

// ApplyExport merges portable settings from bundle into an existing local Config,
// preserving machine-local HTTP settings and tokens.
func ApplyExport(local *Config, bundle *ExportBundle) *Config {
	if local == nil {
		local = Default()
	}
	out := *local
	out.Servers = bundle.Servers
	out.Wrappers = bundle.Wrappers
	out.Permissions = bundle.Permissions
	out.Rules = bundle.Rules
	out.Fallbacks = bundle.Fallbacks
	out.normalize()
	return &out
}
