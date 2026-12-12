package projects

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/plugins"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/rules"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/skills"
)

// Project defines a per-project workspace profile of MCP servers, plugin bundles,
// hub skills, and shared agent rules that can be switched atomically across harnesses.
type Project struct {
	Policy       *registry.HubPolicy `json:"policy,omitempty"`
	ID           string              `json:"id"`
	Name         string              `json:"name"`
	Description  string              `json:"description,omitempty"`
	Path         string              `json:"path,omitempty"`
	Servers      []string            `json:"servers,omitempty"`
	Plugins      []string            `json:"plugins,omitempty"`
	Skills       []string            `json:"skills,omitempty"`
	Rules        string              `json:"rules,omitempty"`
	RulesTargets []string            `json:"rules_targets,omitempty"`
	Tags         []string            `json:"tags,omitempty"`
	CreatedAt    time.Time           `json:"created_at"`
	UpdatedAt    time.Time           `json:"updated_at"`
}

// ProjectStore persists saved projects and active workspace metadata in projects.json.
type ProjectStore struct {
	Version         int                `json:"version"`
	ActiveProjectID string             `json:"active_project_id,omitempty"`
	DefaultRules    string             `json:"default_rules,omitempty"`
	HasDefaultRules bool               `json:"has_default_rules,omitempty"`
	Projects        map[string]Project `json:"projects"`
}

// ListResponse is returned by List and GET /api/projects.
type ListResponse struct {
	ActiveProjectID string    `json:"active_project_id,omitempty"`
	Projects        []Project `json:"projects"`
}

// ActivateOptions controls whether Activate syncs rules and skills to agent configs.
type ActivateOptions struct {
	SyncRules  bool `json:"sync_rules"`
	SyncSkills bool `json:"sync_skills"`
}

// ActivateResult summarizes the changes applied when switching to a project.
type ActivateResult struct {
	Project         Project             `json:"project"`
	EnabledServers  []string            `json:"enabled_servers,omitempty"`
	DisabledServers []string            `json:"disabled_servers,omitempty"`
	EnabledPlugins  []string            `json:"enabled_plugins,omitempty"`
	DisabledPlugins []string            `json:"disabled_plugins,omitempty"`
	SyncedRules     []rules.SyncResult  `json:"synced_rules,omitempty"`
	SyncedSkills    []skills.SyncResult `json:"synced_skills,omitempty"`
	Warnings        []string            `json:"warnings,omitempty"`
}

// Manager manages per-project workspaces and switches live amb state between them.
type Manager struct {
	mu      sync.Mutex
	adapter platform.Adapter
	secrets platform.SecretStore
}

// NewManager creates a projects Manager backed by adapter and optional secrets store.
func NewManager(adapter platform.Adapter, secrets platform.SecretStore) *Manager {
	return &Manager{
		adapter: adapter,
		secrets: secrets,
	}
}

// List returns all saved projects (active project first, then sorted by name and ID).
func (m *Manager) List() (*ListResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	st, err := m.loadStoreLocked()
	if err != nil {
		return nil, err
	}
	list := make([]Project, 0, len(st.Projects))
	for _, proj := range st.Projects {
		list = append(list, proj)
	}
	sort.Slice(list, func(i, j int) bool {
		ai := list[i].ID == st.ActiveProjectID
		aj := list[j].ID == st.ActiveProjectID
		if ai != aj {
			return ai
		}
		ni := strings.ToLower(list[i].Name)
		nj := strings.ToLower(list[j].Name)
		if ni != nj {
			return ni < nj
		}
		return list[i].ID < list[j].ID
	})
	return &ListResponse{
		ActiveProjectID: st.ActiveProjectID,
		Projects:        list,
	}, nil
}

// Active returns the currently active project, or nil if no project is active.
func (m *Manager) Active() (*Project, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	st, err := m.loadStoreLocked()
	if err != nil {
		return nil, err
	}
	if st.ActiveProjectID == "" {
		return nil, nil
	}
	proj, ok := st.Projects[st.ActiveProjectID]
	if !ok {
		return nil, nil
	}
	cp := proj
	return &cp, nil
}

// Save creates or updates a project definition in projects.json.
func (m *Manager) Save(proj Project) (*Project, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.saveLocked(proj)
}

