package pool

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
)

// UpstreamHealth summarizes the connection state and tool count of an upstream MCP server.
type UpstreamHealth struct {
	Name        string    `json:"name"`
	Transport   string    `json:"transport"`
	Status      string    `json:"status"` // "connected", "unavailable", "disabled", "error"
	ToolCount   int       `json:"tool_count"`
	Error       string    `json:"error,omitempty"`
	LastChecked time.Time `json:"last_checked,omitempty"`
	Reconnects  int       `json:"reconnects,omitempty"`
}

type upstreamDiscovered struct {
	srv     registry.ServerConfig
	session *mcp.ClientSession
	tools   []*mcp.Tool
	err     error
}

type headerRoundTripper struct {
	base    http.RoundTripper
	headers map[string]string
}

func (rt headerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	for k, v := range rt.headers {
		clone.Header.Set(k, v)
	}
	base := rt.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(clone)
}

func normalizeTransport(t string) string {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "", "stdio":
		return "stdio"
	case "http":
		return "http"
	default:
		return strings.ToLower(strings.TrimSpace(t))
	}
}

func serverTimeout(srv registry.ServerConfig, fallback time.Duration) time.Duration {
	if srv.TimeoutSeconds > 0 {
		return time.Duration(srv.TimeoutSeconds) * time.Second
	}
	return fallback
}

// SetUpstreamHTTPClient configures a custom HTTP client (primarily for tests) used as the
// base transport for upstream HTTP MCP servers.
func (p *Pool) SetUpstreamHTTPClient(client *http.Client) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.httpClient = client
}

// UpstreamStatus returns a snapshot of upstream MCP server health sorted by server name.
func (p *Pool) UpstreamStatus() []UpstreamHealth {
	p.mu.RLock()
	defer p.mu.RUnlock()

	out := make([]UpstreamHealth, 0, len(p.upstreamHealth))
	for _, h := range p.upstreamHealth {
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Name < out[j].Name
	})
	return out
}

// ensureUpstreamDiscovered lazily connects to all enabled upstream MCP servers in parallel.
func (p *Pool) ensureUpstreamDiscovered(ctx context.Context) {
	p.mu.RLock()
	loaded := p.upstreamLoaded
	p.mu.RUnlock()
	if loaded {
		return
	}

	p.discoverMu.Lock()
	defer p.discoverMu.Unlock()

	p.mu.RLock()
	if p.upstreamLoaded {
		p.mu.RUnlock()
		return
	}
	servers := append([]registry.ServerConfig(nil), p.cfg.Servers...)
	startGen := p.gen
	baseHTTPClient := p.httpClient
	p.mu.RUnlock()

	results := make([]upstreamDiscovered, len(servers))
	var wg sync.WaitGroup
	for i, srv := range servers {
		if !srv.Enabled {
			results[i] = upstreamDiscovered{srv: srv}
			continue
		}
		wg.Add(1)
		go func(idx int, s registry.ServerConfig) {
			defer wg.Done()
			sess, err := p.connectUpstreamServer(ctx, s, baseHTTPClient)
			if err != nil {
				results[idx] = upstreamDiscovered{srv: s, err: err}
				return
			}
			listCtx, listCancel := context.WithTimeout(ctx, serverTimeout(s, 10*time.Second))
			listed, listErr := sess.ListTools(listCtx, &mcp.ListToolsParams{})
			listCancel()
			if listErr != nil {
				_ = sess.Close()
				results[idx] = upstreamDiscovered{
					srv: s,
					err: fmt.Errorf("unavailable here: failed to list tools from %q: %v", s.Name, listErr),
				}
				return
			}
			results[idx] = upstreamDiscovered{
				srv:     s,
				session: sess,
				tools:   listed.Tools,
			}
		}(i, srv)
	}
	wg.Wait()

	p.mu.Lock()
	if p.gen != startGen {
		p.mu.Unlock()
		for _, r := range results {
			if r.session != nil {
				_ = r.session.Close()
			}
		}
		return
	}

	now := time.Now().UTC()
	for _, r := range results {
		tr := normalizeTransport(r.srv.Transport)
		if !r.srv.Enabled {
			p.upstreamHealth[r.srv.Name] = UpstreamHealth{
				Name:        r.srv.Name,
				Transport:   tr,
				Status:      "disabled",
				LastChecked: now,
			}
			continue
		}
		if r.err != nil {
			p.upstreamHealth[r.srv.Name] = UpstreamHealth{
				Name:        r.srv.Name,
				Transport:   tr,
				Status:      "unavailable",
				Error:       r.err.Error(),
				LastChecked: now,
			}
			p.registerUnavailableServerLocked(r.srv, r.err.Error())
			continue
		}

		p.serverMu[r.srv.Name] = &sync.Mutex{}
		p.upstreamCache[r.srv.Name] = r.session
		p.upstreamHealth[r.srv.Name] = UpstreamHealth{
			Name:        r.srv.Name,
			Transport:   tr,
			Status:      "connected",
			ToolCount:   len(r.tools),
			LastChecked: now,
		}
		for _, t := range r.tools {
			srvCfg := r.srv
			upstreamToolName := t.Name
			pooledName := fmt.Sprintf("mcp:%s:%s", srvCfg.Name, t.Name)
			p.tools[pooledName] = pooledTool{
				summary: ToolSummary{
					Name:        pooledName,
					Source:      "mcp:" + srvCfg.Name,
					Description: t.Description,
					Available:   true,
				},
				schema: t.InputSchema,
				execute: func(callCtx context.Context, args map[string]any) (string, error) {
					return p.callUpstreamTool(callCtx, srvCfg, startGen, upstreamToolName, args)
				},
			}
		}
	}
	p.upstreamLoaded = true
	p.mu.Unlock()
}

