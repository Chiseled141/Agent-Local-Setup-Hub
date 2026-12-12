package skills

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
)

func TestValidateSlug(t *testing.T) {
	valid := []string{"amb", "go-test", "my_skill_1", "a"}
	for _, s := range valid {
		if err := ValidateSlug(s); err != nil {
			t.Fatalf("ValidateSlug(%q) unexpected error: %v", s, err)
		}
	}
	invalid := []string{"", ".hidden", "../escape", "a/b", "UPPER", "has space", "-dash", "_under", strings.Repeat("x", 65)}
	for _, s := range invalid {
		if err := ValidateSlug(s); err == nil {
			t.Fatalf("ValidateSlug(%q) expected error", s)
		}
	}
}

func TestSkillsLifecycleCopyOnly(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	cfg := filepath.Join(tmp, "cfg")
	adapter := platform.NewWithBase(home, cfg)

	// Seed built-in amb skill.
	ambInfo, err := SeedBuiltinAmb(adapter)
	if err != nil {
		t.Fatalf("SeedBuiltinAmb failed: %v", err)
	}
	if !ambInfo.InHub || ambInfo.Slug != "amb" || ambInfo.Name != "amb" {
		t.Fatalf("unexpected amb skill: %+v", ambInfo)
	}

	if !strings.Contains(ambInfo.Content, "amb_agent_help") || !strings.Contains(ambInfo.Content, "help_topics") {
		t.Fatal("built-in skill is missing CLI guide instructions")
	}

	// Save a custom skill without explicit frontmatter.
	custom, err := Save(adapter, "review-pr", "PR Reviewer", "Concise review checklist.", "Check tests and edge cases.")
	if err != nil {
		t.Fatalf("Save custom skill failed: %v", err)
	}
	if !custom.InHub || custom.Name != "PR Reviewer" || custom.Description != "Concise review checklist." {
		t.Fatalf("unexpected custom skill: %+v", custom)
	}

	// Add an agent-only skill plus hidden dirs (.trash, .system) and a symlink that must be ignored.
	claudeSkills, _ := adapter.ClaudeSkillsDir()
	_ = os.MkdirAll(filepath.Join(claudeSkills, "agent-native"), 0o755)
	_ = os.WriteFile(filepath.Join(claudeSkills, "agent-native", "SKILL.md"), []byte("---\nname: Agent Native\ndescription: Already in Claude.\n---\nBody\n"), 0o644)
	_ = os.WriteFile(filepath.Join(claudeSkills, "agent-native", "notes.txt"), []byte("extra file\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(claudeSkills, ".trash", "deleted"), 0o755)
	_ = os.WriteFile(filepath.Join(claudeSkills, ".trash", "deleted", "SKILL.md"), []byte("# ignored\n"), 0o644)
	codexSkills, _ := adapter.CodexSkillsDir()
	_ = os.MkdirAll(filepath.Join(codexSkills, ".system", "builtin"), 0o755)
	_ = os.WriteFile(filepath.Join(codexSkills, ".system", "builtin", "SKILL.md"), []byte("# ignored\n"), 0o644)

	linkTarget := filepath.Join(tmp, "outside-skill")
	_ = os.MkdirAll(linkTarget, 0o755)
	_ = os.WriteFile(filepath.Join(linkTarget, "SKILL.md"), []byte("# symlinked\n"), 0o644)
	if err := os.Symlink(linkTarget, filepath.Join(claudeSkills, "sym-ignored")); err != nil {
		t.Logf("symlink creation skipped on platform: %v", err)
	}

	listed, err := List(adapter)
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	if len(listed.Skills) != 3 {
		t.Fatalf("expected 3 listed skills (amb, review-pr, agent-native), got %d: %+v", len(listed.Skills), listed.Skills)
	}

	// Dry-run sync.
	dryRes, err := Sync(adapter, []string{"review-pr"}, []string{"claude", "codex"}, true)
	if err != nil {
		t.Fatalf("Sync dry-run failed: %v", err)
	}
	if len(dryRes) != 2 || dryRes[0].Action != "dry-run" {
		t.Fatalf("unexpected dry-run results: %+v", dryRes)
	}

	// Real copy sync across all 5 targets.
	res, err := Sync(adapter, []string{"review-pr"}, nil, false)
	if err != nil {
		t.Fatalf("Sync failed: %v", err)
	}
	if len(res) != 5 {
		t.Fatalf("expected 5 sync results, got %d", len(res))
	}
	for _, r := range res {
		if r.Action != "created" {
			t.Fatalf("expected created on first sync, got %+v", r)
		}
		info, err := os.Lstat(r.Path)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			t.Fatalf("target dir %s must be a real directory, not symlink: err=%v info=%v", r.Path, err, info)
		}
		finfo, err := os.Lstat(filepath.Join(r.Path, "SKILL.md"))
		if err != nil || finfo.Mode()&os.ModeSymlink != 0 || !finfo.Mode().IsRegular() {
			t.Fatalf("target SKILL.md must be regular file, not symlink: err=%v info=%v", err, finfo)
		}
	}

	// Idempotent second sync -> unchanged.
	res2, err := Sync(adapter, []string{"review-pr"}, nil, false)
	if err != nil {
		t.Fatalf("second Sync failed: %v", err)
	}
	for _, r := range res2 {
		if r.Action != "unchanged" {
			t.Fatalf("expected unchanged on second sync, got %+v", r)
		}
	}

	// Edit hub skill -> updated with backup.
	if _, err := Save(adapter, "review-pr", "PR Reviewer", "Updated description.", "Updated body."); err != nil {
		t.Fatalf("Save update failed: %v", err)
	}
	res3, err := Sync(adapter, []string{"review-pr"}, []string{"claude"}, false)
	if err != nil {
		t.Fatalf("third Sync failed: %v", err)
	}
	if len(res3) != 1 || res3[0].Action != "updated" {
		t.Fatalf("expected updated on claude sync, got %+v", res3)
	}
	bdir, _ := adapter.BackupDir()
	baks, _ := os.ReadDir(bdir)
	if len(baks) == 0 {
		t.Fatalf("expected backup file in %s when updating synced skill", bdir)
	}

	// Import agent-native (multi-file) from Claude into hub.
	imported, err := ImportFromAgent(adapter, "agent-native", "claude")
	if err != nil {
		t.Fatalf("ImportFromAgent failed: %v", err)
	}
	if !imported.InHub || imported.FileCount != 2 {
		t.Fatalf("expected imported skill in hub with 2 files, got %+v", imported)
	}

	// Import an agent-only skill from OpenCode and unsync from Hermes.
	openCodeSkills, _ := adapter.OpenCodeSkillsDir()
	_ = os.MkdirAll(filepath.Join(openCodeSkills, "oc-skill"), 0o755)
	_ = os.WriteFile(filepath.Join(openCodeSkills, "oc-skill", "SKILL.md"), []byte("---\nname: OC Skill\ndescription: From OpenCode.\n---\nBody\n"), 0o644)
	if ocImported, err := ImportFromAgent(adapter, "oc-skill", "opencode"); err != nil || !ocImported.InHub {
		t.Fatalf("ImportFromAgent(opencode) failed: %+v err=%v", ocImported, err)
	}

	// Unsync from codex and hermes -> removed.
	unsyncRes, err := Unsync(adapter, "review-pr", []string{"codex", "hermes"}, false)
	if err != nil {
		t.Fatalf("Unsync failed: %v", err)
	}
	if len(unsyncRes) != 2 || unsyncRes[0].Action != "removed" || unsyncRes[1].Action != "removed" {
		t.Fatalf("expected removed from codex and hermes, got %+v", unsyncRes)
	}
	if _, err := os.Stat(filepath.Join(codexSkills, "review-pr")); !os.IsNotExist(err) {
		t.Fatalf("expected review-pr removed from codex")
	}
	hermesSkills, _ := adapter.HermesSkillsDir()
	if _, err := os.Stat(filepath.Join(hermesSkills, "review-pr")); !os.IsNotExist(err) {
		t.Fatalf("expected review-pr removed from hermes")
	}

	// Delete from hub only leaves synced claude copy untouched.
	if err := Delete(adapter, "review-pr"); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(claudeSkills, "review-pr", "SKILL.md")); err != nil {
		t.Fatalf("expected synced claude copy to remain after hub delete: %v", err)
	}
}