func (m *Manager) saveLocked(proj Project) (*Project, error) {
	proj.ID = strings.TrimSpace(proj.ID)
	if err := plugins.ValidateID(proj.ID); err != nil {
		return nil, fmt.Errorf("invalid project id: %w", err)
	}
	proj.Name = strings.TrimSpace(proj.Name)
	if proj.Name == "" {
		proj.Name = proj.ID
	}
	proj.Description = strings.TrimSpace(proj.Description)
	proj.Path = strings.TrimSpace(proj.Path)
	proj.Servers = dedupeStrings(proj.Servers)
	proj.Plugins = dedupeStrings(proj.Plugins)
	proj.Skills = dedupeStrings(proj.Skills)
	proj.RulesTargets = dedupeStrings(proj.RulesTargets)
	proj.Tags = dedupeStrings(proj.Tags)
	if proj.Policy != nil {
		policy := *proj.Policy
		policy.MemoryIDs = dedupeStrings(policy.MemoryIDs)
		policy.Deny = dedupeStrings(policy.Deny)
		policy.RequireApproval = dedupeStrings(policy.RequireApproval)
		proj.Policy = &policy
	}

	for _, pid := range proj.Plugins {
		if err := plugins.ValidateID(pid); err != nil {
			return nil, fmt.Errorf("project plugin %q: %w", pid, err)
		}
	}
	for _, slug := range proj.Skills {
		if err := skills.ValidateSlug(slug); err != nil {
			return nil, fmt.Errorf("project skill %q: %w", slug, err)
		}
	}

	st, err := m.loadStoreLocked()
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	if prev, exists := st.Projects[proj.ID]; exists && !prev.CreatedAt.IsZero() {
		proj.CreatedAt = prev.CreatedAt
	} else {
		proj.CreatedAt = now
	}
	proj.UpdatedAt = now
	st.Projects[proj.ID] = proj

	if err := m.saveStoreLocked(st); err != nil {
		return nil, err
	}
	cp := proj
	return &cp, nil
}

// Capture snapshots the currently enabled standalone MCP servers, enabled plugin bundles,
// hub skills, and shared rules preferences into a saved Project.
func (m *Manager) Capture(id, name, description, projectPath string) (*Project, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	cfgDir, err := m.adapter.ConfigDir()
	if err != nil {
		return nil, err
	}
	cfg, err := registry.Load(cfgDir)
	if err != nil {
		return nil, err
	}

	pluginMgr := plugins.NewManager(m.adapter, nil)
	pState, err := pluginMgr.LoadState()
	if err != nil {
		return nil, err
	}

	var enabledPlugins []string
	pluginOwnedServers := make(map[string]bool)
	for pid, pl := range pState.Plugins {
		if !pl.Enabled {
			continue
		}
		enabledPlugins = append(enabledPlugins, pid)
		for _, srvName := range pl.Applied.Servers {
			pluginOwnedServers[srvName] = true
		}
	}
	sort.Strings(enabledPlugins)

	var standaloneServers []string
	for _, srv := range cfg.Servers {
		if srv.Enabled && !pluginOwnedServers[srv.Name] {
			standaloneServers = append(standaloneServers, srv.Name)
		}
	}
	sort.Strings(standaloneServers)

	listedSkills, err := skills.List(m.adapter)
	if err != nil {
		return nil, err
	}
	var hubSkills []string
	for _, sk := range listedSkills.Skills {
		if sk.InHub {
			hubSkills = append(hubSkills, sk.Slug)
		}
	}
	sort.Strings(hubSkills)

	return m.saveLocked(Project{
		ID:           id,
		Name:         name,
		Description:  description,
		Path:         projectPath,
		Policy:       cfg.ActiveHub,
		Servers:      standaloneServers,
		Plugins:      enabledPlugins,
		Skills:       hubSkills,
		Rules:        cfg.Rules.Preferences,
		RulesTargets: append([]string(nil), cfg.Rules.Targets...),
	})
}

