package web

import (
	"crypto/subtle"
	"embed"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/audit"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/doctor"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/installer"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/memory"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/pool"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/rules"
)

//go:embed index.html styles/design-system.css scripts/ui-primitives.js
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

	mux.HandleFunc("/api/audit", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		entries, err := auditLog.Tail(100)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, entries)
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
		res, err := installer.Install(p, installer.Options{
			Agents:     req.Agents,
			DryRun:     req.DryRun,
			IncludeAll: len(req.Agents) > 0,
			PreferCLI:  false,
		})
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
		res, err := installer.Uninstall(p, installer.Options{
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

	if mcpHandler != nil {
		mux.Handle("/mcp", requireAuth(func(w http.ResponseWriter, r *http.Request) {
			mcpHandler.ServeHTTP(w, r)
		}))
	}

	return mux
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