func TestSharedAgentsSkillsDetectionAndImport(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	cfg := filepath.Join(tmp, "cfg")
	adapter := platform.NewWithBase(home, cfg)

	sharedSkills, err := adapter.SharedSkillsDir()
	if err != nil {
		t.Fatalf("SharedSkillsDir failed: %v", err)
	}
	skillDir := filepath.Join(sharedSkills, "aws-serverless")
	if err := os.MkdirAll(filepath.Join(skillDir, "references"), 0o755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: aws-serverless\ndescription: Serverless on AWS.\n---\nBody\n"), 0o644); err != nil {
		t.Fatalf("WriteFile SKILL.md failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "references", "guide.md"), []byte("# Guide\n"), 0o644); err != nil {
		t.Fatalf("WriteFile guide.md failed: %v", err)
	}

	listed, err := List(adapter)
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	if listed.Targets["agents"] != sharedSkills {
		t.Fatalf("Targets[agents] = %q, want %q", listed.Targets["agents"], sharedSkills)
	}
	if len(listed.Skills) != 1 {
		t.Fatalf("expected 1 listed skill, got %d: %+v", len(listed.Skills), listed.Skills)
	}
	sk := listed.Skills[0]
	if sk.Slug != "aws-serverless" || sk.InHub || len(sk.Agents) != 1 || sk.Agents[0] != "agents" {
		t.Fatalf("unexpected listed shared skill: %+v", sk)
	}

	imported, err := ImportFromAgent(adapter, "aws-serverless", "agents")
	if err != nil {
		t.Fatalf("ImportFromAgent(agents) failed: %v", err)
	}
	if !imported.InHub || imported.FileCount != 2 {
		t.Fatalf("expected imported skill in hub with 2 files, got %+v", imported)
	}

	// Explicit sync to "agents" target succeeds.
	explicitRes, err := Sync(adapter, []string{"aws-serverless"}, []string{"agents"}, false)
	if err != nil {
		t.Fatalf("Sync([agents]) failed: %v", err)
	}
	if len(explicitRes) != 1 || explicitRes[0].Agent != "agents" || explicitRes[0].Action != "unchanged" {
		t.Fatalf("unexpected explicit shared sync result: %+v", explicitRes)
	}

	// Default sync (nil targets) continues targeting the 5 canonical agents only.
	defaultRes, err := Sync(adapter, []string{"aws-serverless"}, nil, false)
	if err != nil {
		t.Fatalf("Sync(nil) failed: %v", err)
	}
	if len(defaultRes) != 5 {
		t.Fatalf("expected 5 default sync results, got %d: %+v", len(defaultRes), defaultRes)
	}
}

func TestScanComputerAndImportFromPath(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	cfg := filepath.Join(tmp, "cfg")
	adapter := platform.NewWithBase(home, cfg)

	// 1. Extra harness skill root (~/.cursor/skills).
	cursorSkill := filepath.Join(home, ".cursor", "skills", "cursor-helper")
	if err := os.MkdirAll(cursorSkill, 0o755); err != nil {
		t.Fatalf("MkdirAll cursorSkill: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cursorSkill, "SKILL.md"), []byte("---\nname: Cursor Helper\ndescription: Cursor skill.\n---\nBody\n"), 0o644); err != nil {
		t.Fatalf("WriteFile cursorSkill: %v", err)
	}

	// 2. Deep project repo skill (~/Documents/Github/my-repo/.agents/skills/aws-cdk).
	repoSkill := filepath.Join(home, "Documents", "Github", "my-repo", ".agents", "skills", "aws-cdk")
	if err := os.MkdirAll(filepath.Join(repoSkill, "references"), 0o755); err != nil {
		t.Fatalf("MkdirAll repoSkill: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repoSkill, "SKILL.md"), []byte("---\nname: AWS CDK\ndescription: CDK stacks.\n---\nBody\n"), 0o644); err != nil {
		t.Fatalf("WriteFile repoSkill: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repoSkill, "references", "stack.md"), []byte("# Stack\n"), 0o644); err != nil {
		t.Fatalf("WriteFile stack.md: %v", err)
	}

	// 3. Ignored directories (node_modules, .git) and symlinks.
	ignoredNM := filepath.Join(home, "Documents", "Github", "my-repo", "node_modules", "fake-pkg")
	_ = os.MkdirAll(ignoredNM, 0o755)
	_ = os.WriteFile(filepath.Join(ignoredNM, "SKILL.md"), []byte("# fake\n"), 0o644)

	ignoredGit := filepath.Join(home, "Documents", "Github", "my-repo", ".git", "hooks")
	_ = os.MkdirAll(ignoredGit, 0o755)
	_ = os.WriteFile(filepath.Join(ignoredGit, "SKILL.md"), []byte("# git\n"), 0o644)

	outside := t.TempDir()
	outsideSkill := filepath.Join(outside, "sym-skill")
	_ = os.MkdirAll(outsideSkill, 0o755)
	_ = os.WriteFile(filepath.Join(outsideSkill, "SKILL.md"), []byte("# outside\n"), 0o644)
	_ = os.Symlink(outsideSkill, filepath.Join(home, "Documents", "sym-skill"))

	scanRes, err := ScanComputer(context.Background(), adapter)
	if err != nil {
		t.Fatalf("ScanComputer failed: %v", err)
	}
	if scanRes.ScannedDirs == 0 || scanRes.FoundExtra < 1 {
		t.Fatalf("expected ScannedDirs > 0 and FoundExtra >= 1, got %+v", scanRes)
	}

	bySlug := make(map[string]SkillInfo, len(scanRes.Skills))
	for _, sk := range scanRes.Skills {
		bySlug[sk.Slug] = sk
	}
	if _, ok := bySlug["cursor-helper"]; !ok {
		t.Fatalf("expected cursor-helper in ScanComputer results: %+v", scanRes.Skills)
	}
	if _, ok := bySlug["aws-cdk"]; !ok {
		t.Fatalf("expected aws-cdk in ScanComputer results: %+v", scanRes.Skills)
	}
	for _, forbidden := range []string{"fake-pkg", "hooks", "sym-skill"} {
		if _, ok := bySlug[forbidden]; ok {
			t.Fatalf("expected %q to be skipped during ScanComputer", forbidden)
		}
	}

	imported, err := ImportFromPath(adapter, repoSkill, "aws-cdk")
	if err != nil {
		t.Fatalf("ImportFromPath failed: %v", err)
	}
	if !imported.InHub || imported.FileCount != 2 {
		t.Fatalf("expected imported aws-cdk in hub with 2 files, got %+v", imported)
	}

	if _, err := ImportFromPath(adapter, outsideSkill, "sym-skill"); err == nil {
		t.Fatalf("expected ImportFromPath outside home/config to fail")
	}

	// Test ~/ expansion and passing SKILL.md directly.
	tildeSkillDir := filepath.Join(home, ".cursor", "skills", "tilde-skill")
	_ = os.MkdirAll(tildeSkillDir, 0o755)
	_ = os.WriteFile(filepath.Join(tildeSkillDir, "SKILL.md"), []byte("---\nname: Tilde Skill\n---\n\nWorks via ~.\n"), 0o644)
	tildeImp, err := ImportFromPath(adapter, "~/.cursor/skills/tilde-skill/SKILL.md", "")
	if err != nil {
		t.Fatalf("ImportFromPath ~/SKILL.md failed: %v", err)
	}
	if tildeImp.Slug != "tilde-skill" || !tildeImp.InHub {
		t.Fatalf("unexpected tilde ImportFromPath result: %+v", tildeImp)
	}

	// Test bulk ImportFromPlatform for cursor.
	bulkRes, err := ImportFromPlatform(context.Background(), adapter, "cursor")
	if err != nil {
		t.Fatalf("ImportFromPlatform cursor failed: %v", err)
	}
	if len(bulkRes.Imported) != 1 || bulkRes.Imported[0] != "cursor-helper" {
		t.Fatalf("expected cursor-helper bulk imported and tilde-skill skipped, got %+v", bulkRes)
	}
}

func TestImportSelectedUsesVisibleAgentCopy(t *testing.T) {
	root := t.TempDir()
	a := platform.NewWithBase(filepath.Join(root, "home"), filepath.Join(root, "cfg"))
	claude, _ := a.ClaudeSkillsDir()
	codex, _ := a.CodexSkillsDir()
	for _, dir := range []string{claude, codex} {
		for _, slug := range []string{"shared", "hidden"} {
			path := filepath.Join(dir, slug)
			if err := os.MkdirAll(path, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(path, "SKILL.md"), []byte("# "+slug+"\n"+dir), 0644); err != nil {
				t.Fatal(err)
			}
		}
	}
	res, err := ImportSelected(context.Background(), a, "all", map[string]string{"shared": "codex"})
	if err != nil || len(res.Imported) != 1 || res.Imported[0] != "shared" {
		t.Fatalf("unexpected import %+v %v", res, err)
	}
	skill, err := lookupSkill(a, "shared")
	if err != nil || !skill.InHub || !strings.Contains(skill.Content, codex) {
		t.Fatalf("wrong source %+v %v", skill, err)
	}
}
