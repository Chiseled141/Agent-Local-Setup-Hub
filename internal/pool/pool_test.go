package pool

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/audit"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/memory"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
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
