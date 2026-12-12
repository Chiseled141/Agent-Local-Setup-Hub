package pool

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/audit"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/memory"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/permissions"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/projects"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/skills"
)

func TestMCPServerEndToEnd(t *testing.T) {
	tmp := t.TempDir()
	adapter := platform.NewWithBase(filepath.Join(tmp, "home"), filepath.Join(tmp, "cfg"))
	auditLog := audit.New(filepath.Join(tmp, "audit.jsonl"))
	memStore := memory.New(filepath.Join(tmp, "memory.json"))

	cfg := registry.Default()
	cfg.Permissions.Allow = []string{"amb_*", "cmd:*"}
	cfg.Wrappers.Commands = []registry.CommandWrapperConfig{
		{
			Name:       "missing_primary",
			Binary:     "nonexistent_bin_xyz_999",
			FallbackTo: "cmd:go_ver",
		},
		{
			Name:      "go_ver",
			Binary:    "go",
			FixedArgs: []string{"version"},
		},
		{
			Name:      "risky_go_ver",
			Binary:    "go",
			FixedArgs: []string{"version"},
			Risky:     true,
		},
	}

	p := New(cfg, adapter, platform.NewMemorySecretStore(), auditLog, memStore)
	defer p.Close()

	srv := NewMCPServer(p)
	clientTransport, serverTransport := mcp.NewInMemoryTransports()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() {
		_ = srv.Run(ctx, serverTransport)
	}()

	client := mcp.NewClient(&mcp.Implementation{Name: "test-agent", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer session.Close()

	// 1. Ping (v0.1 connectivity check).
	pingRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "amb_ping",
		Arguments: map[string]any{"message": "hello"},
	})
	if err != nil || pingRes.IsError {
		t.Fatalf("amb_ping failed: err=%v res=%+v", err, pingRes)
	}
	if !strings.Contains(extractMCPResultText(pingRes), "hello") {
		t.Fatalf("unexpected ping output: %s", extractMCPResultText(pingRes))
	}

	// A mentor publishes to the selected project and a new client can pick it up.
	manager := projects.NewManager(adapter, nil)
	if _, err := manager.Save(projects.Project{ID: "demo", Name: "Demo"}); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Activate("demo", projects.ActivateOptions{}); err != nil {
		t.Fatal(err)
	}
	brief := "Build a local timer. Verify the pause and resume paths."
	for _, id := range []string{"another-project", "demo"} {
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "amb_distill", Arguments: map[string]any{"project_id": id, "brief": brief}})
		if err != nil || result.IsError != (id != "demo") {
			t.Fatalf("distill %s: %v, %+v", id, err, result)
		}
	}
	nextClient, nextServer := mcp.NewInMemoryTransports()
	go func() { _ = NewMCPServer(p).Run(ctx, nextServer) }()
	next, err := client.Connect(ctx, nextClient, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	handoff, err := next.CallTool(ctx, &mcp.CallToolParams{Name: "amb_handoff", Arguments: map[string]any{}})
	if err != nil || handoff.IsError || !strings.Contains(extractMCPResultText(handoff), brief) {
		t.Fatalf("read handoff: %v, %+v", err, handoff)
	}

	t.Run("mentor revises and publishes a student-tested skill", func(t *testing.T) {
		call := func(agent *mcp.ClientSession, args map[string]any, wantError bool) string {
			t.Helper()
			args["project_id"] = "demo"
			result, err := agent.CallTool(ctx, &mcp.CallToolParams{Name: "amb_skill_training", Arguments: args})
			if err != nil || result.IsError != wantError {
				t.Fatalf("training %v: %v, %+v", args["action"], err, result)
			}
			return extractMCPResultText(result)
		}
		lesson := map[string]any{"skill": "sort-lines", "student": "test harness/model", "prompt": "Sort the supplied lines.", "starting_point": "input.txt from the fixture", "reference": "reference-only marker: alpha then beta", "instructions": "Sort the lines."}
		draft := func() string {
			t.Helper()
			var record struct{ Version string }
			reply := call(session, map[string]any{"action": "draft", "lesson": lesson}, false)
			if err := json.Unmarshal([]byte(reply), &record); err != nil || record.Version == "" {
				t.Fatal(reply)
			}
			return record.Version
		}
		trial := func(version string, passed bool, evidence string) {
			call(session, map[string]any{"action": "trial", "version": version, "trial": map[string]any{"id": "attempt-1", "student": lesson["student"], "passed": passed, "result": evidence}}, false)
		}
		v1 := draft()
		packet := call(next, map[string]any{"action": "practice", "version": v1}, false)
		if !strings.Contains(packet, "Sort the supplied lines") || strings.Contains(packet, "reference-only") {
			t.Fatal(packet)
		}
		trial(v1, false, "Student sorted descending.")
		call(session, map[string]any{"action": "publish", "version": v1}, true)
		lesson["instructions"] = "Sort the lines in ascending order."
		v2 := draft()
		if v1 == v2 {
			t.Fatal("revision reused version")
		}
		call(session, map[string]any{"action": "publish", "version": v2}, true)
		list := call(next, map[string]any{"action": "list"}, false)
		if !strings.Contains(list, v2) {
			t.Fatal(list)
		}
		call(next, map[string]any{"action": "practice", "version": v2}, false)
		trial(v2, true, "Student output matched both expected lines.")
		review := call(session, map[string]any{"action": "review", "version": v2}, false)
		if !strings.Contains(review, "matched both") || strings.Contains(review, "descending") {
			t.Fatal(review)
		}
		var published struct {
			Skill string
			Path  string
		}
		reply := call(session, map[string]any{"action": "publish", "version": v2}, false)
		if err := json.Unmarshal([]byte(reply), &published); err != nil {
			t.Fatal(err)
		}
		content, err := os.ReadFile(published.Path)
		if err != nil || !strings.Contains(string(content), "Sort the lines in ascending order.") || strings.Contains(string(content), "reference-only") {
			t.Fatalf("published skill: %s, %v", content, err)
		}
		listed, err := skills.List(adapter)
		if err != nil {
			t.Fatal(err)
		}
		for _, skill := range listed.Skills {
			if skill.Slug == published.Skill && skill.InHub {
				return
			}
		}
		t.Fatalf("published skill missing from library: %s", published.Skill)
	})

	// 2. Lazy search.
	searchRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "amb_search",
		Arguments: map[string]any{"query": "go_ver"},
	})
	if err != nil || searchRes.IsError {
		t.Fatalf("amb_search failed: %v", err)
	}
	if !strings.Contains(extractMCPResultText(searchRes), "cmd:go_ver") {
		t.Fatalf("expected cmd:go_ver in search results: %s", extractMCPResultText(searchRes))
	}

	// 3. Fallback: calling unavailable primary falls back to cmd:go_ver.
	fbRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "amb_call",
		Arguments: map[string]any{"name": "cmd:missing_primary"},
	})
	if err != nil || fbRes.IsError {
		t.Fatalf("fallback call failed: err=%v out=%s", err, extractMCPResultText(fbRes))
	}
	if !strings.Contains(extractMCPResultText(fbRes), "cmd:go_ver") {
		t.Fatalf("expected fallback execution of cmd:go_ver, got: %s", extractMCPResultText(fbRes))
	}

	// 4. Risky tool requires explicit approval.
	riskyDenied, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "amb_call",
		Arguments: map[string]any{"name": "cmd:risky_go_ver", "approved": false},
	})
	if err != nil || !riskyDenied.IsError {
		t.Fatalf("expected risky tool without approval to error, got: %+v", riskyDenied)
	}
	riskyOK, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "amb_call",
		Arguments: map[string]any{"name": "cmd:risky_go_ver", "approved": true},
	})
	if err != nil || riskyOK.IsError {
		t.Fatalf("expected approved risky tool to succeed, got: %s", extractMCPResultText(riskyOK))
	}

	// 5. Audit log recorded calls.
	entries, err := auditLog.Tail(20)
	if err != nil || len(entries) < 3 {
		t.Fatalf("expected at least 3 audit entries, got %d (err=%v)", len(entries), err)
	}

	// 6. Memory note includes safety notice.
	addMemRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "amb_memory_add",
		Arguments: map[string]any{"title": "Repo tip", "body": "Run go test ./..."},
	})
	if err != nil || addMemRes.IsError {
		t.Fatalf("amb_memory_add failed: %v", err)
	}
	if !strings.Contains(extractMCPResultText(addMemRes), "passive reference notes") {
		t.Fatalf("expected safety notice in memory response")
	}
}

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newEchoUpstreamHandler(requiredToken string) http.Handler {
	srv := mcp.NewServer(&mcp.Implementation{Name: "remote-http-test", Version: "1.0.0"}, nil)
	type echoIn struct {
		Msg string `json:"msg"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "echo_tool",
		Description: "Echoes msg from upstream HTTP MCP",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in echoIn) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: "echo:" + in.Msg}},
		}, nil, nil
	})
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{
		Stateless:    true,
		JSONResponse: true,
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requiredToken != "" && r.Header.Get("Authorization") != "Bearer "+requiredToken {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	})
}

func TestUpstreamHTTPPoolingAndReconnect(t *testing.T) {
	tmp := t.TempDir()
	adapter := platform.NewWithBase(filepath.Join(tmp, "home"), filepath.Join(tmp, "cfg"))
	secrets := platform.NewMemorySecretStore()
	_ = secrets.Set("UPSTREAM_TOKEN", "tok-abc-123")

	upstreamHandler := newEchoUpstreamHandler("tok-abc-123")
	var failOnce atomic.Bool
	failOnce.Store(true)

	mockClient := &http.Client{
		Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
			var bodyBytes []byte
			if r.Body != nil {
				bodyBytes, _ = io.ReadAll(r.Body)
				r.Body = io.NopCloser(bytes.NewReader(bodyBytes))
			}
			if bytes.Contains(bodyBytes, []byte(`"tools/call"`)) && failOnce.CompareAndSwap(true, false) {
				return nil, errors.New("simulated transient upstream disconnect")
			}
			rec := httptest.NewRecorder()
			upstreamHandler.ServeHTTP(rec, r)
			res := rec.Result()
			res.Request = r
			return res, nil
		}),
	}

	cfg := registry.Default()
	cfg.Permissions.Allow = []string{"amb_*", "mcp:*"}
	cfg.Servers = []registry.ServerConfig{
		{
			Name:           "remote_http",
			Enabled:        true,
			Transport:      "http",
			URL:            "https://upstream.local.test/mcp",
			Headers:        map[string]string{"Authorization": "Bearer ${secret:UPSTREAM_TOKEN}"},
			TimeoutSeconds: 5,
		},
	}

	p := New(cfg, adapter, secrets, audit.New(filepath.Join(tmp, "audit.jsonl")), memory.New(filepath.Join(tmp, "memory.json")))
	p.SetUpstreamHTTPClient(mockClient)
	defer p.Close()

	tools := p.Search(context.Background(), "echo_tool", 10)
	if len(tools) != 1 || tools[0].Name != "mcp:remote_http:echo_tool" || !tools[0].Available {
		t.Fatalf("expected mcp:remote_http:echo_tool available, got %+v", tools)
	}
	detail, ok := p.Describe(context.Background(), "mcp:remote_http:echo_tool")
	if !ok || detail.Schema == nil {
		t.Fatalf("expected schema for upstream HTTP tool, got %+v ok=%v", detail, ok)
	}

	out, execName, err := p.Call(context.Background(), "mcp:remote_http:echo_tool", map[string]any{"msg": "ping"}, false)
	if err != nil || execName != "mcp:remote_http:echo_tool" || out != "echo:ping" {
		t.Fatalf("Call after auto-reconnect failed: out=%q exec=%q err=%v", out, execName, err)
	}

	status := p.UpstreamStatus()
	if len(status) != 1 || status[0].Status != "connected" || status[0].ToolCount != 1 || status[0].Reconnects != 1 {
		t.Fatalf("unexpected upstream status: %+v", status)
	}
}

func TestParallelUpstreamDiscovery(t *testing.T) {
	tmp := t.TempDir()
	adapter := platform.NewWithBase(filepath.Join(tmp, "home"), filepath.Join(tmp, "cfg"))
	fastHandler := newEchoUpstreamHandler("")

	mockClient := &http.Client{
		Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "slow.local.test" {
				time.Sleep(120 * time.Millisecond)
				return nil, errors.New("slow server down")
			}
			time.Sleep(120 * time.Millisecond)
			rec := httptest.NewRecorder()
			fastHandler.ServeHTTP(rec, r)
			res := rec.Result()
			res.Request = r
			return res, nil
		}),
	}

	cfg := registry.Default()
	cfg.Permissions.Allow = []string{"amb_*", "mcp:*"}
	cfg.Servers = []registry.ServerConfig{
		{Name: "fast", Enabled: true, Transport: "http", URL: "https://fast.local.test/mcp", TimeoutSeconds: 5},
		{Name: "slow_fail", Enabled: true, Transport: "http", URL: "https://slow.local.test/mcp", TimeoutSeconds: 5},
	}
	p := New(cfg, adapter, nil, audit.New(filepath.Join(tmp, "audit.jsonl")), nil)
	p.SetUpstreamHTTPClient(mockClient)
	defer p.Close()

	start := time.Now()
	tools := p.Search(context.Background(), "", 50)
	elapsed := time.Since(start)
	// Two 120ms initialize+list calls in parallel should complete well under 4x sequential.
	if elapsed > 420*time.Millisecond {
		t.Fatalf("parallel discovery took too long: %v", elapsed)
	}

	var foundFast, foundUnavailableSlow bool
	for _, tool := range tools {
		if tool.Name == "mcp:fast:echo_tool" && tool.Available {
			foundFast = true
		}
		if tool.Name == "mcp:slow_fail" && !tool.Available {
			foundUnavailableSlow = true
		}
	}
	if !foundFast || !foundUnavailableSlow {
		t.Fatalf("expected fast tool + slow unavailable placeholder, got %+v", tools)
	}
}

func TestHostEnforcedApprovalAndArgRulesEndToEnd(t *testing.T) {
	tmp := t.TempDir()
	adapter := platform.NewWithBase(filepath.Join(tmp, "home"), filepath.Join(tmp, "cfg"))
	cfg := registry.Default()
	cfg.Permissions = registry.PermissionsConfig{
		Mode:         "allowlist",
		Allow:        []string{"amb_*", "cmd:*"},
		HostApproval: true,
		ArgRules: []registry.ArgRule{
			{Tool: "cmd:echo_args", Patterns: []string{"--force"}, Action: "deny", Reason: "no force"},
		},
	}
	cfg.Wrappers.Commands = []registry.CommandWrapperConfig{
		{Name: "echo_args", Binary: "echo", FixedArgs: []string{"run"}, AllowExtraArgs: true},
		{Name: "risky_echo", Binary: "echo", FixedArgs: []string{"risky-ok"}, AllowExtraArgs: true, Risky: true},
	}

	p := New(cfg, adapter, nil, audit.New(filepath.Join(tmp, "audit.jsonl")), nil)
	defer p.Close()

	// ArgRules blocks --force even when agent passes approved=true.
	if _, _, err := p.CallWithApproval(context.Background(), "cmd:echo_args", map[string]any{"args": []string{"--force"}}, true, ""); err == nil || !strings.Contains(err.Error(), "no force") {
		t.Fatalf("expected --force denied by arg_rules, got %v", err)
	}
	// Safe args allowed immediately.
	if out, _, err := p.CallWithApproval(context.Background(), "cmd:echo_args", map[string]any{"args": []string{"safe"}}, false, ""); err != nil || !strings.Contains(out, "safe") {
		t.Fatalf("expected safe args allowed, got out=%q err=%v", out, err)
	}

	// Host-enforced approval ignores agent self-approval (approved=true).
	_, _, err := p.CallWithApproval(context.Background(), "cmd:risky_echo", map[string]any{"args": []string{"x"}}, true, "")
	if err == nil || !strings.Contains(err.Error(), "apr_") {
		t.Fatalf("expected host approval ID prompt, got %v", err)
	}
	pending, err := p.Approvals().List()
	if err != nil || len(pending) != 1 {
		t.Fatalf("expected 1 pending approval, got %+v err=%v", pending, err)
	}
	aprID := pending[0].ID

	if _, err := p.Approvals().Grant(aprID); err != nil {
		t.Fatalf("Grant failed: %v", err)
	}
	// Tampered args with granted token must fail.
	if _, _, err := p.CallWithApproval(context.Background(), "cmd:risky_echo", map[string]any{"args": []string{"tampered"}}, true, aprID); err == nil {
		t.Fatalf("expected tampered args rejected")
	}
	// Exact args with granted token succeed once, and replay fails.
	out, _, err := p.CallWithApproval(context.Background(), "cmd:risky_echo", map[string]any{"args": []string{"x"}}, false, aprID)
	if err != nil || !strings.Contains(out, "risky-ok") {
		t.Fatalf("expected host-approved call to succeed, got out=%q err=%v", out, err)
	}
	if _, _, err := p.CallWithApproval(context.Background(), "cmd:risky_echo", map[string]any{"args": []string{"x"}}, false, aprID); err == nil {
		t.Fatalf("expected replay of consumed token to fail")
	}
}

func TestWatchConfigLiveReload(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "cfg")
	adapter := platform.NewWithBase(filepath.Join(tmp, "home"), cfgDir)

	cfg := registry.Default()
	cfg.Permissions.Allow = []string{"amb_*", "cmd:*"}
	if err := registry.Save(cfgDir, cfg); err != nil {
		t.Fatal(err)
	}

	p := New(cfg, adapter, nil, audit.New(filepath.Join(tmp, "audit.jsonl")), nil)
	defer p.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var errCount atomic.Int32
	go WatchConfig(ctx, cfgDir, p, 20*time.Millisecond, func(_ *registry.Config, reloadErr error) {
		if reloadErr != nil {
			errCount.Add(1)
		}
	})

	waitFor := func(cond func() bool, msg string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if cond() {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for: %s", msg)
	}

	cfg.Wrappers.Commands = []registry.CommandWrapperConfig{
		{Name: "live_echo", Binary: "echo", FixedArgs: []string{"live"}},
	}
	if err := registry.Save(cfgDir, cfg); err != nil {
		t.Fatal(err)
	}
	waitFor(func() bool {
		return p.ConfigGeneration() >= 2 && len(p.Search(context.Background(), "live_echo", 10)) == 1
	}, "live_echo tool to appear after config save")

	// Corrupt config.yaml must not crash or wipe active pool tools.
	cfgPath := registry.ConfigPath(cfgDir)
	_ = writeRawTestFile(cfgPath, []byte(":::not valid yaml"))
	waitFor(func() bool { return errCount.Load() >= 1 }, "corrupt YAML callback")
	if len(p.Search(context.Background(), "live_echo", 10)) != 1 {
		t.Fatalf("expected active pool tools preserved during corrupt YAML edit")
	}

	// Valid save recovers cleanly.
	cfg.Wrappers.Commands = append(cfg.Wrappers.Commands, registry.CommandWrapperConfig{
		Name: "live_echo_2", Binary: "echo", FixedArgs: []string{"live2"},
	})
	if err := registry.Save(cfgDir, cfg); err != nil {
		t.Fatal(err)
	}
	waitFor(func() bool {
		return len(p.Search(context.Background(), "live_echo_2", 10)) == 1
	}, "live_echo_2 recovery after valid YAML save")
}

func writeRawTestFile(path string, data []byte) error {
	return os.WriteFile(path, data, 0o600)
}

func TestMCPGuidePolicy(t *testing.T) {
	tmp := t.TempDir()
	adapter := platform.NewWithBase(tmp, tmp)
	cfg := registry.Default()
	cfg.Permissions.Deny = []string{"amb_agent_help"}
	log := audit.New(filepath.Join(tmp, "audit.jsonl"))
	p := New(cfg, adapter, nil, log, nil)
	defer p.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c, s := mcp.NewInMemoryTransports()
	srv := NewMCPServer(p)
	go func() { _ = srv.Run(ctx, s) }()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "guide-test", Version: "1"}, nil).Connect(ctx, c, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "amb_agent_help", Arguments: map[string]any{"agent": "codex"}})
	if err != nil || !result.IsError || !strings.Contains(extractMCPResultText(result), "blocked by permissions") {
		t.Fatalf("%+v %v", result, err)
	}
	entries, err := log.Tail(1)
	if err != nil || len(entries) != 1 || entries[0].Status != "denied" {
		t.Fatalf("audit %+v %v", entries, err)
	}
}

func TestFilterGuide(t *testing.T) {
	guide := "Flags:\n  --model NAME    Select a model\n                  for this project\n  --help          Show help\n"
	if got := filterGuide(guide, "--MODEL"); got != "  --model NAME    Select a model\n                  for this project" {
		t.Fatalf("wrapped option: %q", got)
	}
	if got := filterGuide(guide, ".*"); !strings.HasPrefix(got, "No matches") {
		t.Fatal(got)
	}
}

func TestHubSwitchUpdatesExistingSession(t *testing.T) {
	dir := t.TempDir()
	adapter := platform.NewWithBase(t.TempDir(), dir)
	cfg := registry.Default()
	cfg.Permissions.Deny = []string{"amb_global"}
	cfg.Permissions.HostApproval = true
	if err := registry.Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	notes := memory.New(filepath.Join(dir, "memory.json"))
	first, err := notes.Add("Selected", "Visible note", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = notes.Add("Other", "Unselected note", nil); err != nil {
		t.Fatal(err)
	}
	mgr := projects.NewManager(adapter, nil)
	for _, proj := range []projects.Project{
		{ID: "limited", Policy: &registry.HubPolicy{SelectedOnly: true, MemoryIDs: []string{first.ID}, Deny: []string{"amb_block"}, RequireApproval: []string{"amb_review"}}},
		{ID: "empty", Policy: &registry.HubPolicy{SelectedOnly: true}},
		{ID: "original"},
	} {
		if _, err := mgr.Save(proj); err != nil {
			t.Fatal(err)
		}
	}
	p := New(cfg, adapter, nil, nil, notes)
	defer p.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c, s := mcp.NewInMemoryTransports()
	srv := NewMCPServer(p)
	go func() { _ = srv.Run(ctx, s) }()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "hub-test", Version: "1"}, nil).Connect(ctx, c, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	for _, tc := range []struct {
		id    string
		count int
	}{{"limited", 1}, {"empty", 0}, {"original", 2}, {"limited", 1}} {
		if _, err = mgr.Activate(tc.id, projects.ActivateOptions{}); err != nil {
			t.Fatal(err)
		}
		current, err := registry.Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		p.Reload(current)
		result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "amb_memory_search", Arguments: map[string]any{"query": "note"}})
		if err != nil || result.IsError {
			t.Fatalf("search: %v %v", result, err)
		}
		var found struct{ Notes []memory.Note }
		if err = json.Unmarshal([]byte(extractMCPResultText(result)), &found); err != nil || len(found.Notes) != tc.count || (tc.count == 1 && found.Notes[0].ID != first.ID) {
			t.Fatalf("%s: %+v, %v", tc.id, found, err)
		}
		if p.perms.Check("amb_global", false, true) != permissions.Deny || !p.perms.HostApprovalRequired() {
			t.Fatal("lost global restrictions")
		}
		if (p.perms.Check("amb_block", false, true) == permissions.Deny) != (tc.id == "limited") || (p.perms.Check("amb_review", false, false) == permissions.RequireApproval) != (tc.id == "limited") {
			t.Errorf("incorrect restrictions for %s", tc.id)
		}
	}
	if err = mgr.Delete("limited"); err != nil {
		t.Fatal(err)
	}
	restored, err := registry.Load(dir)
	if err != nil || restored.ActiveHub != nil || len(restored.Permissions.Deny) != 1 {
		t.Fatalf("failed to restore global policy: %v", err)
	}
}
