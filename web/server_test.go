package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/audit"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/hub"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/memory"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/plugins"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/pool"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/projects"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
)

func TestValidateLoopbackHost(t *testing.T) {
	if err := ValidateLoopbackHost("127.0.0.1"); err != nil {
		t.Fatalf("expected 127.0.0.1 allowed, got %v", err)
	}
	if err := ValidateLoopbackHost("localhost"); err != nil {
		t.Fatalf("expected localhost allowed, got %v", err)
	}
	if err := ValidateLoopbackHost("0.0.0.0"); err == nil {
		t.Fatalf("expected 0.0.0.0 to be rejected")
	}
}

func TestAPIRequiresBearerToken(t *testing.T) {
	tmp := t.TempDir()
	p := platform.NewWithBase(filepath.Join(tmp, "home"), filepath.Join(tmp, "cfg"))
	h := NewHandler(p, nil, audit.New(filepath.Join(tmp, "audit.jsonl")), "test-token", nil)

	// Without token -> 401.
	req := httptest.NewRequest(http.MethodGet, "/api/env", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}

	// With valid token -> 200.
	req2 := httptest.NewRequest(http.MethodGet, "/api/env", nil)
	req2.Header.Set("Authorization", "Bearer test-token")
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 with valid token, got %d", rec2.Code)
	}

	// Embedded design system assets are served.
	for _, asset := range []string{"/", "/styles/design-system.css", "/scripts/ui-primitives.js", "/scripts/highcharts.js"} {
		aReq := httptest.NewRequest(http.MethodGet, asset, nil)
		aRec := httptest.NewRecorder()
		h.ServeHTTP(aRec, aReq)
		if aRec.Code != http.StatusOK || aRec.Body.Len() == 0 {
			t.Fatalf("asset %s failed: code=%d len=%d", asset, aRec.Code, aRec.Body.Len())
		}
	}

	// Embedded harness SVG icons are served with image/svg+xml content type.
	for _, icon := range []string{"/icons/claude.svg", "/icons/codex.svg", "/icons/gemini.svg", "/icons/opencode.svg", "/icons/hermesagent.svg", "/icons/cursor.svg"} {
		iReq := httptest.NewRequest(http.MethodGet, icon, nil)
		iRec := httptest.NewRecorder()
		h.ServeHTTP(iRec, iReq)
		if iRec.Code != http.StatusOK {
			t.Fatalf("icon %s status = %d, want 200", icon, iRec.Code)
		}
		if ct := iRec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "image/svg+xml") {
			t.Fatalf("icon %s Content-Type = %q, want image/svg+xml", icon, ct)
		}
		if !strings.Contains(iRec.Body.String(), "<svg") {
			t.Fatalf("icon %s missing <svg body", icon)
		}
	}

	// Path traversal / invalid / unknown icons return 404.
	for _, bad := range []string{"/icons/sub/claude.svg", "/icons/..claude.svg", "/icons/nonexistent.svg", "/icons/"} {
		bReq := httptest.NewRequest(http.MethodGet, bad, nil)
		bRec := httptest.NewRecorder()
		h.ServeHTTP(bRec, bReq)
		if bRec.Code != http.StatusNotFound {
			t.Fatalf("bad icon path %s status = %d, want 404", bad, bRec.Code)
		}
	}

	// Doctor endpoint requires auth and returns 200 with token.
	docReq := httptest.NewRequest(http.MethodGet, "/api/doctor", nil)
	docReq.Header.Set("Authorization", "Bearer test-token")
	docRec := httptest.NewRecorder()
	h.ServeHTTP(docRec, docReq)
	if docRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/doctor, got %d", docRec.Code)
	}

	// /api/agents/detect requires auth and returns a JSON array with token.
	detUnauth := httptest.NewRequest(http.MethodGet, "/api/agents/detect", nil)
	detUnauthRec := httptest.NewRecorder()
	h.ServeHTTP(detUnauthRec, detUnauth)
	if detUnauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token on /api/agents/detect, got %d", detUnauthRec.Code)
	}

	for _, method := range []string{http.MethodGet, http.MethodPost} {
		detReq := httptest.NewRequest(method, "/api/agents/detect", nil)
		detReq.Header.Set("Authorization", "Bearer test-token")
		detRec := httptest.NewRecorder()
		h.ServeHTTP(detRec, detReq)
		if detRec.Code != http.StatusOK {
			t.Fatalf("expected 200 on %s /api/agents/detect, got %d", method, detRec.Code)
		}
		if cc := detRec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Fatalf("expected Cache-Control=no-store on %s /api/agents/detect, got %q", method, cc)
		}
		var detected []map[string]any
		if err := json.Unmarshal(detRec.Body.Bytes(), &detected); err != nil || len(detected) < 5 {
			t.Fatalf("expected >=5 detected entries JSON array on %s, got len=%d err=%v", method, len(detected), err)
		}
		foundInstallable := map[string]bool{}
		for _, item := range detected {
			id, _ := item["id"].(string)
			if id == "hermesagent" {
				t.Fatalf("unexpected duplicate hermesagent entry in /api/agents/detect: %+v", item)
			}
			if inst, _ := item["installable"].(bool); inst {
				foundInstallable[id] = true
			}
		}
		for _, id := range []string{"claude", "codex", "gemini", "opencode", "hermes"} {
			if !foundInstallable[id] {
				t.Fatalf("expected %s installable=true in /api/agents/detect on %s", id, method)
			}
		}
	}
}

