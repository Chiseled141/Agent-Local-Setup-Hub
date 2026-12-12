package plugins

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
)

func TestCreateCustomPluginLifecycle(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	cfgDir := filepath.Join(tmp, "cfg")
	p := platform.NewWithBase(home, cfgDir)
	mgr := NewManager(p, nil)

	pl, warnings, err := mgr.CreateCustom(context.Background(), CustomPluginInput{
		ID:            "custom-toolkit",
		Name:          "Custom Toolkit",
		Description:   "Custom MCP server + wrapper + skill",
		ServerName:    "docs_srv",
		ServerCommand: "npx",
		ServerArgs:    []string{"-y", "@example/docs"},
		CommandName:   "repo_status",
		CommandBinary: "git",
		CommandArgs:   []string{"status", "--short"},
		SkillSlug:     "custom-guide",
		SkillContent:  "Use custom-guide before coding.",
		Enable:        true,
	})
	if err != nil {
		t.Fatalf("CreateCustom failed: %v (warnings=%v)", err, warnings)
	}
	if pl.ID != "custom-toolkit" || !pl.Enabled || pl.Source != "custom:custom-toolkit" {
		t.Fatalf("unexpected installed plugin: %+v", pl)
	}

	cfg, err := registry.Load(cfgDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Servers) != 1 || cfg.Servers[0].Name != "docs_srv" || len(cfg.Wrappers.Commands) != 1 {
		t.Fatalf("expected enabled custom server & wrapper in config.yaml, got %+v", cfg)
	}

	// Disable and remove cleanly unwinds custom resources.
	if err := mgr.Remove("custom-toolkit"); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	cfgAfter, err := registry.Load(cfgDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfgAfter.Servers) != 0 || len(cfgAfter.Wrappers.Commands) != 0 {
		t.Fatalf("expected custom server & wrapper unwound after Remove, got %+v", cfgAfter)
	}
}

