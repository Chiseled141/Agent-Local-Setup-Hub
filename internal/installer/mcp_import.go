package installer

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"gopkg.in/yaml.v3"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
)

// DiscoveredMCPServer represents an upstream MCP server read-only discovered from
// another local coding harness or client configuration file.
type DiscoveredMCPServer struct {
	Name         string            `json:"name"`
	PlatformID   string            `json:"platform_id"`
	PlatformName string            `json:"platform_name"`
	PlatformIcon string            `json:"platform_icon,omitempty"`
	PlatformMono bool              `json:"platform_mono,omitempty"`
	SourcePath   string            `json:"source_path"`
	AlreadyInHub bool              `json:"already_in_hub"`
	Transport    string            `json:"transport"` // "stdio" or "http"
	Command      string            `json:"command,omitempty"`
	Args         []string          `json:"args,omitempty"`
	URL          string            `json:"url,omitempty"`
	Env          map[string]string `json:"env,omitempty"`
	Headers      map[string]string `json:"headers,omitempty"`
	RedactedKeys []string          `json:"redacted_keys,omitempty"`
}

var mcpSectionKeys = []string{"mcpServers", "mcp_servers", "mcp", "servers", "context_servers"}

// TOML presets write dotted section paths. JSON and YAML use literal keys.
func mcpSection(root map[string]any, format, key string) (map[string]any, bool) {
	if format != "toml" {
		return toStringAnyMap(root[key])
	}
	for part := range strings.SplitSeq(key, ".") {
		next, ok := toStringAnyMap(root[part])
		if !ok {
			return nil, false
		}
		root = next
	}
	return root, true
}

type mcpDiscoverySource struct {
	platformID   string
	platformName string
	platformIcon string
	platformMono bool
	cfgPath      string
	format       string
	mcpKey       string
}

// DiscoverPlatformMCPServers inspects local platform MCP configurations read-only
// (never touching logins or auth sections) and returns discovered upstream servers.
func DiscoverPlatformMCPServers(p platform.Adapter, cfg *registry.Config) []DiscoveredMCPServer {
	existingServers := make(map[string]bool)
	if cfg != nil {
		for _, srv := range cfg.Servers {
			existingServers[strings.ToLower(strings.TrimSpace(srv.Name))] = true
		}
	}

	sources := collectMCPDiscoverySources(p, cfg)
	var out []DiscoveredMCPServer
	seenSourceFiles := make(map[string]bool)

	for _, src := range sources {
		if src.cfgPath == "" {
			continue
		}
		cleanPath := filepath.Clean(src.cfgPath)
		dedupKey := src.platformID + "::" + cleanPath
		if seenSourceFiles[dedupKey] {
			continue
		}
		seenSourceFiles[dedupKey] = true

		root, ok := readPlatformConfigRoot(cleanPath, src.format)
		if !ok || len(root) == 0 {
			continue
		}

		keysToCheck := mcpSectionKeys
		if src.mcpKey != "" {
			keysToCheck = append([]string{src.mcpKey}, keysToCheck...)
		}

		seenNamesInFile := make(map[string]bool)
		for _, k := range keysToCheck {
			srvMap, ok := mcpSection(root, src.format, k)
			if !ok {
				continue
			}
			for rawName, rawEntry := range srvMap {
				name := strings.TrimSpace(rawName)
				if name == "" || seenNamesInFile[name] {
					continue
				}
				entryMap, ok := toStringAnyMap(rawEntry)
				if !ok {
					continue
				}
				srv, redacted, valid := parseMCPEntry(name, entryMap, true)
				if !valid || isSelfAmbServer(srv) {
					continue
				}
				seenNamesInFile[name] = true
				out = append(out, DiscoveredMCPServer{
					Name:         srv.Name,
					PlatformID:   src.platformID,
					PlatformName: src.platformName,
					PlatformIcon: src.platformIcon,
					PlatformMono: src.platformMono,
					SourcePath:   cleanPath,
					AlreadyInHub: existingServers[strings.ToLower(srv.Name)],
					Transport:    srv.Transport,
					Command:      srv.Command,
					Args:         srv.Args,
					URL:          srv.URL,
					Env:          srv.Env,
					Headers:      srv.Headers,
					RedactedKeys: redacted,
				})
			}
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].AlreadyInHub != out[j].AlreadyInHub {
			return !out[i].AlreadyInHub
		}
		if out[i].PlatformName != out[j].PlatformName {
			return out[i].PlatformName < out[j].PlatformName
		}
		return out[i].Name < out[j].Name
	})

	if out == nil {
		return []DiscoveredMCPServer{}
	}
	return out
}