func TestDesktopInstallRegistersCLI(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "amb")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if err := os.WriteFile(bin, []byte("fixture"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root)
	adapter := platform.NewWithBase(filepath.Join(root, "home"), filepath.Join(root, "config"))
	h := NewDesktopHandler(adapter, nil, nil)
	request := httptest.NewRequest(http.MethodPost, "/api/install", strings.NewReader(`{"agents":["claude"]}`))
	response := httptest.NewRecorder()
	h.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatal(response.Body.String())
	}
	config, err := adapter.ClaudeConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	var registered struct {
		Servers map[string]struct {
			Command string
			Args    []string
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &registered); err != nil {
		t.Fatal(err)
	}
	cmd := registered.Servers["amb"]
	if filepath.Base(cmd.Command) != filepath.Base(bin) || len(cmd.Args) != 1 || cmd.Args[0] != "serve" {
		t.Fatalf("desktop registered %q %v; want the amb CLI with serve", cmd.Command, cmd.Args)
	}
}

func TestDesktopHandlerMode(t *testing.T) {
	tmp := t.TempDir()
	p := platform.NewWithBase(filepath.Join(tmp, "home"), filepath.Join(tmp, "cfg"))
	auditLog := audit.New(filepath.Join(tmp, "audit.jsonl"))

	req := httptest.NewRequest(http.MethodGet, "/api/mode", nil)
	rec := httptest.NewRecorder()
	NewDesktopHandler(p, nil, auditLog).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("/api/mode status = %d, want 200", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode /api/mode: %v", err)
	}
	if desktop, _ := body["desktop"].(bool); !desktop {
		t.Fatalf("expected desktop=true in /api/mode: %+v", body)
	}
	if osVal, _ := body["os"].(string); osVal == "" {
		t.Fatalf("expected non-empty os in /api/mode: %+v", body)
	}
	if _, hasDemo := body["demo"]; hasDemo {
		t.Fatalf("expected no demo field in /api/mode: %+v", body)
	}
}

