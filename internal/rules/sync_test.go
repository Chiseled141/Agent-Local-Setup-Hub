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

	cfg := registry.RulesConfig{
		Preferences: "- Always run go test ./...",
		Targets:     []string{"claude", "codex", "gemini"},
	}

	results, err := Sync(adapter, cfg, false)
	if err != nil {
		t.Fatalf("Sync failed: %v", err)
	}
	if len(results) != 3 {
		t.Fatalf("expected 3 results, got %d", len(results))
	}

	gotBytes, err := os.ReadFile(claudePath)
	if err != nil {
		t.Fatalf("read claude rules: %v", err)
	}
	got := string(gotBytes)
	if !strings.Contains(got, "# My Personal Claude Rules") || !strings.Contains(got, "Always run go test ./...") {
		t.Fatalf("merged content missing expected sections:\n%s", got)
	}

	// Ensure it's a regular file, not a symlink.
	info, err := os.Lstat(claudePath)
	if err != nil || info.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("expected regular file, got symlink or error: %v", err)
	}

	// Remove managed block and confirm personal content remains intact.
	if _, err := Remove(adapter, []string{"claude"}, false); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	afterBytes, _ := os.ReadFile(claudePath)
	after := string(afterBytes)
	if strings.Contains(after, StartMarker) || !strings.Contains(after, "# My Personal Claude Rules") {
		t.Fatalf("unexpected content after Remove:\n%s", after)
	}
}