// Delete removes a project record from projects.json without touching user servers, plugins, or skills.
func (m *Manager) Delete(id string) error {
	id = strings.TrimSpace(id)
	if err := plugins.ValidateID(id); err != nil {
		return fmt.Errorf("invalid project id: %w", err)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	st, err := m.loadStoreLocked()
	if err != nil {
		return err
	}
	project, ok := st.Projects[id]
	if !ok {
		return fmt.Errorf("project %q not found", id)
	}
	delete(st.Projects, id)
	if st.ActiveProjectID == id {
		if project.Policy != nil {
			dir, err := m.adapter.ConfigDir()
			if err != nil {
				return err
			}
			cfg, err := registry.Load(dir)
			if err != nil {
				return err
			}
			cfg.ActiveHub = nil
			if err := registry.Save(dir, cfg); err != nil {
				return err
			}
		}
		st.ActiveProjectID = ""
	}
	path, err := m.handoffPath(&project)
	if err != nil {
		return err
	}
	if err := m.saveStoreLocked(st); err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Activate switches amb's active workspace to project id by toggling plugins, enabling/disabling
// MCP servers in config.yaml, applying project rules, and syncing rules/skills across agents.
func (m *Manager) Activate(id string, opts ActivateOptions) (*ActivateResult, error) {
	id = strings.TrimSpace(id)
	if err := plugins.ValidateID(id); err != nil {
		return nil, fmt.Errorf("invalid project id: %w", err)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	st, err := m.loadStoreLocked()
	if err != nil {
		return nil, err
	}
	proj, ok := st.Projects[id]
	if !ok {
		return nil, fmt.Errorf("project %q not found", id)
	}

	res := &ActivateResult{Project: proj}

	// 1. Switch plugin bundles cleanly in dependency-safe multi-pass order.
	pluginMgr := plugins.NewManager(m.adapter, m.secrets)
	pState, err := pluginMgr.LoadState()
	if err != nil {
		return nil, err
	}
	wantedPlugins := toStringSet(proj.Plugins)
	for _, pid := range proj.Plugins {
		if _, exists := pState.Plugins[pid]; !exists {
			res.Warnings = append(res.Warnings, fmt.Sprintf("plugin %q is not installed", pid))
		}
	}

	var toDisable []string
	for pid, pl := range pState.Plugins {
		if pl.Enabled && !wantedPlugins[pid] {
			toDisable = append(toDisable, pid)
		}
	}
	sort.Strings(toDisable)
	for len(toDisable) > 0 {
		progress := false
		var remaining []string
		lastErrs := make(map[string]error)
		for _, pid := range toDisable {
			if _, err := pluginMgr.Disable(pid); err != nil {
				remaining = append(remaining, pid)
				lastErrs[pid] = err
				continue
			}
			res.DisabledPlugins = append(res.DisabledPlugins, pid)
			progress = true
		}
		if !progress {
			for _, pid := range remaining {
				res.Warnings = append(res.Warnings, fmt.Sprintf("could not disable plugin %q: %v", pid, lastErrs[pid]))
			}
			break
		}
		toDisable = remaining
	}

	pState, err = pluginMgr.LoadState()
	if err != nil {
		return nil, err
	}
	var toEnable []string
	for _, pid := range proj.Plugins {
		if pl, exists := pState.Plugins[pid]; exists && !pl.Enabled {
			toEnable = append(toEnable, pid)
		}
	}
	sort.Strings(toEnable)
	for len(toEnable) > 0 {
		progress := false
		var remaining []string
		lastErrs := make(map[string]error)
		for _, pid := range toEnable {
			_, warns, err := pluginMgr.Enable(pid)
			if err != nil {
				remaining = append(remaining, pid)
				lastErrs[pid] = err
				continue
			}
			res.EnabledPlugins = append(res.EnabledPlugins, pid)
			res.Warnings = append(res.Warnings, warns...)
			progress = true
		}
		if !progress {
			for _, pid := range remaining {
				res.Warnings = append(res.Warnings, fmt.Sprintf("could not enable plugin %q: %v", pid, lastErrs[pid]))
			}
			break
		}
		toEnable = remaining
	}

	// 2. Toggle MCP servers in config.yaml (keeping plugin-owned servers enabled).
	cfgDir, err := m.adapter.ConfigDir()
	if err != nil {
		return nil, err
	}
	cfg, err := registry.Load(cfgDir)
	if err != nil {
		return nil, err
	}
	pState, err = pluginMgr.LoadState()
	if err != nil {
		return nil, err
	}

	wantedServers := toStringSet(proj.Servers)
	for _, pl := range pState.Plugins {
		if !pl.Enabled {
			continue
		}
		for _, srvName := range pl.Applied.Servers {
			wantedServers[srvName] = true
		}
	}

	configuredServers := make(map[string]bool, len(cfg.Servers))
	for i := range cfg.Servers {
		name := cfg.Servers[i].Name
		configuredServers[name] = true
		want := wantedServers[name]
		if cfg.Servers[i].Enabled != want {
			cfg.Servers[i].Enabled = want
			if want {
				res.EnabledServers = append(res.EnabledServers, name)
			} else {
				res.DisabledServers = append(res.DisabledServers, name)
			}
		}
	}
	for _, srvName := range proj.Servers {
		if !configuredServers[srvName] {
			res.Warnings = append(res.Warnings, fmt.Sprintf("MCP server %q is not configured in config.yaml", srvName))
		}
	}

	// 3. Apply project rules (capturing or restoring global default rules cleanly).
	if strings.TrimSpace(proj.Rules) != "" {
		if !st.HasDefaultRules {
			st.DefaultRules = cfg.Rules.Preferences
			st.HasDefaultRules = true
		}
		cfg.Rules.Preferences = proj.Rules
	} else if st.HasDefaultRules {
		cfg.Rules.Preferences = st.DefaultRules
	}

	cfg.ActiveHub = proj.Policy
	if err := registry.Save(cfgDir, cfg); err != nil {
		return nil, err
	}

	targets := proj.RulesTargets
	if len(targets) == 0 {
		targets = cfg.Rules.Targets
	}
	if opts.SyncRules && len(targets) > 0 {
		rulesCfg := cfg.Rules
		rulesCfg.Targets = append([]string(nil), targets...)
		syncedRules, err := rules.Sync(m.adapter, rulesCfg, false)
		if err != nil {
			return nil, fmt.Errorf("sync project rules: %w", err)
		}
		res.SyncedRules = syncedRules
	}

	// 4. Copy-sync project skills across connected agent targets (never symlinks).
	if opts.SyncSkills && len(proj.Skills) > 0 {
		listed, err := skills.List(m.adapter)
		if err != nil {
			return nil, err
		}
		inHub := make(map[string]bool, len(listed.Skills))
		for _, sk := range listed.Skills {
			if sk.InHub {
				inHub[sk.Slug] = true
			}
		}
		var validSlugs []string
		for _, slug := range proj.Skills {
			if !inHub[slug] {
				res.Warnings = append(res.Warnings, fmt.Sprintf("skill %q not found in amb hub", slug))
				continue
			}
			validSlugs = append(validSlugs, slug)
		}
		if len(validSlugs) > 0 {
			syncedSkills, err := skills.Sync(m.adapter, validSlugs, targets, false)
			if err != nil {
				return nil, fmt.Errorf("sync project skills: %w", err)
			}
			res.SyncedSkills = syncedSkills
		}
	}

	st.ActiveProjectID = id
	if err := m.saveStoreLocked(st); err != nil {
		return nil, err
	}
	return res, nil
}

func (m *Manager) loadStoreLocked() (*ProjectStore, error) {
	p, err := m.adapter.ProjectsPath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &ProjectStore{
				Version:  1,
				Projects: make(map[string]Project),
			}, nil
		}
		return nil, fmt.Errorf("read projects %s: %w", p, err)
	}
	if len(data) == 0 {
		return &ProjectStore{
			Version:  1,
			Projects: make(map[string]Project),
		}, nil
	}
	var st ProjectStore
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("parse projects %s: %w", p, err)
	}
	if st.Version == 0 {
		st.Version = 1
	}
	if st.Projects == nil {
		st.Projects = make(map[string]Project)
	}
	return &st, nil
}

func (m *Manager) saveStoreLocked(st *ProjectStore) error {
	if st == nil {
		return fmt.Errorf("project store is nil")
	}
	if st.Version == 0 {
		st.Version = 1
	}
	if st.Projects == nil {
		st.Projects = make(map[string]Project)
	}
	p, err := m.adapter.ProjectsPath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create projects dir %s: %w", dir, err)
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal projects: %w", err)
	}
	tmp, err := os.CreateTemp(dir, "projects-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp projects file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpPath) }
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpPath, p); err != nil {
		cleanup()
		return fmt.Errorf("replace projects %s: %w", p, err)
	}
	return nil
}

func dedupeStrings(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(items))
	var out []string
	for _, raw := range items {
		s := strings.TrimSpace(raw)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func toStringSet(items []string) map[string]bool {
	out := make(map[string]bool, len(items))
	for _, s := range items {
		out[s] = true
	}
	return out
}
