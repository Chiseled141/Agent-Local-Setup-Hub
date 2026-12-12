package web

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/audit"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/doctor"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/hub"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/installer"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/memory"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/permissions"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/plugins"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/pool"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/projects"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/rules"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/skills"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/supervision"
)

//go:embed index.html styles/design-system.css scripts/ui-primitives.js scripts/highcharts.js icons/*.svg
var Assets embed.FS

// ValidateLoopbackHost ensures amb never binds to a non-localhost address.
func ValidateLoopbackHost(host string) error {
	h := strings.TrimSpace(host)
	if h == "localhost" || h == "127.0.0.1" || h == "::1" {
		return nil
	}
	ip := net.ParseIP(h)
	if ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("refusing to bind to non-loopback host %q: amb is strictly local-only", host)
}

// NewDesktopHandler creates an in-process handler for the native Wails desktop WebView.
// Requests never leave the local process (no TCP listener), so bearer auth is bypassed
// and /api/mode reports desktop=true so the UI enables native window framing.
func NewDesktopHandler(
	p platform.Adapter,
	toolPool *pool.Pool,
	auditLog *audit.Logger,
) http.Handler {
	return newHandler(p, toolPool, auditLog, "", nil, true)
}

// NewHandler creates the localhost settings page + token-authenticated JSON API.
func NewHandler(
	p platform.Adapter,
	toolPool *pool.Pool,
	auditLog *audit.Logger,
	token string,
	mcpHandler http.Handler,
) http.Handler {
	return newHandler(p, toolPool, auditLog, token, mcpHandler, false)
}

