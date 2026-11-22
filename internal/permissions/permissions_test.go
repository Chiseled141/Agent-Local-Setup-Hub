package permissions

import (
	"testing"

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