func TestEnvIconsEmbedded(t *testing.T) {
	tmp := t.TempDir()
	p := platform.NewWithBase(filepath.Join(tmp, "home"), filepath.Join(tmp, "cfg"))
	h := NewHandler(p, nil, audit.New(filepath.Join(tmp, "audit.jsonl")), "test-token", nil)

	icons := []string{
		"/icons/docker.svg",
		"/icons/vim.svg",
		"/icons/java.svg",
		"/icons/nodejs.svg",
		"/icons/npm.svg",
		"/icons/python.svg",
		"/icons/ruby.svg",
		"/icons/pnpm.svg",
		"/icons/bun.svg",
		"/icons/dotnet.svg",
		"/icons/git.svg",
		"/icons/gitlab.svg",
		"/icons/vscode.svg",
		"/icons/podman.svg",
		"/icons/kubernetes.svg",
		"/icons/helm.svg",
		"/icons/cmake.svg",
		"/icons/sqlite.svg",
		"/icons/go.svg",
		"/icons/github.svg",
		"/icons/rust.svg",
		"/icons/curl.svg",
		"/icons/jq.svg",
		"/icons/make.svg",
		"/icons/cargo.svg",
		"/icons/jujutsu.svg",
		"/icons/ripgrep.svg",
		"/icons/fd.svg",
		"/icons/fzf.svg",
		"/icons/orbstack.svg",
		"/icons/apple.svg",
		"/icons/windows.svg",
		"/icons/linux.svg",
		"/icons/amb-icon.svg",
	}

	for _, icon := range icons {
		req := httptest.NewRequest(http.MethodGet, icon, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("icon %s status = %d, want 200", icon, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "image/svg+xml") {
			t.Fatalf("icon %s Content-Type = %q, want image/svg+xml", icon, ct)
		}
		body := rec.Body.String()
		if !strings.Contains(body, "<svg") {
			t.Fatalf("icon %s missing <svg", icon)
		}
		if !strings.Contains(body, "viewBox") {
			t.Fatalf("icon %s missing viewBox", icon)
		}
	}
}

func TestSkillsAPI(t *testing.T) {
	tmp := t.TempDir()
	p := platform.NewWithBase(filepath.Join(tmp, "home"), filepath.Join(tmp, "cfg"))
	h := NewHandler(p, nil, audit.New(filepath.Join(tmp, "audit.jsonl")), "test-token", nil)

	// Unauthenticated requests must be rejected.
	for _, ep := range []struct{ method, path string }{
		{http.MethodGet, "/api/skills"},
		{http.MethodPost, "/api/skills"},
		{http.MethodDelete, "/api/skills?slug=amb"},
		{http.MethodPost, "/api/skills/sync"},
		{http.MethodPost, "/api/skills/unsync"},
		{http.MethodPost, "/api/skills/import"},
		{http.MethodPost, "/api/skills/scan"},
	} {
		req := httptest.NewRequest(ep.method, ep.path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s without token = %d, want 401", ep.method, ep.path, rec.Code)
		}
	}

	authedReq := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test-token")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// Seed built-in amb skill.
	if rec := authedReq(http.MethodPost, "/api/skills", `{"action":"seed_amb"}`); rec.Code != http.StatusOK {
		t.Fatalf("seed_amb status = %d body=%s", rec.Code, rec.Body.String())
	}

	// Save custom skill.
	if rec := authedReq(http.MethodPost, "/api/skills", `{"slug":"verify-app","name":"Verify App","description":"Run verification","content":"Run go test."}`); rec.Code != http.StatusOK {
		t.Fatalf("save skill status = %d body=%s", rec.Code, rec.Body.String())
	}

	// List skills.
	listRec := authedReq(http.MethodGet, "/api/skills", "")
	if listRec.Code != http.StatusOK {
		t.Fatalf("list status = %d body=%s", listRec.Code, listRec.Body.String())
	}
	if !strings.Contains(listRec.Body.String(), `"verify-app"`) || !strings.Contains(listRec.Body.String(), `"amb"`) {
		t.Fatalf("expected seeded and custom skills in list: %s", listRec.Body.String())
	}

	// Sync verify-app across claude and codex.
	syncRec := authedReq(http.MethodPost, "/api/skills/sync", `{"slugs":["verify-app"],"targets":["claude","codex"]}`)
	if syncRec.Code != http.StatusOK || !strings.Contains(syncRec.Body.String(), `"created"`) {
		t.Fatalf("sync status=%d body=%s", syncRec.Code, syncRec.Body.String())
	}

	// Unsync verify-app from codex.
	unsyncRec := authedReq(http.MethodPost, "/api/skills/unsync", `{"slug":"verify-app","targets":["codex"]}`)
	if unsyncRec.Code != http.StatusOK || !strings.Contains(unsyncRec.Body.String(), `"removed"`) {
		t.Fatalf("unsync status=%d body=%s", unsyncRec.Code, unsyncRec.Body.String())
	}

	// Delete custom skill from hub.
	delRec := authedReq(http.MethodDelete, "/api/skills?slug=verify-app", "")
	if delRec.Code != http.StatusOK {
		t.Fatalf("delete status=%d body=%s", delRec.Code, delRec.Body.String())
	}
	listRec2 := authedReq(http.MethodGet, "/api/skills", "")
	if !strings.Contains(listRec2.Body.String(), `"amb"`) {
		t.Fatalf("expected amb remaining in list: %s", listRec2.Body.String())
	}

	// Scan computer discovers nested project skills and imports by source_path.
	nestedDir := filepath.Join(tmp, "home", "Documents", "proj", "my-local-skill")
	if err := os.MkdirAll(nestedDir, 0o755); err != nil {
		t.Fatalf("MkdirAll nestedDir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(nestedDir, "SKILL.md"), []byte("---\nname: My Local Skill\ndescription: Local repo skill.\n---\nBody\n"), 0o644); err != nil {
		t.Fatalf("WriteFile nested SKILL.md: %v", err)
	}

	scanRec := authedReq(http.MethodPost, "/api/skills/scan", "")
	if scanRec.Code != http.StatusOK || !strings.Contains(scanRec.Body.String(), `"my-local-skill"`) {
		t.Fatalf("scan status=%d body=%s", scanRec.Code, scanRec.Body.String())
	}

	importBody := `{"slug":"my-local-skill","agent":"local","source_path":` + `"` + filepath.ToSlash(nestedDir) + `"` + `}`
	if runtime.GOOS == "windows" {
		importBody = `{"slug":"my-local-skill","agent":"local","source_path":` + `"` + strings.ReplaceAll(nestedDir, `\`, `\\`) + `"` + `}`
	}
	impRec := authedReq(http.MethodPost, "/api/skills/import", importBody)
	if impRec.Code != http.StatusOK || !strings.Contains(impRec.Body.String(), `"in_hub":true`) {
		t.Fatalf("import by path status=%d body=%s", impRec.Code, impRec.Body.String())
	}
}

func TestHubAPI(t *testing.T) {
	tmp := t.TempDir()
	p := platform.NewWithBase(filepath.Join(tmp, "home"), filepath.Join(tmp, "cfg"))
	h := NewHandler(p, nil, audit.New(filepath.Join(tmp, "audit.jsonl")), "test-token", nil)

	// Unauthenticated request returns 401.
	unauthReq := httptest.NewRequest(http.MethodGet, "/api/hub", nil)
	unauthRec := httptest.NewRecorder()
	h.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("GET /api/hub without token = %d, want 401", unauthRec.Code)
	}

	// Non-GET returns 405.
	postReq := httptest.NewRequest(http.MethodPost, "/api/hub", nil)
	postReq.Header.Set("Authorization", "Bearer test-token")
	postRec := httptest.NewRecorder()
	h.ServeHTTP(postRec, postReq)
	if postRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/hub = %d, want 405", postRec.Code)
	}

	// Authenticated GET returns curated catalog JSON with no-store caching.
	getReq := httptest.NewRequest(http.MethodGet, "/api/hub", nil)
	getReq.Header.Set("Authorization", "Bearer test-token")
	getRec := httptest.NewRecorder()
	h.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET /api/hub = %d, body=%s", getRec.Code, getRec.Body.String())
	}
	if cc := getRec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("GET /api/hub Cache-Control = %q, want no-store", cc)
	}

	var cat hub.Catalog
	if err := json.Unmarshal(getRec.Body.Bytes(), &cat); err != nil {
		t.Fatalf("unmarshal /api/hub: %v", err)
	}
	if len(cat.MCPServers) < 10 || len(cat.Skills) < 6 {
		t.Fatalf("unexpected catalog size: mcp=%d skills=%d", len(cat.MCPServers), len(cat.Skills))
	}

	checkIcon := func(icon string) {
		if icon == "" {
			return
		}
		req := httptest.NewRequest(http.MethodGet, icon, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("catalog icon %s status = %d, want 200", icon, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "image/svg+xml") {
			t.Fatalf("catalog icon %s Content-Type = %q, want image/svg+xml", icon, ct)
		}
	}
	for _, m := range cat.MCPServers {
		checkIcon(m.Icon)
	}
	for _, s := range cat.Skills {
		checkIcon(s.Icon)
	}
}

