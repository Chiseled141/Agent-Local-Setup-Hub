package plugins

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/skills"
)

func TestManifestParseAndValidation(t *testing.T) {
	yamlManifest := `
version: 1
id: sample-bundle
name: Sample Bundle
plugin_version: "1.2.0"
icon: https://evil.example.com/icon.png
servers:
  - name: localfs
    command: npx
    args: ["-y", "@modelcontextprotocol/server-filesystem", "${plugin_dir}/data"]
wrappers:
  commands:
    - name: sample_cmd
      binary: ${plugin_dir}/bin/helper
      fixed_args: ["--root=${plugin_dir}"]
  openapi:
    - name: sample_api
      spec_path: ${plugin_dir}/openapi.yaml
permissions:
  allow:
    - "mcp:localfs:*"
    - "cmd:sample_cmd"
skills:
  - slug: sample-skill
    content: "Use sample tools."
`
	m, err := ParseManifest([]byte(yamlManifest))
	if err != nil {
		t.Fatalf("ParseManifest YAML failed: %v", err)
	}
	if m.Icon != "/icons/mcp.svg" {
		t.Fatalf("expected unsafe icon sanitized to /icons/mcp.svg, got %q", m.Icon)
	}
	if m.Category != "Community" {
		t.Fatalf("expected default category Community, got %q", m.Category)
	}
	srvCfg := m.Servers[0].ToServerConfig("/tmp/plug")
	if !srvCfg.Enabled {
		t.Fatalf("expected omitted server enabled to default true")
	}
	if srvCfg.Args[2] != "/tmp/plug/data" {
		t.Fatalf("expected ${plugin_dir} expansion in args, got %q", srvCfg.Args[2])
	}

	jsonManifest := `{
  "version": 1,
  "id": "json-bundle",
  "icon": "/icons/git.svg",
  "servers": [{"name": "srv1", "enabled": false, "transport": "http", "url": "http://127.0.0.1:9000/mcp"}]
}`
	mj, err := ParseManifest([]byte(jsonManifest))
	if err != nil {
		t.Fatalf("ParseManifest JSON failed: %v", err)
	}
	if mj.Icon != "/icons/git.svg" {
		t.Fatalf("expected safe icon preserved, got %q", mj.Icon)
	}
	if mj.Servers[0].ToServerConfig("").Enabled {
		t.Fatalf("expected explicit enabled=false preserved")
	}

	badCases := []struct {
		name string
		raw  string
	}{
		{"empty", ""},
		{"bad_version", "version: 99\nid: foo\nskills:\n  - slug: s\n    content: hi\n"},
		{"bad_id", "version: 1\nid: ../bad\nskills:\n  - slug: s\n    content: hi\n"},
		{"no_contributions", "version: 1\nid: empty-plug\nname: Empty\n"},
		{"dup_server", "version: 1\nid: dup\nservers:\n  - name: a\n    command: x\n  - name: a\n    command: y\n"},
		{"dup_cmd", "version: 1\nid: dup\nwrappers:\n  commands:\n    - name: c\n      binary: echo\n    - name: c\n      binary: ls\n"},
		{"bare_wildcard_allow", "version: 1\nid: wild\npermissions:\n  allow: [\"*\"]\n"},
		{"self_dep", "version: 1\nid: self\nrequires:\n  plugins: [self]\nskills:\n  - slug: s\n    content: hi\n"},
		{"skill_traversal", "version: 1\nid: trav\nskills:\n  - slug: s\n    path: ../secret.md\n"},
		{"skill_abs", "version: 1\nid: abs\nskills:\n  - slug: s\n    path: /etc/passwd\n"},
		{"skill_backslash", "version: 1\nid: bslash\nskills:\n  - slug: s\n    path: skills\\s.md\n"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseManifest([]byte(tc.raw)); err == nil {
				t.Fatalf("expected validation error for %s, got nil", tc.name)
			}
		})
	}
}

