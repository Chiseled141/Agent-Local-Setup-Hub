package pool

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/audit"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/memory"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/permissions"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/wrapper"
)

// Version is the current amb version string.
const Version = "0.2.0"

// ToolSummary is the compact lazy-loaded representation returned by amb_search.
type ToolSummary struct {
	Name        string `json:"name"`
	Source      string `json:"source"`
	Description string `json:"description"`
	Available   bool   `json:"available"`
	Unavailable string `json:"unavailable,omitempty"`
	Risky       bool   `json:"risky"`
}

// ToolDetail includes the full input schema returned on demand by amb_describe.
type ToolDetail struct {
	ToolSummary
	Schema    any      `json:"schema,omitempty"`
	Fallbacks []string `json:"fallbacks,omitempty"`
}

type pooledTool struct {
	summary ToolSummary
	schema  any
	execute func(ctx context.Context, args map[string]any) (string, error)
}

// Pool aggregates wrappers, upstream MCP servers, rules, environment, and memory.
type Pool struct {
	mu         sync.RWMutex
	discoverMu sync.Mutex
	gen        uint64

	cfg        *registry.Config
	adapter    platform.Adapter
	secrets    platform.SecretStore
	perms      *permissions.Evaluator
	audit      *audit.Logger
	mem        *memory.Store
	approvals  *permissions.ApprovalStore
	httpClient *http.Client

	tools          map[string]pooledTool
	upstreamCache  map[string]*mcp.ClientSession
	upstreamHealth map[string]UpstreamHealth
	serverMu       map[string]*sync.Mutex
	upstreamLoaded bool
}

// New constructs a Pool from the loaded configuration and adapters.
func New(
	cfg *registry.Config,
	adapter platform.Adapter,
	secrets platform.SecretStore,
	auditLog *audit.Logger,
	memStore *memory.Store,
) *Pool {
	if cfg == nil {
		cfg = registry.Default()
	}
	var approvals *permissions.ApprovalStore
	if adapter != nil {
		if appPath, err := adapter.ApprovalsPath(); err == nil && appPath != "" {
			approvals = permissions.NewApprovalStore(appPath)
		}
	}
	p := &Pool{
		gen:            1,
		cfg:            cfg,
		adapter:        adapter,
		secrets:        secrets,
		perms:          permissions.New(cfg.EffectivePermissions()),
		audit:          auditLog,
		mem:            memStore,
		approvals:      approvals,
		tools:          make(map[string]pooledTool),
		upstreamCache:  make(map[string]*mcp.ClientSession),
		upstreamHealth: make(map[string]UpstreamHealth),
		serverMu:       make(map[string]*sync.Mutex),
	}
	p.loadWrappersLocked()
	return p
}

// Approvals returns the host approval store used when permissions.host_approval is enabled.
func (p *Pool) Approvals() *permissions.ApprovalStore {
	return p.approvals
}

// ConfigGeneration returns the monotonically increasing pool configuration generation counter.
func (p *Pool) ConfigGeneration() uint64 {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.gen
}

// Close shuts down any active upstream MCP sessions.
func (p *Pool) Close() error {
	p.mu.Lock()
	p.gen++
	oldSessions := make([]*mcp.ClientSession, 0, len(p.upstreamCache))
	for name, sess := range p.upstreamCache {
		oldSessions = append(oldSessions, sess)
		delete(p.upstreamCache, name)
	}
	p.mu.Unlock()

	for _, sess := range oldSessions {
		_ = sess.Close()
	}
	return nil
}

// Reload updates the pool's configuration, closes active upstream sessions, and refreshes wrappers.
func (p *Pool) Reload(cfg *registry.Config) {
	if cfg == nil {
		cfg = registry.Default()
	}
	p.mu.Lock()
	oldSessions := make([]*mcp.ClientSession, 0, len(p.upstreamCache))
	for name, sess := range p.upstreamCache {
		oldSessions = append(oldSessions, sess)
		delete(p.upstreamCache, name)
	}
	p.gen++
	p.cfg = cfg
	p.perms = permissions.New(cfg.EffectivePermissions())
	p.tools = make(map[string]pooledTool)
	p.upstreamHealth = make(map[string]UpstreamHealth)
	p.serverMu = make(map[string]*sync.Mutex)
	p.upstreamLoaded = false
	p.loadWrappersLocked()
	p.mu.Unlock()

	for _, sess := range oldSessions {
		_ = sess.Close()
	}
}