func TestPluginsAPI(t *testing.T) {
	tmp := t.TempDir()
	p := platform.NewWithBase(filepath.Join(tmp, "home"), filepath.Join(tmp, "cfg"))
	h := NewHandler(p, nil, audit.New(filepath.Join(tmp, "audit.jsonl")), "test-token", nil)

	// Unauthenticated request returns 401.
	unauthReq := httptest.NewRequest(http.MethodGet, "/api/plugins", nil)
	unauthRec := httptest.NewRecorder()
	h.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("GET /api/plugins without token = %d, want 401", unauthRec.Code)
	}

	// Unsupported method returns 405.
	delReq := httptest.NewRequest(http.MethodDelete, "/api/plugins", nil)
	delReq.Header.Set("Authorization", "Bearer test-token")
	delRec := httptest.NewRecorder()
	h.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE /api/plugins = %d, want 405", delRec.Code)
	}

	// GET and POST both return 200 with Cache-Control: no-store and plugin statuses.
	var list []plugins.PluginStatus
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		req := httptest.NewRequest(method, "/api/plugins", nil)
		req.Header.Set("Authorization", "Bearer test-token")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s /api/plugins = %d, body=%s", method, rec.Code, rec.Body.String())
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Fatalf("%s /api/plugins Cache-Control = %q, want no-store", method, cc)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
			t.Fatalf("unmarshal %s /api/plugins: %v", method, err)
		}
	}

	byID := make(map[string]plugins.PluginStatus, len(list))
	for _, pl := range list {
		byID[pl.ID] = pl
		iReq := httptest.NewRequest(http.MethodGet, pl.Icon, nil)
		iRec := httptest.NewRecorder()
		h.ServeHTTP(iRec, iReq)
		if iRec.Code != http.StatusOK {
			t.Fatalf("plugin icon %s status = %d, want 200", pl.Icon, iRec.Code)
		}
		if ct := iRec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "image/svg+xml") {
			t.Fatalf("plugin icon %s Content-Type = %q, want image/svg+xml", pl.Icon, ct)
		}
		body := iRec.Body.String()
		if !strings.Contains(body, "<svg") || !strings.Contains(body, "viewBox") {
			t.Fatalf("plugin icon %s missing <svg or viewBox", pl.Icon)
		}
	}

	if len(list) < 20 {
		t.Fatalf("expected >=20 plugins in /api/plugins response, got %d", len(list))
	}
	for _, id := range []string{
		"blender", "unity", "autocad",
		"photoshop", "ableton", "davinci-resolve", "obs", "maya", "houdini",
		"roblox-studio", "kicad", "xcode", "notion",
	} {
		if _, ok := byID[id]; !ok {
			t.Fatalf("expected plugin %q in /api/plugins response", id)
		}
	}
}

