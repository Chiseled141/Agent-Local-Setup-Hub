package installer

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
)

// HermesAdapter manages MCP registration for Nous Research Hermes Agent (YAML config).
type HermesAdapter struct{}

func (h *HermesAdapter) Name() string { return "hermes" }

func (h *HermesAdapter) ConfigPath(p platform.Adapter) (string, error) {
	return p.HermesConfigPath()
}

func (h *HermesAdapter) Detect(p platform.Adapter) (bool, string) {
	if bin, ok := p.LookPath("hermes"); ok {
		return true, bin
	}
	if app, ok := p.AppInstalled("Hermes"); ok {
		return true, app
	}
	if app, ok := p.AppInstalled("Hermes Agent"); ok {
		return true, app
	}
	if cfg, err := p.HermesConfigPath(); err == nil {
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

func (h *HermesAdapter) Install(p platform.Adapter, opts Options) (Result, error) {
	cfgPath, err := p.HermesConfigPath()
	if err != nil {
		return Result{}, err
	}

	existingBytes, err := os.ReadFile(cfgPath)
	if err != nil && !os.IsNotExist(err) {
		return Result{}, err
	}

	updated, err := upsertHermesMCPConfig(existingBytes, cfgPath, opts.AmbBinary)
	if err != nil {
		return Result{}, err
	}

	if opts.DryRun {
		return Result{
			Agent:      h.Name(),
			ConfigPath: cfgPath,
			Method:     "dry-run",
			Action:     "dry-run",
			Message:    fmt.Sprintf("would merge mcp_servers.amb -> %s serve into %s", opts.AmbBinary, cfgPath),
		}, nil
	}

	backupPath, err := backupFile(p, h.Name(), cfgPath)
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
		Agent:      h.Name(),
		ConfigPath: cfgPath,
		BackupPath: backupPath,
		Method:     "config-merge",
		Action:     "installed",
		Message:    "merged mcp_servers.amb while preserving comments and other sections",
	}, nil
}

func (h *HermesAdapter) Uninstall(p platform.Adapter, opts Options) (Result, error) {
	cfgPath, err := p.HermesConfigPath()
	if err != nil {
		return Result{}, err
	}

	existingBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		if os.IsNotExist(err) {
			return Result{Agent: h.Name(), ConfigPath: cfgPath, Method: "config-merge", Action: "unchanged"}, nil
		}
		return Result{}, err
	}

	updated, removed, err := removeHermesMCPConfig(existingBytes, cfgPath)
	if err != nil {
		return Result{}, err
	}
	if !removed {
		return Result{Agent: h.Name(), ConfigPath: cfgPath, Method: "config-merge", Action: "unchanged"}, nil
	}

	if opts.DryRun {
		return Result{
			Agent:      h.Name(),
			ConfigPath: cfgPath,
			Method:     "dry-run",
			Action:     "dry-run",
			Message:    fmt.Sprintf("would remove mcp_servers.amb from %s", cfgPath),
		}, nil
	}

	backupPath, err := backupFile(p, h.Name(), cfgPath)
	if err != nil {
		return Result{}, err
	}
	if err := writeAtomic(cfgPath, updated, 0o600); err != nil {
		return Result{}, err
	}

	return Result{
		Agent:      h.Name(),
		ConfigPath: cfgPath,
		BackupPath: backupPath,
		Method:     "config-merge",
		Action:     "uninstalled",
		Message:    "removed mcp_servers.amb",
	}, nil
}

func upsertHermesMCPConfig(existing []byte, cfgPath, ambBin string) ([]byte, error) {
	return upsertYAMLMCPConfig(existing, cfgPath, "mcp_servers", ambBin)
}

