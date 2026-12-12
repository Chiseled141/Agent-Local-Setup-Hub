package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/skills"
)

const stateFileName = "state.json"

// AppliedEffects records the exact config and skill entries added by an enabled plugin
// so Disable/Remove can cleanly unwind only what this plugin contributed.
type AppliedEffects struct {
	Servers      []string            `json:"servers,omitempty"`
	Commands     []string            `json:"commands,omitempty"`
	OpenAPI      []string            `json:"openapi,omitempty"`
	PermAllow    []string            `json:"perm_allow,omitempty"`
	PermDeny     []string            `json:"perm_deny,omitempty"`
	PermApproval []string            `json:"perm_approval,omitempty"`
	Skills       []string            `json:"skills,omitempty"`
	Fallbacks    map[string][]string `json:"fallbacks,omitempty"`
}

// InstalledPlugin represents a plugin bundle stored locally in amb's PluginsDir.
type InstalledPlugin struct {
	ID          string         `json:"id"`
	Source      string         `json:"source"`
	InstallDir  string         `json:"install_dir"`
	Enabled     bool           `json:"enabled"`
	InstalledAt time.Time      `json:"installed_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	Manifest    Manifest       `json:"manifest"`
	Applied     AppliedEffects `json:"applied"`
}

// InstalledPluginView enriches InstalledPlugin with live local requirement checks.
type InstalledPluginView struct {
	InstalledPlugin
	OSCompatible    bool     `json:"os_compatible"`
	MissingBinaries []string `json:"missing_binaries,omitempty"`
	MissingSecrets  []string `json:"missing_secrets,omitempty"`
	MissingPlugins  []string `json:"missing_plugins,omitempty"`
	Warnings        []string `json:"warnings,omitempty"`
}

// PluginState persists installed plugin records in <PluginsDir>/state.json.
type PluginState struct {
	Version int                        `json:"version"`
	Plugins map[string]InstalledPlugin `json:"plugins"`
}

// InstallOptions controls plugin installation behavior.
type InstallOptions struct {
	Enable bool
	Force  bool
	Fetch  FetchOptions
}

// Manager handles plugin bundle installation, reversible activation, dependency checks,
// scaffolding, and custom plugin indexes.
type Manager struct {
	adapter   platform.Adapter
	secrets   platform.SecretStore
	fetchOpts FetchOptions
}

// NewManager creates a plugin lifecycle Manager backed by adapter and optional secrets store.
func NewManager(adapter platform.Adapter, secrets platform.SecretStore) *Manager {
	return &Manager{
		adapter: adapter,
		secrets: secrets,
	}
}

// WithFetchOptions returns a copy of Manager configured with custom FetchOptions.
func (m *Manager) WithFetchOptions(opts FetchOptions) *Manager {
	cp := *m
	cp.fetchOpts = opts
	return &cp
}

func (m *Manager) statePath() (string, error) {
	dir, err := m.adapter.PluginsDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, stateFileName), nil
}

func (m *Manager) bundlesDir() (string, error) {
	dir, err := m.adapter.PluginsDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "bundles"), nil
}

// LoadState reads <PluginsDir>/state.json, returning an initialized empty state if absent.
func (m *Manager) LoadState() (*PluginState, error) {
	p, err := m.statePath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &PluginState{
				Version: 1,
				Plugins: make(map[string]InstalledPlugin),
			}, nil
		}
		return nil, fmt.Errorf("read plugin state %s: %w", p, err)
	}
	var st PluginState
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("parse plugin state %s: %w", p, err)
	}
	if st.Version == 0 {
		st.Version = 1
	}
	if st.Plugins == nil {
		st.Plugins = make(map[string]InstalledPlugin)
	}
	return &st, nil
}

func (m *Manager) saveState(st *PluginState) error {
	if st == nil {
		return fmt.Errorf("plugin state is nil")
	}
	if st.Version == 0 {
		st.Version = 1
	}
	if st.Plugins == nil {
		st.Plugins = make(map[string]InstalledPlugin)
	}
	p, err := m.statePath()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal plugin state: %w", err)
	}
	return writeFileAtomic(p, append(data, '\n'), 0o600)
}

// Install stages a plugin from a local path, GitHub ref, remote URL/archive, or registered
// index ID, copies regular files into <PluginsDir>/bundles/<id>, and optionally enables it.
func (m *Manager) Install(ctx context.Context, source string, opts InstallOptions) (*InstalledPlugin, []string, error) {
	source = strings.TrimSpace(source)
	if source == "" {
		return nil, nil, fmt.Errorf("plugin source cannot be empty")
	}

	resolvedSource := source
	if _, ok := ParseGitHubSource(source); !ok && !isRemoteURL(source) {
		if _, statErr := os.Lstat(source); statErr != nil {
			if entry, _, idxErr := m.FindInIndexes(source); idxErr == nil && entry != nil {
				resolvedSource = entry.Source
			}
		}
	}

	fetchOpts := mergeFetchOptions(m.fetchOpts, opts.Fetch)
	stageDir, cleanup, normalizedSource, err := StageSource(ctx, resolvedSource, fetchOpts)
	if err != nil {
		return nil, nil, err
	}
	defer cleanup()

	manifest, _, err := LoadManifestFromDir(stageDir)
	var adaptWarnings []string
	if err != nil {
		var adaptErr error
		adaptWarnings, adaptErr = adaptForeignStagedBundle(stageDir)
		if adaptErr != nil {
			return nil, nil, err
		}
		manifest, _, err = LoadManifestFromDir(stageDir)
		if err != nil {
			return nil, nil, err
		}
	}

	bundlesDir, err := m.bundlesDir()
	if err != nil {
		return nil, nil, err
	}

	state, err := m.LoadState()
	if err != nil {
		return nil, nil, err
	}

	var wasEnabled bool
	installedAt := time.Now().UTC()
	if existing, exists := state.Plugins[manifest.ID]; exists {
		if !opts.Force {
			return nil, nil, fmt.Errorf("plugin %q is already installed (pass --force to reinstall)", manifest.ID)
		}
		wasEnabled = existing.Enabled
		if !existing.InstalledAt.IsZero() {
			installedAt = existing.InstalledAt
		}
		if existing.Enabled {
			if _, err := m.Disable(manifest.ID); err != nil {
				return nil, nil, fmt.Errorf("unwind existing plugin %q before reinstall: %w", manifest.ID, err)
			}
			state, err = m.LoadState()
			if err != nil {
				return nil, nil, err
			}
		}
	}

	if err := os.MkdirAll(bundlesDir, 0o755); err != nil {
		return nil, nil, fmt.Errorf("create bundles dir: %w", err)
	}
	targetDir := filepath.Join(bundlesDir, manifest.ID)
	if err := swapBundleDir(stageDir, bundlesDir, targetDir, manifest.ID); err != nil {
		return nil, nil, err
	}

	pl := InstalledPlugin{
		ID:          manifest.ID,
		Source:      normalizedSource,
		InstallDir:  targetDir,
		Enabled:     false,
		InstalledAt: installedAt,
		UpdatedAt:   time.Now().UTC(),
		Manifest:    *manifest,
	}
	state.Plugins[manifest.ID] = pl
	if err := m.saveState(state); err != nil {
		return nil, nil, err
	}

	if opts.Enable || wasEnabled {
		enabledPl, enableWarnings, enableErr := m.Enable(manifest.ID)
		return enabledPl, mergeUniqueWarnings(adaptWarnings, enableWarnings), enableErr
	}

	warnings := mergeUniqueWarnings(adaptWarnings, m.evaluateRequirements(state, manifest))
	return &pl, warnings, nil
}

// Enable activates an installed plugin by checking dependencies/conflicts and non-destructively
// merging its servers, wrappers, permissions, fallbacks, and skills into amb.
func (m *Manager) Enable(id string) (*InstalledPlugin, []string, error) {
	id = strings.TrimSpace(id)
	if err := ValidateID(id); err != nil {
		return nil, nil, err
	}

	state, err := m.LoadState()
	if err != nil {
		return nil, nil, err
	}
	pl, ok := state.Plugins[id]
	if !ok {
		return nil, nil, fmt.Errorf("plugin %q is not installed", id)
	}
	if pl.Enabled {
		return &pl, m.evaluateRequirements(state, &pl.Manifest), nil
	}

	for _, dep := range pl.Manifest.Requires.Plugins {
		depPl, exists := state.Plugins[dep]
		if !exists || !depPl.Enabled {
			return nil, nil, fmt.Errorf("plugin %q requires enabled plugin %q", id, dep)
		}
	}

	// Reject naming collisions with resources already owned by another enabled plugin.
	ownedServers := make(map[string]string)
	ownedCommands := make(map[string]string)
	ownedOpenAPI := make(map[string]string)
	for otherID, other := range state.Plugins {
		if otherID == id || !other.Enabled {
			continue
		}
		for _, s := range other.Applied.Servers {
			ownedServers[s] = otherID
		}
		for _, c := range other.Applied.Commands {
			ownedCommands[c] = otherID
		}
		for _, o := range other.Applied.OpenAPI {
			ownedOpenAPI[o] = otherID
		}
	}
	for _, ms := range pl.Manifest.Servers {
		if owner, conflict := ownedServers[ms.Name]; conflict {
			return nil, nil, fmt.Errorf("server %q in plugin %q conflicts with enabled plugin %q", ms.Name, id, owner)
		}
	}
	for _, cw := range pl.Manifest.Wrappers.Commands {
		if owner, conflict := ownedCommands[cw.Name]; conflict {
			return nil, nil, fmt.Errorf("command wrapper %q in plugin %q conflicts with enabled plugin %q", cw.Name, id, owner)
		}
	}
	for _, oa := range pl.Manifest.Wrappers.OpenAPI {
		if owner, conflict := ownedOpenAPI[oa.Name]; conflict {
			return nil, nil, fmt.Errorf("OpenAPI wrapper %q in plugin %q conflicts with enabled plugin %q", oa.Name, id, owner)
		}
	}

	cfgDir, err := m.adapter.ConfigDir()
	if err != nil {
		return nil, nil, err
	}
	cfg, err := registry.Load(cfgDir)
	if err != nil {
		return nil, nil, err
	}
	prevCfgData, prevCfgExisted := readOptionalFile(registry.ConfigPath(cfgDir))

	var (
		applied           AppliedEffects
		warnings          []string
		createdSkillSlugs []string
	)
	rollbackSkills := func() {
		for _, slug := range createdSkillSlugs {
			_ = skills.Delete(m.adapter, slug)
		}
	}

	existingServers := make(map[string]bool, len(cfg.Servers))
	for _, s := range cfg.Servers {
		existingServers[s.Name] = true
	}
	for _, ms := range pl.Manifest.Servers {
		if existingServers[ms.Name] {
			warnings = append(warnings, fmt.Sprintf("server %q already exists in config.yaml (kept user configuration)", ms.Name))
			continue
		}
		cfg.Servers = append(cfg.Servers, ms.ToServerConfig(pl.InstallDir))
		existingServers[ms.Name] = true
		applied.Servers = append(applied.Servers, ms.Name)
	}

	existingCmds := make(map[string]bool, len(cfg.Wrappers.Commands))
	for _, c := range cfg.Wrappers.Commands {
		existingCmds[c.Name] = true
	}
	for _, cw := range pl.Manifest.Wrappers.Commands {
		if existingCmds[cw.Name] {
			warnings = append(warnings, fmt.Sprintf("command wrapper %q already exists in config.yaml (kept user configuration)", cw.Name))
			continue
		}
		cfg.Wrappers.Commands = append(cfg.Wrappers.Commands, toCommandWrapperConfig(cw, pl.InstallDir))
		existingCmds[cw.Name] = true
		applied.Commands = append(applied.Commands, cw.Name)
	}

	existingOA := make(map[string]bool, len(cfg.Wrappers.OpenAPI))
	for _, o := range cfg.Wrappers.OpenAPI {
		existingOA[o.Name] = true
	}
	for _, oa := range pl.Manifest.Wrappers.OpenAPI {
		if existingOA[oa.Name] {
			warnings = append(warnings, fmt.Sprintf("OpenAPI wrapper %q already exists in config.yaml (kept user configuration)", oa.Name))
			continue
		}
		cfg.Wrappers.OpenAPI = append(cfg.Wrappers.OpenAPI, toOpenAPIWrapperConfig(oa, pl.InstallDir))
		existingOA[oa.Name] = true
		applied.OpenAPI = append(applied.OpenAPI, oa.Name)
	}

	cfg.Permissions.Allow, applied.PermAllow = appendUniqueStrings(cfg.Permissions.Allow, pl.Manifest.Permissions.Allow)
	cfg.Permissions.Deny, applied.PermDeny = appendUniqueStrings(cfg.Permissions.Deny, pl.Manifest.Permissions.Deny)
	cfg.Permissions.RequireApproval, applied.PermApproval = appendUniqueStrings(cfg.Permissions.RequireApproval, pl.Manifest.Permissions.RequireApproval)

	if len(pl.Manifest.Fallbacks) > 0 {
		if cfg.Fallbacks == nil {
			cfg.Fallbacks = make(map[string][]string)
		}
		for toolName, targets := range pl.Manifest.Fallbacks {
			merged, added := appendUniqueStrings(cfg.Fallbacks[toolName], targets)
			cfg.Fallbacks[toolName] = merged
			if len(added) > 0 {
				if applied.Fallbacks == nil {
					applied.Fallbacks = make(map[string][]string)
				}
				applied.Fallbacks[toolName] = added
			}
		}
	}

	if len(pl.Manifest.Skills) > 0 {
		hubSkillsDir, err := m.adapter.SkillsDir()
		if err != nil {
			return nil, nil, err
		}
		for _, sk := range pl.Manifest.Skills {
			skillPath := filepath.Join(hubSkillsDir, sk.Slug)
			if _, lstatErr := os.Lstat(skillPath); lstatErr == nil {
				warnings = append(warnings, fmt.Sprintf("skill %q already exists in hub (kept existing skill)", sk.Slug))
				continue
			} else if !os.IsNotExist(lstatErr) {
				rollbackSkills()
				return nil, nil, fmt.Errorf("check existing skill %q: %w", sk.Slug, lstatErr)
			}

			content, err := readManifestSkillContent(pl.InstallDir, sk)
			if err != nil {
				rollbackSkills()
				return nil, nil, err
			}
			if _, err := skills.Save(m.adapter, sk.Slug, sk.Name, sk.Description, content); err != nil {
				rollbackSkills()
				return nil, nil, fmt.Errorf("install plugin skill %q: %w", sk.Slug, err)
			}
			createdSkillSlugs = append(createdSkillSlugs, sk.Slug)
			applied.Skills = append(applied.Skills, sk.Slug)
		}
	}

	if err := registry.Save(cfgDir, cfg); err != nil {
		rollbackSkills()
		return nil, nil, err
	}

	pl.Enabled = true
	pl.Applied = applied
	pl.UpdatedAt = time.Now().UTC()
	state.Plugins[id] = pl
	if err := m.saveState(state); err != nil {
		rollbackSkills()
		restoreOptionalFile(registry.ConfigPath(cfgDir), prevCfgData, prevCfgExisted)
		return nil, nil, err
	}

	warnings = append(warnings, m.evaluateRequirements(state, &pl.Manifest)...)
	return &pl, warnings, nil
}

// Disable reversibly unwinds only the config entries and hub skills recorded in pl.Applied,
// preserving all user-authored entries and resources shared with other enabled plugins.
func (m *Manager) Disable(id string) (*InstalledPlugin, error) {
	id = strings.TrimSpace(id)
	if err := ValidateID(id); err != nil {
		return nil, err
	}

	state, err := m.LoadState()
	if err != nil {
		return nil, err
	}
	pl, ok := state.Plugins[id]
	if !ok {
		return nil, fmt.Errorf("plugin %q is not installed", id)
	}

	var dependents []string
	for otherID, other := range state.Plugins {
		if otherID == id || !other.Enabled {
			continue
		}
		for _, dep := range other.Manifest.Requires.Plugins {
			if dep == id {
				dependents = append(dependents, otherID)
			}
		}
	}
	if len(dependents) > 0 {
		sort.Strings(dependents)
		return nil, fmt.Errorf("cannot disable plugin %q: enabled plugin %q depends on it", id, dependents[0])
	}

	if !pl.Enabled {
		return &pl, nil
	}

	cfgDir, err := m.adapter.ConfigDir()
	if err != nil {
		return nil, err
	}
	cfg, err := registry.Load(cfgDir)
	if err != nil {
		return nil, err
	}

	otherAllow := make(map[string]bool)
	otherDeny := make(map[string]bool)
	otherApproval := make(map[string]bool)
	otherFallbacks := make(map[string]map[string]bool)
	for otherID, other := range state.Plugins {
		if otherID == id || !other.Enabled {
			continue
		}
		for _, a := range other.Applied.PermAllow {
			otherAllow[a] = true
		}
		for _, d := range other.Applied.PermDeny {
			otherDeny[d] = true
		}
		for _, r := range other.Applied.PermApproval {
			otherApproval[r] = true
		}
		for k, targets := range other.Applied.Fallbacks {
			if otherFallbacks[k] == nil {
				otherFallbacks[k] = make(map[string]bool)
			}
			for _, t := range targets {
				otherFallbacks[k][t] = true
			}
		}
	}

	srvDrop := toStringSet(pl.Applied.Servers)
	if len(srvDrop) > 0 {
		filtered := cfg.Servers[:0]
		for _, s := range cfg.Servers {
			if !srvDrop[s.Name] {
				filtered = append(filtered, s)
			}
		}
		cfg.Servers = filtered
	}

	cmdDrop := toStringSet(pl.Applied.Commands)
	if len(cmdDrop) > 0 {
		filtered := cfg.Wrappers.Commands[:0]
		for _, c := range cfg.Wrappers.Commands {
			if !cmdDrop[c.Name] {
				filtered = append(filtered, c)
			}
		}
		cfg.Wrappers.Commands = filtered
	}

	oaDrop := toStringSet(pl.Applied.OpenAPI)
	if len(oaDrop) > 0 {
		filtered := cfg.Wrappers.OpenAPI[:0]
		for _, o := range cfg.Wrappers.OpenAPI {
			if !oaDrop[o.Name] {
				filtered = append(filtered, o)
			}
		}
		cfg.Wrappers.OpenAPI = filtered
	}

	cfg.Permissions.Allow = removeOwnedStrings(cfg.Permissions.Allow, pl.Applied.PermAllow, otherAllow)
	cfg.Permissions.Deny = removeOwnedStrings(cfg.Permissions.Deny, pl.Applied.PermDeny, otherDeny)
	cfg.Permissions.RequireApproval = removeOwnedStrings(cfg.Permissions.RequireApproval, pl.Applied.PermApproval, otherApproval)

	if len(pl.Applied.Fallbacks) > 0 && cfg.Fallbacks != nil {
		for k, targets := range pl.Applied.Fallbacks {
			remaining := removeOwnedStrings(cfg.Fallbacks[k], targets, otherFallbacks[k])
			if len(remaining) == 0 {
				delete(cfg.Fallbacks, k)
			} else {
				cfg.Fallbacks[k] = remaining
			}
		}
		if len(cfg.Fallbacks) == 0 {
			cfg.Fallbacks = nil
		}
	}

	for _, slug := range pl.Applied.Skills {
		_ = skills.Delete(m.adapter, slug)
	}

	if err := registry.Save(cfgDir, cfg); err != nil {
		return nil, err
	}

	pl.Enabled = false
	pl.Applied = AppliedEffects{}
	pl.UpdatedAt = time.Now().UTC()
	state.Plugins[id] = pl
	if err := m.saveState(state); err != nil {
		return nil, err
	}
	return &pl, nil
}

// Remove disables the plugin (if enabled), deletes its local bundle files, and removes its state entry.
func (m *Manager) Remove(id string) error {
	id = strings.TrimSpace(id)
	if err := ValidateID(id); err != nil {
		return err
	}

	state, err := m.LoadState()
	if err != nil {
		return err
	}
	pl, ok := state.Plugins[id]
	if !ok {
		return fmt.Errorf("plugin %q is not installed", id)
	}

	if pl.Enabled {
		if _, err := m.Disable(id); err != nil {
			return err
		}
		state, err = m.LoadState()
		if err != nil {
			return err
		}
	}

	bundlesDir, err := m.bundlesDir()
	if err != nil {
		return err
	}
	targetDir := filepath.Join(bundlesDir, id)
	if info, statErr := os.Lstat(targetDir); statErr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to remove symlinked plugin directory %s", targetDir)
		}
		if err := os.RemoveAll(targetDir); err != nil {
			return fmt.Errorf("remove plugin bundle dir %s: %w", targetDir, err)
		}
	} else if !os.IsNotExist(statErr) {
		return statErr
	}

	delete(state.Plugins, id)
	return m.saveState(state)
}

// ListInstalled returns all installed plugins sorted with enabled plugins first, then by ID.
func (m *Manager) ListInstalled() ([]InstalledPluginView, error) {
	state, err := m.LoadState()
	if err != nil {
		return nil, err
	}

	views := make([]InstalledPluginView, 0, len(state.Plugins))
	for _, pl := range state.Plugins {
		view := m.buildView(state, pl)
		views = append(views, view)
	}

	sort.Slice(views, func(i, j int) bool {
		if views[i].Enabled != views[j].Enabled {
			return views[i].Enabled
		}
		return views[i].ID < views[j].ID
	})
	return views, nil
}

// InitScaffold creates a starter plugin bundle directory with amb-plugin.yaml and skills/<id>/SKILL.md.
func (m *Manager) InitScaffold(dir, id, name string) (string, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		dir = "."
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("resolve directory %q: %w", dir, err)
	}

	id = strings.TrimSpace(id)
	if id == "" {
		id = slugifyID(filepath.Base(absDir))
	}
	if err := ValidateID(id); err != nil {
		return "", err
	}

	for _, existingName := range ManifestFileNames {
		cand := filepath.Join(absDir, existingName)
		if _, err := os.Lstat(cand); err == nil {
			return "", fmt.Errorf("plugin manifest already exists at %s", cand)
		}
	}

	manifestYAML, skillMD, err := ScaffoldTemplate(id, name)
	if err != nil {
		return "", err
	}

	if err := os.MkdirAll(absDir, 0o755); err != nil {
		return "", fmt.Errorf("create plugin directory %s: %w", absDir, err)
	}
	manifestPath := filepath.Join(absDir, "amb-plugin.yaml")
	if err := os.WriteFile(manifestPath, []byte(manifestYAML), 0o644); err != nil {
		return "", fmt.Errorf("write %s: %w", manifestPath, err)
	}

	skillPath := filepath.Join(absDir, "skills", id, "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(skillPath), 0o755); err != nil {
		return "", fmt.Errorf("create skill directory: %w", err)
	}
	if err := os.WriteFile(skillPath, []byte(skillMD), 0o644); err != nil {
		return "", fmt.Errorf("write %s: %w", skillPath, err)
	}
	return manifestPath, nil
}

func (m *Manager) buildView(state *PluginState, pl InstalledPlugin) InstalledPluginView {
	osCompat, missingBins, missingSecs, missingDeps, warnings := m.inspectRequirements(state, &pl.Manifest)
	return InstalledPluginView{
		InstalledPlugin: pl,
		OSCompatible:    osCompat,
		MissingBinaries: missingBins,
		MissingSecrets:  missingSecs,
		MissingPlugins:  missingDeps,
		Warnings:        warnings,
	}
}

func (m *Manager) evaluateRequirements(state *PluginState, manifest *Manifest) []string {
	_, _, _, _, warnings := m.inspectRequirements(state, manifest)
	return warnings
}

func (m *Manager) inspectRequirements(state *PluginState, manifest *Manifest) (
	osCompat bool,
	missingBins []string,
	missingSecs []string,
	missingDeps []string,
	warnings []string,
) {
	osCompat = true
	if len(manifest.Requires.OS) > 0 {
		osCompat = false
		curOS := strings.ToLower(m.adapter.OS())
		for _, target := range manifest.Requires.OS {
			norm := normalizeOSName(target)
			if norm == curOS {
				osCompat = true
				break
			}
		}
		if !osCompat {
			warnings = append(warnings, fmt.Sprintf("targets OS %s (current: %s)", strings.Join(manifest.Requires.OS, ", "), m.adapter.OS()))
		}
	}

	for _, bin := range manifest.Requires.Binaries {
		if _, ok := m.adapter.LookPath(bin); !ok {
			missingBins = append(missingBins, bin)
			warnings = append(warnings, fmt.Sprintf("missing binary %q on PATH", bin))
		}
	}

	// Only probe SecretStore when caller supplied one so read-only status/doctor paths
	// never trigger macOS keychain unlock prompts.
	if m.secrets != nil {
		for _, sec := range manifest.Requires.Secrets {
			if _, err := m.secrets.Get(sec); err != nil {
				missingSecs = append(missingSecs, sec)
				warnings = append(warnings, fmt.Sprintf("missing secret %q (amb secret set %s <value>)", sec, sec))
			}
		}
	}

	for _, dep := range manifest.Requires.Plugins {
		depPl, ok := state.Plugins[dep]
		if !ok || !depPl.Enabled {
			missingDeps = append(missingDeps, dep)
			warnings = append(warnings, fmt.Sprintf("requires enabled plugin %q", dep))
		}
	}

	return osCompat, missingBins, missingSecs, missingDeps, warnings
}

func normalizeOSName(osName string) string {
	switch strings.ToLower(strings.TrimSpace(osName)) {
	case "macos", "osx":
		return "darwin"
	default:
		return strings.ToLower(strings.TrimSpace(osName))
	}
}

func readManifestSkillContent(installDir string, sk ManifestSkill) (string, error) {
	if sk.Path != "" {
		target := filepath.Join(installDir, filepath.FromSlash(sk.Path))
		if err := ensureContainedPath(installDir, target); err != nil {
			return "", fmt.Errorf("skill %q path %q: %w", sk.Slug, sk.Path, err)
		}
		info, err := os.Lstat(target)
		if err != nil {
			return "", fmt.Errorf("read skill %q file %s: %w", sk.Slug, target, err)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return "", fmt.Errorf("skill %q file %s must be a regular non-symlink file", sk.Slug, target)
		}
		if info.Size() > maxManifestReadBytes {
			return "", fmt.Errorf("skill %q file %s exceeds maximum size", sk.Slug, target)
		}
		data, err := os.ReadFile(target)
		if err != nil {
			return "", fmt.Errorf("read skill %q file %s: %w", sk.Slug, target, err)
		}
		return string(data), nil
	}
	return sk.Content, nil
}

func swapBundleDir(stageDir, bundlesDir, targetDir, id string) error {
	if info, err := os.Lstat(targetDir); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing symlinked plugin install directory %s", targetDir)
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	tmpDir, err := os.MkdirTemp(bundlesDir, id+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp bundle dir: %w", err)
	}
	if err := copyDirSafe(stageDir, tmpDir); err != nil {
		_ = os.RemoveAll(tmpDir)
		return err
	}

	var backupDir string
	if _, err := os.Lstat(targetDir); err == nil {
		backupDir = filepath.Join(bundlesDir, fmt.Sprintf("%s.old-%d", id, time.Now().UnixNano()))
		if err := os.Rename(targetDir, backupDir); err != nil {
			_ = os.RemoveAll(tmpDir)
			return fmt.Errorf("rotate existing bundle dir: %w", err)
		}
	}

	if err := os.Rename(tmpDir, targetDir); err != nil {
		_ = os.RemoveAll(tmpDir)
		if backupDir != "" {
			_ = os.Rename(backupDir, targetDir)
		}
		return fmt.Errorf("install bundle dir %s: %w", targetDir, err)
	}
	if backupDir != "" {
		_ = os.RemoveAll(backupDir)
	}
	return nil
}

func appendUniqueStrings(existing, additions []string) ([]string, []string) {
	if len(additions) == 0 {
		return existing, nil
	}
	seen := make(map[string]bool, len(existing))
	for _, item := range existing {
		seen[item] = true
	}
	out := append([]string(nil), existing...)
	var added []string
	for _, item := range additions {
		if seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
		added = append(added, item)
	}
	return out, added
}

func removeOwnedStrings(current, owned []string, keepSet map[string]bool) []string {
	if len(owned) == 0 || len(current) == 0 {
		return current
	}
	drop := make(map[string]bool, len(owned))
	for _, item := range owned {
		if !keepSet[item] {
			drop[item] = true
		}
	}
	if len(drop) == 0 {
		return current
	}
	out := make([]string, 0, len(current))
	for _, item := range current {
		if !drop[item] {
			out = append(out, item)
		}
	}
	return out
}

func toStringSet(items []string) map[string]bool {
	out := make(map[string]bool, len(items))
	for _, item := range items {
		out[item] = true
	}
	return out
}

func mergeFetchOptions(base, override FetchOptions) FetchOptions {
	out := base
	if override.HTTPClient != nil {
		out.HTTPClient = override.HTTPClient
	}
	if override.GitHubArchiveBaseURL != "" {
		out.GitHubArchiveBaseURL = override.GitHubArchiveBaseURL
	}
	if override.GitHubAPIBaseURL != "" {
		out.GitHubAPIBaseURL = override.GitHubAPIBaseURL
	}
	if override.AllowInsecureHTTP {
		out.AllowInsecureHTTP = true
	}
	return out
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create dir %s: %w", dir, err)
	}
	tmpFile, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file for %s: %w", path, err)
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := func() { _ = os.Remove(tmpPath) }

	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		cleanupTmp()
		return fmt.Errorf("write temp file for %s: %w", path, err)
	}
	if err := tmpFile.Chmod(mode); err != nil {
		_ = tmpFile.Close()
		cleanupTmp()
		return fmt.Errorf("chmod temp file for %s: %w", path, err)
	}
	if err := tmpFile.Close(); err != nil {
		cleanupTmp()
		return fmt.Errorf("close temp file for %s: %w", path, err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		cleanupTmp()
		return fmt.Errorf("replace %s: %w", path, err)
	}
	return nil
}

func readOptionalFile(path string) ([]byte, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	return data, true
}

func restoreOptionalFile(path string, data []byte, existed bool) {
	if !existed {
		_ = os.Remove(path)
		return
	}
	_ = writeFileAtomic(path, data, 0o600)
}