func TestPluginBundlesAndIndexesAPI(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	cfgDir := filepath.Join(tmp, "cfg")
	p := platform.NewWithBase(home, cfgDir)
	auditLog := audit.New(filepath.Join(tmp, "audit.jsonl"))
	memStore := memory.New(filepath.Join(tmp, "memory.json"))
	toolPool := pool.New(registry.Default(), p, nil, auditLog, memStore)
	defer toolPool.Close()

	h := NewHandler(p, toolPool, auditLog, "test-token", nil)

	// Unauthenticated requests to all new plugin endpoints must fail with 401.
	for _, ep := range []struct{ method, path string }{
		{http.MethodGet, "/api/plugins/bundles"},
		{http.MethodPost, "/api/plugins/bundles"},
		{http.MethodPost, "/api/plugins/bundles/toggle"},
		{http.MethodPost, "/api/plugins/bundles/remove"},
		{http.MethodGet, "/api/plugins/indexes"},
		{http.MethodPost, "/api/plugins/indexes"},
		{http.MethodDelete, "/api/plugins/indexes?id=test"},
		{http.MethodPost, "/api/plugins/indexes/refresh"},
	} {
		req := httptest.NewRequest(ep.method, ep.path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s without token = %d, want 401", ep.method, ep.path, rec.Code)
		}
	}

	authedReq := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test-token")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// Prepare a local plugin bundle with a command wrapper.
	bundleDir := filepath.Join(tmp, "hello-plugin")
	if err := os.MkdirAll(bundleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `
version: 1
id: hello-plugin
name: Hello Plugin
wrappers:
  commands:
    - name: hello_echo
      description: Echo hello from plugin
      binary: echo
      fixed_args: ["hello"]
permissions:
  allow:
    - "cmd:hello_echo"
`
	if err := os.WriteFile(filepath.Join(bundleDir, "amb-plugin.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}

	hasTool := func(name string) bool {
		for _, tool := range toolPool.Search(context.Background(), "", 100) {
			if tool.Name == name {
				return true
			}
		}
		return false
	}

	// Install & enable via API -> updates live toolPool immediately.
	instRec := authedReq(http.MethodPost, "/api/plugins/bundles", `{"source":`+jsonQuote(t, bundleDir)+`,"enable":true}`)
	if instRec.Code != http.StatusOK {
		t.Fatalf("POST /api/plugins/bundles = %d, body=%s", instRec.Code, instRec.Body.String())
	}
	if !hasTool("cmd:hello_echo") {
		t.Fatalf("expected cmd:hello_echo in live toolPool after install")
	}

	// List bundles -> Cache-Control: no-store and contains hello-plugin.
	listRec := authedReq(http.MethodGet, "/api/plugins/bundles", "")
	if listRec.Code != http.StatusOK || listRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("GET /api/plugins/bundles = %d cc=%q", listRec.Code, listRec.Header().Get("Cache-Control"))
	}
	if !strings.Contains(listRec.Body.String(), `"hello-plugin"`) {
		t.Fatalf("expected hello-plugin in bundles list: %s", listRec.Body.String())
	}

	// Disable via toggle -> removes tool from live pool.
	disRec := authedReq(http.MethodPost, "/api/plugins/bundles/toggle", `{"id":"hello-plugin","enabled":false}`)
	if disRec.Code != http.StatusOK {
		t.Fatalf("disable toggle = %d body=%s", disRec.Code, disRec.Body.String())
	}
	if hasTool("cmd:hello_echo") {
		t.Fatalf("expected cmd:hello_echo unwound from live toolPool after disable")
	}

	// Re-enable via toggle -> restores tool to live pool.
	enRec := authedReq(http.MethodPost, "/api/plugins/bundles/toggle", `{"id":"hello-plugin","enabled":true}`)
	if enRec.Code != http.StatusOK || !hasTool("cmd:hello_echo") {
		t.Fatalf("enable toggle = %d body=%s", enRec.Code, enRec.Body.String())
	}

	// Remove bundle -> unwinds pool and deletes bundle.
	rmRec := authedReq(http.MethodPost, "/api/plugins/bundles/remove", `{"id":"hello-plugin"}`)
	if rmRec.Code != http.StatusOK || hasTool("cmd:hello_echo") {
		t.Fatalf("remove = %d body=%s", rmRec.Code, rmRec.Body.String())
	}

	// Custom Index API lifecycle.
	idxPath := filepath.Join(tmp, "index.yaml")
	if err := os.WriteFile(idxPath, []byte("version: 1\nname: Test Index\nplugins:\n  - id: hello-plugin\n    source: ./hello-plugin\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	addIdxRec := authedReq(http.MethodPost, "/api/plugins/indexes", `{"source":`+jsonQuote(t, idxPath)+`,"id":"test-idx"}`)
	if addIdxRec.Code != http.StatusOK {
		t.Fatalf("POST /api/plugins/indexes = %d body=%s", addIdxRec.Code, addIdxRec.Body.String())
	}
	getIdxRec := authedReq(http.MethodGet, "/api/plugins/indexes", "")
	if getIdxRec.Code != http.StatusOK || !strings.Contains(getIdxRec.Body.String(), `"test-idx"`) {
		t.Fatalf("GET /api/plugins/indexes = %d body=%s", getIdxRec.Code, getIdxRec.Body.String())
	}
	refRec := authedReq(http.MethodPost, "/api/plugins/indexes/refresh", "")
	if refRec.Code != http.StatusOK {
		t.Fatalf("POST /api/plugins/indexes/refresh = %d body=%s", refRec.Code, refRec.Body.String())
	}
	delIdxRec := authedReq(http.MethodDelete, "/api/plugins/indexes?id=test-idx", "")
	if delIdxRec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/plugins/indexes = %d body=%s", delIdxRec.Code, delIdxRec.Body.String())
	}
}

func TestApprovalsAndUpstreamsAPI(t *testing.T) {
	tmp := t.TempDir()
	p := platform.NewWithBase(filepath.Join(tmp, "home"), filepath.Join(tmp, "cfg"))
	auditLog := audit.New(filepath.Join(tmp, "audit.jsonl"))
	memStore := memory.New(filepath.Join(tmp, "memory.json"))

	cfg := registry.Default()
	cfg.Permissions.Allow = []string{"amb_*", "cmd:*"}
	cfg.Permissions.HostApproval = true
	cfg.Wrappers.Commands = []registry.CommandWrapperConfig{
		{Name: "risky_echo", Binary: "echo", FixedArgs: []string{"ok"}, Risky: true},
	}
	toolPool := pool.New(cfg, p, nil, auditLog, memStore)
	defer toolPool.Close()

	h := NewHandler(p, toolPool, auditLog, "test-token", nil)

	for _, ep := range []struct{ method, path string }{
		{http.MethodGet, "/api/approvals"},
		{http.MethodPost, "/api/approvals/decide"},
		{http.MethodGet, "/api/upstreams"},
	} {
		req := httptest.NewRequest(ep.method, ep.path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s without token = %d, want 401", ep.method, ep.path, rec.Code)
		}
	}

	authedReq := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test-token")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// Trigger a pending host approval request via pool.CallWithApproval.
	if _, _, err := toolPool.CallWithApproval(context.Background(), "cmd:risky_echo", nil, true, ""); err == nil {
		t.Fatalf("expected host approval error when token omitted")
	}

	listRec := authedReq(http.MethodGet, "/api/approvals", "")
	if listRec.Code != http.StatusOK || listRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("GET /api/approvals = %d cc=%q", listRec.Code, listRec.Header().Get("Cache-Control"))
	}
	var approvals []map[string]any
	if err := json.Unmarshal(listRec.Body.Bytes(), &approvals); err != nil || len(approvals) != 1 {
		t.Fatalf("expected 1 pending approval, got %s err=%v", listRec.Body.String(), err)
	}
	aprID, _ := approvals[0]["id"].(string)

	grantRec := authedReq(http.MethodPost, "/api/approvals/decide", `{"id":`+jsonQuote(t, aprID)+`,"decision":"grant"}`)
	if grantRec.Code != http.StatusOK || !strings.Contains(grantRec.Body.String(), `"approved"`) {
		t.Fatalf("POST /api/approvals/decide = %d body=%s", grantRec.Code, grantRec.Body.String())
	}

	if out, _, err := toolPool.CallWithApproval(context.Background(), "cmd:risky_echo", nil, false, aprID); err != nil || strings.TrimSpace(out) != "ok" {
		t.Fatalf("CallWithApproval with granted token failed: out=%q err=%v", out, err)
	}

	// Unauthenticated DELETE /api/approvals must be rejected with 401.
	delUnauthReq := httptest.NewRequest(http.MethodDelete, "/api/approvals", nil)
	delUnauthRec := httptest.NewRecorder()
	h.ServeHTTP(delUnauthRec, delUnauthReq)
	if delUnauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("DELETE /api/approvals without token = %d, want 401", delUnauthRec.Code)
	}

	// Authenticated DELETE /api/approvals clears resolved (consumed) entries.
	delRec := authedReq(http.MethodDelete, "/api/approvals", "")
	if delRec.Code != http.StatusOK || !strings.Contains(delRec.Body.String(), `"removed":1`) {
		t.Fatalf("DELETE /api/approvals = %d body=%s", delRec.Code, delRec.Body.String())
	}
	afterClearRec := authedReq(http.MethodGet, "/api/approvals", "")
	if afterClearRec.Code != http.StatusOK || strings.TrimSpace(afterClearRec.Body.String()) != "[]" {
		t.Fatalf("GET /api/approvals after clear = %d body=%s", afterClearRec.Code, afterClearRec.Body.String())
	}

	upRec := authedReq(http.MethodGet, "/api/upstreams", "")
	if upRec.Code != http.StatusOK || upRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("GET /api/upstreams = %d cc=%q", upRec.Code, upRec.Header().Get("Cache-Control"))
	}
}