func (p *Pool) connectUpstreamServer(ctx context.Context, srv registry.ServerConfig, baseHTTPClient *http.Client) (*mcp.ClientSession, error) {
	tr := normalizeTransport(srv.Transport)
	connTimeout := serverTimeout(srv, 10*time.Second)

	switch tr {
	case "stdio":
		binPath, ok := p.adapter.LookPath(srv.Command)
		if !ok {
			return nil, fmt.Errorf("unavailable here: upstream binary %q not found in PATH", srv.Command)
		}
		sandboxMode, err := platform.ParseSandboxMode(srv.Sandbox.Mode)
		if err != nil {
			return nil, fmt.Errorf("unavailable here: invalid sandbox config for %q: %v", srv.Name, err)
		}
		policy := platform.SandboxPolicy{
			Mode:         sandboxMode,
			WorkDir:      srv.Sandbox.WorkDir,
			WritePaths:   srv.Sandbox.WritePaths,
			AllowNetwork: srv.Sandbox.AllowNetwork,
		}
		cmd, err := platform.ConfineCommand(context.Background(), policy, binPath, srv.Args...)
		if err != nil {
			return nil, fmt.Errorf("unavailable here: sandbox confinement failed for %q: %v", srv.Name, err)
		}
		cmd.Env = os.Environ()
		for k, v := range srv.Env {
			resolved, err := platform.ResolveSecretRefs(v, p.secrets)
			if err != nil {
				return nil, fmt.Errorf("unavailable here: secret resolution failed for %s: %v", k, err)
			}
			cmd.Env = append(cmd.Env, k+"="+resolved)
		}
		client := mcp.NewClient(&mcp.Implementation{Name: "amb-pool-client", Version: Version}, nil)
		connCtx, cancel := context.WithTimeout(ctx, connTimeout)
		defer cancel()
		sess, err := client.Connect(connCtx, &mcp.CommandTransport{Command: cmd}, nil)
		if err != nil {
			return nil, fmt.Errorf("unavailable here: failed to connect to upstream %q: %v", srv.Name, err)
		}
		return sess, nil

	case "http":
		rawURL := strings.TrimSpace(srv.URL)
		if rawURL == "" {
			return nil, fmt.Errorf("unavailable here: upstream HTTP server %q missing url", srv.Name)
		}
		u, err := url.Parse(rawURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, fmt.Errorf("unavailable here: invalid HTTP URL %q for upstream %q", rawURL, srv.Name)
		}
		resolvedHeaders := make(map[string]string, len(srv.Headers))
		for k, v := range srv.Headers {
			resolved, err := platform.ResolveSecretRefs(v, p.secrets)
			if err != nil {
				return nil, fmt.Errorf("unavailable here: secret resolution failed for header %s: %v", k, err)
			}
			resolvedHeaders[k] = resolved
		}
		var baseRT http.RoundTripper
		if baseHTTPClient != nil {
			baseRT = baseHTTPClient.Transport
		}
		hc := &http.Client{
			Transport: headerRoundTripper{
				base:    baseRT,
				headers: resolvedHeaders,
			},
		}
		client := mcp.NewClient(&mcp.Implementation{Name: "amb-pool-client", Version: Version}, nil)
		connCtx, cancel := context.WithTimeout(ctx, connTimeout)
		defer cancel()
		sess, err := client.Connect(connCtx, &mcp.StreamableClientTransport{
			Endpoint:             rawURL,
			HTTPClient:           hc,
			DisableStandaloneSSE: true,
			MaxRetries:           1,
		}, nil)
		if err != nil {
			return nil, fmt.Errorf("unavailable here: failed to connect to HTTP upstream %q: %v", srv.Name, err)
		}
		return sess, nil

	default:
		return nil, fmt.Errorf("unavailable here: transport %q not supported for upstream pooling", srv.Transport)
	}
}