func (p *Pool) loadWrappersLocked() {
	for _, wt := range wrapper.BuildCommandTools(p.adapter, p.cfg.Wrappers.Commands) {
		tool := wt
		p.tools[tool.Name] = pooledTool{
			summary: ToolSummary{
				Name:        tool.Name,
				Source:      tool.Source,
				Description: tool.Description,
				Available:   tool.Available,
				Unavailable: tool.Unavailable,
				Risky:       tool.Risky,
			},
			schema:  tool.Schema,
			execute: tool.Execute,
		}
	}
	for _, wt := range wrapper.BuildOpenAPITools(p.cfg.Wrappers.OpenAPI, p.secrets) {
		tool := wt
		p.tools[tool.Name] = pooledTool{
			summary: ToolSummary{
				Name:        tool.Name,
				Source:      tool.Source,
				Description: tool.Description,
				Available:   tool.Available,
				Unavailable: tool.Unavailable,
				Risky:       tool.Risky,
			},
			schema:  tool.Schema,
			execute: tool.Execute,
		}
	}
}

func (p *Pool) registerUnavailableServerLocked(srv registry.ServerConfig, reason string) {
	name := "mcp:" + srv.Name
	p.tools[name] = pooledTool{
		summary: ToolSummary{
			Name:        name,
			Source:      "mcp:" + srv.Name,
			Description: fmt.Sprintf("Upstream MCP server %s", srv.Name),
			Available:   false,
			Unavailable: reason,
		},
		execute: func(ctx context.Context, args map[string]any) (string, error) {
			return "", fmt.Errorf("%s", reason)
		},
	}
}

// Search performs lazy-loading discovery across pooled tools.
func (p *Pool) Search(ctx context.Context, query string, limit int) []ToolSummary {
	p.ensureUpstreamDiscovered(ctx)
	if limit <= 0 {
		limit = 20
	}
	q := strings.ToLower(strings.TrimSpace(query))

	p.mu.RLock()
	defer p.mu.RUnlock()

	results := make([]ToolSummary, 0, len(p.tools))
	for _, t := range p.tools {
		if q == "" ||
			strings.Contains(strings.ToLower(t.summary.Name), q) ||
			strings.Contains(strings.ToLower(t.summary.Description), q) ||
			strings.Contains(strings.ToLower(t.summary.Source), q) {
			results = append(results, t.summary)
		}
	}
	sort.Slice(results, func(i, j int) bool { return results[i].Name < results[j].Name })
	if len(results) > limit {
		results = results[:limit]
	}
	return results
}

// Describe returns full metadata and input schema for one tool.
func (p *Pool) Describe(ctx context.Context, name string) (ToolDetail, bool) {
	p.ensureUpstreamDiscovered(ctx)
	p.mu.RLock()
	defer p.mu.RUnlock()

	t, ok := p.tools[name]
	if !ok {
		return ToolDetail{}, false
	}
	return ToolDetail{
		ToolSummary: t.summary,
		Schema:      t.schema,
		Fallbacks:   p.fallbacksForLocked(name),
	}, true
}

// Call executes a pooled tool with permission checks, audit logging, and fallback support.
func (p *Pool) Call(ctx context.Context, name string, args map[string]any, approved bool) (string, string, error) {
	return p.CallWithApproval(ctx, name, args, approved, "")
}

