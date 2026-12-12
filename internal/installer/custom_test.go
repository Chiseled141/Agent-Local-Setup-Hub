package installer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
)

func TestValidateCustomAgent(t *testing.T) {
	if _, err := ValidateCustomAgent(registry.CustomAgentConfig{ID: "claude", ConfigPath: "~/.claude.json"}); err == nil {
		t.Fatalf("expected core agent ID 'claude' to be rejected")
	}
	if _, err := ValidateCustomAgent(registry.CustomAgentConfig{ID: "bad/id", ConfigPath: "~/.foo.json"}); err == nil {
		t.Fatalf("expected invalid ID to be rejected")
	}
	if _, err := ValidateCustomAgent(registry.CustomAgentConfig{ID: "my-agent", ConfigPath: "~/.my/cfg.toml", Format: "toml"}); err != nil {
		t.Fatalf("unexpected validation error: %v", err)
	} else {
		valid, _ := ValidateCustomAgent(registry.CustomAgentConfig{ID: "my-agent", ConfigPath: "~/.my/cfg.toml", Format: "toml"})
		if valid.MCPKey != "mcp_servers" {
			t.Fatalf("expected default toml mcp_key 'mcp_servers', got %q", valid.MCPKey)
		}
	}
}

func TestCustomAgentInstallUninstallAllFormats(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	cfgDir := filepath.Join(tmp, "cfg")
	p := platform.NewWithBase(home, cfgDir)

	// 1. JSON (JSONC comments + unrelated keys preserved, trailing commas allowed).
	jsonPath := filepath.Join(home, ".cursor", "mcp.json")
	_ = os.MkdirAll(filepath.Dir(jsonPath), 0o755)
	_ = os.WriteFile(jsonPath, []byte("{\n  // keep theme\n  \"theme\": \"dark\",\n  \"mcpServers\": {\n    \"github\": {\"command\": \"npx\", \"args\": [\"-y\", \"gh\"]},\n  }\n}\n"), 0o600)

	// 2. TOML (comment + other section preserved).
	tomlPath := filepath.Join(home, ".custom-toml", "config.toml")
	_ = os.MkdirAll(filepath.Dir(tomlPath), 0o755)
	_ = os.WriteFile(tomlPath, []byte("# keep top comment\nmodel = \"gpt\"\n\n[mcp_servers.docs]\ncommand = \"npx\"\n"), 0o600)

	// 3. YAML (comment + unrelated keys preserved).
	yamlPath := filepath.Join(home, ".custom-yaml", "config.yaml")
	_ = os.MkdirAll(filepath.Dir(yamlPath), 0o755)
	_ = os.WriteFile(yamlPath, []byte("# keep yaml comment\ntheme: slate\nmcp_servers:\n  fs:\n    command: npx\n"), 0o600)

	custom := []registry.CustomAgentConfig{
		{ID: "cursor", Name: "Cursor", Format: "json", ConfigPath: "~/.cursor/mcp.json", MCPKey: "mcpServers", Icon: "/icons/cursor.svg", Mono: true},
		{ID: "my-toml", Name: "My TOML", Format: "toml", ConfigPath: tomlPath, MCPKey: "mcp_servers"},
		{ID: "my-yaml", Name: "My YAML", Format: "yaml", ConfigPath: yamlPath, MCPKey: "mcp_servers"},
	}

	// Dry run should leave all files untouched.
	dryRes, err := InstallWithCustom(p, custom, Options{
		AmbBinary: "/usr/local/bin/amb",
		Agents:    []string{"cursor", "my-toml", "my-yaml"},
		DryRun:    true,
	})
	if err != nil {
		t.Fatalf("dry-run InstallWithCustom failed: %v", err)
	}
	if len(dryRes) != 3 {
		t.Fatalf("expected 3 results, got %d", len(dryRes))
	}

	res, err := InstallWithCustom(p, custom, Options{
		AmbBinary: "/usr/local/bin/amb",
		Agents:    []string{"cursor", "my-toml", "my-yaml"},
	})
	if err != nil {
		t.Fatalf("InstallWithCustom failed: %v", err)
	}
	for _, r := range res {
		if r.Action != "installed" || r.BackupPath == "" {
			t.Fatalf("expected installed with backup, got %+v", r)
		}
	}

	jOut, _ := os.ReadFile(jsonPath)
	if !strings.Contains(string(jOut), `"amb"`) || !strings.Contains(string(jOut), `"github"`) || !strings.Contains(string(jOut), `"theme": "dark"`) {
		t.Fatalf("unexpected merged JSON: %s", jOut)
	}
	tOut, _ := os.ReadFile(tomlPath)
	if !strings.Contains(string(tOut), "[mcp_servers.amb]") || !strings.Contains(string(tOut), "[mcp_servers.docs]") || !strings.Contains(string(tOut), "# keep top comment") {
		t.Fatalf("unexpected merged TOML: %s", tOut)
	}
	yOut, _ := os.ReadFile(yamlPath)
	if !strings.Contains(string(yOut), "amb:") || !strings.Contains(string(yOut), "fs:") || !strings.Contains(string(yOut), "# keep yaml comment") {
		t.Fatalf("unexpected merged YAML: %s", yOut)
	}

	// DetectAllWithCustom marks cursor as custom & registered and removes duplicate probe entry.
	statuses := DetectAllWithCustom(p, custom)
	cursorCount := 0
	for _, st := range statuses {
		if st.ID == "cursor" {
			cursorCount++
			if !st.Custom || !st.Installable || !st.Registered {
				t.Fatalf("expected cursor custom/installable/registered, got %+v", st)
			}
		}
	}
	if cursorCount != 1 {
		t.Fatalf("expected 1 deduplicated cursor status, got %d", cursorCount)
	}

	// Uninstall removes only amb while preserving sibling servers.
	if _, err := UninstallWithCustom(p, custom, Options{Agents: []string{"cursor", "my-toml", "my-yaml"}}); err != nil {
		t.Fatalf("UninstallWithCustom failed: %v", err)
	}
	jAfter, _ := os.ReadFile(jsonPath)
	if strings.Contains(string(jAfter), `"amb"`) || !strings.Contains(string(jAfter), `"github"`) {
		t.Fatalf("expected amb removed and github kept in JSON: %s", jAfter)
	}
	tAfter, _ := os.ReadFile(tomlPath)
	if strings.Contains(string(tAfter), "[mcp_servers.amb]") || !strings.Contains(string(tAfter), "[mcp_servers.docs]") {
		t.Fatalf("expected amb removed and docs kept in TOML: %s", tAfter)
	}
	yAfter, _ := os.ReadFile(yamlPath)
	if strings.Contains(string(yAfter), "amb:") || !strings.Contains(string(yAfter), "fs:") {
		t.Fatalf("expected amb removed and fs kept in YAML: %s", yAfter)
	}
}

