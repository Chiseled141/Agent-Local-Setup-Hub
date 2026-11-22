package installer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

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

	// 1. Dry-run must not modify files.
	dryRes, err := Install(p, Options{AmbBinary: "/usr/local/bin/amb", DryRun: true, IncludeAll: true})
	if err != nil {
		t.Fatalf("dry-run Install failed: %v", err)
	}
	if len(dryRes) != 3 {
		t.Fatalf("expected 3 results, got %d", len(dryRes))
	}
	codexRaw, _ := os.ReadFile(codexPath)
	if strings.Contains(string(codexRaw), "[mcp_servers.amb]") {
		t.Fatalf("dry-run modified codex config")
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
}
