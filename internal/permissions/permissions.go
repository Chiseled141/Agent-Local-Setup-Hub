package permissions

import (
	"encoding/json"
	"fmt"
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

// EvalResult pairs a permission Decision with an optional policy explanation.
type EvalResult struct {
	Decision Decision
	Reason   string
}

// Evaluator enforces allowlist, denylist, argument-level rules, and approval policies.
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

// HostApprovalRequired reports whether risky or approval-gated calls require a
// host-granted single-use approval token rather than agent self-approval.
func (e *Evaluator) HostApprovalRequired() bool {
	return e.cfg.HostApproval
}

// Check determines whether a tool may execute immediately, needs explicit approval, or is denied.
func (e *Evaluator) Check(toolName string, risky bool, approved bool) Decision {
	return e.CheckWithArgs(toolName, nil, risky, approved).Decision
}

// CheckWithArgs evaluates tool-level and argument-level policies for an invocation.
func (e *Evaluator) CheckWithArgs(toolName string, args map[string]any, risky bool, approved bool) EvalResult {
	// Limit the catalog Git server to known inspection tools, including on fallback.
	if e.cfg.ReadOnlyGit && strings.HasPrefix(strings.ToLower(toolName), "mcp:git:") {
		switch toolName {
		case "mcp:git:git_status", "mcp:git:git_diff", "mcp:git:git_diff_unstaged",
			"mcp:git:git_diff_staged", "mcp:git:git_log", "mcp:git:git_show", "mcp:git:git_branch":
		default:
			return EvalResult{Decision: Deny, Reason: "hub limits the git server to inspection tools"}
		}
	}
	// 1. Explicit tool deny always wins.
	if matchesAny(toolName, e.cfg.Deny) {
		return EvalResult{
			Decision: Deny,
			Reason:   fmt.Sprintf("tool %q matched permissions.deny", toolName),
		}
	}

	// 2. Argument-level deny rules also override allowlist.
	for _, rule := range e.cfg.ArgRules {
		if !strings.EqualFold(strings.TrimSpace(rule.Action), "deny") {
			continue
		}
		if matchesRuleTool(toolName, rule.Tool) && matchesArgPatterns(args, rule.Patterns) {
			reason := strings.TrimSpace(rule.Reason)
			if reason == "" {
				reason = fmt.Sprintf("arguments for %q matched deny arg_rule", toolName)
			}
			return EvalResult{Decision: Deny, Reason: reason}
		}
	}

	// 3. Allowlist check when in allowlist mode.
	if strings.EqualFold(e.cfg.Mode, "allowlist") {
		if !matchesAny(toolName, e.cfg.Allow) {
			return EvalResult{
				Decision: Deny,
				Reason:   fmt.Sprintf("tool %q is not in permissions.allow", toolName),
			}
		}
	}

	// 4. Argument-level approval rules.
	for _, rule := range e.cfg.ArgRules {
		action := strings.ToLower(strings.TrimSpace(rule.Action))
		if action != "" && action != "require_approval" {
			continue
		}
		if matchesRuleTool(toolName, rule.Tool) && matchesArgPatterns(args, rule.Patterns) {
			if !approved {
				reason := strings.TrimSpace(rule.Reason)
				if reason == "" {
					reason = fmt.Sprintf("arguments for %q require explicit approval", toolName)
				}
				return EvalResult{Decision: RequireApproval, Reason: reason}
			}
		}
	}

	// 5. Risky tool or explicit approval pattern requires approval.
	if (risky || matchesAny(toolName, e.cfg.RequireApproval)) && !approved {
		return EvalResult{
			Decision: RequireApproval,
			Reason:   fmt.Sprintf("tool %q is risky or listed in permissions.require_approval", toolName),
		}
	}

	return EvalResult{Decision: Allow}
}

func matchesRuleTool(toolName, pattern string) bool {
	p := strings.TrimSpace(pattern)
	if p == "" {
		return false
	}
	return matchesPattern(strings.ToLower(toolName), strings.ToLower(p))
}

func matchesAny(name string, patterns []string) bool {
	lower := strings.ToLower(name)
	for _, p := range patterns {
		lp := strings.ToLower(strings.TrimSpace(p))
		if lp == "" {
			continue
		}
		if matchesPattern(lower, lp) {
			return true
		}
	}
	return false
}

func matchesPattern(lowerName, lowerPattern string) bool {
	if lowerPattern == "*" || lowerPattern == lowerName {
		return true
	}
	if ok, err := path.Match(lowerPattern, lowerName); err == nil && ok {
		return true
	}
	return wildcardMatch(lowerPattern, lowerName)
}

func matchesArgPatterns(args map[string]any, patterns []string) bool {
	if len(args) == 0 || len(patterns) == 0 {
		return false
	}
	candidates := collectArgStrings(args)
	if len(candidates) == 0 {
		return false
	}
	for _, raw := range patterns {
		pat := strings.ToLower(strings.TrimSpace(raw))
		if pat == "" {
			continue
		}
		hasGlob := strings.ContainsAny(pat, "*?[")
		for _, cand := range candidates {
			lc := strings.ToLower(cand)
			if !hasGlob {
				if strings.Contains(lc, pat) {
					return true
				}
				continue
			}
			if wildcardMatch(pat, lc) {
				return true
			}
			if ok, err := path.Match(pat, lc); err == nil && ok {
				return true
			}
		}
	}
	return false
}

func collectArgStrings(args map[string]any) []string {
	var out []string
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case nil:
			return
		case string:
			if x != "" {
				out = append(out, x)
			}
		case []string:
			for _, s := range x {
				if s != "" {
					out = append(out, s)
				}
			}
		case []any:
			for _, item := range x {
				walk(item)
			}
		case map[string]any:
			for _, val := range x {
				walk(val)
			}
		default:
			out = append(out, fmt.Sprint(x))
		}
	}
	walk(args)
	if b, err := json.Marshal(args); err == nil && len(b) > 0 {
		out = append(out, string(b))
	}
	return out
}

// wildcardMatch matches s against pattern supporting '*' (including across '/') and '?'.
func wildcardMatch(pattern, s string) bool {
	pi, si := 0, 0
	starIdx, matchIdx := -1, 0

	for si < len(s) {
		if pi < len(pattern) && (pattern[pi] == '?' || pattern[pi] == s[si]) {
			pi++
			si++
		} else if pi < len(pattern) && pattern[pi] == '*' {
			starIdx = pi
			matchIdx = si
			pi++
		} else if starIdx != -1 {
			pi = starIdx + 1
			matchIdx++
			si = matchIdx
		} else {
			return false
		}
	}
	for pi < len(pattern) && pattern[pi] == '*' {
		pi++
	}
	return pi == len(pattern)
}