// ParseMCPJSONSnippet parses pasted JSON/JSONC MCP server snippets into ServerConfigs.
// Supports wrapper keys (mcpServers/mcp_servers/mcp/servers/context_servers), a direct
// server map, or a single server object with a "name" field.
func ParseMCPJSONSnippet(raw string) ([]registry.ServerConfig, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, fmt.Errorf("JSON snippet cannot be empty")
	}
	root, err := parseOpenCodeJSON([]byte(raw), "snippet.json")
	if err != nil {
		return nil, err
	}

	var out []registry.ServerConfig
	seen := make(map[string]bool)
	addEntry := func(name string, entry map[string]any) {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			return
		}
		srv, _, ok := parseMCPEntry(name, entry, false)
		if !ok || isSelfAmbServer(srv) {
			return
		}
		seen[name] = true
		out = append(out, srv)
	}

	for _, wrapperKey := range mcpSectionKeys {
		if rawSub, exists := root[wrapperKey]; exists {
			if subMap, ok := toStringAnyMap(rawSub); ok {
				for srvName, rawEntry := range subMap {
					if entry, ok := toStringAnyMap(rawEntry); ok {
						addEntry(srvName, entry)
					}
				}
			}
		}
	}

	if len(out) == 0 {
		if rawName, hasName := root["name"].(string); hasName && strings.TrimSpace(rawName) != "" {
			addEntry(rawName, root)
		} else {
			for srvName, rawEntry := range root {
				if entry, ok := toStringAnyMap(rawEntry); ok {
					addEntry(srvName, entry)
				}
			}
		}
	}

	if len(out) == 0 {
		return nil, fmt.Errorf("no valid MCP server entries found in JSON snippet")
	}

	sort.Slice(out, func(i, j int) bool {
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func collectMCPDiscoverySources(p platform.Adapter, cfg *registry.Config) []mcpDiscoverySource {
	var sources []mcpDiscoverySource

	for _, ag := range AllAdapters() {
		if src := coreSource(p, ag); src.cfgPath != "" {
			sources = append(sources, src)
		}
	}

	home, _ := p.HomeDir()
	if home != "" {
		for _, probe := range extraHarnessProbes {
			for _, rel := range probe.cfgPaths {
				cand := filepath.Join(home, rel)
				format := inferFormatFromPath(cand)
				sources = append(sources, mcpDiscoverySource{
					platformID:   probe.id,
					platformName: probe.name,
					platformIcon: probe.icon,
					platformMono: probe.mono,
					cfgPath:      cand,
					format:       format,
					mcpKey:       inferMCPKeyForProbe(probe.id, rel, format),
				})
			}
		}
	}

	if cfg != nil {
		for _, custom := range cfg.CustomAgents {
			valid, err := ValidateCustomAgent(custom)
			if err != nil {
				continue
			}
			expanded, err := expandHomePath(p, valid.ConfigPath)
			if err != nil {
				continue
			}
			icon := valid.Icon
			mono := valid.Mono
			if icon == "" {
				icon = "/icons/mcp.svg"
				mono = true
			}
			sources = append(sources, mcpDiscoverySource{
				platformID:   valid.ID,
				platformName: valid.Name,
				platformIcon: icon,
				platformMono: mono,
				cfgPath:      expanded,
				format:       valid.Format,
				mcpKey:       valid.MCPKey,
			})
		}
	}

	return sources
}

func readPlatformConfigRoot(path, format string) (map[string]any, bool) {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() > (4<<20) {
		return nil, false
	}
	data, err := os.ReadFile(path)
	if err != nil || len(strings.TrimSpace(string(data))) == 0 {
		return nil, false
	}

	switch strings.ToLower(format) {
	case "toml":
		var root map[string]any
		if err := toml.Unmarshal(data, &root); err != nil {
			return nil, false
		}
		return root, true
	case "yaml", "yml":
		var root map[string]any
		if err := yaml.Unmarshal(data, &root); err != nil {
			return nil, false
		}
		return root, true
	default:
		root, err := parseOpenCodeJSON(data, path)
		if err != nil {
			return nil, false
		}
		return root, true
	}
}

func parseMCPEntry(name string, entry map[string]any, redactSecrets bool) (registry.ServerConfig, []string, bool) {
	srv := registry.ServerConfig{
		Name:      strings.TrimSpace(name),
		Enabled:   true,
		Transport: "stdio",
	}
	if en, ok := entry["enabled"].(bool); ok {
		srv.Enabled = en
	}
	if disabled, ok := entry["disabled"].(bool); ok && disabled {
		srv.Enabled = false
	}
	if t := extractInt(entry["timeout_seconds"]); t > 0 {
		srv.TimeoutSeconds = t
	} else if t := extractInt(entry["timeout"]); t > 0 {
		srv.TimeoutSeconds = t
	}

	typ := strings.ToLower(strings.TrimSpace(stringVal(entry["type"])))
	rawURL := strings.TrimSpace(stringVal(entry["url"]))
	if rawURL == "" {
		rawURL = strings.TrimSpace(stringVal(entry["serverUrl"]))
	}
	if rawURL == "" {
		rawURL = strings.TrimSpace(stringVal(entry["httpUrl"]))
	}

	if typ == "http" || typ == "sse" || typ == "remote" || typ == "streamable-http" || rawURL != "" {
		if rawURL == "" {
			return srv, nil, false
		}
		srv.Transport = "http"
		srv.URL = rawURL
	} else {
		switch cmd := entry["command"].(type) {
		case string:
			srv.Command = strings.TrimSpace(cmd)
			srv.Args = stringSliceVal(entry["args"])
		case []any:
			parts := stringSliceVal(cmd)
			if len(parts) > 0 {
				srv.Command = strings.TrimSpace(parts[0])
				if len(parts) > 1 {
					srv.Args = parts[1:]
				}
			}
		case []string:
			if len(cmd) > 0 {
				srv.Command = strings.TrimSpace(cmd[0])
				if len(cmd) > 1 {
					srv.Args = append([]string(nil), cmd[1:]...)
				}
			}
		}
		if len(srv.Args) == 0 {
			if extraArgs := stringSliceVal(entry["args"]); len(extraArgs) > 0 {
				srv.Args = extraArgs
			}
		}
		if srv.Command == "" {
			return srv, nil, false
		}
	}

	var redacted []string
	rawEnv := toStringMap(entry["env"])
	if len(rawEnv) == 0 {
		rawEnv = toStringMap(entry["environment"])
	}
	if len(rawEnv) > 0 {
		if redactSecrets {
			srv.Env, redacted = sanitizeSecretMap(rawEnv, redacted)
		} else {
			srv.Env = rawEnv
		}
	}

	rawHeaders := toStringMap(entry["headers"])
	if len(rawHeaders) > 0 {
		if redactSecrets {
			srv.Headers, redacted = sanitizeSecretMap(rawHeaders, redacted)
		} else {
			srv.Headers = rawHeaders
		}
	}

	sort.Strings(redacted)
	return srv, redacted, true
}

func isSelfAmbServer(srv registry.ServerConfig) bool {
	if strings.EqualFold(strings.TrimSpace(srv.Name), "amb") {
		return true
	}
	base := strings.ToLower(filepath.Base(strings.TrimSpace(srv.Command)))
	if (base == "amb" || base == "amb.exe") && len(srv.Args) > 0 && strings.EqualFold(strings.TrimSpace(srv.Args[0]), "serve") {
		return true
	}
	return false
}

func sanitizeSecretMap(src map[string]string, redacted []string) (map[string]string, []string) {
	if len(src) == 0 {
		return nil, redacted
	}
	out := make(map[string]string, len(src))
	seenRedacted := make(map[string]bool, len(redacted))
	for _, k := range redacted {
		seenRedacted[k] = true
	}
	for k, v := range src {
		trimmedVal := strings.TrimSpace(v)
		if isSecretLikeKey(k) && trimmedVal != "" && !strings.HasPrefix(trimmedVal, "${") {
			placeholderKey := normalizeSecretPlaceholderKey(k)
			out[k] = fmt.Sprintf("${secret:%s}", placeholderKey)
			if !seenRedacted[k] {
				seenRedacted[k] = true
				redacted = append(redacted, k)
			}
		} else {
			out[k] = v
		}
	}
	return out, redacted
}

func isSecretLikeKey(key string) bool {
	upper := strings.ToUpper(strings.TrimSpace(key))
	for _, marker := range []string{
		"TOKEN",
		"SECRET",
		"API_KEY",
		"APIKEY",
		"PASSWORD",
		"PASSWD",
		"PRIVATE_KEY",
		"AUTHORIZATION",
		"AUTH",
		"BEARER",
		"COOKIE",
		"CREDENTIAL",
	} {
		if strings.Contains(upper, marker) {
			return true
		}
	}
	return false
}

func normalizeSecretPlaceholderKey(key string) string {
	upper := strings.ToUpper(strings.TrimSpace(key))
	var b strings.Builder
	b.Grow(len(upper))
	for i := 0; i < len(upper); i++ {
		ch := upper[i]
		if (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' {
			b.WriteByte(ch)
		} else {
			b.WriteByte('_')
		}
	}
	res := strings.Trim(b.String(), "_")
	if res == "" {
		return "SECRET_VALUE"
	}
	return res
}

func toStringAnyMap(v any) (map[string]any, bool) {
	switch m := v.(type) {
	case map[string]any:
		return m, true
	case map[any]any:
		out := make(map[string]any, len(m))
		for k, val := range m {
			out[fmt.Sprint(k)] = val
		}
		return out, true
	default:
		return nil, false
	}
}

func toStringMap(v any) map[string]string {
	m, ok := toStringAnyMap(v)
	if !ok || len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, val := range m {
		k = strings.TrimSpace(k)
		if k == "" || val == nil {
			continue
		}
		out[k] = fmt.Sprint(val)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func stringVal(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func stringSliceVal(v any) []string {
	switch s := v.(type) {
	case []string:
		if len(s) == 0 {
			return nil
		}
		return append([]string(nil), s...)
	case []any:
		if len(s) == 0 {
			return nil
		}
		out := make([]string, 0, len(s))
		for _, item := range s {
			if item == nil {
				continue
			}
			out = append(out, fmt.Sprint(item))
		}
		return out
	default:
		return nil
	}
}

func extractInt(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	case string:
		i, _ := strconv.Atoi(strings.TrimSpace(n))
		return i
	default:
		return 0
	}
}
