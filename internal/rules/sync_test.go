package rules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
)

func TestSyncPreservesUserContentAndNoSymlinks(t *testing.T) {
	tmp := t.TempDir()
	adapter := platform.NewWithBase(filepath.Join(tmp, "home"), filepath.Join(tmp, "cfg"))

	claudePath, _ := adapter.ClaudeRulesPath()
	_ = os.MkdirAll(filepath.Dir(claudePath), 0o755)
	_ = os.WriteFile(claudePath, []byte("# My Personal Claude Rules\nKeep diffs small.\n"), 0o644)

	openCodePath, _ := adapter.OpenCodeRulesPath()
	_ = os.MkdirAll(filepath.Dir(openCodePath), 0o755)
	_ = os.WriteFile(openCodePath, []byte("# OpenCode Project Rules\n"), 0o644)

	hermesPath, _ := adapter.HermesRulesPath()
	_ = os.MkdirAll(filepath.Dir(hermesPath), 0o755)
	_ = os.WriteFile(hermesPath, []byte("# Hermes Persona\nBe helpful.\n"), 0o644)

	cfg := registry.RulesConfig{
		Preferences: "- Always run go test ./...",
		Targets:     []string{"claude", "codex", "gemini", "opencode", "hermes"},
	}

	results, err := Sync(adapter, cfg, false)
	if err != nil {
		t.Fatalf("Sync failed: %v", err)
	}
	if len(results) != 5 {
		t.Fatalf("expected 5 results, got %d", len(results))
	}

	for _, checkPath := range []string{claudePath, openCodePath, hermesPath} {
		gotBytes, err := os.ReadFile(checkPath)
		if err != nil {
			t.Fatalf("read rules %s: %v", checkPath, err)
		}
		got := string(gotBytes)
		if !strings.Contains(got, "Always run go test ./...") {
			t.Fatalf("merged content missing expected block in %s:\n%s", checkPath, got)
		}
		info, err := os.Lstat(checkPath)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			t.Fatalf("expected regular file for %s, got symlink or error: %v", checkPath, err)
		}
	}
	if b, _ := os.ReadFile(claudePath); !strings.Contains(string(b), "# My Personal Claude Rules") {
		t.Fatalf("claude personal content missing:\n%s", string(b))
	}
	if b, _ := os.ReadFile(hermesPath); !strings.Contains(string(b), "# Hermes Persona") {
		t.Fatalf("hermes personal content missing:\n%s", string(b))
	}

	// Remove managed block using canonical names and aliases, confirming personal content remains intact.
	if _, err := Remove(adapter, []string{"claude", "open-code", "hermes-agent"}, false); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	for _, checkPath := range []string{claudePath, openCodePath, hermesPath} {
		afterBytes, _ := os.ReadFile(checkPath)
		after := string(afterBytes)
		if strings.Contains(after, StartMarker) {
			t.Fatalf("managed block still present in %s:\n%s", checkPath, after)
		}
	}
	if b, _ := os.ReadFile(claudePath); !strings.Contains(string(b), "# My Personal Claude Rules") {
		t.Fatalf("unexpected content after Remove in claude:\n%s", string(b))
	}
	if b, _ := os.ReadFile(hermesPath); !strings.Contains(string(b), "# Hermes Persona") {
		t.Fatalf("unexpected content after Remove in hermes:\n%s", string(b))
	}
}