func TestDiscoverAndImportPlatformPlugins(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	cfgDir := filepath.Join(tmp, "cfg")
	p := platform.NewWithBase(home, cfgDir)
	mgr := NewManager(p, nil)

	// 1. Claude-style plugin bundle with .claude-plugin/plugin.json, .mcp.json, and skills/*/SKILL.md.
	claudePluginDir := filepath.Join(home, ".claude", "plugins", "context7-kit")
	_ = os.MkdirAll(filepath.Join(claudePluginDir, ".claude-plugin"), 0o755)
	_ = os.MkdirAll(filepath.Join(claudePluginDir, "skills", "context7-docs"), 0o755)
	_ = os.WriteFile(filepath.Join(claudePluginDir, ".claude-plugin", "plugin.json"), []byte(`{"name":"Context7 Kit","description":"Up-to-date docs lookup"}`), 0o644)
	_ = os.WriteFile(filepath.Join(claudePluginDir, ".mcp.json"), []byte(`{
  "mcpServers": {
    "amb": {"command": "amb", "args": ["serve"]},
    "context7": {"command": "npx", "args": ["-y", "@upstash/context7-mcp"], "env": {"API_KEY": "secret-val"}}
  }
}`), 0o644)
	_ = os.WriteFile(filepath.Join(claudePluginDir, "skills", "context7-docs", "SKILL.md"), []byte("---\nname: Context7 Docs\n---\n\nAlways query context7 first.\n"), 0o644)

	// 2. Native amb bundle inside Antigravity plugins dir.
	nativeDir := filepath.Join(home, ".gemini", "antigravity", "plugins", "agy-helper")
	_ = os.MkdirAll(nativeDir, 0o755)
	_ = os.WriteFile(filepath.Join(nativeDir, "amb-plugin.yaml"), []byte("version: 1\nid: agy-helper\nname: Antigravity Helper\npermissions:\n  allow:\n    - amb_*\n"), 0o644)

	// 3. Symlinked directory should be ignored during discovery and rejected on import.
	outsideDir := filepath.Join(tmp, "outside-plugin")
	_ = os.MkdirAll(outsideDir, 0o755)
	_ = os.WriteFile(filepath.Join(outsideDir, "amb-plugin.yaml"), []byte("version: 1\nid: sym-plug\npermissions:\n  allow: [amb_search]\n"), 0o644)
	symPlugin := filepath.Join(home, ".cursor", "plugins", "sym-plug")
	_ = os.MkdirAll(filepath.Dir(symPlugin), 0o755)
	_ = os.Symlink(outsideDir, symPlugin)

	found, err := mgr.DiscoverPlatformPlugins()
	if err != nil {
		t.Fatalf("DiscoverPlatformPlugins failed: %v", err)
	}
	if len(found) != 2 {
		t.Fatalf("expected 2 discovered platform plugins (excluding symlink), got %d: %+v", len(found), found)
	}

	installed, _, err := mgr.ImportPlatformPlugin(context.Background(), claudePluginDir, "", true, false)
	if err != nil {
		t.Fatalf("ImportPlatformPlugin failed: %v", err)
	}
	if installed.ID != "context7-kit" || !installed.Enabled {
		t.Fatalf("unexpected imported plugin: %+v", installed)
	}
	if len(installed.Manifest.Servers) != 1 || installed.Manifest.Servers[0].Name != "context7" {
		t.Fatalf("expected 1 sanitized server (excluding amb), got %+v", installed.Manifest.Servers)
	}
	if installed.Manifest.Servers[0].Env["API_KEY"] != "${secret:API_KEY}" {
		t.Fatalf("expected API_KEY redacted, got %v", installed.Manifest.Servers[0].Env)
	}
	if len(installed.Manifest.Skills) != 1 || installed.Manifest.Skills[0].Slug != "context7-docs" {
		t.Fatalf("expected companion skill context7-docs imported, got %+v", installed.Manifest.Skills)
	}

	if _, _, err := mgr.ImportPlatformPlugin(context.Background(), symPlugin, "", true, false); err == nil {
		t.Fatalf("expected symlinked plugin import to fail")
	}
}

func buildTestZipArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for rel, content := range files {
		w, err := zw.Create(rel)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDiscoverAndImportClaudeDesktopAndModernFormats(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	cfgDir := filepath.Join(tmp, "cfg")
	p := platform.NewWithBase(home, cfgDir)
	mgr := NewManager(p, nil)

	// 1. Unpacked Claude Desktop Extension (.mcpb / .dxt manifest.json).
	claudeExtDir := filepath.Join(home, "Library", "Application Support", "Claude", "Claude Extensions", "ant.dir.gh.demo")
	_ = os.MkdirAll(filepath.Join(claudeExtDir, "server"), 0o755)
	_ = os.WriteFile(filepath.Join(claudeExtDir, "server", "index.js"), []byte("console.log('ok');\n"), 0o644)
	_ = os.WriteFile(filepath.Join(claudeExtDir, "manifest.json"), []byte(`{
  "dxt_version": "0.1",
  "name": "ant-dir-demo",
  "display_name": "Claude Desktop Demo",
  "version": "1.4.0",
  "description": "Unpacked Claude Desktop Extension",
  "author": {"name": "Anthropic"},
  "homepage": "https://example.com/demo",
  "license": "MIT",
  "server": {
    "type": "node",
    "entry_point": "server/index.js",
    "mcp_config": {
      "command": "node",
      "args": ["${__dirname}/server/index.js"],
      "env": {
        "API_TOKEN": "${user_config.api_key}",
        "MODE": "${user_config.workspace}"
      }
    }
  }
}`), 0o644)

	// 2. Agent Plugins 1.0 + failure isolation (valid streamable-http + malformed server + skills + ignored vendor namespace).
	agentPlugDir := filepath.Join(home, ".agents", "plugins", "portable-kit")
	_ = os.MkdirAll(filepath.Join(agentPlugDir, "skills", "guide"), 0o755)
	_ = os.MkdirAll(filepath.Join(agentPlugDir, "com.openai"), 0o755)
	_ = os.WriteFile(filepath.Join(agentPlugDir, "plugin.json"), []byte(`{
  "$schema": "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json",
  "name": "Portable Kit",
  "version": "1.0.0",
  "description": "Portable Agent Plugin 1.0",
  "author": "Coalition",
  "keywords": ["portable", "http"]
}`), 0o644)
	_ = os.WriteFile(filepath.Join(agentPlugDir, "mcp.json"), []byte(`{
  "mcpServers": {
    "docs_http": {"type": "streamable-http", "url": "https://docs.example.com/mcp"},
    "broken_http": {"type": "http"}
  }
}`), 0o644)
	_ = os.WriteFile(filepath.Join(agentPlugDir, "skills", "guide", "SKILL.md"), []byte("---\nname: Portable Guide\ndescription: How to use docs_http\n---\n\nAlways call docs_http first.\n"), 0o644)
	_ = os.WriteFile(filepath.Join(agentPlugDir, "com.openai", "extra.json"), []byte(`{"ignored":true}`), 0o644)

	// 3. Codex deep cache plugin with .codex-plugin/plugin.json and ${CODEX_PLUGIN_ROOT}.
	codexDir := filepath.Join(home, ".codex", "plugins", "cache", "openai", "code-helper", "0.2.0")
	_ = os.MkdirAll(filepath.Join(codexDir, ".codex-plugin"), 0o755)
	_ = os.WriteFile(filepath.Join(codexDir, ".codex-plugin", "plugin.json"), []byte(`{
  "version": "0.2.0",
  "interface": {"displayName": "Code Helper", "shortDescription": "Codex helper"}
}`), 0o644)
	_ = os.WriteFile(filepath.Join(codexDir, ".mcp.json"), []byte(`{
  "mcpServers": {
    "codex_srv": {"command": "node", "args": ["${CODEX_PLUGIN_ROOT}/dist/srv.js"]}
  }
}`), 0o644)

	// 4. Claude Code installed_plugins.json + multiple cache versions + ignored marketplaces directory.
	ccV1 := filepath.Join(home, ".claude", "plugins", "cache", "official", "context7", "1.0.0")
	ccV2 := filepath.Join(home, ".claude", "plugins", "cache", "official", "context7", "1.2.0")
	ccMarket := filepath.Join(home, ".claude", "plugins", "marketplaces", "official", "uninstalled-plug")
	for _, d := range []string{ccV1, ccV2, ccMarket} {
		_ = os.MkdirAll(filepath.Join(d, ".claude-plugin"), 0o755)
	}
	_ = os.WriteFile(filepath.Join(ccV1, ".claude-plugin", "plugin.json"), []byte(`{"description":"Old v1"}`), 0o644)
	_ = os.WriteFile(filepath.Join(ccV1, ".mcp.json"), []byte(`{"mcpServers":{"ctx_old":{"command":"npx","args":["old"]}}}`), 0o644)
	_ = os.WriteFile(filepath.Join(ccV2, ".claude-plugin", "plugin.json"), []byte(`{"description":"Pinned v2","version":"1.2.0"}`), 0o644)
	_ = os.WriteFile(filepath.Join(ccV2, ".mcp.json"), []byte(`{"mcpServers":{"ctx_new":{"command":"node","args":["${CLAUDE_PLUGIN_ROOT}/index.js"]}}}`), 0o644)
	_ = os.WriteFile(filepath.Join(ccMarket, ".claude-plugin", "plugin.json"), []byte(`{"name":"Uninstalled Market Plugin"}`), 0o644)
	_ = os.WriteFile(filepath.Join(ccMarket, ".mcp.json"), []byte(`{"mcpServers":{"market_srv":{"command":"echo"}}}`), 0o644)
	_ = os.WriteFile(filepath.Join(home, ".claude", "plugins", "installed_plugins.json"), []byte(`{
  "version": 2,
  "plugins": {
    "context7@official": [{"installPath": "`+filepath.ToSlash(ccV2)+`", "version": "1.2.0"}]
  }
}`), 0o644)

	// 5. Gemini Extension with inline mcpServers and ${extensionPath}.
	geminiExtDir := filepath.Join(home, ".gemini", "extensions", "cloud-run")
	_ = os.MkdirAll(geminiExtDir, 0o755)
	_ = os.WriteFile(filepath.Join(geminiExtDir, "gemini-extension.json"), []byte(`{
  "name": "cloud-run",
  "version": "0.5.0",
  "description": "Cloud Run extension",
  "mcpServers": {
    "cloudrun": {"command": "${extensionPath}/bin/cloudrun-mcp"}
  }
}`), 0o644)

	found, err := mgr.DiscoverPlatformPlugins()
	if err != nil {
		t.Fatalf("DiscoverPlatformPlugins failed: %v", err)
	}

	byPlatID := make(map[string]DiscoveredPlatformPlugin, len(found))
	for _, item := range found {
		byPlatID[item.PlatformID+":"+item.ID] = item
	}

	if _, exists := byPlatID["claude:uninstalled-market-plugin"]; exists {
		t.Fatalf("expected marketplaces/ clone to be skipped, got %+v", found)
	}
	if got, ok := byPlatID["claude-desktop:ant-dir-demo"]; !ok || got.Kind != "claude-desktop-ext" || len(got.Warnings) == 0 {
		t.Fatalf("expected Claude Desktop extension discovered with warnings, got ok=%v item=%+v (all=%+v)", ok, got, found)
	}
	if got, ok := byPlatID["agents:portable-kit"]; !ok || got.Kind != "agent-plugin" || got.ServerCount != 1 || got.SkillCount != 1 || len(got.Warnings) == 0 {
		t.Fatalf("expected Agent Plugin 1.0 discovered cleanly, got ok=%v item=%+v", ok, got)
	}
	if got, ok := byPlatID["codex:code-helper"]; !ok || got.Kind != "codex-plugin" || got.Version != "0.2.0" {
		t.Fatalf("expected Codex cache plugin ID resolved to code-helper, got ok=%v item=%+v", ok, got)
	}
	if got, ok := byPlatID["claude:context7"]; !ok || got.Version != "1.2.0" || got.SourcePath != ccV2 {
		t.Fatalf("expected pinned installed_plugins.json version 1.2.0, got ok=%v item=%+v", ok, got)
	}
	if got, ok := byPlatID["gemini:cloud-run"]; !ok || got.Kind != "gemini-extension" || got.ServerCount != 1 {
		t.Fatalf("expected Gemini extension discovered, got ok=%v item=%+v", ok, got)
	}

	// Import unpacked Claude Desktop Extension and check ${__dirname} expansion & secret redaction.
	cdPl, cdWarns, err := mgr.ImportPlatformPlugin(context.Background(), claudeExtDir, "", true, false)
	if err != nil {
		t.Fatalf("ImportPlatformPlugin(claude-desktop) failed: %v", err)
	}
	if len(cdWarns) < 2 || cdPl.Manifest.Author != "Anthropic" || len(cdPl.Manifest.Servers) != 1 {
		t.Fatalf("unexpected imported Claude Desktop plugin: %+v warns=%v", cdPl, cdWarns)
	}
	if cdPl.Manifest.Servers[0].Args[0] != claudeExtDir+"/server/index.js" {
		t.Fatalf("expected ${__dirname} expanded to extension dir, got %q", cdPl.Manifest.Servers[0].Args[0])
	}
	if cdPl.Manifest.Servers[0].Env["API_TOKEN"] != "${secret:API_TOKEN}" {
		t.Fatalf("expected user_config secret mapped to ${secret:API_TOKEN}, got %v", cdPl.Manifest.Servers[0].Env)
	}
	if err := mgr.Remove(cdPl.ID); err != nil {
		t.Fatalf("Remove claude-desktop plugin failed: %v", err)
	}

	// Import Agent Plugin 1.0 (streamable-http + frontmatter skill + isolated warning).
	agPl, agWarns, err := mgr.ImportPlatformPlugin(context.Background(), agentPlugDir, "", true, false)
	if err != nil {
		t.Fatalf("ImportPlatformPlugin(agent-plugin) failed: %v", err)
	}
	if len(agWarns) == 0 || agPl.Manifest.Servers[0].Transport != "http" || agPl.Manifest.Skills[0].Name != "Portable Guide" {
		t.Fatalf("unexpected imported Agent Plugin 1.0: %+v warns=%v", agPl, agWarns)
	}

	// Import Codex + Claude Code + Gemini plugins and verify root vars expanded.
	codexPl, _, err := mgr.ImportPlatformPlugin(context.Background(), codexDir, "", false, false)
	if err != nil || !strings.HasPrefix(codexPl.Manifest.Servers[0].Args[0], codexDir+"/") {
		t.Fatalf("Codex import failed or root var not expanded: pl=%+v err=%v", codexPl, err)
	}
	ccPl, _, err := mgr.ImportPlatformPlugin(context.Background(), ccV2, "", false, false)
	if err != nil || ccPl.ID != "context7" || !strings.HasPrefix(ccPl.Manifest.Servers[0].Args[0], ccV2+"/") {
		t.Fatalf("Claude Code import failed or root var not expanded: pl=%+v err=%v", ccPl, err)
	}
	gemPl, _, err := mgr.ImportPlatformPlugin(context.Background(), geminiExtDir, "", false, false)
	if err != nil || gemPl.Manifest.Servers[0].Command != geminiExtDir+"/bin/cloudrun-mcp" {
		t.Fatalf("Gemini extension import failed: pl=%+v err=%v", gemPl, err)
	}

	// Import packaged .mcpb zip archive and verify ${__dirname} maps to ${plugin_dir}.
	mcpbPath := filepath.Join(home, "Downloads", "packed-ext.mcpb")
	_ = os.MkdirAll(filepath.Dir(mcpbPath), 0o755)
	_ = os.WriteFile(mcpbPath, buildTestZipArchive(t, map[string]string{
		"manifest.json": `{"dxt_version":"0.1","name":"packed-ext","version":"0.3.0","server":{"type":"node","entry_point":"server/main.js","mcp_config":{"command":"node","args":["${__dirname}/server/main.js"]}}}`,
		"server/main.js": "console.log('packed');\n",
	}), 0o644)

	packedPl, _, err := mgr.ImportPlatformPlugin(context.Background(), mcpbPath, "", true, false)
	if err != nil {
		t.Fatalf("ImportPlatformPlugin(.mcpb) failed: %v", err)
	}
	if packedPl.Manifest.Servers[0].Args[0] != "${plugin_dir}/server/main.js" {
		t.Fatalf("expected ${plugin_dir} in unpacked .mcpb manifest, got %q", packedPl.Manifest.Servers[0].Args[0])
	}
	if cfg, err := registry.Load(cfgDir); err != nil {
		t.Fatal(err)
	} else {
		foundSrv := false
		for _, srv := range cfg.Servers {
			if srv.Name == "packed-ext" && strings.Contains(srv.Args[0], packedPl.InstallDir) {
				foundSrv = true
			}
		}
		if !foundSrv {
			t.Fatalf("expected packed-ext server enabled with expanded InstallDir, got %+v", cfg.Servers)
		}
	}

	// Manager.Install auto-adapts a foreign Agent Plugin 1.0 directory cleanly.
	autoPl, _, err := mgr.Install(context.Background(), agentPlugDir, InstallOptions{Enable: true, Force: true})
	if err != nil || autoPl.ID != "portable-kit" {
		t.Fatalf("Manager.Install auto-adapt Agent Plugin 1.0 failed: pl=%+v err=%v", autoPl, err)
	}
}