func (p *Pool) callUpstreamTool(
	ctx context.Context,
	srv registry.ServerConfig,
	expectedGen uint64,
	upstreamToolName string,
	args map[string]any,
) (string, error) {
	p.mu.RLock()
	if p.gen != expectedGen {
		p.mu.RUnlock()
		return "", fmt.Errorf("upstream server %q was reloaded; retry the tool call", srv.Name)
	}
	sess := p.upstreamCache[srv.Name]
	smu := p.serverMu[srv.Name]
	p.mu.RUnlock()

	callTimeout := serverTimeout(srv, 30*time.Second)

	var firstErr error
	if sess != nil {
		attemptCtx, cancel := context.WithTimeout(ctx, callTimeout)
		res, err := sess.CallTool(attemptCtx, &mcp.CallToolParams{
			Name:      upstreamToolName,
			Arguments: args,
		})
		cancel()
		if err == nil {
			return extractMCPResultText(res), nil
		}
		if ctx.Err() != nil {
			return "", err
		}
		firstErr = err
	} else {
		firstErr = fmt.Errorf("upstream session %q not connected", srv.Name)
	}

	if smu == nil {
		return "", firstErr
	}

	smu.Lock()
	p.mu.RLock()
	if p.gen != expectedGen {
		p.mu.RUnlock()
		smu.Unlock()
		return "", fmt.Errorf("upstream server %q was reloaded; retry the tool call", srv.Name)
	}
	curSess := p.upstreamCache[srv.Name]
	baseHTTPClient := p.httpClient
	p.mu.RUnlock()

	if curSess == nil || curSess == sess {
		newSess, connErr := p.connectUpstreamServer(ctx, srv, baseHTTPClient)
		if connErr != nil {
			p.mu.Lock()
			if p.gen == expectedGen {
				h := p.upstreamHealth[srv.Name]
				h.Status = "error"
				h.Error = connErr.Error()
				h.LastChecked = time.Now().UTC()
				p.upstreamHealth[srv.Name] = h
			}
			p.mu.Unlock()
			smu.Unlock()
			return "", fmt.Errorf("%w (reconnect failed: %v)", firstErr, connErr)
		}

		p.mu.Lock()
		if p.gen != expectedGen {
			p.mu.Unlock()
			smu.Unlock()
			_ = newSess.Close()
			return "", fmt.Errorf("upstream server %q was reloaded; retry the tool call", srv.Name)
		}
		p.upstreamCache[srv.Name] = newSess
		h := p.upstreamHealth[srv.Name]
		h.Status = "connected"
		h.Error = ""
		h.Reconnects++
		h.LastChecked = time.Now().UTC()
		p.upstreamHealth[srv.Name] = h
		p.mu.Unlock()

		if sess != nil && sess != newSess {
			_ = sess.Close()
		}
		curSess = newSess
	}
	smu.Unlock()

	retryCtx, cancel := context.WithTimeout(ctx, callTimeout)
	res, retryErr := curSess.CallTool(retryCtx, &mcp.CallToolParams{
		Name:      upstreamToolName,
		Arguments: args,
	})
	cancel()
	if retryErr != nil {
		return "", retryErr
	}
	return extractMCPResultText(res), nil
}