func upsertYAMLMCPConfig(existing []byte, cfgPath, mcpKey, ambBin string) ([]byte, error) {
	if strings.TrimSpace(mcpKey) == "" {
		mcpKey = "mcp_servers"
	}
	var doc yaml.Node
	if len(bytes.TrimSpace(existing)) > 0 {
		if err := yaml.Unmarshal(existing, &doc); err != nil {
			return nil, fmt.Errorf("parse existing YAML %s: %w", cfgPath, err)
		}
	}

	ambVal := &yaml.Node{
		Kind: yaml.MappingNode,
		Tag:  "!!map",
		Content: []*yaml.Node{
			{Kind: yaml.ScalarNode, Tag: "!!str", Value: "command"},
			{Kind: yaml.ScalarNode, Tag: "!!str", Value: ambBin},
			{Kind: yaml.ScalarNode, Tag: "!!str", Value: "args"},
			{
				Kind: yaml.SequenceNode,
				Tag:  "!!seq",
				Content: []*yaml.Node{
					{Kind: yaml.ScalarNode, Tag: "!!str", Value: "serve"},
				},
			},
		},
	}

	// Preserve comments-only YAML files cleanly if yaml.Unmarshal produced an empty document.
	commentsOnlyPrefix := ""
	if doc.Kind == 0 || len(doc.Content) == 0 {
		if trimmed := strings.TrimRight(string(existing), "\r\n"); strings.TrimSpace(trimmed) != "" {
			commentsOnlyPrefix = trimmed + "\n\n"
		}
		doc = yaml.Node{
			Kind: yaml.DocumentNode,
			Content: []*yaml.Node{
				{Kind: yaml.MappingNode, Tag: "!!map"},
			},
		}
	}

	root := doc.Content[0]
	if root.Kind == yaml.ScalarNode && root.Tag == "!!null" {
		root.Kind = yaml.MappingNode
		root.Tag = "!!map"
		root.Value = ""
		root.Content = nil
	}
	if root.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("parse existing YAML %s: root must be a YAML mapping", cfgPath)
	}

	mcpIdx := findYAMLMappingKey(root, mcpKey)
	if mcpIdx == -1 {
		root.Content = append(root.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: mcpKey},
			&yaml.Node{
				Kind: yaml.MappingNode,
				Tag:  "!!map",
				Content: []*yaml.Node{
					{Kind: yaml.ScalarNode, Tag: "!!str", Value: "amb"},
					ambVal,
				},
			},
		)
	} else {
		mcpVal := root.Content[mcpIdx+1]
		if mcpVal.Kind == yaml.ScalarNode && mcpVal.Tag == "!!null" {
			mcpVal.Kind = yaml.MappingNode
			mcpVal.Tag = "!!map"
			mcpVal.Value = ""
			mcpVal.Content = []*yaml.Node{
				{Kind: yaml.ScalarNode, Tag: "!!str", Value: "amb"},
				ambVal,
			}
		} else if mcpVal.Kind == yaml.MappingNode {
			ambIdx := findYAMLMappingKey(mcpVal, "amb")
			if ambIdx == -1 {
				mcpVal.Content = append(mcpVal.Content,
					&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "amb"},
					ambVal,
				)
			} else {
				ambVal.HeadComment = mcpVal.Content[ambIdx+1].HeadComment
				ambVal.LineComment = mcpVal.Content[ambIdx+1].LineComment
				mcpVal.Content[ambIdx+1] = ambVal
			}
		} else {
			return nil, fmt.Errorf("parse existing YAML %s: %s must be a YAML mapping", cfgPath, mcpKey)
		}
	}

	out, err := encodeYAMLNode(&doc)
	if err != nil {
		return nil, err
	}
	if commentsOnlyPrefix != "" {
		out = append([]byte(commentsOnlyPrefix), out...)
	}

	var check map[string]any
	if err := yaml.Unmarshal(out, &check); err != nil {
		return nil, fmt.Errorf("generated invalid YAML: %w", err)
	}
	return out, nil
}

func removeHermesMCPConfig(existing []byte, cfgPath string) ([]byte, bool, error) {
	return removeYAMLMCPConfig(existing, cfgPath, "mcp_servers")
}

func removeYAMLMCPConfig(existing []byte, cfgPath, mcpKey string) ([]byte, bool, error) {
	if strings.TrimSpace(mcpKey) == "" {
		mcpKey = "mcp_servers"
	}
	if len(bytes.TrimSpace(existing)) == 0 {
		return nil, false, nil
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(existing, &doc); err != nil {
		return nil, false, fmt.Errorf("parse existing YAML %s: %w", cfgPath, err)
	}
	if doc.Kind == 0 || len(doc.Content) == 0 {
		return nil, false, nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, false, nil
	}

	mcpIdx := findYAMLMappingKey(root, mcpKey)
	if mcpIdx == -1 {
		return nil, false, nil
	}
	mcpVal := root.Content[mcpIdx+1]
	if mcpVal.Kind != yaml.MappingNode {
		return nil, false, nil
	}
	ambIdx := findYAMLMappingKey(mcpVal, "amb")
	if ambIdx == -1 {
		return nil, false, nil
	}

	mcpVal.Content = append(mcpVal.Content[:ambIdx], mcpVal.Content[ambIdx+2:]...)
	out, err := encodeYAMLNode(&doc)
	if err != nil {
		return nil, false, err
	}
	return out, true, nil
}

func findYAMLMappingKey(m *yaml.Node, key string) int {
	if m == nil || m.Kind != yaml.MappingNode {
		return -1
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Kind == yaml.ScalarNode && m.Content[i].Value == key {
			return i
		}
	}
	return -1
}

func encodeYAMLNode(doc *yaml.Node) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		_ = enc.Close()
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
