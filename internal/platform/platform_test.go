package platform

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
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
	gotOpenCode, err := a.OpenCodeConfigPath()
	if err != nil || gotOpenCode != filepath.Join(home, ".config", "opencode", "opencode.json") {
		t.Fatalf("OpenCodeConfigPath() = %q, %v", gotOpenCode, err)
	}
	gotHermes, err := a.HermesConfigPath()
	if err != nil || gotHermes != filepath.Join(home, ".hermes", "config.yaml") {
		t.Fatalf("HermesConfigPath() = %q, %v", gotHermes, err)
	}
	gotOpenCodeRules, err := a.OpenCodeRulesPath()
	if err != nil || gotOpenCodeRules != filepath.Join(home, ".config", "opencode", "AGENTS.md") {
		t.Fatalf("OpenCodeRulesPath() = %q, %v", gotOpenCodeRules, err)
	}
	gotHermesRules, err := a.HermesRulesPath()
	if err != nil || gotHermesRules != filepath.Join(home, ".hermes", "SOUL.md") {
		t.Fatalf("HermesRulesPath() = %q, %v", gotHermesRules, err)
	}
	gotSkills, err := a.SkillsDir()
	if err != nil || gotSkills != filepath.Join(cfg, "data", "skills") {
		t.Fatalf("SkillsDir() = %q, %v", gotSkills, err)
	}
	gotPlugins, err := a.PluginsDir()
	if err != nil || gotPlugins != filepath.Join(cfg, "data", "plugins") {
		t.Fatalf("PluginsDir() = %q, %v", gotPlugins, err)
	}
	gotApprovals, err := a.ApprovalsPath()
	if err != nil || gotApprovals != filepath.Join(cfg, "data", "approvals.json") {
		t.Fatalf("ApprovalsPath() = %q, %v", gotApprovals, err)
	}
	gotProjects, err := a.ProjectsPath()
	if err != nil || gotProjects != filepath.Join(cfg, "data", "projects.json") {
		t.Fatalf("ProjectsPath() = %q, %v", gotProjects, err)
	}
	gotClaudeSkills, err := a.ClaudeSkillsDir()
	if err != nil || gotClaudeSkills != filepath.Join(home, ".claude", "skills") {
		t.Fatalf("ClaudeSkillsDir() = %q, %v", gotClaudeSkills, err)
	}
	gotCodexSkills, err := a.CodexSkillsDir()
	if err != nil || gotCodexSkills != filepath.Join(home, ".codex", "skills") {
		t.Fatalf("CodexSkillsDir() = %q, %v", gotCodexSkills, err)
	}
	gotGeminiSkills, err := a.GeminiSkillsDir()
	if err != nil || gotGeminiSkills != filepath.Join(home, ".gemini", "skills") {
		t.Fatalf("GeminiSkillsDir() = %q, %v", gotGeminiSkills, err)
	}
	gotOpenCodeSkills, err := a.OpenCodeSkillsDir()
	if err != nil || gotOpenCodeSkills != filepath.Join(home, ".config", "opencode", "skills") {
		t.Fatalf("OpenCodeSkillsDir() = %q, %v", gotOpenCodeSkills, err)
	}
	gotHermesSkills, err := a.HermesSkillsDir()
	if err != nil || gotHermesSkills != filepath.Join(home, ".hermes", "skills") {
		t.Fatalf("HermesSkillsDir() = %q, %v", gotHermesSkills, err)
	}
	gotSharedSkills, err := a.SharedSkillsDir()
	if err != nil || gotSharedSkills != filepath.Join(home, ".agents", "skills") {
		t.Fatalf("SharedSkillsDir() = %q, %v", gotSharedSkills, err)
	}

	envDir := filepath.Join(tmp, "env-cfg")
	hermesHome := filepath.Join(tmp, "custom-hermes")
	t.Setenv("AMB_CONFIG_DIR", envDir)
	t.Setenv("HERMES_HOME", hermesHome)
	envAdapter := New()
	if got, err := envAdapter.ConfigDir(); err != nil || got != envDir {
		t.Fatalf("env ConfigDir() = %q, %v; want %q", got, err, envDir)
	}
	if got, err := envAdapter.PluginsDir(); err != nil || got != filepath.Join(envDir, "data", "plugins") {
		t.Fatalf("env PluginsDir() = %q, %v", got, err)
	}
	if got, err := envAdapter.HermesConfigPath(); err != nil || got != filepath.Join(hermesHome, "config.yaml") {
		t.Fatalf("env HermesConfigPath() = %q, %v; want %q", got, err, filepath.Join(hermesHome, "config.yaml"))
	}
	if got, err := envAdapter.HermesRulesPath(); err != nil || got != filepath.Join(hermesHome, "SOUL.md") {
		t.Fatalf("env HermesRulesPath() = %q, %v; want %q", got, err, filepath.Join(hermesHome, "SOUL.md"))
	}
	if got, err := envAdapter.HermesSkillsDir(); err != nil || got != filepath.Join(hermesHome, "skills") {
		t.Fatalf("env HermesSkillsDir() = %q, %v; want %q", got, err, filepath.Join(hermesHome, "skills"))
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
	if rep.OSName == "" {
		t.Fatalf("expected OSName, got %+v", rep)
	}
	if runtime.GOOS == "darwin" && rep.OSVersion == "" {
		t.Fatalf("expected OSVersion on darwin, got %+v", rep)
	}
	if _, ok := rep.Categories["languages"]; !ok {
		t.Fatalf("expected languages category in report")
	}
}

func TestInstalledAgentCommands(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	want := []string{"agy", "codex", "qodercli"}
	for _, cmd := range want {
		if runtime.GOOS == "windows" {
			cmd += ".exe"
		}
		if err := os.WriteFile(filepath.Join(dir, cmd), nil, 0755); err != nil {
			t.Fatal(err)
		}
	}
	rep, err := NewWithBase(t.TempDir(), t.TempDir()).ScanEnvironment()
	if err != nil {
		t.Fatal(err)
	}
	if got := rep.Categories["agents"]; !slices.Equal(got, want) {
		t.Fatalf("agents = %v, want %v", got, want)
	}
}