func TestProjectsAPI(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	cfgDir := filepath.Join(tmp, "cfg")
	p := platform.NewWithBase(home, cfgDir)
	auditLog := audit.New(filepath.Join(tmp, "audit.jsonl"))
	memStore := memory.New(filepath.Join(tmp, "memory.json"))

	cfg := registry.Default()
	cfg.Permissions.Allow = []string{"amb_*", "mcp:*"}
	cfg.Servers = []registry.ServerConfig{
		{Name: "srv_alpha", Enabled: false, Transport: "stdio", Command: "nonexistent_alpha_bin"},
		{Name: "srv_beta", Enabled: true, Transport: "stdio", Command: "nonexistent_beta_bin"},
	}
	if err := registry.Save(cfgDir, cfg); err != nil {
		t.Fatal(err)
	}

	toolPool := pool.New(cfg, p, nil, auditLog, memStore)
	defer toolPool.Close()
	h := NewHandler(p, toolPool, auditLog, "test-token", nil)

	// Unauthenticated requests must be rejected with 401.
	for _, ep := range []struct{ method, path string }{
		{http.MethodGet, "/api/projects"},
		{http.MethodPost, "/api/projects"},
		{http.MethodDelete, "/api/projects?id=p1"},
		{http.MethodPost, "/api/projects/activate"},
	} {
		req := httptest.NewRequest(ep.method, ep.path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s without token = %d, want 401", ep.method, ep.path, rec.Code)
		}
	}

	authedReq := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test-token")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// A hub with explicit selections must not implicitly capture srv_beta.
	hub := authedReq(http.MethodPost, "/api/projects", `{"action":"create_hub","name":"Review","plugins":["review"],"skills":["lint"],"servers":["srv_alpha"],"policy":{"selected_only":true,"memory_ids":["n1"],"deny":["cmd:*"],"require_approval":["*write*"]}}`)
	var createdHub projects.Project
	if err := json.Unmarshal(hub.Body.Bytes(), &createdHub); err != nil || !strings.HasPrefix(createdHub.ID, "hub-") || createdHub.Policy == nil || !createdHub.Policy.SelectedOnly || strings.Join(createdHub.Servers, ",") != "srv_alpha" || strings.Join(createdHub.Plugins, ",") != "review" || strings.Join(createdHub.Skills, ",") != "lint" || strings.Join(createdHub.Policy.MemoryIDs, ",") != "n1" || strings.Join(createdHub.Policy.Deny, ",") != "cmd:*" || strings.Join(createdHub.Policy.RequireApproval, ",") != "*write*" {
		t.Fatalf("create hub: %s", hub.Body.String())
	}
	if bad := authedReq(http.MethodPost, "/api/projects", `{"action":"create_hub","name":" "}`); bad.Code != http.StatusBadRequest {
		t.Fatal("accepted blank name")
	}

	// Name-only creation snapshots the setup and keeps same-name projects separate.
	var previousID string
	for i := 0; i < 2; i++ {
		rec := authedReq(http.MethodPost, "/api/projects", `{"action":"create","name":"My project"}`)
		var created struct {
			ID      string
			Servers []string
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &created) != nil ||
			created.ID == "" || created.ID == previousID || len(created.Servers) != 1 || created.Servers[0] != "srv_beta" {
			t.Fatalf("name-only creation = %d body=%s", rec.Code, rec.Body.String())
		}
		previousID = created.ID
	}

	// Capture current setup (should capture srv_beta).
	capRec := authedReq(http.MethodPost, "/api/projects", `{"action":"capture","id":"beta-proj","name":"Beta Project"}`)
	if capRec.Code != http.StatusOK || !strings.Contains(capRec.Body.String(), `"srv_beta"`) {
		t.Fatalf("capture project = %d body=%s", capRec.Code, capRec.Body.String())
	}

	// Save alpha-proj selecting srv_alpha.
	saveRec := authedReq(http.MethodPost, "/api/projects", `{"id":"alpha-proj","name":"Alpha Project","servers":["srv_alpha"],"rules":"- Use Alpha."}`)
	if saveRec.Code != http.StatusOK {
		t.Fatalf("save project = %d body=%s", saveRec.Code, saveRec.Body.String())
	}

	// Activate alpha-proj and verify live config/pool reloads.
	actRec := authedReq(http.MethodPost, "/api/projects/activate", `{"id":"alpha-proj","sync_rules":true,"sync_skills":true}`)
	if actRec.Code != http.StatusOK || !strings.Contains(actRec.Body.String(), `"srv_alpha"`) {
		t.Fatalf("activate project = %d body=%s", actRec.Code, actRec.Body.String())
	}

	listRec := authedReq(http.MethodGet, "/api/projects", "")
	if listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), `"active_project_id":"alpha-proj"`) {
		t.Fatalf("GET /api/projects = %d body=%s", listRec.Code, listRec.Body.String())
	}

	// Tool pool reloaded with srv_alpha enabled and srv_beta disabled.
	tools := toolPool.Search(context.Background(), "srv_", 20)
	if len(tools) != 1 || tools[0].Name != "mcp:srv_alpha" {
		t.Fatalf("expected only mcp:srv_alpha in reloaded pool, got %+v", tools)
	}

	delRec := authedReq(http.MethodDelete, "/api/projects?id=beta-proj", "")
	if delRec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/projects = %d body=%s", delRec.Code, delRec.Body.String())
	}
}