// CallWithApproval executes a pooled tool, enforcing argument-level rules and optional
// host-granted single-use approval tokens when permissions.host_approval is enabled.
func (p *Pool) CallWithApproval(ctx context.Context, name string, args map[string]any, approved bool, approvalToken string) (string, string, error) {
	p.ensureUpstreamDiscovered(ctx)

	p.mu.RLock()
	candidates := append([]string{name}, p.fallbacksForLocked(name)...)
	p.mu.RUnlock()

	recordAudit := func(entry audit.Entry) {
		if p.audit != nil {
			_ = p.audit.Record(entry)
		}
	}

	var lastErr error
	for _, candidate := range candidates {
		start := time.Now()
		p.mu.RLock()
		t, ok := p.tools[candidate]
		perms := p.perms
		p.mu.RUnlock()
		if !ok {
			lastErr = fmt.Errorf("tool %q not found in pool", candidate)
			continue
		}

		// Permission check before execution.
		hostReq := perms.HostApprovalRequired()
		checkApproved := approved
		if hostReq {
			checkApproved = false // never trust agent self-approval when host_approval is enabled
		}
		eval := perms.CheckWithArgs(candidate, args, t.summary.Risky, checkApproved)
		switch eval.Decision {
		case permissions.Deny:
			err := fmt.Errorf("permission denied for tool %q: %s", candidate, eval.Reason)
			recordAudit(audit.Entry{
				Tool:       candidate,
				Source:     t.summary.Source,
				Status:     "denied",
				DurationMs: time.Since(start).Milliseconds(),
				Args:       args,
				Error:      err.Error(),
			})
			return "", candidate, err
		case permissions.RequireApproval:
			if hostReq {
				if p.approvals == nil {
					err := fmt.Errorf("host approval store is not configured for %q", candidate)
					recordAudit(audit.Entry{
						Tool:       candidate,
						Source:     t.summary.Source,
						Status:     "approval_required",
						DurationMs: time.Since(start).Milliseconds(),
						Args:       args,
						Error:      err.Error(),
					})
					return "", candidate, err
				}
				argsHash := permissions.CanonicalArgsHash(args)
				if strings.TrimSpace(approvalToken) != "" {
					if cErr := p.approvals.ConsumeApproved(approvalToken, candidate, argsHash); cErr != nil {
						status := "approval_required"
						if strings.Contains(cErr.Error(), "denied by host") {
							status = "denied"
						}
						recordAudit(audit.Entry{
							Tool:       candidate,
							Source:     t.summary.Source,
							Status:     status,
							DurationMs: time.Since(start).Milliseconds(),
							Args:       args,
							Error:      cErr.Error(),
						})
						return "", candidate, cErr
					}
					// Valid host approval token consumed; proceed to execute.
				} else {
					req, rErr := p.approvals.RequestOrReuse(candidate, t.summary.Source, args, eval.Reason)
					var err error
					if rErr != nil {
						err = fmt.Errorf("host approval required for %q (%s); failed to record request: %v", candidate, eval.Reason, rErr)
					} else {
						err = fmt.Errorf("host approval required for %q (%s); ask the user to run 'amb approve grant %s' (or approve %s in the UI), then retry amb_call with approval_token=%q", candidate, eval.Reason, req.ID, req.ID, req.ID)
					}
					recordAudit(audit.Entry{
						Tool:       candidate,
						Source:     t.summary.Source,
						Status:     "approval_required",
						DurationMs: time.Since(start).Milliseconds(),
						Args:       args,
						Error:      err.Error(),
					})
					return "", candidate, err
				}
			} else {
				err := fmt.Errorf("tool %q is marked risky and requires explicit user approval (%s; re-call with approved=true after user confirmation)", candidate, eval.Reason)
				recordAudit(audit.Entry{
					Tool:       candidate,
					Source:     t.summary.Source,
					Status:     "approval_required",
					DurationMs: time.Since(start).Milliseconds(),
					Args:       args,
					Error:      err.Error(),
				})
				return "", candidate, err
			}
		}

		if !t.summary.Available {
			lastErr = fmt.Errorf("%s", t.summary.Unavailable)
			recordAudit(audit.Entry{
				Tool:       candidate,
				Source:     t.summary.Source,
				Status:     "unavailable",
				DurationMs: time.Since(start).Milliseconds(),
				Args:       args,
				Error:      lastErr.Error(),
			})
			continue
		}

		out, err := t.execute(ctx, args)
		if err != nil {
			lastErr = err
			recordAudit(audit.Entry{
				Tool:       candidate,
				Source:     t.summary.Source,
				Status:     "error",
				DurationMs: time.Since(start).Milliseconds(),
				Args:       args,
				Error:      err.Error(),
			})
			continue
		}

		recordAudit(audit.Entry{
			Tool:       candidate,
			Source:     t.summary.Source,
			Status:     "ok",
			DurationMs: time.Since(start).Milliseconds(),
			Args:       args,
		})
		return out, candidate, nil
	}

	if lastErr == nil {
		lastErr = fmt.Errorf("tool %q not found", name)
	}
	return "", name, lastErr
}

func (p *Pool) fallbacksForLocked(name string) []string {
	var out []string
	if p.cfg != nil && p.cfg.Fallbacks != nil {
		out = append(out, p.cfg.Fallbacks[name]...)
	}
	for _, cw := range p.cfg.Wrappers.Commands {
		if "cmd:"+cw.Name == name && cw.FallbackTo != "" {
			out = append(out, cw.FallbackTo)
		}
	}
	return out
}

func extractMCPResultText(res *mcp.CallToolResult) string {
	if res == nil {
		return ""
	}
	parts := make([]string, 0, len(res.Content))
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			parts = append(parts, tc.Text)
		} else if b, err := json.Marshal(c); err == nil {
			parts = append(parts, string(b))
		}
	}
	return strings.Join(parts, "\n")
}