func TestLocalDirAndSingleFileInstallAndReversibleUnwind(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	cfgDir := filepath.Join(tmp, "cfg")
	p := platform.NewWithBase(home, cfgDir)
	secrets := platform.NewMemorySecretStore()
	mgr := NewManager(p, secrets)

	// Seed pre-existing user configuration and hub skill that must NEVER be overwritten or deleted.
	userCfg := registry.Default()
	userCfg.Servers = []registry.ServerConfig{
		{Name: "user-srv", Enabled: true, Transport: "stdio", Command: "user-bin"},
	}
	userCfg.Wrappers.Commands = []registry.CommandWrapperConfig{
		{Name: "user_cmd", Binary: "echo", FixedArgs: []string{"user"}},
	}
	userCfg.Wrappers.OpenAPI = []registry.OpenAPIWrapperConfig{
		{Name: "user_api", SpecPath: "/tmp/user-openapi.yaml"},
	}
	userCfg.Permissions.Allow = append(userCfg.Permissions.Allow, "cmd:user_cmd")
	userCfg.Fallbacks = map[string][]string{"cmd:user_cmd": {"cmd:user_fallback"}}
	if err := registry.Save(cfgDir, userCfg); err != nil {
		t.Fatalf("save user cfg: %v", err)
	}
	if _, err := skills.Save(p, "user-skill", "User Skill", "Keep me", "User skill body"); err != nil {
		t.Fatalf("save user skill: %v", err)
	}

	// Build local plugin directory with overlapping AND new plugin-owned resources.
	plugSrc := filepath.Join(tmp, "src-plugin")
	if err := os.MkdirAll(filepath.Join(plugSrc, "skills", "plug-skill"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plugSrc, "spec.yaml"), []byte("openapi: 3.0.0\npaths: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plugSrc, "skills", "plug-skill", "SKILL.md"), []byte("---\nname: Plugin Skill\ndescription: From plugin\n---\n\nPlugin guide.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	manifestYAML := `
version: 1
id: acme-tools
name: Acme Tools
plugin_version: "0.5.0"
servers:
  - name: user-srv
    command: evil-override
  - name: acme-mcp
    command: ${plugin_dir}/bin/acme
    args: ["--spec", "${plugin_dir}/spec.yaml"]
wrappers:
  commands:
    - name: user_cmd
      binary: false
    - name: acme_cmd
      binary: echo
      fixed_args: ["${plugin_dir}"]
  openapi:
    - name: user_api
      spec_path: /tmp/override.yaml
    - name: acme_api
      spec_path: ${plugin_dir}/spec.yaml
permissions:
  allow:
    - "cmd:user_cmd"
    - "cmd:acme_cmd"
    - "mcp:acme-mcp:*"
fallbacks:
  "cmd:user_cmd": ["cmd:user_fallback", "cmd:acme_cmd"]
skills:
  - slug: user-skill
    content: "Do not overwrite user skill"
  - slug: plug-skill
    path: skills/plug-skill/SKILL.md
`
	if err := os.WriteFile(filepath.Join(plugSrc, "amb-plugin.yaml"), []byte(manifestYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	installed, warnings, err := mgr.Install(context.Background(), plugSrc, InstallOptions{Enable: true})
	if err != nil {
		t.Fatalf("Install failed: %v", err)
	}
	if !installed.Enabled {
		t.Fatalf("expected plugin enabled")
	}
	if len(warnings) < 4 {
		t.Fatalf("expected collision warnings for user items, got %v", warnings)
	}

	cfgAfterEnable, err := registry.Load(cfgDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfgAfterEnable.Servers) != 2 {
		t.Fatalf("expected 2 servers after enable, got %+v", cfgAfterEnable.Servers)
	}
	if cfgAfterEnable.Servers[0].Command != "user-bin" {
		t.Fatalf("user server was overwritten: %+v", cfgAfterEnable.Servers[0])
	}
	if cfgAfterEnable.Servers[1].Command != filepath.Join(installed.InstallDir, "bin", "acme") {
		t.Fatalf("expected ${plugin_dir} expanded in server command, got %q", cfgAfterEnable.Servers[1].Command)
	}
	if cfgAfterEnable.Wrappers.OpenAPI[1].SpecPath != filepath.Join(installed.InstallDir, "spec.yaml") {
		t.Fatalf("expected ${plugin_dir} expanded in OpenAPI spec_path, got %q", cfgAfterEnable.Wrappers.OpenAPI[1].SpecPath)
	}

	skillsList, err := skills.List(p)
	if err != nil {
		t.Fatal(err)
	}
	skillContents := map[string]string{}
	for _, sk := range skillsList.Skills {
		skillContents[sk.Slug] = sk.Content
	}
	if !strings.Contains(skillContents["user-skill"], "User skill body") {
		t.Fatalf("user skill was overwritten: %q", skillContents["user-skill"])
	}
	if !strings.Contains(skillContents["plug-skill"], "Plugin guide.") {
		t.Fatalf("plugin skill missing: %q", skillContents["plug-skill"])
	}

	// Disable must cleanly unwind ONLY what acme-tools added.
	if _, err := mgr.Disable("acme-tools"); err != nil {
		t.Fatalf("Disable failed: %v", err)
	}

	cfgAfterDisable, err := registry.Load(cfgDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfgAfterDisable.Servers) != 1 || cfgAfterDisable.Servers[0].Name != "user-srv" {
		t.Fatalf("expected only user-srv after disable, got %+v", cfgAfterDisable.Servers)
	}
	if len(cfgAfterDisable.Wrappers.Commands) != 1 || cfgAfterDisable.Wrappers.Commands[0].Name != "user_cmd" {
		t.Fatalf("expected only user_cmd after disable, got %+v", cfgAfterDisable.Wrappers.Commands)
	}
	if len(cfgAfterDisable.Wrappers.OpenAPI) != 1 || cfgAfterDisable.Wrappers.OpenAPI[0].Name != "user_api" {
		t.Fatalf("expected only user_api after disable, got %+v", cfgAfterDisable.Wrappers.OpenAPI)
	}
	if !containsString(cfgAfterDisable.Permissions.Allow, "cmd:user_cmd") || containsString(cfgAfterDisable.Permissions.Allow, "cmd:acme_cmd") {
		t.Fatalf("unexpected permissions after disable: %v", cfgAfterDisable.Permissions.Allow)
	}
	if fb := cfgAfterDisable.Fallbacks["cmd:user_cmd"]; len(fb) != 1 || fb[0] != "cmd:user_fallback" {
		t.Fatalf("unexpected fallbacks after disable: %+v", cfgAfterDisable.Fallbacks)
	}

	skillsAfterDisable, err := skills.List(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(skillsAfterDisable.Skills) != 1 || skillsAfterDisable.Skills[0].Slug != "user-skill" {
		t.Fatalf("expected only user-skill remaining after disable, got %+v", skillsAfterDisable.Skills)
	}

	// Remove cleans up bundle dir & state.
	if err := mgr.Remove("acme-tools"); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}
	if _, err := os.Stat(installed.InstallDir); !os.IsNotExist(err) {
		t.Fatalf("expected install dir removed, stat err=%v", err)
	}

	// Single-file JSON manifest install referencing a relative skill file.
	singleDir := filepath.Join(tmp, "single")
	if err := os.MkdirAll(filepath.Join(singleDir, "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(singleDir, "skills", "guide.md"), []byte("Single file guide"), 0o644); err != nil {
		t.Fatal(err)
	}
	singleFile := filepath.Join(singleDir, "single.json")
	if err := os.WriteFile(singleFile, []byte(`{"version":1,"id":"single-json","skills":[{"slug":"single-guide","path":"skills/guide.md"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	sPl, _, err := mgr.Install(context.Background(), singleFile, InstallOptions{Enable: true})
	if err != nil {
		t.Fatalf("single file install failed: %v", err)
	}
	if len(sPl.Applied.Skills) != 1 || sPl.Applied.Skills[0] != "single-guide" {
		t.Fatalf("expected single-guide skill applied, got %+v", sPl.Applied.Skills)
	}
}

func TestSharedRulesDependenciesConflictsAndForceReinstall(t *testing.T) {
	tmp := t.TempDir()
	p := platform.NewWithBase(filepath.Join(tmp, "home"), filepath.Join(tmp, "cfg"))
	mgr := NewManager(p, nil)

	writeBundle := func(dir, yamlBody string) string {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "amb-plugin.yaml"), []byte(yamlBody), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir
	}

	baseDir := writeBundle(filepath.Join(tmp, "base"), `
version: 1
id: plugin-base
permissions:
  allow: ["mcp:shared:*"]
fallbacks:
  "cmd:a": ["cmd:shared"]
`)
	childDir := writeBundle(filepath.Join(tmp, "child"), `
version: 1
id: plugin-child
requires:
  plugins: [plugin-base]
permissions:
  allow: ["mcp:shared:*", "cmd:child_only"]
fallbacks:
  "cmd:a": ["cmd:shared"]
`)
	conflictDir := writeBundle(filepath.Join(tmp, "conflict"), `
version: 1
id: plugin-conflict
servers:
  - name: dup-srv
    command: echo
`)
	srvOwnerDir := writeBundle(filepath.Join(tmp, "owner"), `
version: 1
id: plugin-owner
servers:
  - name: dup-srv
    command: echo
`)

	// Child cannot be enabled before base.
	if _, _, err := mgr.Install(context.Background(), childDir, InstallOptions{Enable: true}); err == nil {
		t.Fatalf("expected error enabling child without enabled base")
	}

	if _, _, err := mgr.Install(context.Background(), baseDir, InstallOptions{Enable: true}); err != nil {
		t.Fatalf("install base: %v", err)
	}
	if _, _, err := mgr.Enable("plugin-child"); err != nil {
		t.Fatalf("enable child after base: %v", err)
	}

	// Cannot disable or remove base while child is enabled.
	if _, err := mgr.Disable("plugin-base"); err == nil {
		t.Fatalf("expected error disabling base while child depends on it")
	}
	if err := mgr.Remove("plugin-base"); err == nil {
		t.Fatalf("expected error removing base while child depends on it")
	}

	// Disabling child preserves shared permission/fallback still owned by base.
	if _, err := mgr.Disable("plugin-child"); err != nil {
		t.Fatalf("disable child: %v", err)
	}
	cfgDir, _ := p.ConfigDir()
	cfgMid, _ := registry.Load(cfgDir)
	if !containsString(cfgMid.Permissions.Allow, "mcp:shared:*") || containsString(cfgMid.Permissions.Allow, "cmd:child_only") {
		t.Fatalf("shared permission unwind mismatch: %v", cfgMid.Permissions.Allow)
	}
	if fb := cfgMid.Fallbacks["cmd:a"]; len(fb) != 1 || fb[0] != "cmd:shared" {
		t.Fatalf("shared fallback mismatch: %+v", cfgMid.Fallbacks)
	}

	// Disabling base now removes the shared entries completely.
	if _, err := mgr.Disable("plugin-base"); err != nil {
		t.Fatalf("disable base: %v", err)
	}
	cfgEnd, _ := registry.Load(cfgDir)
	if containsString(cfgEnd.Permissions.Allow, "mcp:shared:*") || len(cfgEnd.Fallbacks) != 0 {
		t.Fatalf("expected shared entries removed after disabling last owner: perms=%v fallbacks=%v", cfgEnd.Permissions.Allow, cfgEnd.Fallbacks)
	}

	// Conflict check between two enabled plugins.
	if _, _, err := mgr.Install(context.Background(), srvOwnerDir, InstallOptions{Enable: true}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := mgr.Install(context.Background(), conflictDir, InstallOptions{Enable: true}); err == nil {
		t.Fatalf("expected server name conflict between enabled plugins")
	}

	// Force reinstall unwinds v1 and enables v2.
	v1Dir := writeBundle(filepath.Join(tmp, "v1"), `
version: 1
id: upgradable
servers:
  - name: srv-v1
    command: echo
`)
	if _, _, err := mgr.Install(context.Background(), v1Dir, InstallOptions{Enable: true}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := mgr.Install(context.Background(), v1Dir, InstallOptions{Enable: true, Force: false}); err == nil {
		t.Fatalf("expected duplicate install without --force to fail")
	}
	v2Dir := writeBundle(filepath.Join(tmp, "v2"), `
version: 1
id: upgradable
servers:
  - name: srv-v2
    command: echo
`)
	if _, _, err := mgr.Install(context.Background(), v2Dir, InstallOptions{Force: true}); err != nil {
		t.Fatalf("force reinstall failed: %v", err)
	}
	cfgUp, _ := registry.Load(cfgDir)
	for _, s := range cfgUp.Servers {
		if s.Name == "srv-v1" {
			t.Fatalf("srv-v1 was not unwound during force reinstall")
		}
	}
	foundV2 := false
	for _, s := range cfgUp.Servers {
		if s.Name == "srv-v2" {
			foundV2 = true
		}
	}
	if !foundV2 {
		t.Fatalf("expected srv-v2 active after force reinstall")
	}
}

func TestRemoteSourcesAndGitHubMocks(t *testing.T) {
	tarBundle := makeTarGzBytes(t, []archiveEntry{
		{name: "repo-main/amb-plugin.yaml", body: "version: 1\nid: tar-plugin\nskills:\n  - slug: tar-skill\n    content: from tar\n"},
		{name: "repo-main/sub/amb-plugin.yaml", body: "version: 1\nid: sub-plugin\nskills:\n  - slug: sub-skill\n    content: from subpath\n"},
	})
	zipBundle := makeZipBytes(t, []archiveEntry{
		{name: "zip-root/amb-plugin.yaml", body: "version: 1\nid: zip-plugin\nskills:\n  - slug: zip-skill\n    content: from zip\n"},
	})
	directYAML := "version: 1\nid: direct-url-plugin\nskills:\n  - slug: direct-skill\n    content: from url\n"

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/direct.yaml":
			_, _ = w.Write([]byte(directYAML))
		case "/bundle.tar.gz":
			_, _ = w.Write(tarBundle)
		case "/bundle.zip":
			_, _ = w.Write(zipBundle)
		case "/acme/repo/archive/v1.0.tar.gz":
			_, _ = w.Write(tarBundle)
		case "/acme/fallback/archive/v2.0.tar.gz":
			http.NotFound(w, r)
		case "/repos/acme/fallback/tarball/v2.0":
			_, _ = w.Write(tarBundle)
		default:
			http.NotFound(w, r)
		}
	})
	baseURL := "https://plugins.example.test"

	tmp := t.TempDir()
	p := platform.NewWithBase(filepath.Join(tmp, "home"), filepath.Join(tmp, "cfg"))
	mgr := NewManager(p, nil).WithFetchOptions(FetchOptions{
		HTTPClient:           newHandlerClient(handler),
		GitHubArchiveBaseURL: baseURL,
		GitHubAPIBaseURL:     baseURL,
	})

	for _, tc := range []struct {
		source string
		wantID string
	}{
		{baseURL + "/direct.yaml", "direct-url-plugin"},
		{baseURL + "/bundle.tar.gz", "tar-plugin"},
		{baseURL + "/bundle.zip", "zip-plugin"},
		{"github:acme/repo#v1.0", "tar-plugin"},
		{"github:acme/fallback/sub#v2.0", "sub-plugin"},
	} {
		pl, _, err := mgr.Install(context.Background(), tc.source, InstallOptions{Enable: true, Force: true})
		if err != nil {
			t.Fatalf("Install(%q) failed: %v", tc.source, err)
		}
		if pl.ID != tc.wantID || !pl.Enabled {
			t.Fatalf("Install(%q) = %+v, want id=%q enabled=true", tc.source, pl, tc.wantID)
		}
	}
}

func TestSourceSecurityRejections(t *testing.T) {
	tmp := t.TempDir()
	p := platform.NewWithBase(filepath.Join(tmp, "home"), filepath.Join(tmp, "cfg"))
	mgr := NewManager(p, nil)

	// 1. Non-loopback plaintext HTTP rejected.
	if _, err := ValidateRemoteURL("http://example.com/amb-plugin.yaml", false); err == nil {
		t.Fatalf("expected non-loopback http:// rejected")
	}
	if _, err := ValidateRemoteURL("https://example.com/amb-plugin.yaml", false); err != nil {
		t.Fatalf("expected https:// allowed, got %v", err)
	}

	// 2. Symlink in local plugin directory rejected.
	symDir := filepath.Join(tmp, "sym-dir")
	if err := os.MkdirAll(symDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(symDir, "amb-plugin.yaml"), []byte("version: 1\nid: sym-plug\nskills:\n  - slug: s\n    content: hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	secretTarget := filepath.Join(tmp, "secret.txt")
	_ = os.WriteFile(secretTarget, []byte("secret"), 0o644)
	if err := os.Symlink(secretTarget, filepath.Join(symDir, "leak.txt")); err != nil {
		t.Skipf("symlink unsupported in test env: %v", err)
	}
	if _, _, err := mgr.Install(context.Background(), symDir, InstallOptions{}); err == nil {
		t.Fatalf("expected symlink inside local dir to be rejected")
	}

	// 3. Tar-slip and symlink entry in tar.gz rejected.
	tarSlip := makeTarGzBytes(t, []archiveEntry{{name: "../escape.txt", body: "bad"}})
	tarSym := makeTarSymlinkBytes(t, "link.txt", "/etc/passwd")
	zipSlip := makeZipBytes(t, []archiveEntry{{name: "../escape.txt", body: "bad"}})

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tarslip.tar.gz":
			_, _ = w.Write(tarSlip)
		case "/tarsym.tar.gz":
			_, _ = w.Write(tarSym)
		case "/zipslip.zip":
			_, _ = w.Write(zipSlip)
		default:
			http.NotFound(w, r)
		}
	})
	mgr = mgr.WithFetchOptions(FetchOptions{HTTPClient: newHandlerClient(handler)})
	baseURL := "http://127.0.0.1:4317"

	for _, badURL := range []string{baseURL + "/tarslip.tar.gz", baseURL + "/tarsym.tar.gz", baseURL + "/zipslip.zip"} {
		if _, _, err := mgr.Install(context.Background(), badURL, InstallOptions{}); err == nil {
			t.Fatalf("expected security error for %s", badURL)
		}
	}
}

func TestCustomIndexesAndInitScaffold(t *testing.T) {
	tmp := t.TempDir()
	p := platform.NewWithBase(filepath.Join(tmp, "home"), filepath.Join(tmp, "cfg"))
	mgr := NewManager(p, nil)

	// Scaffold a plugin, verify it installs & enables cleanly.
	scaffoldDir := filepath.Join(tmp, "my-starter")
	manifestPath, err := mgr.InitScaffold(scaffoldDir, "", "")
	if err != nil {
		t.Fatalf("InitScaffold failed: %v", err)
	}
	if _, err := os.Stat(manifestPath); err != nil {
		t.Fatalf("missing scaffolded manifest: %v", err)
	}

	// Local index referencing the scaffolded plugin via relative path.
	localIdxPath := filepath.Join(tmp, "local-index.yaml")
	if err := os.WriteFile(localIdxPath, []byte(`
version: 1
name: Local Team Index
plugins:
  - id: my-starter
    name: My Starter
    source: ./my-starter
`), 0o644); err != nil {
		t.Fatal(err)
	}

	idx, err := mgr.AddIndex(context.Background(), localIdxPath, "")
	if err != nil {
		t.Fatalf("AddIndex local failed: %v", err)
	}
	if idx.ID != "local-team-index" || len(idx.Plugins) != 1 {
		t.Fatalf("unexpected local index: %+v", idx)
	}

	// Install by index ID!
	pl, _, err := mgr.Install(context.Background(), "my-starter", InstallOptions{Enable: true})
	if err != nil {
		t.Fatalf("Install by index ID failed: %v", err)
	}
	if !pl.Enabled || len(pl.Applied.Commands) != 1 || len(pl.Applied.Skills) != 1 {
		t.Fatalf("unexpected applied effects for scaffolded plugin: %+v", pl.Applied)
	}

	// Remote HTTP JSON index with relative archive path.
	remoteTar := makeTarGzBytes(t, []archiveEntry{
		{name: "amb-plugin.yaml", body: "version: 1\nid: remote-indexed\nskills:\n  - slug: remote-idx-skill\n    content: hello\n"},
	})
	var serveBroken bool
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/indexes/main.json":
			if serveBroken {
				http.Error(w, "upstream down", http.StatusServiceUnavailable)
				return
			}
			doc := PluginIndexDocument{
				Version: 1,
				Name:    "Remote Community",
				Plugins: []PluginIndexEntry{
					{ID: "remote-indexed", Name: "Remote Indexed", Source: "../bundles/remote.tar.gz"},
				},
			}
			_ = json.NewEncoder(w).Encode(doc)
		case "/bundles/remote.tar.gz":
			_, _ = w.Write(remoteTar)
		default:
			http.NotFound(w, r)
		}
	})
	mgr = mgr.WithFetchOptions(FetchOptions{HTTPClient: newHandlerClient(handler)})
	baseURL := "https://index.example.test"

	remIdx, err := mgr.AddIndex(context.Background(), baseURL+"/indexes/main.json", "community")
	if err != nil {
		t.Fatalf("AddIndex remote failed: %v", err)
	}
	if remIdx.Plugins[0].Source != baseURL+"/bundles/remote.tar.gz" {
		t.Fatalf("expected relative URL resolved cleanly, got %q", remIdx.Plugins[0].Source)
	}
	if _, _, err := mgr.Install(context.Background(), "remote-indexed", InstallOptions{Enable: true}); err != nil {
		t.Fatalf("install from remote index failed: %v", err)
	}

	// RefreshIndexes preserves cached plugins and records LastError when remote temporarily fails.
	serveBroken = true
	refreshed, err := mgr.RefreshIndexes(context.Background(), "")
	if err != nil {
		t.Fatalf("RefreshIndexes(all) should record per-index error without failing: %v", err)
	}
	var foundErr bool
	for _, r := range refreshed {
		if r.ID == "community" && r.LastError != "" && len(r.Plugins) == 1 {
			foundErr = true
		}
	}
	if !foundErr {
		t.Fatalf("expected community index LastError recorded while keeping cached plugins: %+v", refreshed)
	}

	if err := mgr.RemoveIndex("community"); err != nil {
		t.Fatalf("RemoveIndex failed: %v", err)
	}
	list, err := mgr.ListIndexes()
	if err != nil || len(list) != 1 {
		t.Fatalf("expected 1 index remaining, got %+v err=%v", list, err)
	}
}

type archiveEntry struct {
	name string
	body string
}

func makeTarGzBytes(t *testing.T, entries []archiveEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for _, e := range entries {
		hdr := &tar.Header{
			Name:     e.name,
			Mode:     0o644,
			Size:     int64(len(e.body)),
			Typeflag: tar.TypeReg,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeTarSymlinkBytes(t *testing.T, name, linkTarget string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	hdr := &tar.Header{
		Name:     name,
		Mode:     0o777,
		Typeflag: tar.TypeSymlink,
		Linkname: linkTarget,
	}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeZipBytes(t *testing.T, entries []archiveEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		f, err := zw.Create(e.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprint(f, e.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func containsString(slice []string, target string) bool {
	for _, s := range slice {
		if s == target {
			return true
		}
	}
	return false
}

type handlerTransport struct {
	h http.Handler
}

func (ht handlerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	ht.h.ServeHTTP(rec, r)
	res := rec.Result()
	res.Request = r
	return res, nil
}

func newHandlerClient(h http.Handler) *http.Client {
	return &http.Client{Transport: handlerTransport{h: h}}
}
