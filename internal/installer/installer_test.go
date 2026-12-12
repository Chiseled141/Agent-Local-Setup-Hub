package installer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
)

func TestInstallDryRunBackupMergeAndUninstall(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	cfg := filepath.Join(tmp, "cfg")
	p := platform.NewWithBase(home, cfg)

	// Pre-populate existing agent configs with user data & comments.
	claudePath, _ := p.ClaudeConfigPath()
	_ = os.MkdirAll(filepath.Dir(claudePath), 0o755)
	_ = os.WriteFile(claudePath, []byte(`{"theme":"dark","mcpServers":{"existing":{"command":"foo"}}}`), 0o600)

	codexPath, _ := p.CodexConfigPath()
	_ = os.MkdirAll(filepath.Dir(codexPath), 0o755)
	_ = os.WriteFile(codexPath, []byte("# Keep this user comment\nmodel = \"o3\"\n\n[mcp_servers.other]\ncommand = \"bar\"\n"), 0o600)

	geminiPath, _ := p.GeminiConfigPath()
	_ = os.MkdirAll(filepath.Dir(geminiPath), 0o755)
	_ = os.WriteFile(geminiPath, []byte(`{"selectedAuthType":"oauth","mcpServers":{"docs":{"command":"npx"}}}`), 0o600)

	openCodePath, _ := p.OpenCodeConfigPath()
	_ = os.MkdirAll(filepath.Dir(openCodePath), 0o755)
	_ = os.WriteFile(openCodePath, []byte("{\n  // Keep OpenCode schema URL\n  \"$schema\": \"https://opencode.ai/config.json\",\n  \"mcp\": {\n    \"other\": {\"type\": \"local\", \"command\": [\"echo\"]}\n  }\n}\n"), 0o600)

	hermesPath, _ := p.HermesConfigPath()
	_ = os.MkdirAll(filepath.Dir(hermesPath), 0o755)
	_ = os.WriteFile(hermesPath, []byte("# Keep this Hermes comment\nmodel: nous-hermes\nmcp_servers:\n  other:\n    command: npx\n    args:\n      - -y\n      - other-mcp\n"), 0o600)

	// 1. Dry-run must not modify files.
	dryRes, err := Install(p, Options{AmbBinary: "/usr/local/bin/amb", DryRun: true, IncludeAll: true})
	if err != nil {
		t.Fatalf("dry-run Install failed: %v", err)
	}
	if len(dryRes) != 5 {
		t.Fatalf("expected 5 results, got %d", len(dryRes))
	}
	codexRaw, _ := os.ReadFile(codexPath)
	if strings.Contains(string(codexRaw), "[mcp_servers.amb]") {
		t.Fatalf("dry-run modified codex config")
	}
	openCodeRaw, _ := os.ReadFile(openCodePath)
	if strings.Contains(string(openCodeRaw), `"amb"`) {
		t.Fatalf("dry-run modified opencode config")
	}
	hermesRaw, _ := os.ReadFile(hermesPath)
	if strings.Contains(string(hermesRaw), "amb:") {
		t.Fatalf("dry-run modified hermes config")
	}

	// 2. Real install merges without overwriting and creates backups.
	res, err := Install(p, Options{AmbBinary: "/usr/local/bin/amb", IncludeAll: true})
	if err != nil {
		t.Fatalf("Install failed: %v", err)
	}
	for _, r := range res {
		if r.Action != "installed" {
			t.Fatalf("expected installed for %s, got %+v", r.Agent, r)
		}
		if r.BackupPath == "" {
			t.Fatalf("expected backup path for %s", r.Agent)
		}
	}

	// Verify existing keys & comments were preserved.
	claudeAfter, _ := os.ReadFile(claudePath)
	if !strings.Contains(string(claudeAfter), `"theme": "dark"`) || !strings.Contains(string(claudeAfter), `"existing"`) || !strings.Contains(string(claudeAfter), `"amb"`) {
		t.Fatalf("claude config merge broke existing keys:\n%s", string(claudeAfter))
	}

	codexAfter, _ := os.ReadFile(codexPath)
	if !strings.Contains(string(codexAfter), "# Keep this user comment") || !strings.Contains(string(codexAfter), "[mcp_servers.other]") || !strings.Contains(string(codexAfter), "[mcp_servers.amb]") {
		t.Fatalf("codex config merge broke comments/tables:\n%s", string(codexAfter))
	}

	geminiAfter, _ := os.ReadFile(geminiPath)
	if !strings.Contains(string(geminiAfter), `"selectedAuthType": "oauth"`) || !strings.Contains(string(geminiAfter), `"docs"`) || !strings.Contains(string(geminiAfter), `"amb"`) {
		t.Fatalf("gemini config merge broke existing keys:\n%s", string(geminiAfter))
	}

	openCodeAfter, _ := os.ReadFile(openCodePath)
	var ocMap map[string]any
	if err := json.Unmarshal(openCodeAfter, &ocMap); err != nil {
		t.Fatalf("opencode result invalid JSON: %v\n%s", err, string(openCodeAfter))
	}
	if ocMap["$schema"] != "https://opencode.ai/config.json" {
		t.Fatalf("opencode $schema URL corrupted: %v", ocMap["$schema"])
	}
	ocMCP, _ := ocMap["mcp"].(map[string]any)
	if ocMCP["other"] == nil || ocMCP["amb"] == nil {
		t.Fatalf("opencode mcp missing other or amb: %+v", ocMCP)
	}
	ocAmb, _ := ocMCP["amb"].(map[string]any)
	if ocAmb["type"] != "local" || ocAmb["enabled"] != true {
		t.Fatalf("opencode mcp.amb unexpected payload: %+v", ocAmb)
	}

	hermesAfter, _ := os.ReadFile(hermesPath)
	if !strings.Contains(string(hermesAfter), "# Keep this Hermes comment") {
		t.Fatalf("hermes config merge dropped comment:\n%s", string(hermesAfter))
	}
	var hermesMap map[string]any
	if err := yaml.Unmarshal(hermesAfter, &hermesMap); err != nil {
		t.Fatalf("hermes result invalid YAML: %v\n%s", err, string(hermesAfter))
	}
	if hermesMap["model"] != "nous-hermes" {
		t.Fatalf("hermes model key lost: %+v", hermesMap)
	}
	hServers, _ := hermesMap["mcp_servers"].(map[string]any)
	if hServers["other"] == nil || hServers["amb"] == nil {
		t.Fatalf("hermes mcp_servers missing other or amb: %+v", hServers)
	}

	// 3. Uninstall removes only amb.
	unRes, err := Uninstall(p, Options{IncludeAll: true})
	if err != nil {
		t.Fatalf("Uninstall failed: %v", err)
	}
	for _, r := range unRes {
		if r.Action != "uninstalled" {
			t.Fatalf("expected uninstalled for %s, got %+v", r.Agent, r)
		}
	}

	codexRemoved, _ := os.ReadFile(codexPath)
	if strings.Contains(string(codexRemoved), "[mcp_servers.amb]") || !strings.Contains(string(codexRemoved), "# Keep this user comment") {
		t.Fatalf("codex uninstall unexpected state:\n%s", string(codexRemoved))
	}

	openCodeRemoved, _ := os.ReadFile(openCodePath)
	if strings.Contains(string(openCodeRemoved), `"amb"`) || !strings.Contains(string(openCodeRemoved), `"other"`) || !strings.Contains(string(openCodeRemoved), `"https://opencode.ai/config.json"`) {
		t.Fatalf("opencode uninstall unexpected state:\n%s", string(openCodeRemoved))
	}

	hermesRemoved, _ := os.ReadFile(hermesPath)
	if strings.Contains(string(hermesRemoved), "amb:") || !strings.Contains(string(hermesRemoved), "# Keep this Hermes comment") || !strings.Contains(string(hermesRemoved), "other:") {
		t.Fatalf("hermes uninstall unexpected state:\n%s", string(hermesRemoved))
	}
}

