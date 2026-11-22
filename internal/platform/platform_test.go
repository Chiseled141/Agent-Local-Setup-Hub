package platform

import (
	"path/filepath"
	"testing"
)

func TestAdapterPaths(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	cfg := filepath.Join(tmp, "cfg")
	a := NewWithBase(home, cfg)

	gotCfg, err := a.ConfigDir()
	if err != nil || gotCfg != cfg {
		t.Fatalf("ConfigDir() = %q, %v; want %q", gotCfg, err, cfg)
	}
	gotClaude, err := a.ClaudeConfigPath()
	if err != nil || gotClaude != filepath.Join(home, ".claude.json") {
		t.Fatalf("ClaudeConfigPath() = %q, %v", gotClaude, err)
	}
	gotCodex, err := a.CodexConfigPath()
	if err != nil || gotCodex != filepath.Join(home, ".codex", "config.toml") {
		t.Fatalf("CodexConfigPath() = %q, %v", gotCodex, err)
	}
	gotGemini, err := a.GeminiConfigPath()
	if err != nil || gotGemini != filepath.Join(home, ".gemini", "settings.json") {
		t.Fatalf("GeminiConfigPath() = %q, %v", gotGemini, err)
	}
}

func TestResolveSecretRefs(t *testing.T) {
	store := NewMemorySecretStore()
	_ = store.Set("API_KEY", "s3cr3t")

	got, err := ResolveSecretRefs("Bearer ${secret:API_KEY}", store)
	if err != nil {
		t.Fatalf("ResolveSecretRefs failed: %v", err)
	}
	if got != "Bearer s3cr3t" {
		t.Fatalf("got %q, want %q", got, "Bearer s3cr3t")
	}

	if _, err := ResolveSecretRefs("${secret:MISSING}", store); err == nil {
		t.Fatalf("expected error for missing secret")
	}
}

func TestScanEnvironment(t *testing.T) {
	a := NewWithBase(t.TempDir(), t.TempDir())
	rep, err := a.ScanEnvironment()
	if err != nil {
		t.Fatalf("ScanEnvironment failed: %v", err)
	}
	if rep.OS == "" || rep.Arch == "" {
		t.Fatalf("expected OS and Arch, got %+v", rep)
	}
	if _, ok := rep.Categories["languages"]; !ok {
		t.Fatalf("expected languages category in report")
	}
}
