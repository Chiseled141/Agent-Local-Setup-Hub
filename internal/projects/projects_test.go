package projects

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/plugins"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/skills"
)

func TestProjectSaveListCaptureDelete(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	cfgDir := filepath.Join(tmp, "cfg")
	p := platform.NewWithBase(home, cfgDir)
	mgr := NewManager(p, nil)

	// Invalid IDs / plugin / skill rejected.
	if _, err := mgr.Save(Project{ID: "../bad"}); err == nil {
		t.Fatalf("expected invalid project id error")
	}
	if _, err := mgr.Save(Project{ID: "good", Plugins: []string{"../bad"}}); err == nil {
		t.Fatalf("expected invalid plugin id error")
	}
	if _, err := mgr.Save(Project{ID: "good", Skills: []string{"../bad"}}); err == nil {
		t.Fatalf("expected invalid skill slug error")
	}

	// Set up an installed enabled plugin owning a server, plus standalone enabled/disabled servers and a hub skill.
	plugDir := filepath.Join(tmp, "plug-cap")
	if err := os.MkdirAll(plugDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plugDir, "amb-plugin.yaml"), []byte(`
version: 1
id: cap-plug
servers:
  - name: cap-plug-srv
    command: echo
`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := registry.Default()
	cfg.Servers = []registry.ServerConfig{
		{Name: "standalone-on", Enabled: true, Transport: "stdio", Command: "echo"},
		{Name: "standalone-off", Enabled: false, Transport: "stdio", Command: "echo"},
	}
	cfg.Rules.Preferences = "- Default global rule."
	if err := registry.Save(cfgDir, cfg); err != nil {
		t.Fatal(err)
	}
	if _, _, err := plugins.NewManager(p, nil).Install(context.Background(), plugDir, plugins.InstallOptions{Enable: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := skills.Save(p, "cap-skill", "Cap Skill", "Captured", "Skill content"); err != nil {
		t.Fatal(err)
	}

	captured, err := mgr.Capture("my-proj", "My Project", "Snapshot test", "/tmp/work")
	if err != nil {
		t.Fatalf("Capture failed: %v", err)
	}
	if len(captured.Servers) != 1 || captured.Servers[0] != "standalone-on" {
		t.Fatalf("expected only standalone-on captured in Servers, got %+v", captured.Servers)
	}
	if len(captured.Plugins) != 1 || captured.Plugins[0] != "cap-plug" {
		t.Fatalf("expected cap-plug captured in Plugins, got %+v", captured.Plugins)
	}
	if len(captured.Skills) != 1 || captured.Skills[0] != "cap-skill" {
		t.Fatalf("expected cap-skill captured in Skills, got %+v", captured.Skills)
	}
	if captured.Rules != "- Default global rule." {
		t.Fatalf("expected captured rules, got %q", captured.Rules)
	}

	// Save another project and verify List sorting.
	if _, err := mgr.Save(Project{ID: "alpha", Name: "Alpha"}); err != nil {
		t.Fatal(err)
	}
	resp, err := mgr.List()
	if err != nil || len(resp.Projects) != 2 {
		t.Fatalf("List = %+v err=%v", resp, err)
	}
	if resp.Projects[0].ID != "alpha" {
		t.Fatalf("expected alphabetical order when none active, got %+v", resp.Projects)
	}

	if err := mgr.Delete("alpha"); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	resp2, _ := mgr.List()
	if len(resp2.Projects) != 1 || resp2.Projects[0].ID != "my-proj" {
		t.Fatalf("unexpected projects after delete: %+v", resp2.Projects)
	}
}

func TestProjectActivateSwitchAndSync(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	cfgDir := filepath.Join(tmp, "cfg")
	p := platform.NewWithBase(home, cfgDir)

	writeBundle := func(name, yamlBody string) string {
		dir := filepath.Join(tmp, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "amb-plugin.yaml"), []byte(yamlBody), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir
	}

	baseDir := writeBundle("plug-base", `
version: 1
id: plug-base
permissions:
  allow: ["cmd:base_cmd"]
wrappers:
  commands:
    - name: base_cmd
      binary: echo
`)
	childDir := writeBundle("plug-a", `
version: 1
id: plug-a
requires:
  plugins: [plug-base]
permissions:
  allow: ["cmd:a_cmd"]
wrappers:
  commands:
    - name: a_cmd
      binary: echo
`)
	plugBDir := writeBundle("plug-b", `
version: 1
id: plug-b
servers:
  - name: plug-b-mcp
    command: echo
`)

	cfg := registry.Default()
	cfg.Servers = []registry.ServerConfig{
		{Name: "srv-a", Enabled: false, Transport: "stdio", Command: "echo"},
		{Name: "srv-b", Enabled: false, Transport: "stdio", Command: "echo"},
	}
	cfg.Rules = registry.RulesConfig{
		Preferences: "- Global default rule.",
		Targets:     []string{"claude", "codex", "gemini"},
	}
	if err := registry.Save(cfgDir, cfg); err != nil {
		t.Fatal(err)
	}

	plugMgr := plugins.NewManager(p, nil)
	for _, dir := range []string{baseDir, childDir, plugBDir} {
		if _, _, err := plugMgr.Install(context.Background(), dir, plugins.InstallOptions{Enable: false}); err != nil {
			t.Fatalf("install %s: %v", dir, err)
		}
	}
	if _, err := skills.Save(p, "skill-a", "Skill A", "For project A", "Project A skill guide."); err != nil {
		t.Fatal(err)
	}
	if _, err := skills.Save(p, "skill-b", "Skill B", "For project B", "Project B skill guide."); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(p, nil)
	if _, err := mgr.Save(Project{
		ID:      "proj-a",
		Name:    "Project A",
		Servers: []string{"srv-a"},
		// Intentionally list dependent before dependency to prove multi-pass order works!
		Plugins: []string{"plug-a", "plug-base"},
		Skills:  []string{"skill-a"},
		Rules:   "- Use Project A architecture.",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Save(Project{
		ID:      "proj-b",
		Name:    "Project B",
		Servers: []string{"srv-b", "missing-srv"},
		Plugins: []string{"plug-b", "missing-plug"},
		Skills:  []string{"skill-b", "missing-skill"},
		Rules:   "", // empty custom rules should restore Global default rule
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Activate Project A.
	resA, err := mgr.Activate("proj-a", ActivateOptions{SyncRules: true, SyncSkills: true})
	if err != nil {
		t.Fatalf("Activate(proj-a) failed: %v", err)
	}
	if len(resA.EnabledPlugins) != 2 || len(resA.EnabledServers) != 1 {
		t.Fatalf("unexpected resA: %+v", resA)
	}

	active, err := mgr.Active()
	if err != nil || active == nil || active.ID != "proj-a" {
		t.Fatalf("expected active proj-a, got %+v err=%v", active, err)
	}

	cfgA, _ := registry.Load(cfgDir)
	srvStatesA := map[string]bool{}
	for _, s := range cfgA.Servers {
		srvStatesA[s.Name] = s.Enabled
	}
	if !srvStatesA["srv-a"] || srvStatesA["srv-b"] {
		t.Fatalf("expected srv-a=true srv-b=false, got %+v", srvStatesA)
	}
	if cfgA.Rules.Preferences != "- Use Project A architecture." {
		t.Fatalf("expected Project A rules applied, got %q", cfgA.Rules.Preferences)
	}

	claudeRulesPath, _ := p.ClaudeRulesPath()
	claudeRulesBytes, err := os.ReadFile(claudeRulesPath)
	if err != nil || !strings.Contains(string(claudeRulesBytes), "Use Project A architecture") {
		t.Fatalf("expected Claude rules synced, got err=%v body=%q", err, string(claudeRulesBytes))
	}

	claudeSkillsDir, _ := p.ClaudeSkillsDir()
	skillAFile := filepath.Join(claudeSkillsDir, "skill-a", "SKILL.md")
	if info, err := os.Lstat(skillAFile); err != nil || info.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("expected regular non-symlink skill-a copy in Claude skills dir, err=%v", err)
	}

	// 2. Switch to Project B (dependency-safe disable of plug-a + plug-base, enable plug-b + plug-b-mcp, restore default rules).
	resB, err := mgr.Activate("proj-b", ActivateOptions{SyncRules: true, SyncSkills: true})
	if err != nil {
		t.Fatalf("Activate(proj-b) failed: %v", err)
	}
	if len(resB.DisabledPlugins) != 2 || len(resB.EnabledPlugins) != 1 {
		t.Fatalf("expected 2 disabled plugins and 1 enabled plugin, got %+v", resB)
	}
	if len(resB.Warnings) < 3 {
		t.Fatalf("expected warnings for missing server/plugin/skill, got %v", resB.Warnings)
	}

	cfgB, _ := registry.Load(cfgDir)
	srvStatesB := map[string]bool{}
	for _, s := range cfgB.Servers {
		srvStatesB[s.Name] = s.Enabled
	}
	if srvStatesB["srv-a"] || !srvStatesB["srv-b"] || !srvStatesB["plug-b-mcp"] {
		t.Fatalf("expected srv-a=false srv-b=true plug-b-mcp=true, got %+v", srvStatesB)
	}
	if cfgB.Rules.Preferences != "- Global default rule." {
		t.Fatalf("expected default rules restored when Project B has no custom rules, got %q", cfgB.Rules.Preferences)
	}

	// List should put active project (proj-b) first.
	listResp, _ := mgr.List()
	if listResp.ActiveProjectID != "proj-b" || listResp.Projects[0].ID != "proj-b" {
		t.Fatalf("expected proj-b active and sorted first, got %+v", listResp)
	}

	// Deleting active project clears ActiveProjectID without deleting servers or plugins.
	if err := mgr.Delete("proj-b"); err != nil {
		t.Fatal(err)
	}
	activeAfterDel, _ := mgr.Active()
	if activeAfterDel != nil {
		t.Fatalf("expected nil active project after deleting active project, got %+v", activeAfterDel)
	}
}
