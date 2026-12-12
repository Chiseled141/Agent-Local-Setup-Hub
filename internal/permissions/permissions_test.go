package permissions

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
)

func TestEvaluator(t *testing.T) {
	ev := New(registry.PermissionsConfig{
		Mode:            "allowlist",
		Allow:           []string{"amb_*", "cmd:*"},
		Deny:            []string{"cmd:rm*"},
		RequireApproval: []string{"*delete*"},
	})

	if got := ev.Check("amb_ping", false, false); got != Allow {
		t.Fatalf("amb_ping = %s, want allow", got)
	}
	if got := ev.Check("unknown_tool", false, false); got != Deny {
		t.Fatalf("unknown_tool = %s, want deny", got)
	}
	if got := ev.Check("cmd:rm_rf", false, true); got != Deny {
		t.Fatalf("cmd:rm_rf = %s, want deny", got)
	}
	if got := ev.Check("cmd:delete_cache", false, false); got != RequireApproval {
		t.Fatalf("cmd:delete_cache (unapproved) = %s, want require_approval", got)
	}
	if got := ev.Check("cmd:delete_cache", false, true); got != Allow {
		t.Fatalf("cmd:delete_cache (approved) = %s, want allow", got)
	}
	if got := ev.Check("cmd:deploy", true, false); got != RequireApproval {
		t.Fatalf("risky tool unapproved = %s, want require_approval", got)
	}
}

func TestArgRulesAndHostApproval(t *testing.T) {
	ev := New(registry.PermissionsConfig{
		Mode:         "allowlist",
		Allow:        []string{"cmd:*", "mcp:*"},
		HostApproval: true,
		ArgRules: []registry.ArgRule{
			{
				Tool:     "cmd:git_*",
				Patterns: []string{"--force", "*-f*"},
				Action:   "deny",
				Reason:   "force flags are blocked",
			},
			{
				Tool:     "mcp:fs:*",
				Patterns: []string{"*/etc/*", "*.env"},
				Action:   "require_approval",
				Reason:   "sensitive file path",
			},
		},
	})
	if !ev.HostApprovalRequired() {
		t.Fatalf("expected HostApprovalRequired() == true")
	}

	// Argument-level deny overrides allowlist.
	resDeny := ev.CheckWithArgs("cmd:git_push", map[string]any{"args": []string{"origin", "--force"}}, false, true)
	if resDeny.Decision != Deny || resDeny.Reason != "force flags are blocked" {
		t.Fatalf("expected deny on --force, got %+v", resDeny)
	}

	// Safe arguments allowed.
	resSafe := ev.CheckWithArgs("cmd:git_push", map[string]any{"args": []string{"origin", "main"}}, false, false)
	if resSafe.Decision != Allow {
		t.Fatalf("expected allow on safe args, got %+v", resSafe)
	}

	// Argument-level require_approval matches nested path patterns.
	resReq := ev.CheckWithArgs("mcp:fs:read", map[string]any{"nested": map[string]any{"path": "/app/.env"}}, false, false)
	if resReq.Decision != RequireApproval || resReq.Reason != "sensitive file path" {
		t.Fatalf("expected require_approval on .env path, got %+v", resReq)
	}

	// ApprovalStore lifecycle: RequestOrReuse, Grant, ConsumeApproved, tamper rejection, replay, Deny, expiration.
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	store := NewApprovalStore(filepath.Join(t.TempDir(), "approvals.json")).
		WithTTL(5 * time.Minute).
		WithClock(func() time.Time { return now })

	args := map[string]any{"b": 2, "a": 1}
	r1, err := store.RequestOrReuse("cmd:deploy", "wrapper:command", args, "risky")
	if err != nil {
		t.Fatalf("RequestOrReuse failed: %v", err)
	}
	// Identical args with different key order reuse the same pending ID.
	r2, err := store.RequestOrReuse("cmd:deploy", "wrapper:command", map[string]any{"a": 1, "b": 2}, "risky")
	if err != nil || r2.ID != r1.ID {
		t.Fatalf("expected pending request reuse, got r1=%s r2=%s err=%v", r1.ID, r2.ID, err)
	}

	// Pending token cannot be consumed before grant.
	if err := store.ConsumeApproved(r1.ID, "cmd:deploy", CanonicalArgsHash(args)); err == nil {
		t.Fatalf("expected pending token consumption to fail")
	}

	if _, err := store.Grant(r1.ID); err != nil {
		t.Fatalf("Grant failed: %v", err)
	}

	// Tampered args or mismatched tool rejected.
	if err := store.ConsumeApproved(r1.ID, "cmd:deploy", CanonicalArgsHash(map[string]any{"a": 99})); err == nil {
		t.Fatalf("expected arg mismatch error")
	}
	if err := store.ConsumeApproved(r1.ID, "cmd:other", CanonicalArgsHash(args)); err == nil {
		t.Fatalf("expected tool mismatch error")
	}

	// Valid consumption succeeds once, then replay is rejected.
	if err := store.ConsumeApproved(r1.ID, "cmd:deploy", CanonicalArgsHash(args)); err != nil {
		t.Fatalf("ConsumeApproved failed: %v", err)
	}
	if err := store.ConsumeApproved(r1.ID, "cmd:deploy", CanonicalArgsHash(args)); err == nil {
		t.Fatalf("expected replay of consumed token to fail")
	}

	// Deny & expiration checks.
	rDeny, _ := store.RequestOrReuse("cmd:deploy", "wrapper:command", map[string]any{"op": "drop"}, "risky")
	if _, err := store.Deny(rDeny.ID); err != nil {
		t.Fatalf("Deny failed: %v", err)
	}
	if err := store.ConsumeApproved(rDeny.ID, "cmd:deploy", CanonicalArgsHash(map[string]any{"op": "drop"})); err == nil {
		t.Fatalf("expected denied token to fail")
	}

	rExp, _ := store.RequestOrReuse("cmd:deploy", "wrapper:command", map[string]any{"op": "expire"}, "risky")
	_, _ = store.Grant(rExp.ID)
	now = now.Add(10 * time.Minute)
	if err := store.ConsumeApproved(rExp.ID, "cmd:deploy", CanonicalArgsHash(map[string]any{"op": "expire"})); err == nil {
		t.Fatalf("expected expired token to fail")
	}

	// ClearHistory drops consumed/denied/expired while keeping pending and unconsumed approved items.
	rPending, _ := store.RequestOrReuse("cmd:deploy", "wrapper:command", map[string]any{"op": "pending"}, "risky")
	rKeepApproved, _ := store.RequestOrReuse("cmd:deploy", "wrapper:command", map[string]any{"op": "approved"}, "risky")
	_, _ = store.Grant(rKeepApproved.ID)

	removed, err := store.ClearHistory()
	if err != nil {
		t.Fatalf("ClearHistory failed: %v", err)
	}
	if removed != 3 {
		t.Fatalf("ClearHistory removed = %d, want 3", removed)
	}
	remaining, err := store.List()
	if err != nil {
		t.Fatalf("List after ClearHistory failed: %v", err)
	}
	if len(remaining) != 2 {
		t.Fatalf("expected 2 active approvals after ClearHistory, got %d", len(remaining))
	}
	seen := map[string]bool{}
	for _, r := range remaining {
		seen[r.ID] = true
	}
	if !seen[rPending.ID] || !seen[rKeepApproved.ID] {
		t.Fatalf("expected pending (%s) and approved (%s) to remain, got %+v", rPending.ID, rKeepApproved.ID, remaining)
	}
}