func jsonQuote(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestUsageAPI(t *testing.T) {
	tmp := t.TempDir()
	p := platform.NewWithBase(filepath.Join(tmp, "home"), filepath.Join(tmp, "cfg"))
	al := audit.New(filepath.Join(tmp, "audit.jsonl"))
	h := NewHandler(p, nil, al, "test-token", nil)

	unauthReq := httptest.NewRequest(http.MethodGet, "/api/usage?range=7d", nil)
	unauthRec := httptest.NewRecorder()
	h.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("GET /api/usage without token = %d, want 401", unauthRec.Code)
	}

	now := time.Now().UTC()
	if err := al.Record(audit.Entry{Timestamp: now.Add(-1 * time.Hour), Tool: "amb_search", Source: "hub", Status: "ok", DurationMs: 12}); err != nil {
		t.Fatalf("Record failed: %v", err)
	}
	if err := al.Record(audit.Entry{Timestamp: now, Tool: "gh_issue", Source: "mcp:github", Status: "denied", DurationMs: 4}); err != nil {
		t.Fatalf("Record failed: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/usage?range=7d", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/usage status = %d body=%s", rec.Code, rec.Body.String())
	}

	var sum audit.UsageSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &sum); err != nil {
		t.Fatalf("decode /api/usage: %v", err)
	}
	if sum.TotalCalls != 2 || sum.OKCalls != 1 || sum.DeniedCalls != 1 {
		t.Fatalf("unexpected usage summary: %+v", sum)
	}
}

func TestCustomAndPlatformImportAPIs(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	cfgDir := filepath.Join(tmp, "cfg")
	p := platform.NewWithBase(home, cfgDir)
	auditLog := audit.New(filepath.Join(tmp, "audit.jsonl"))
	memStore := memory.New(filepath.Join(tmp, "memory.json"))
	cfg := registry.Default()
	cfg.Permissions.Allow = []string{"amb_*", "mcp:*", "cmd:*"}
	if err := registry.Save(cfgDir, cfg); err != nil {
		t.Fatal(err)
	}

	// Prepare Cursor MCP config + plugin + skill for discovery & import tests.
	cursorCfg := filepath.Join(home, ".cursor", "mcp.json")
	_ = os.MkdirAll(filepath.Dir(cursorCfg), 0o755)
	_ = os.WriteFile(cursorCfg, []byte(`{"mcpServers":{"fetch":{"command":"uvx","args":["mcp-server-fetch"]}}}`), 0o600)

	cursorPluginDir := filepath.Join(home, ".cursor", "plugins", "fetch-bundle")
	_ = os.MkdirAll(cursorPluginDir, 0o755)
	_ = os.WriteFile(filepath.Join(cursorPluginDir, ".mcp.json"), []byte(`{"mcpServers":{"bundle_fetch":{"command":"uvx","args":["mcp-server-fetch"]}}}`), 0o644)

	claudeDesktopExtDir := filepath.Join(home, "Library", "Application Support", "Claude", "Claude Extensions", "ant.dir.demo")
	_ = os.MkdirAll(filepath.Join(claudeDesktopExtDir, "server"), 0o755)
	_ = os.WriteFile(filepath.Join(claudeDesktopExtDir, "server", "index.js"), []byte("console.log('cd');\n"), 0o644)
	_ = os.WriteFile(filepath.Join(claudeDesktopExtDir, "manifest.json"), []byte(`{"dxt_version":"0.1","name":"claude-demo-ext","version":"1.0.0","server":{"type":"node","entry_point":"server/index.js","mcp_config":{"command":"node","args":["${__dirname}/server/index.js"],"env":{"API_KEY":"${user_config.api_key}"}}}}`), 0o644)

	cursorSkillDir := filepath.Join(home, ".cursor", "skills", "cursor-lint")
	_ = os.MkdirAll(cursorSkillDir, 0o755)
	_ = os.WriteFile(filepath.Join(cursorSkillDir, "SKILL.md"), []byte("---\nname: Cursor Lint\n---\n\nRun lint.\n"), 0o644)

	toolPool := pool.New(cfg, p, nil, auditLog, memStore)
	defer toolPool.Close()
	h := NewHandler(p, toolPool, auditLog, "test-token", nil)

	// Unauthenticated access must fail across new routes.
	for _, ep := range []struct{ method, path string }{
		{http.MethodGet, "/api/agents/custom"},
		{http.MethodPost, "/api/agents/custom"},
		{http.MethodGet, "/api/mcp/discover"},
		{http.MethodPost, "/api/mcp/import"},
		{http.MethodPost, "/api/plugins/bundles/custom"},
		{http.MethodGet, "/api/plugins/discover"},
		{http.MethodPost, "/api/plugins/import"},
		{http.MethodPost, "/api/skills/import-platform"},
	} {
		req := httptest.NewRequest(ep.method, ep.path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s without token = %d, want 401", ep.method, ep.path, rec.Code)
		}
	}

	authedReq := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test-token")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. Adopt Cursor + create custom TOML agent + remove custom TOML agent.
	adoptRec := authedReq(http.MethodPost, "/api/agents/custom", `{"adopt_id":"cursor"}`)
	if adoptRec.Code != http.StatusOK || !strings.Contains(adoptRec.Body.String(), `"id":"cursor"`) {
		t.Fatalf("adopt cursor = %d body=%s", adoptRec.Code, adoptRec.Body.String())
	}
	instRec := authedReq(http.MethodPost, "/api/install", `{"agents":["cursor"]}`)
	if instRec.Code != http.StatusOK || !strings.Contains(instRec.Body.String(), `"installed"`) {
		t.Fatalf("install adopted cursor = %d body=%s", instRec.Code, instRec.Body.String())
	}
	customRec := authedReq(http.MethodPost, "/api/agents/custom", `{"id":"custom-cli","name":"Custom CLI","format":"toml","config_path":"~/.custom-cli/config.toml","mcp_key":"mcp_servers"}`)
	if customRec.Code != http.StatusOK {
		t.Fatalf("create custom agent = %d body=%s", customRec.Code, customRec.Body.String())
	}
	delCustomRec := authedReq(http.MethodDelete, "/api/agents/custom?id=custom-cli", "")
	if delCustomRec.Code != http.StatusOK {
		t.Fatalf("delete custom agent = %d body=%s", delCustomRec.Code, delCustomRec.Body.String())
	}

	// 2. Discover MCP from Cursor & import via JSON snippet.
	mcpDiscRec := authedReq(http.MethodGet, "/api/mcp/discover", "")
	if mcpDiscRec.Code != http.StatusOK || !strings.Contains(mcpDiscRec.Body.String(), `"fetch"`) {
		t.Fatalf("GET /api/mcp/discover = %d body=%s", mcpDiscRec.Code, mcpDiscRec.Body.String())
	}
	mcpImpRec := authedReq(http.MethodPost, "/api/mcp/import", `{"snippet":"{\"mcpServers\":{\"fetch\":{\"command\":\"uvx\",\"args\":[\"mcp-server-fetch\"]}}}"}`)
	if mcpImpRec.Code != http.StatusOK || !strings.Contains(mcpImpRec.Body.String(), `"count":1`) {
		t.Fatalf("POST /api/mcp/import = %d body=%s", mcpImpRec.Code, mcpImpRec.Body.String())
	}

	// 3. Create custom plugin bundle & discover/import platform plugin.
	plCustomRec := authedReq(http.MethodPost, "/api/plugins/bundles/custom", `{"id":"my-kit","name":"My Kit","command_name":"git_ver","command_binary":"git","command_args":["--version"],"enable":true}`)
	if plCustomRec.Code != http.StatusOK || !strings.Contains(plCustomRec.Body.String(), `"id":"my-kit"`) {
		t.Fatalf("POST /api/plugins/bundles/custom = %d body=%s", plCustomRec.Code, plCustomRec.Body.String())
	}
	plDiscRec := authedReq(http.MethodGet, "/api/plugins/discover", "")
	if plDiscRec.Code != http.StatusOK || !strings.Contains(plDiscRec.Body.String(), `"fetch-bundle"`) || !strings.Contains(plDiscRec.Body.String(), `"claude-desktop"`) {
		t.Fatalf("GET /api/plugins/discover = %d body=%s", plDiscRec.Code, plDiscRec.Body.String())
	}
	plImpRec := authedReq(http.MethodPost, "/api/plugins/import", `{"source_path":`+jsonQuote(t, cursorPluginDir)+`,"enable":true}`)
	if plImpRec.Code != http.StatusOK || !strings.Contains(plImpRec.Body.String(), `"fetch-bundle"`) {
		t.Fatalf("POST /api/plugins/import = %d body=%s", plImpRec.Code, plImpRec.Body.String())
	}
	cdImpRec := authedReq(http.MethodPost, "/api/plugins/import", `{"source_path":`+jsonQuote(t, claudeDesktopExtDir)+`,"enable":true}`)
	if cdImpRec.Code != http.StatusOK || !strings.Contains(cdImpRec.Body.String(), `"claude-demo-ext"`) || !strings.Contains(cdImpRec.Body.String(), `"warnings"`) {
		t.Fatalf("POST /api/plugins/import (claude-desktop) = %d body=%s", cdImpRec.Code, cdImpRec.Body.String())
	}

	// 4. Bulk import skills from Cursor platform.
	skImpRec := authedReq(http.MethodPost, "/api/skills/import-platform", `{"platform":"cursor"}`)
	if skImpRec.Code != http.StatusOK || !strings.Contains(skImpRec.Body.String(), `"cursor-lint"`) {
		t.Fatalf("POST /api/skills/import-platform = %d body=%s", skImpRec.Code, skImpRec.Body.String())
	}

	// 5. Embedded index.html includes custom & platform import UI controls.
	htmlBytes, err := Assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(htmlBytes)
	for _, needle := range []string{
		`/scripts/highcharts.js`,
		`id="usage-chart-type"`,
		`id="nav-approvals-badge"`,
		`id="approvals-list"`,
		`id="perm-host-approval"`,
		`id="arg-rules-list"`,
		`id="arg-rule-form"`,
		`id="custom-agent-drawer"`,
		`id="mcp-import-drawer"`,
		`data-value="json"`,
		`id="plugin-import-drawer"`,
		`id="plugin-discover-platforms"`,
		`id="btn-import-all-plugins"`,
		`id="plugin-custom-drawer"`,
		`id="skills-import-drawer"`,
		`id="nav-running-list"`,
	} {
		if !strings.Contains(html, needle) {
			t.Fatalf("embedded index.html missing %s", needle)
		}
	}
}

