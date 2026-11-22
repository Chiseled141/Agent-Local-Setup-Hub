package permissions

import (
	"path"
	"strings"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
)

// Decision is the result of evaluating a tool call against permissions.
type Decision string

const (
	Allow           Decision = "allow"
	Deny            Decision = "deny"
	RequireApproval Decision = "require_approval"
)

// Evaluator enforces allowlist, denylist, and risky-tool approval rules.
type Evaluator struct {
	cfg registry.PermissionsConfig
}

// New creates a new permissions Evaluator.
func New(cfg registry.PermissionsConfig) *Evaluator {
	if cfg.Mode == "" {
		cfg.Mode = "allowlist"
	}
	return &Evaluator{cfg: cfg}
}

// Check determines whether a tool may execute immediately, needs explicit approval, or is denied.
func (e *Evaluator) Check(toolName string, risky bool, approved bool) Decision {
	// 1. Explicit deny always wins.
	if matchesAny(toolName, e.cfg.Deny) {
		return Deny
	}

	// 2. Allowlist check when in allowlist mode.
	if strings.EqualFold(e.cfg.Mode, "allowlist") {
		if !matchesAny(toolName, e.cfg.Allow) {
			return Deny
		}
	}

	// 3. Risky tool or explicit approval pattern requires approved=true.
	if (risky || matchesAny(toolName, e.cfg.RequireApproval)) && !approved {
		return RequireApproval
	}

	return Allow
}

func matchesAny(name string, patterns []string) bool {
	lower := strings.ToLower(name)
	for _, p := range patterns {
		lp := strings.ToLower(strings.TrimSpace(p))
		if lp == "" {
			continue
		}
		if lp == "*" || lp == lower {
			return true
		}
		if ok, err := path.Match(lp, lower); err == nil && ok {
			return true
		}
	}
	return false
}