func newHandler(
	p platform.Adapter,
	toolPool *pool.Pool,
	auditLog *audit.Logger,
	token string,
	mcpHandler http.Handler,
	desktopMode bool,
) http.Handler {
	mux := http.NewServeMux()

	serveAsset := func(assetPath, contentType string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			data, err := Assets.ReadFile(assetPath)
			if err != nil {
				http.Error(w, "ui asset missing", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", contentType)
			_, _ = w.Write(data)
		}
	}

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		serveAsset("index.html", "text/html; charset=utf-8")(w, r)
	})
	mux.HandleFunc("/styles/design-system.css", serveAsset("styles/design-system.css", "text/css; charset=utf-8"))
	mux.HandleFunc("/scripts/ui-primitives.js", serveAsset("scripts/ui-primitives.js", "application/javascript; charset=utf-8"))
	mux.HandleFunc("/scripts/highcharts.js", serveAsset("scripts/highcharts.js", "application/javascript; charset=utf-8"))
	mux.HandleFunc("/icons/", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/icons/")
		if name == "" || strings.Contains(name, "/") || strings.Contains(name, "..") || !strings.HasSuffix(name, ".svg") {
			http.NotFound(w, r)
			return
		}
		data, err := Assets.ReadFile("icons/" + name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
		_, _ = w.Write(data)
	})

	mux.HandleFunc("/api/mode", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"desktop": desktopMode,
			"os":      p.OS(),
		})
	})

	requireAuth := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if desktopMode {
				next(w, r)
				return
			}
			if token == "" {
				http.Error(w, "HTTP bearer token is required", http.StatusUnauthorized)
				return
			}
			auth := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			if auth == r.Header.Get("Authorization") || subtle.ConstantTimeCompare([]byte(auth), []byte(token)) != 1 {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			next(w, r)
		}
	}

	mux.HandleFunc("/api/student", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		dir, err := p.ConfigDir()
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		var result any
		switch r.Method {
		case http.MethodGet:
			var selected *supervision.Target
			selected, err = supervision.Selected(dir)
			if err == nil {
				var socket string
				socket, err = platform.CodexControlSocket(p)
				result = map[string]any{"selected": selected, "default_socket": socket}
			}
		case http.MethodPost:
			var req struct {
				Action, Socket string
				ThreadID       string `json:"thread_id"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
				http.Error(w, "invalid student request", 400)
				return
			}
			switch req.Action {
			case "list":
				result, err = supervision.ListStudents(r.Context(), req.Socket)
			case "connect":
				result, err = supervision.Select(r.Context(), dir, req.Socket, req.ThreadID)
			default:
				http.Error(w, "unknown student action", 400)
				return
			}
		case http.MethodDelete:
			err = supervision.Disconnect(dir)
			result = map[string]bool{"disconnected": err == nil}
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		writeJSON(w, result)
	}))

	mux.HandleFunc("/api/config", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		cfgDir, err := p.ConfigDir()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		switch r.Method {
		case http.MethodGet:
			cfg, err := registry.Load(cfgDir)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			// Never expose the HTTP token back through the API.
			safe := *cfg
			safe.HTTP.Token = ""
			writeJSON(w, safe)
		case http.MethodPut:
			var next registry.Config
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&next); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			existing, _ := registry.Load(cfgDir)
			next.HTTP.Token = existing.HTTP.Token
			// Only hub activation may change the active restrictions.
			next.ActiveHub = existing.ActiveHub
			if err := ValidateLoopbackHost(next.HTTP.Host); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if err := registry.Save(cfgDir, &next); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			if toolPool != nil {
				toolPool.Reload(&next)
			}
			writeJSON(w, map[string]string{"status": "saved"})
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))

	mux.HandleFunc("/api/doctor", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, doctor.Run(p))
	}))

	mux.HandleFunc("/api/agents/detect", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		cfg := loadOptionalConfig(p)
		var custom []registry.CustomAgentConfig
		if cfg != nil {
			custom = cfg.CustomAgents
		}
		writeJSON(w, installer.DetectAllWithCustom(p, custom))
	}))

	mux.HandleFunc("/api/agents/running", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		items, _ := p.ListRunningAgents(ctx)
		if items == nil {
			items = []platform.RunningAgent{}
		}
		writeJSON(w, items)
	}))

	mux.HandleFunc("/api/agents/custom", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		cfgDir, err := p.ConfigDir()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		cfg, err := registry.Load(cfgDir)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		switch r.Method {
		case http.MethodGet:
			list := cfg.CustomAgents
			if list == nil {
				list = []registry.CustomAgentConfig{}
			}
			writeJSON(w, list)
		case http.MethodPost:
			var req struct {
				AdoptID    string `json:"adopt_id"`
				ID         string `json:"id"`
				Name       string `json:"name"`
				Format     string `json:"format"`
				ConfigPath string `json:"config_path"`
				MCPKey     string `json:"mcp_key"`
				Binary     string `json:"binary"`
				SkillsDir  string `json:"skills_dir"`
				Icon       string `json:"icon"`
				Mono       *bool  `json:"mono"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			var candidate registry.CustomAgentConfig
			if adoptID := strings.TrimSpace(req.AdoptID); adoptID != "" {
				probed, ok := installer.ProbeToCustomAgent(p, adoptID)
				if !ok {
					http.Error(w, fmt.Sprintf("unknown or non-adoptable platform %q", adoptID), http.StatusBadRequest)
					return
				}
				candidate = probed
			}
			if strings.TrimSpace(req.ID) != "" {
				candidate.ID = req.ID
			}
			if strings.TrimSpace(req.Name) != "" {
				candidate.Name = req.Name
			}
			if strings.TrimSpace(req.Format) != "" {
				candidate.Format = req.Format
			}
			if strings.TrimSpace(req.ConfigPath) != "" {
				candidate.ConfigPath = req.ConfigPath
			}
			if strings.TrimSpace(req.MCPKey) != "" {
				candidate.MCPKey = req.MCPKey
			}
			if strings.TrimSpace(req.Binary) != "" {
				candidate.Binary = req.Binary
			}
			if strings.TrimSpace(req.SkillsDir) != "" {
				candidate.SkillsDir = req.SkillsDir
			}
			if strings.TrimSpace(req.Icon) != "" {
				candidate.Icon = req.Icon
			}
			if req.Mono != nil {
				candidate.Mono = *req.Mono
			}

			valid, err := installer.ValidateCustomAgent(candidate)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			updated := false
			for i := range cfg.CustomAgents {
				if strings.EqualFold(cfg.CustomAgents[i].ID, valid.ID) {
					cfg.CustomAgents[i] = valid
					updated = true
					break
				}
			}
			if !updated {
				cfg.CustomAgents = append(cfg.CustomAgents, valid)
			}
			if err := registry.Save(cfgDir, cfg); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			writeJSON(w, valid)
		case http.MethodDelete:
			id := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("id")))
			if id == "" {
				http.Error(w, "id is required", http.StatusBadRequest)
				return
			}
			filtered := make([]registry.CustomAgentConfig, 0, len(cfg.CustomAgents))
			found := false
			for _, c := range cfg.CustomAgents {
				if strings.EqualFold(c.ID, id) {
					found = true
					continue
				}
				filtered = append(filtered, c)
			}
			if !found {
				http.Error(w, fmt.Sprintf("custom agent %q not found", id), http.StatusNotFound)
				return
			}
			cfg.CustomAgents = filtered
			if err := registry.Save(cfgDir, cfg); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			writeJSON(w, map[string]string{
				"status": "deleted",
				"id":     id,
			})
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))

	mux.HandleFunc("/api/tools", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if toolPool == nil {
			writeJSON(w, []pool.ToolSummary{})
			return
		}
		writeJSON(w, toolPool.Search(r.Context(), "", 500))
	}))

	mux.HandleFunc("/api/env", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		rep, err := p.ScanEnvironment()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, rep)
	}))

	mux.HandleFunc("/api/usage", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		summary, err := auditLog.Summarize(r.URL.Query().Get("range"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, summary)
	}))

	mux.HandleFunc("/api/rules/sync", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		cfgDir, err := p.ConfigDir()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		cfg, err := registry.Load(cfgDir)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		res, err := rules.Sync(p, cfg.Rules, false)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, res)
	}))

	mux.HandleFunc("/api/install", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Agents []string `json:"agents"`
			DryRun bool     `json:"dry_run"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req)
		var custom []registry.CustomAgentConfig
		if cfg := loadOptionalConfig(p); cfg != nil {
			custom = cfg.CustomAgents
		}
		opts := installer.Options{
			Agents:     req.Agents,
			DryRun:     req.DryRun,
			IncludeAll: len(req.Agents) > 0,
			PreferCLI:  false,
		}
		if desktopMode {
			cli, err := platform.DesktopCLIPath(p)
			if err != nil {
				http.Error(w, err.Error(), http.StatusServiceUnavailable)
				return
			}
			opts.AmbBinary = cli
		}
		res, err := installer.InstallWithCustom(p, custom, opts)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, res)
	}))

	mux.HandleFunc("/api/uninstall", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Agents []string `json:"agents"`
			DryRun bool     `json:"dry_run"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req)
		var custom []registry.CustomAgentConfig
		if cfg := loadOptionalConfig(p); cfg != nil {
			custom = cfg.CustomAgents
		}
		res, err := installer.UninstallWithCustom(p, custom, installer.Options{
			Agents:    req.Agents,
			DryRun:    req.DryRun,
			PreferCLI: false,
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, res)
	}))

	mux.HandleFunc("/api/mcp/discover", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		cfg := loadOptionalConfig(p)
		writeJSON(w, installer.DiscoverPlatformMCPServers(p, cfg))
	}))

	mux.HandleFunc("/api/mcp/import", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Servers   []registry.ServerConfig `json:"servers"`
			Snippet   string                  `json:"snippet"`
			Overwrite bool                    `json:"overwrite"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		candidates := append([]registry.ServerConfig(nil), req.Servers...)
		if strings.TrimSpace(req.Snippet) != "" {
			parsed, err := installer.ParseMCPJSONSnippet(req.Snippet)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			candidates = append(candidates, parsed...)
		}
		if len(candidates) == 0 {
			http.Error(w, "no MCP servers provided to import", http.StatusBadRequest)
			return
		}

		cfgDir, err := p.ConfigDir()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		cfg, err := registry.Load(cfgDir)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		existingIdx := make(map[string]int, len(cfg.Servers))
		for i, s := range cfg.Servers {
			existingIdx[strings.ToLower(strings.TrimSpace(s.Name))] = i
		}

		var (
			imported []string
			skipped  []string
		)
		for _, srv := range candidates {
			srv.Name = strings.TrimSpace(srv.Name)
			if srv.Name == "" || strings.EqualFold(srv.Name, "amb") {
				if srv.Name != "" {
					skipped = append(skipped, srv.Name)
				}
				continue
			}
			tr := strings.ToLower(strings.TrimSpace(srv.Transport))
			if tr == "" {
				if strings.TrimSpace(srv.URL) != "" {
					tr = "http"
				} else {
					tr = "stdio"
				}
			}
			srv.Transport = tr
			srv.Enabled = true
			if tr == "http" {
				if strings.TrimSpace(srv.URL) == "" {
					http.Error(w, fmt.Sprintf("server %q (http) requires url", srv.Name), http.StatusBadRequest)
					return
				}
			} else {
				srv.Transport = "stdio"
				if strings.TrimSpace(srv.Command) == "" {
					http.Error(w, fmt.Sprintf("server %q (stdio) requires command", srv.Name), http.StatusBadRequest)
					return
				}
			}

			key := strings.ToLower(srv.Name)
			if idx, exists := existingIdx[key]; exists {
				if !req.Overwrite {
					skipped = append(skipped, srv.Name)
					continue
				}
				cfg.Servers[idx] = srv
				imported = append(imported, srv.Name)
				continue
			}
			existingIdx[key] = len(cfg.Servers)
			cfg.Servers = append(cfg.Servers, srv)
			imported = append(imported, srv.Name)
		}

		if len(imported) > 0 {
			if err := registry.Save(cfgDir, cfg); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			reloadPoolFromDisk(p, toolPool)
		}
		if imported == nil {
			imported = []string{}
		}
		if skipped == nil {
			skipped = []string{}
		}
		writeJSON(w, map[string]any{
			"imported": imported,
			"skipped":  skipped,
			"count":    len(imported),
		})
	}))

	mux.HandleFunc("/api/memory", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		memPath, err := p.MemoryPath()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		store := memory.New(memPath)
		switch r.Method {
		case http.MethodGet:
			notes, err := store.List()
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			writeJSON(w, map[string]any{
				"safety_notice": memory.SafetyNotice,
				"notes":         notes,
			})
		case http.MethodPost:
			var req struct {
				Title string   `json:"title"`
				Body  string   `json:"body"`
				Tags  []string `json:"tags"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			note, err := store.Add(req.Title, req.Body, req.Tags)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			writeJSON(w, note)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))

	mux.HandleFunc("/api/skills", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			customRoots := customSkillRootsMap(loadOptionalConfig(p))
			listed, err := skills.ListWithCustomRoots(p, customRoots)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			writeJSON(w, listed)
		case http.MethodPost:
			var req struct {
				Action      string `json:"action"`
				Slug        string `json:"slug"`
				Name        string `json:"name"`
				Description string `json:"description"`
				Content     string `json:"content"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10)).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			var (
				info *skills.SkillInfo
				err  error
			)
			if req.Action == "seed_amb" {
				info, err = skills.SeedBuiltinAmb(p)
			} else {
				info, err = skills.Save(p, req.Slug, req.Name, req.Description, req.Content)
			}
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			writeJSON(w, info)
		case http.MethodDelete:
			slug := strings.TrimSpace(r.URL.Query().Get("slug"))
			if err := skills.Delete(p, slug); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			writeJSON(w, map[string]string{"status": "deleted"})
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))

	mux.HandleFunc("/api/skills/scan", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		res, err := skills.ScanComputer(r.Context(), p)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, res)
	}))

	mux.HandleFunc("/api/skills/import", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Slug       string `json:"slug"`
			Agent      string `json:"agent"`
			SourcePath string `json:"source_path"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var (
			info *skills.SkillInfo
			err  error
		)
		if strings.TrimSpace(req.SourcePath) != "" {
			info, err = skills.ImportFromPath(p, req.SourcePath, req.Slug)
		} else {
			info, err = skills.ImportFromAgent(p, req.Slug, req.Agent)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, info)
	}))

	mux.HandleFunc("/api/skills/import-platform", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Platform string            `json:"platform"`
			Sources  map[string]string `json:"sources"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		res, err := skills.ImportSelected(r.Context(), p, req.Platform, req.Sources)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, res)
	}))

	mux.HandleFunc("/api/skills/sync", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Slugs   []string `json:"slugs"`
			Targets []string `json:"targets"`
			DryRun  bool     `json:"dry_run"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		res, err := skills.Sync(p, req.Slugs, req.Targets, req.DryRun)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, res)
	}))

	mux.HandleFunc("/api/skills/unsync", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Slug    string   `json:"slug"`
			Targets []string `json:"targets"`
			DryRun  bool     `json:"dry_run"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		res, err := skills.Unsync(p, req.Slug, req.Targets, req.DryRun)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, res)
	}))

	mux.HandleFunc("/api/hub", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		writeJSON(w, hub.DefaultCatalog())
	}))

	mux.HandleFunc("/api/plugins", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var cfg *registry.Config
		if cfgDir, err := p.ConfigDir(); err == nil {
			if loaded, err := registry.Load(cfgDir); err == nil {
				cfg = loaded
			}
		}
		writeJSON(w, plugins.DetectAll(p, cfg))
	}))

	mux.HandleFunc("/api/plugins/bundles", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		mgr := plugins.NewManager(p, nil)
		switch r.Method {
		case http.MethodGet:
			pluginsDir, err := p.PluginsDir()
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			bundles, err := mgr.ListInstalled()
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			writeJSON(w, map[string]any{
				"plugins_dir": pluginsDir,
				"bundles":     bundles,
			})
		case http.MethodPost:
			var req struct {
				Source string `json:"source"`
				Enable *bool  `json:"enable"`
				Force  bool   `json:"force"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			enable := true
			if req.Enable != nil {
				enable = *req.Enable
			}
			installed, warnings, err := mgr.Install(r.Context(), req.Source, plugins.InstallOptions{
				Enable: enable,
				Force:  req.Force,
			})
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if installed.Enabled {
				reloadPoolFromDisk(p, toolPool)
			}
			writeJSON(w, map[string]any{
				"plugin":   installed,
				"warnings": warnings,
			})
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))

	mux.HandleFunc("/api/plugins/bundles/toggle", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			ID      string `json:"id"`
			Enabled bool   `json:"enabled"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mgr := plugins.NewManager(p, nil)
		if req.Enabled {
			pl, warnings, err := mgr.Enable(req.ID)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			reloadPoolFromDisk(p, toolPool)
			writeJSON(w, map[string]any{
				"plugin":   pl,
				"warnings": warnings,
			})
			return
		}
		pl, err := mgr.Disable(req.ID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		reloadPoolFromDisk(p, toolPool)
		writeJSON(w, map[string]any{
			"plugin":   pl,
			"warnings": []string{},
		})
	}))

	mux.HandleFunc("/api/plugins/bundles/remove", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			ID string `json:"id"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mgr := plugins.NewManager(p, nil)
		if err := mgr.Remove(req.ID); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		reloadPoolFromDisk(p, toolPool)
		writeJSON(w, map[string]string{
			"status": "removed",
			"id":     req.ID,
		})
	}))

	mux.HandleFunc("/api/plugins/bundles/custom", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req plugins.CustomPluginInput
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mgr := plugins.NewManager(p, nil)
		installed, warnings, err := mgr.CreateCustom(r.Context(), req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if installed.Enabled {
			reloadPoolFromDisk(p, toolPool)
		}
		writeJSON(w, map[string]any{
			"plugin":   installed,
			"warnings": warnings,
		})
	}))

	mux.HandleFunc("/api/plugins/discover", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		discovered, err := plugins.NewManager(p, nil).DiscoverPlatformPlugins()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, discovered)
	}))

	mux.HandleFunc("/api/plugins/import", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			SourcePath string `json:"source_path"`
			ID         string `json:"id"`
			Enable     *bool  `json:"enable"`
			Force      bool   `json:"force"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		enable := true
		if req.Enable != nil {
			enable = *req.Enable
		}
		installed, warnings, err := plugins.NewManager(p, nil).ImportPlatformPlugin(r.Context(), req.SourcePath, req.ID, enable, req.Force)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if installed.Enabled {
			reloadPoolFromDisk(p, toolPool)
		}
		writeJSON(w, map[string]any{
			"plugin":   installed,
			"warnings": warnings,
		})
	}))

	mux.HandleFunc("/api/plugins/indexes", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		mgr := plugins.NewManager(p, nil)
		switch r.Method {
		case http.MethodGet:
			indexes, err := mgr.ListIndexes()
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			writeJSON(w, indexes)
		case http.MethodPost:
			var req struct {
				Source string `json:"source"`
				ID     string `json:"id"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			idx, err := mgr.AddIndex(r.Context(), req.Source, req.ID)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			writeJSON(w, idx)
		case http.MethodDelete:
			id := strings.TrimSpace(r.URL.Query().Get("id"))
			if err := mgr.RemoveIndex(id); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			writeJSON(w, map[string]string{
				"status": "deleted",
				"id":     id,
			})
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))

	mux.HandleFunc("/api/plugins/indexes/refresh", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			ID string `json:"id"`
		}
		if r.Body != nil {
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}
		indexes, err := plugins.NewManager(p, nil).RefreshIndexes(r.Context(), req.ID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, indexes)
	}))

	mux.HandleFunc("/api/approvals", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		appPath, err := p.ApprovalsPath()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		store := permissions.NewApprovalStore(appPath)
		switch r.Method {
		case http.MethodGet:
			list, err := store.List()
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			writeJSON(w, list)
		case http.MethodDelete:
			removed, err := store.ClearHistory()
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			writeJSON(w, map[string]any{
				"status":  "cleared",
				"removed": removed,
			})
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))

	mux.HandleFunc("/api/approvals/decide", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			ID       string `json:"id"`
			Decision string `json:"decision"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		appPath, err := p.ApprovalsPath()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		store := permissions.NewApprovalStore(appPath)
		var (
			res   *permissions.ApprovalRequest
			opErr error
		)
		switch strings.ToLower(strings.TrimSpace(req.Decision)) {
		case "approve", "grant":
			res, opErr = store.Grant(req.ID)
		case "deny":
			res, opErr = store.Deny(req.ID)
		default:
			http.Error(w, "decision must be approve, grant, or deny", http.StatusBadRequest)
			return
		}
		if opErr != nil {
			http.Error(w, opErr.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, res)
	}))

	mux.HandleFunc("/api/upstreams", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if toolPool == nil {
			writeJSON(w, []pool.UpstreamHealth{})
			return
		}
		writeJSON(w, toolPool.UpstreamStatus())
	}))

	projectManager := projects.NewManager(p, nil)
	mux.HandleFunc("/api/projects", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			resp, err := projectManager.List()
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			writeJSON(w, resp)
		case http.MethodPost:
			var req struct {
				Action string `json:"action"`
				projects.Project
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			var (
				saved *projects.Project
				err   error
			)
			if req.Action == "create" {
				if strings.TrimSpace(req.Name) == "" {
					http.Error(w, "project name is required", http.StatusBadRequest)
					return
				}
				saved, err = projectManager.Capture("project-"+strings.ToLower(rand.Text()), req.Name, "", "")
			} else if req.Action == "capture" {
				saved, err = projectManager.Capture(req.ID, req.Name, req.Description, req.Path)
			} else {
				if req.Action == "create_hub" {
					if strings.TrimSpace(req.Name) == "" {
						http.Error(w, "hub name is required", http.StatusBadRequest)
						return
					}
					req.ID = "hub-" + strings.ToLower(rand.Text())
					if req.Policy == nil {
						req.Policy = &registry.HubPolicy{SelectedOnly: true}
					}
				}
				saved, err = projectManager.Save(req.Project)
			}
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			writeJSON(w, saved)
		case http.MethodDelete:
			id := strings.TrimSpace(r.URL.Query().Get("id"))
			if err := projectManager.Delete(id); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			reloadPoolFromDisk(p, toolPool)
			writeJSON(w, map[string]string{
				"status": "deleted",
				"id":     id,
			})
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))

	mux.HandleFunc("/api/projects/activate", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			ID         string `json:"id"`
			SyncRules  *bool  `json:"sync_rules"`
			SyncSkills *bool  `json:"sync_skills"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		syncRules := true
		if req.SyncRules != nil {
			syncRules = *req.SyncRules
		}
		syncSkills := true
		if req.SyncSkills != nil {
			syncSkills = *req.SyncSkills
		}
		res, err := projectManager.Activate(req.ID, projects.ActivateOptions{
			SyncRules:  syncRules,
			SyncSkills: syncSkills,
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		reloadPoolFromDisk(p, toolPool)
		writeJSON(w, res)
	}))

	if mcpHandler != nil {
		mux.Handle("/mcp", requireAuth(func(w http.ResponseWriter, r *http.Request) {
			mcpHandler.ServeHTTP(w, r)
		}))
	}

	return mux
}

func loadOptionalConfig(p platform.Adapter) *registry.Config {
	cfgDir, err := p.ConfigDir()
	if err != nil {
		return nil
	}
	cfg, err := registry.Load(cfgDir)
	if err != nil {
		return nil
	}
	return cfg
}

func customSkillRootsMap(cfg *registry.Config) map[string]string {
	if cfg == nil || len(cfg.CustomAgents) == 0 {
		return nil
	}
	out := make(map[string]string)
	for _, c := range cfg.CustomAgents {
		if strings.TrimSpace(c.SkillsDir) != "" && strings.TrimSpace(c.ID) != "" {
			out[strings.ToLower(strings.TrimSpace(c.ID))] = strings.TrimSpace(c.SkillsDir)
		}
	}
	return out
}

func reloadPoolFromDisk(p platform.Adapter, toolPool *pool.Pool) {
	if toolPool == nil {
		return
	}
	cfgDir, err := p.ConfigDir()
	if err != nil {
		return
	}
	cfg, err := registry.Load(cfgDir)
	if err != nil {
		return
	}
	toolPool.Reload(cfg)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}