func TestRunningAgentsEndpoint(t *testing.T) {
	tmp := t.TempDir()
	p := platform.NewWithBase(filepath.Join(tmp, "home"), filepath.Join(tmp, "cfg"))
	h := NewHandler(p, nil, audit.New(filepath.Join(tmp, "audit.jsonl")), "test-token", nil)

	// Unauthenticated -> 401.
	unauthReq := httptest.NewRequest(http.MethodGet, "/api/agents/running", nil)
	unauthRec := httptest.NewRecorder()
	h.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", unauthRec.Code)
	}

	// Authenticated GET -> 200 JSON array.
	getReq := httptest.NewRequest(http.MethodGet, "/api/agents/running", nil)
	getReq.Header.Set("Authorization", "Bearer test-token")
	getRec := httptest.NewRecorder()
	h.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for GET /api/agents/running, got %d body=%s", getRec.Code, getRec.Body.String())
	}
	var items []platform.RunningAgent
	if err := json.Unmarshal(getRec.Body.Bytes(), &items); err != nil {
		t.Fatalf("expected valid JSON array, got %v body=%s", err, getRec.Body.String())
	}

	// Authenticated POST -> 405.
	postReq := httptest.NewRequest(http.MethodPost, "/api/agents/running", nil)
	postReq.Header.Set("Authorization", "Bearer test-token")
	postRec := httptest.NewRecorder()
	h.ServeHTTP(postRec, postReq)
	if postRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for POST /api/agents/running, got %d", postRec.Code)
	}
}