func TestDiscoverPlatformMCPServersAndSnippet(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	cfgDir := filepath.Join(tmp, "cfg")
	p := platform.NewWithBase(home, cfgDir)

	// Claude config with a token secret & self amb entry.
	claudeCfg, _ := p.ClaudeConfigPath()
	_ = os.MkdirAll(filepath.Dir(claudeCfg), 0o755)
	_ = os.WriteFile(claudeCfg, []byte(`{
  "oauthToken": "do-not-read-this",
  "mcpServers": {
    "amb": {"command": "amb", "args": ["serve"]},
    "github": {"command": "npx", "args": ["-y", "@modelcontextprotocol/server-github"], "env": {"GITHUB_TOKEN": "ghp_secret123", "MODE": "read"}}
  }
}`), 0o600)

	// Cursor HTTP server already present in hub.
	cursorCfg := filepath.Join(home, ".cursor", "mcp.json")
	_ = os.MkdirAll(filepath.Dir(cursorCfg), 0o755)
	_ = os.WriteFile(cursorCfg, []byte(`{
  "mcpServers": {
    "linear": {"url": "https://mcp.linear.app/mcp", "headers": {"Authorization": "Bearer secret-tok"}}
  }
}`), 0o600)

	// Codex TOML server.
	codexCfg, _ := p.CodexConfigPath()
	_ = os.MkdirAll(filepath.Dir(codexCfg), 0o755)
	_ = os.WriteFile(codexCfg, []byte("[mcp_servers.filesystem]\ncommand = \"npx\"\nargs = [\"-y\", \"fs\"]\n"), 0o600)

	cfg := registry.Default()
	cfg.Servers = []registry.ServerConfig{
		{Name: "linear", Enabled: true, Transport: "http", URL: "https://mcp.linear.app/mcp"},
	}

	discovered := DiscoverPlatformMCPServers(p, cfg)
	if len(discovered) != 3 {
		t.Fatalf("expected 3 discovered external servers (github, filesystem, linear), got %d: %+v", len(discovered), discovered)
	}

	byName := map[string]DiscoveredMCPServer{}
	for _, d := range discovered {
		byName[d.Name] = d
	}
	gh, ok := byName["github"]
	if !ok {
		t.Fatalf("expected github in discovered servers")
	}
	if gh.Env["GITHUB_TOKEN"] != "${secret:GITHUB_TOKEN}" || gh.Env["MODE"] != "read" || len(gh.RedactedKeys) != 1 {
		t.Fatalf("expected GITHUB_TOKEN redacted and MODE preserved, got env=%v redacted=%v", gh.Env, gh.RedactedKeys)
	}
	lin, ok := byName["linear"]
	if !ok || !lin.AlreadyInHub || lin.Transport != "http" || lin.Headers["Authorization"] != "${secret:AUTHORIZATION}" {
		t.Fatalf("unexpected linear server discovery: %+v", lin)
	}
	if _, hasAmb := byName["amb"]; hasAmb {
		t.Fatalf("amb itself must never be returned by DiscoverPlatformMCPServers")
	}

	// ParseMCPJSONSnippet handles JSONC wrapper, direct map, and single object.
	parsed, err := ParseMCPJSONSnippet(`{
	  // comment
	  "mcpServers": {
	    "amb": {"command": "amb", "args": ["serve"]},
	    "sqlite": {"command": "uvx", "args": ["mcp-server-sqlite"],},
	  }
	}`)
	if err != nil || len(parsed) != 1 || parsed[0].Name != "sqlite" {
		t.Fatalf("ParseMCPJSONSnippet wrapper failed: parsed=%+v err=%v", parsed, err)
	}
	single, err := ParseMCPJSONSnippet(`{"name":"remote-api","url":"http://127.0.0.1:9000/mcp"}`)
	if err != nil || len(single) != 1 || single[0].Transport != "http" {
		t.Fatalf("ParseMCPJSONSnippet single failed: single=%+v err=%v", single, err)
	}
}