func TestOpenCodeJSONCAndAgentAliases(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	cfg := filepath.Join(tmp, "cfg")
	p := platform.NewWithBase(home, cfg)

	openCodePath, _ := p.OpenCodeConfigPath()
	_ = os.MkdirAll(filepath.Dir(openCodePath), 0o755)
	jsonc := `{
  /* block comment with // inside */
  "$schema": "https://opencode.ai/config.json",
  "instructions": ["AGENTS.md",],
}`
	if err := os.WriteFile(openCodePath, []byte(jsonc), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := Install(p, Options{
		AmbBinary: "/usr/local/bin/amb",
		Agents:    []string{"open-code", "hermesagent"},
	})
	if err != nil {
		t.Fatalf("Install with aliases failed: %v", err)
	}
	if len(res) != 2 {
		t.Fatalf("expected 2 results for aliases, got %d: %+v", len(res), res)
	}

	openCodeAfter, _ := os.ReadFile(openCodePath)
	var ocMap map[string]any
	if err := json.Unmarshal(openCodeAfter, &ocMap); err != nil {
		t.Fatalf("invalid JSON after JSONC merge: %v\n%s", err, string(openCodeAfter))
	}
	if ocMap["$schema"] != "https://opencode.ai/config.json" {
		t.Fatalf("expected $schema preserved, got %v", ocMap["$schema"])
	}

	hermesPath, _ := p.HermesConfigPath()
	hermesAfter, err := os.ReadFile(hermesPath)
	if err != nil {
		t.Fatalf("expected hermes config created: %v", err)
	}
	if !strings.Contains(string(hermesAfter), "mcp_servers:") || !strings.Contains(string(hermesAfter), "amb:") {
		t.Fatalf("unexpected hermes config:\n%s", string(hermesAfter))
	}
}

func TestDetectAll(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	cfg := filepath.Join(tmp, "cfg")
	p := platform.NewWithBase(home, cfg)

	initial := DetectAll(p)
	if len(initial) < 5 {
		t.Fatalf("expected at least 5 agents from DetectAll, got %d", len(initial))
	}
	core := map[string]AgentStatus{}
	for _, a := range initial {
		if a.ID == "hermesagent" {
			t.Fatalf("unexpected duplicate hermesagent probe in DetectAll: %+v", a)
		}
		if a.ID == "claude" || a.ID == "codex" || a.ID == "gemini" || a.ID == "opencode" || a.ID == "hermes" {
			core[a.ID] = a
		}
	}
	if len(core) != 5 {
		t.Fatalf("missing core agents in DetectAll: %+v", core)
	}
	for id, st := range core {
		if !st.Installable {
			t.Fatalf("expected %s to be Installable", id)
		}
	}

	// Installing should mark all 5 core agents as registered,
	// and extra harness directories/configs should be detected.
	if err := os.MkdirAll(filepath.Join(home, ".zcode"), 0o755); err != nil {
		t.Fatalf("mkdir .zcode: %v", err)
	}
	kiloCfg := filepath.Join(home, ".config", "kilo", "kilo.jsonc")
	if err := os.MkdirAll(filepath.Dir(kiloCfg), 0o755); err != nil {
		t.Fatalf("mkdir .config/kilo: %v", err)
	}
	if err := os.WriteFile(kiloCfg, []byte(`{"mcp":{}}`), 0o600); err != nil {
		t.Fatalf("write kilo.jsonc: %v", err)
	}

	if _, err := Install(p, Options{AmbBinary: "/usr/local/bin/amb", IncludeAll: true}); err != nil {
		t.Fatalf("Install failed: %v", err)
	}
	after := DetectAll(p)
	byID := map[string]AgentStatus{}
	for _, a := range after {
		byID[a.ID] = a
	}
	for _, id := range []string{"claude", "codex", "gemini", "opencode", "hermes"} {
		st, ok := byID[id]
		if !ok || !st.Registered || st.Status != "registered" {
			t.Fatalf("expected %s to be registered after Install, got %+v", id, st)
		}
	}
	for _, id := range []string{"zcode", "kilocode"} {
		st, ok := byID[id]
		if !ok || !st.Detected || st.Status != "detected" {
			t.Fatalf("expected %s to be detected, got %+v", id, st)
		}
	}
}

func TestRegistrationUsesMCPSection(t *testing.T) {
	for _, tc := range []struct {
		name, format, key, content string
		want                       bool
	}{
		{"substring", "json", "mcpServers", `{"mcpServers":{"lambda":{"command":"amb"}},"theme":"amber"}`, false},
		{"unrelated", "json", "mcpServers", `{"other":{"amb":{"command":"x"}}}`, false},
		{"invalid", "json", "mcpServers", `{"mcpServers":{"amb":{}}}`, false},
		{"jsonc", "json", "mcp", `{/*local*/"mcp":{"amb":{"command":["/bin/amb","serve"]},}}`, true},
		{"toml comment", "toml", "mcp_servers", `# [mcp_servers.amb]`, false},
		{"custom toml", "toml", "my.servers", "[my.servers.amb]\ncommand='amb'\nargs=['serve']", true},
		{"custom json", "json", "my.servers", `{"my.servers":{"amb":{"command":"amb","args":["serve"]}}}`, true},
		{"yaml", "yaml", "mcp_servers", "mcp_servers:\n  amb:\n    command: amb\n    args: [serve]\n", true},
		{"yaml comment", "yaml", "mcp_servers", "mcp_servers: {} # amb", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config")
			if err := os.WriteFile(path, []byte(tc.content), 0600); err != nil {
				t.Fatal(err)
			}
			if got := hasRegistration(path, tc.format, tc.key); got != tc.want {
				t.Fatalf("registered = %t, want %t", got, tc.want)
			}
		})
	}
}
