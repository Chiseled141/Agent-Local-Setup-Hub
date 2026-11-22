package pool

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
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
	mu      sync.RWMutex
	cfg     *registry.Config
	adapter platform.Adapter
	secrets platform.SecretStore
	perms   *permissions.Evaluator
	audit   *audit.Logger
	mem     *memory.Store

	tools         map[string]pooledTool
	upstreamCache map[string]*mcp.ClientSession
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
	p := &Pool{
		cfg:           cfg,
		adapter:       adapter,
		secrets:       secrets,
		perms:         permissions.New(cfg.Permissions),
		audit:         auditLog,
		mem:           memStore,
		tools:         make(map[string]pooledTool),
		upstreamCache: make(map[string]*mcp.ClientSession),
	}
	p.loadWrappersLocked()
	return p
}

// Close shuts down any active upstream MCP sessions.
func (p *Pool) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	for name, sess := range p.upstreamCache {
		_ = sess.Close()
		delete(p.upstreamCache, name)
	}
	return nil
}

// Reload updates the pool's configuration and refreshes wrappers.
func (p *Pool) Reload(cfg *registry.Config) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cfg = cfg
	p.perms = permissions.New(cfg.Permissions)
	p.tools = make(map[string]pooledTool)
	p.upstreamLoaded = false
	p.loadWrappersLocked()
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

// ensureUpstreamDiscovered lazily connects to enabled upstream MCP servers on first search/call.
func (p *Pool) ensureUpstreamDiscovered(ctx context.Context) {
	p.mu.Lock()
	if p.upstreamLoaded {
		p.mu.Unlock()
		return
	}
	servers := append([]registry.ServerConfig{}, p.cfg.Servers...)
	p.upstreamLoaded = true
	p.mu.Unlock()

	for _, srv := range servers {
		if !srv.Enabled {
			continue
		}
		if srv.Transport != "" && srv.Transport != "stdio" {
			// Placeholder for non-stdio transports not yet reachable locally.
			p.registerUnavailableServer(srv, fmt.Sprintf("unavailable here: transport %q not supported for upstream pooling yet", srv.Transport))
			continue
		}
		binPath, ok := p.adapter.LookPath(srv.Command)
		if !ok {
			p.registerUnavailableServer(srv, fmt.Sprintf("unavailable here: upstream binary %q not found in PATH", srv.Command))
			continue
		}

		cmd := exec.CommandContext(context.Background(), binPath, srv.Args...)
		cmd.Env = os.Environ()
		for k, v := range srv.Env {
			resolved, err := platform.ResolveSecretRefs(v, p.secrets)
			if err != nil {
				p.registerUnavailableServer(srv, fmt.Sprintf("unavailable here: secret resolution failed for %s: %v", k, err))
				cmd = nil
				break
			}
			cmd.Env = append(cmd.Env, k+"="+resolved)
		}
		if cmd == nil {
			continue
		}

		client := mcp.NewClient(&mcp.Implementation{Name: "amb-pool-client", Version: Version}, nil)
		connCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		session, err := client.Connect(connCtx, &mcp.CommandTransport{Command: cmd}, nil)
		cancel()
		if err != nil {
			p.registerUnavailableServer(srv, fmt.Sprintf("unavailable here: failed to connect to upstream %q: %v", srv.Name, err))
			continue
		}

		listCtx, listCancel := context.WithTimeout(ctx, 10*time.Second)
		listed, err := session.ListTools(listCtx, &mcp.ListToolsParams{})
		listCancel()
		if err != nil {
			_ = session.Close()
			p.registerUnavailableServer(srv, fmt.Sprintf("unavailable here: failed to list tools from %q: %v", srv.Name, err))
			continue
		}

		p.mu.Lock()
		p.upstreamCache[srv.Name] = session
		for _, t := range listed.Tools {
			upstreamToolName := t.Name
			pooledName := fmt.Sprintf("mcp:%s:%s", srv.Name, t.Name)
			sess := session
			p.tools[pooledName] = pooledTool{
				summary: ToolSummary{
					Name:        pooledName,
					Source:      "mcp:" + srv.Name,
					Description: t.Description,
					Available:   true,
				},
				schema: t.InputSchema,
				execute: func(callCtx context.Context, args map[string]any) (string, error) {
					res, err := sess.CallTool(callCtx, &mcp.CallToolParams{
						Name:      upstreamToolName,
						Arguments: args,
					})
					if err != nil {
						return "", err
					}
					return extractMCPResultText(res), nil
				},
			}
		}
		p.mu.Unlock()
	}
}

func (p *Pool) registerUnavailableServer(srv registry.ServerConfig, reason string) {
	p.mu.Lock()
	defer p.mu.Unlock()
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
	p.ensureUpstreamDiscovered(ctx)

	p.mu.RLock()
	candidates := append([]string{name}, p.fallbacksForLocked(name)...)
	p.mu.RUnlock()

	var lastErr error
	for _, candidate := range candidates {
		start := time.Now()
		p.mu.RLock()
		t, ok := p.tools[candidate]
		p.mu.RUnlock()
		if !ok {
			lastErr = fmt.Errorf("tool %q not found in pool", candidate)
			continue
		}

		// Permission check before execution.
		decision := p.perms.Check(candidate, t.summary.Risky, approved)
		switch decision {
		case permissions.Deny:
			err := fmt.Errorf("permission denied for tool %q (add it to permissions.allow in config.yaml)", candidate)
			_ = p.audit.Record(audit.Entry{
				Tool:       candidate,
				Source:     t.summary.Source,
				Status:     "denied",
				DurationMs: time.Since(start).Milliseconds(),
				Args:       args,
				Error:      err.Error(),
			})
			return "", candidate, err
		case permissions.RequireApproval:
			err := fmt.Errorf("tool %q is marked risky and requires explicit user approval (re-call with approved=true after user confirmation)", candidate)
			_ = p.audit.Record(audit.Entry{
				Tool:       candidate,
				Source:     t.summary.Source,
				Status:     "approval_required",
				DurationMs: time.Since(start).Milliseconds(),
				Args:       args,
				Error:      err.Error(),
			})
			return "", candidate, err
		}

		if !t.summary.Available {
			lastErr = fmt.Errorf("%s", t.summary.Unavailable)
			_ = p.audit.Record(audit.Entry{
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
			_ = p.audit.Record(audit.Entry{
				Tool:       candidate,
				Source:     t.summary.Source,
				Status:     "error",
				DurationMs: time.Since(start).Milliseconds(),
				Args:       args,
				Error:      err.Error(),
			})
			continue
		}

		_ = p.audit.Record(audit.Entry{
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