type probeTestAdapter struct {
	platform.Adapter
	bins map[string]string
}

func (p probeTestAdapter) LookPath(bin string) (string, bool) {
	path, ok := p.bins[bin]
	return path, ok
}

func TestQoderBinarySelection(t *testing.T) {
	for _, tc := range []struct {
		bins map[string]string
		want string
	}{
		{map[string]string{"qodercli": "/bin/qodercli"}, "qodercli"},
		{map[string]string{"qodercli": "/bin/qodercli", "qoder": "/bin/qoder"}, "qodercli"},
		{map[string]string{"qoder": "/bin/qoder"}, "qoder"},
	} {
		p := probeTestAdapter{platform.NewWithBase(t.TempDir(), t.TempDir()), tc.bins}
		cfg, ok := ProbeToCustomAgent(p, "qoder")
		if !ok || cfg.Binary != tc.want {
			t.Errorf("adopted binary = %q, want %q", cfg.Binary, tc.want)
		}
		found := false
		for _, st := range DetectAll(p) {
			if st.ID == "qoder" {
				found = st.Detected && st.Binary == tc.want && st.Location == tc.bins[tc.want]
			}
		}
		if !found {
			t.Errorf("expected Qoder detection via %s in %v", tc.want, tc.bins)
		}
	}
}

func TestCLIDiscoveryAndPresets(t *testing.T) {
	bins := map[string]string{"cursor": "/bin/cursor", "cursor-agent": "/bin/cursor-agent", "kiro": "/bin/kiro", "kiro-cli": "/bin/kiro-cli", "cn": "/bin/cn", "qwen": "/bin/qwen", "cline": "/bin/cline", "kilocode": "/bin/kilocode"}
	p := probeTestAdapter{platform.NewWithBase(t.TempDir(), t.TempDir()), bins}
	byID := map[string]AgentStatus{}
	for _, st := range DetectAll(p) {
		if _, dup := byID[st.ID]; dup {
			t.Fatalf("duplicate %s", st.ID)
		}
		byID[st.ID] = st
	}
	for id, cmd := range map[string]string{"cursor": "cursor-agent", "kiro": "kiro-cli", "continue": "cn", "qwen-code": "qwen", "cline": "cline", "kilocode": "kilocode"} {
		st := byID[id]
		if !st.Detected || st.Binary != cmd || st.Location != bins[cmd] {
			t.Errorf("%s: %+v", id, st)
		}
		if id == "continue" && (st.Adoptable || st.Installable) {
			t.Error("detection should not enable registration")
		}
		if st.Adoptable {
			cfg, ok := ProbeToCustomAgent(p, id)
			if !ok || cfg.Binary != cmd {
				t.Errorf("preset %s: %+v", id, cfg)
			}
		}
	}
}
