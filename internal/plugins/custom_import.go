package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/skills"
)

var (
	versionDirPattern = regexp.MustCompile(`^(?:v?\d+(?:\.\d+)+(?:[._-][A-Za-z0-9._-]+)?|[0-9a-fA-F]{7,40})$`)
	userConfigPattern = regexp.MustCompile(`\$\{user_config\.([A-Za-z0-9_.-]+)\}`)
	errNotForeignPlug = errors.New("not a recognized foreign plugin format")
)

var skipDiscoverDirNames = map[string]bool{
	"node_modules": true,
	"__pycache__":  true,
	"dist":         true,
	"build":        true,
	"marketplaces": true,
	"repos":        true,
	"skills":       true,
	"commands":     true,
	"agents":       true,
	"hooks":        true,
	"scripts":      true,
	"references":   true,
	"assets":       true,
}

var nonPluginParentNames = map[string]bool{
	".":                 true,
	"/":                 true,
	"plugins":           true,
	"extensions":        true,
	"cache":             true,
	"Claude Extensions": true,
}

// CustomPluginInput defines fields for creating a custom local amb plugin bundle from the UI/API.
type CustomPluginInput struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Description     string   `json:"description,omitempty"`
	Category        string   `json:"category,omitempty"`
	ServerName      string   `json:"server_name,omitempty"`
	ServerTransport string   `json:"server_transport,omitempty"`
	ServerCommand   string   `json:"server_command,omitempty"`
	ServerArgs      []string `json:"server_args,omitempty"`
	ServerURL       string   `json:"server_url,omitempty"`
	CommandName     string   `json:"command_name,omitempty"`
	CommandBinary   string   `json:"command_binary,omitempty"`
	CommandArgs     []string `json:"command_args,omitempty"`
	CommandDesc     string   `json:"command_desc,omitempty"`
	SkillSlug       string   `json:"skill_slug,omitempty"`
	SkillContent    string   `json:"skill_content,omitempty"`
	AllowPatterns   []string `json:"allow_patterns,omitempty"`
	Enable          bool     `json:"enable"`
	Force           bool     `json:"force"`
}

// DiscoveredPlatformPlugin describes a local plugin/extension bundle discovered inside
// another platform's plugin or extension directories.
type DiscoveredPlatformPlugin struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Description  string   `json:"description,omitempty"`
	Version      string   `json:"version,omitempty"`
	PlatformID   string   `json:"platform_id"`
	PlatformName string   `json:"platform_name"`
	PlatformIcon string   `json:"platform_icon,omitempty"`
	PlatformMono bool     `json:"platform_mono,omitempty"`
	SourcePath   string   `json:"source_path"`
	Kind         string   `json:"kind"` // "amb-bundle", "agent-plugin", "claude-plugin", "codex-plugin", "claude-desktop-ext", "gemini-extension", "platform-plugin"
	ServerCount  int      `json:"server_count"`
	SkillCount   int      `json:"skill_count"`
	Installed    bool     `json:"installed"`
	Warnings     []string `json:"warnings,omitempty"`
}

type platformPluginRoot struct {
	platformID   string
	platformName string
	platformIcon string
	platformMono bool
	rel          string
	maxDepth     int
}

type platformPluginRegistry struct {
	platformID   string
	platformName string
	platformIcon string
	platformMono bool
	rel          string
}

type registeredPluginEntry struct {
	hintID      string
	version     string
	installPath string
}

var platformPluginRoots = []platformPluginRoot{
	// Claude Desktop unpacked extensions (.mcpb / .dxt) across macOS, Windows, Linux
	{platformID: "claude-desktop", platformName: "Claude Desktop", platformIcon: "/icons/claude.svg", rel: filepath.Join("Library", "Application Support", "Claude", "Claude Extensions"), maxDepth: 1},
	{platformID: "claude-desktop", platformName: "Claude Desktop", platformIcon: "/icons/claude.svg", rel: filepath.Join("AppData", "Roaming", "Claude", "Claude Extensions"), maxDepth: 1},
	{platformID: "claude-desktop", platformName: "Claude Desktop", platformIcon: "/icons/claude.svg", rel: filepath.Join(".config", "Claude", "Claude Extensions"), maxDepth: 1},
	// CLI / IDE agent platforms
	{platformID: "claude", platformName: "Claude Code", platformIcon: "/icons/claude.svg", rel: filepath.Join(".claude", "plugins"), maxDepth: 4},
	{platformID: "codex", platformName: "Codex CLI", platformIcon: "/icons/codex.svg", rel: filepath.Join(".codex", "plugins"), maxDepth: 4},
	{platformID: "antigravity", platformName: "Antigravity", platformIcon: "/icons/antigravity.svg", rel: filepath.Join(".gemini", "antigravity", "plugins"), maxDepth: 3},
	{platformID: "antigravity", platformName: "Antigravity", platformIcon: "/icons/antigravity.svg", rel: filepath.Join(".gemini", "antigravity", "extensions"), maxDepth: 3},
	{platformID: "gemini", platformName: "Gemini CLI", platformIcon: "/icons/gemini.svg", rel: filepath.Join(".gemini", "extensions"), maxDepth: 2},
	{platformID: "gemini", platformName: "Gemini CLI", platformIcon: "/icons/gemini.svg", rel: filepath.Join(".gemini", "plugins"), maxDepth: 2},
	{platformID: "opencode", platformName: "OpenCode", platformIcon: "/icons/opencode.svg", platformMono: true, rel: filepath.Join(".config", "opencode", "plugins"), maxDepth: 2},
	{platformID: "hermes", platformName: "Hermes Agent", platformIcon: "/icons/hermesagent.svg", platformMono: true, rel: filepath.Join(".hermes", "plugins"), maxDepth: 2},
	{platformID: "cursor", platformName: "Cursor", platformIcon: "/icons/cursor.svg", platformMono: true, rel: filepath.Join(".cursor", "plugins"), maxDepth: 3},
	{platformID: "kiro", platformName: "Kiro", platformIcon: "/icons/kiro.svg", rel: filepath.Join(".kiro", "plugins"), maxDepth: 2},
	{platformID: "kiro", platformName: "Kiro", platformIcon: "/icons/kiro.svg", rel: filepath.Join(".kiro", "extensions"), maxDepth: 2},
	{platformID: "dsh", platformName: "DeepSeek Harness", platformIcon: "/icons/deepseek.svg", rel: filepath.Join(".dsh", "plugins"), maxDepth: 2},
	{platformID: "dsh", platformName: "DeepSeek Harness", platformIcon: "/icons/deepseek.svg", rel: filepath.Join(".config", "dsh", "plugins"), maxDepth: 2},
	{platformID: "windsurf", platformName: "Windsurf", platformIcon: "/icons/windsurf.svg", platformMono: true, rel: filepath.Join(".codeium", "windsurf", "plugins"), maxDepth: 2},
	{platformID: "copilot", platformName: "GitHub Copilot", platformIcon: "/icons/githubcopilot.svg", platformMono: true, rel: filepath.Join(".copilot", "plugins"), maxDepth: 2},
	{platformID: "agents", platformName: "Shared (~/.agents)", rel: filepath.Join(".agents", "plugins"), maxDepth: 3},
}

var platformPluginRegistries = []platformPluginRegistry{
	{platformID: "claude", platformName: "Claude Code", platformIcon: "/icons/claude.svg", rel: filepath.Join(".claude", "plugins", "installed_plugins.json")},
	{platformID: "codex", platformName: "Codex CLI", platformIcon: "/icons/codex.svg", rel: filepath.Join(".codex", "plugins", "installed_plugins.json")},
}

// CreateCustom builds a local amb plugin bundle from structured input, stages it cleanly,
// installs it into <PluginsDir>/bundles/<id>, and optionally enables it.
func (m *Manager) CreateCustom(ctx context.Context, in CustomPluginInput) (*InstalledPlugin, []string, error) {
	id := strings.TrimSpace(in.ID)
	name := strings.TrimSpace(in.Name)
	if id == "" && name != "" {
		id = normalizePluginSlug(name)
	}
	if err := ValidateID(id); err != nil {
		return nil, nil, err
	}
	if name == "" {
		name = humanizeSlug(id)
	}
	category := strings.TrimSpace(in.Category)
	if category == "" {
		category = "Custom"
	}

	mSpec := Manifest{
		Version:       ManifestVersion,
		ID:            id,
		Name:          name,
		PluginVersion: "0.1.0",
		Category:      category,
		Description:   strings.TrimSpace(in.Description),
		Icon:          "/icons/mcp.svg",
		Tags:          []string{"custom"},
	}

	if srvName := strings.TrimSpace(in.ServerName); srvName != "" {
		tr := strings.ToLower(strings.TrimSpace(in.ServerTransport))
		if tr == "" {
			if strings.TrimSpace(in.ServerURL) != "" {
				tr = "http"
			} else {
				tr = "stdio"
			}
		}
		mSpec.Servers = append(mSpec.Servers, ManifestServer{
			Name:      srvName,
			Transport: tr,
			Command:   strings.TrimSpace(in.ServerCommand),
			Args:      trimNonEmptySlice(in.ServerArgs),
			URL:       strings.TrimSpace(in.ServerURL),
		})
	}

	if cmdName := strings.TrimSpace(in.CommandName); cmdName != "" {
		mSpec.Wrappers.Commands = append(mSpec.Wrappers.Commands, registry.CommandWrapperConfig{
			Name:        cmdName,
			Description: strings.TrimSpace(in.CommandDesc),
			Binary:      strings.TrimSpace(in.CommandBinary),
			FixedArgs:   trimNonEmptySlice(in.CommandArgs),
		})
	}

	stageDir, err := os.MkdirTemp("", "amb-custom-plugin-*")
	if err != nil {
		return nil, nil, fmt.Errorf("create temp plugin dir: %w", err)
	}
	defer os.RemoveAll(stageDir)

	skillSlug := strings.TrimSpace(in.SkillSlug)
	skillContent := strings.TrimSpace(in.SkillContent)
	if skillSlug != "" || skillContent != "" {
		if skillSlug == "" {
			skillSlug = id
		}
		if err := skills.ValidateSlug(skillSlug); err != nil {
			return nil, nil, fmt.Errorf("skill slug: %w", err)
		}
		if skillContent == "" {
			skillContent = fmt.Sprintf("# %s\n\nWorkflow instructions for %s.\n", name, name)
		}
		relSkillPath := path.Join("skills", skillSlug, "SKILL.md")
		absSkillPath := filepath.Join(stageDir, filepath.FromSlash(relSkillPath))
		if err := os.MkdirAll(filepath.Dir(absSkillPath), 0o755); err != nil {
			return nil, nil, err
		}
		formattedSkill := ensureSkillFrontmatter(skillSlug, name, mSpec.Description, skillContent)
		if err := os.WriteFile(absSkillPath, []byte(formattedSkill), 0o644); err != nil {
			return nil, nil, err
		}
		mSpec.Skills = append(mSpec.Skills, ManifestSkill{
			Slug:        skillSlug,
			Name:        name,
			Description: mSpec.Description,
			Path:        relSkillPath,
		})
	}

	for _, pat := range in.AllowPatterns {
		trimmed := strings.TrimSpace(pat)
		if trimmed != "" {
			mSpec.Permissions.Allow = append(mSpec.Permissions.Allow, trimmed)
		}
	}
	if len(mSpec.Permissions.Allow) == 0 && len(mSpec.Wrappers.Commands) > 0 {
		mSpec.Permissions.Allow = append(mSpec.Permissions.Allow, "cmd:"+mSpec.Wrappers.Commands[0].Name)
	}

	if err := ValidateManifest(&mSpec); err != nil {
		return nil, nil, err
	}

	rawYAML, err := yaml.Marshal(&mSpec)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal custom manifest: %w", err)
	}
	if err := os.WriteFile(filepath.Join(stageDir, "amb-plugin.yaml"), rawYAML, 0o644); err != nil {
		return nil, nil, err
	}

	installed, warnings, err := m.Install(ctx, stageDir, InstallOptions{
		Enable: in.Enable,
		Force:  in.Force,
	})
	if err != nil {
		return nil, nil, err
	}
	if err := m.updatePluginSource(installed.ID, "custom:"+installed.ID); err == nil {
		installed.Source = "custom:" + installed.ID
	}
	return installed, warnings, nil
}

// DiscoverPlatformPlugins scans local coding platform plugin directories and installed_plugins.json
// registries read-only for importable native amb bundles and foreign plugin formats (Agent Plugins 1.0,
// Claude Desktop Extensions, Claude Code plugins, Codex plugins, and Gemini extensions).
func (m *Manager) DiscoverPlatformPlugins() ([]DiscoveredPlatformPlugin, error) {
	home, err := m.adapter.HomeDir()
	if err != nil || home == "" {
		return []DiscoveredPlatformPlugin{}, nil
	}
	state, err := m.LoadState()
	if err != nil {
		return nil, err
	}

	seenDirs := make(map[string]bool)
	seenPlatIdx := make(map[string]int)
	pinnedByRegistry := make(map[string]bool)
	var discovered []DiscoveredPlatformPlugin

	addOrMerge := func(item DiscoveredPlatformPlugin, fromRegistry bool) {
		platKey := item.PlatformID + ":" + item.ID
		if existingIdx, exists := seenPlatIdx[platKey]; exists {
			if pinnedByRegistry[platKey] && !fromRegistry {
				return
			}
			if fromRegistry || comparePluginVersions(item.Version, discovered[existingIdx].Version) > 0 {
				discovered[existingIdx] = item
				if fromRegistry {
					pinnedByRegistry[platKey] = true
				}
			}
			return
		}
		seenPlatIdx[platKey] = len(discovered)
		if fromRegistry {
			pinnedByRegistry[platKey] = true
		}
		discovered = append(discovered, item)
	}

	// 1. Scan installed_plugins.json registries first so pinned versions win over cache siblings.
	for _, reg := range platformPluginRegistries {
		regPath := filepath.Join(home, reg.rel)
		entries := readInstalledPluginsRegistry(regPath, home)
		root := platformPluginRoot{
			platformID:   reg.platformID,
			platformName: reg.platformName,
			platformIcon: reg.platformIcon,
			platformMono: reg.platformMono,
		}
		for _, entry := range entries {
			cleanDir := filepath.Clean(entry.installPath)
			if seenDirs[cleanDir] {
				continue
			}
			item, ok := inspectPlatformPluginDir(cleanDir, root, entry.hintID, entry.version, state)
			if !ok {
				continue
			}
			seenDirs[cleanDir] = true
			addOrMerge(item, true)
		}
	}

	// 2. Walk platform plugin/extension directories read-only.
	for _, root := range platformPluginRoots {
		baseDir := filepath.Join(home, root.rel)
		if info, statErr := os.Lstat(baseDir); statErr != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			continue
		}
		candDirs := collectCandidatePluginDirs(baseDir, root.maxDepth)
		for _, dir := range candDirs {
			cleanDir := filepath.Clean(dir)
			if seenDirs[cleanDir] {
				continue
			}
			item, ok := inspectPlatformPluginDir(cleanDir, root, "", "", state)
			if !ok {
				continue
			}
			seenDirs[cleanDir] = true
			addOrMerge(item, false)
		}
	}

	sort.Slice(discovered, func(i, j int) bool {
		if discovered[i].Installed != discovered[j].Installed {
			return !discovered[i].Installed
		}
		if discovered[i].PlatformName != discovered[j].PlatformName {
			return discovered[i].PlatformName < discovered[j].PlatformName
		}
		return discovered[i].ID < discovered[j].ID
	})
	if discovered == nil {
		return []DiscoveredPlatformPlugin{}, nil
	}
	return discovered, nil
}

// ImportPlatformPlugin imports either a native amb-plugin bundle, a local foreign plugin folder
// (Claude Desktop Extension, Claude Code, Codex, Agent Plugin 1.0, Gemini extension), or a
// local .mcpb / .dxt / .zip archive into amb.
func (m *Manager) ImportPlatformPlugin(ctx context.Context, sourcePath, idOverride string, enable, force bool) (*InstalledPlugin, []string, error) {
	cleanSrc, isArchive, err := m.resolveSafePluginSource(sourcePath)
	if err != nil {
		return nil, nil, err
	}

	overrideID := strings.TrimSpace(idOverride)
	if overrideID != "" {
		if err := ValidateID(overrideID); err != nil {
			return nil, nil, err
		}
	}

	if isArchive {
		info, statErr := os.Lstat(cleanSrc)
		if statErr != nil {
			return nil, nil, statErr
		}
		if info.Size() > maxArchiveBytes {
			return nil, nil, fmt.Errorf("plugin archive %s exceeds size limit (%d bytes)", cleanSrc, maxArchiveBytes)
		}
		data, readErr := os.ReadFile(cleanSrc)
		if readErr != nil {
			return nil, nil, readErr
		}
		unpackedDir, tmpErr := os.MkdirTemp("", "amb-import-archive-*")
		if tmpErr != nil {
			return nil, nil, fmt.Errorf("create temp unpack dir: %w", tmpErr)
		}
		defer os.RemoveAll(unpackedDir)

		if err := extractArchiveIntoStage(data, false, unpackedDir, ""); err != nil {
			return nil, nil, err
		}
		var parseWarnings []string
		if manifest, _, loadErr := LoadManifestFromDir(unpackedDir); loadErr == nil {
			if overrideID != "" && overrideID != manifest.ID {
				return nil, nil, fmt.Errorf("cannot rename native amb archive %q to %q", manifest.ID, overrideID)
			}
		} else {
			spec, ok := parseForeignPluginDir(unpackedDir, "${plugin_dir}", overrideID, "")
			if !ok {
				return nil, nil, fmt.Errorf("no MCP servers, plugin manifest, or SKILL.md files found in archive %s", cleanSrc)
			}
			parseWarnings, err = materializeForeignPluginInDir(spec, unpackedDir, overrideID)
			if err != nil {
				return nil, nil, err
			}
		}
		installed, installWarnings, instErr := m.Install(ctx, unpackedDir, InstallOptions{
			Enable: enable,
			Force:  force,
		})
		if instErr != nil {
			return nil, nil, instErr
		}
		srcTag := "import:" + cleanSrc
		if err := m.updatePluginSource(installed.ID, srcTag); err == nil {
			installed.Source = srcTag
		}
		return installed, mergeUniqueWarnings(parseWarnings, installWarnings), nil
	}

	// If the folder is already a native amb bundle and caller doesn't override ID, install directly.
	if manifest, _, err := LoadManifestFromDir(cleanSrc); err == nil {
		if overrideID == "" || overrideID == manifest.ID {
			installed, warnings, instErr := m.Install(ctx, cleanSrc, InstallOptions{
				Enable: enable,
				Force:  force,
			})
			if instErr != nil {
				return nil, nil, instErr
			}
			return installed, warnings, nil
		}
	}

	spec, ok := parseForeignPluginDir(cleanSrc, cleanSrc, overrideID, "")
	if !ok {
		return nil, nil, fmt.Errorf("no MCP servers or SKILL.md files found in %s", cleanSrc)
	}
	if len(spec.servers) == 0 && len(spec.skills) == 0 {
		if len(spec.warnings) > 0 {
			return nil, spec.warnings, fmt.Errorf("no importable MCP servers or SKILL.md files found in %s (%s)", cleanSrc, strings.Join(spec.warnings, "; "))
		}
		return nil, nil, fmt.Errorf("no MCP servers or SKILL.md files found in %s", cleanSrc)
	}

	stageDir, err := os.MkdirTemp("", "amb-import-plugin-*")
	if err != nil {
		return nil, nil, fmt.Errorf("create staging dir: %w", err)
	}
	defer os.RemoveAll(stageDir)

	mSpec, copyErr := buildForeignManifestAndStageSkills(spec, stageDir, overrideID)
	if copyErr != nil {
		return nil, nil, copyErr
	}
	rawYAML, err := yaml.Marshal(&mSpec)
	if err != nil {
		return nil, nil, err
	}
	if err := os.WriteFile(filepath.Join(stageDir, "amb-plugin.yaml"), rawYAML, 0o644); err != nil {
		return nil, nil, err
	}

	installed, installWarnings, err := m.Install(ctx, stageDir, InstallOptions{
		Enable: enable,
		Force:  force,
	})
	if err != nil {
		return nil, nil, err
	}
	srcTag := "import:" + cleanSrc
	if err := m.updatePluginSource(installed.ID, srcTag); err == nil {
		installed.Source = srcTag
	}
	return installed, mergeUniqueWarnings(spec.warnings, installWarnings), nil
}

// adaptForeignStagedBundle inspects an already-staged directory (from GitHub, remote archive, or
// local .mcpb/.dxt archive/folder) and materializes an amb-plugin.yaml when it carries a recognized
// foreign plugin manifest (plugin.json, .claude-plugin/plugin.json, .codex-plugin/plugin.json,
// gemini-extension.json, or DXT/MCPB manifest.json).
func adaptForeignStagedBundle(stageDir string) ([]string, error) {
	if !hasExplicitForeignManifest(stageDir) {
		return nil, errNotForeignPlug
	}
	spec, ok := parseForeignPluginDir(stageDir, "${plugin_dir}", "", "")
	if !ok {
		return nil, errNotForeignPlug
	}
	return materializeForeignPluginInDir(spec, stageDir, "")
}

func materializeForeignPluginInDir(spec *foreignPluginSpec, targetDir, overrideID string) ([]string, error) {
	if spec == nil {
		return nil, errNotForeignPlug
	}
	if len(spec.servers) == 0 && len(spec.skills) == 0 {
		if len(spec.warnings) > 0 {
			return spec.warnings, fmt.Errorf("plugin contains no valid MCP servers or skills (%s)", strings.Join(spec.warnings, "; "))
		}
		return nil, fmt.Errorf("plugin contains no valid MCP servers or skills")
	}
	mSpec, err := buildForeignManifestAndStageSkills(spec, targetDir, overrideID)
	if err != nil {
		return nil, err
	}
	rawYAML, err := yaml.Marshal(&mSpec)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(targetDir, "amb-plugin.yaml"), rawYAML, 0o644); err != nil {
		return nil, err
	}
	return spec.warnings, nil
}

func buildForeignManifestAndStageSkills(spec *foreignPluginSpec, targetDir, overrideID string) (Manifest, error) {
	id := strings.TrimSpace(overrideID)
	if id == "" {
		id = spec.id
	}
	if err := ValidateID(id); err != nil {
		return Manifest{}, err
	}
	name := strings.TrimSpace(spec.name)
	if name == "" {
		name = humanizeSlug(id)
	}
	tags := []string{"imported"}
	if spec.kind != "" && spec.kind != "platform-plugin" {
		tags = append(tags, spec.kind)
	}
	for _, t := range spec.tags {
		t = normalizePluginSlug(t)
		if t != "" && !stringInSlice(tags, t) && len(tags) < 6 {
			tags = append(tags, t)
		}
	}
	ver := strings.TrimSpace(spec.version)
	if ver == "" {
		ver = "0.1.0"
	}

	mSpec := Manifest{
		Version:       ManifestVersion,
		ID:            id,
		Name:          name,
		PluginVersion: ver,
		Category:      "Imported",
		Description:   strings.TrimSpace(spec.description),
		Author:        strings.TrimSpace(spec.author),
		Homepage:      strings.TrimSpace(spec.homepage),
		License:       strings.TrimSpace(spec.license),
		Icon:          "/icons/mcp.svg",
		Tags:          tags,
		Servers:       spec.servers,
	}

	for _, sk := range spec.skills {
		relPath := path.Join("skills", sk.slug, "SKILL.md")
		absDst := filepath.Join(targetDir, filepath.FromSlash(relPath))
		cleanSrcSkill := filepath.Clean(sk.skillMDPath)
		if cleanSrcSkill != filepath.Clean(absDst) {
			if err := copyRegularFile(cleanSrcSkill, absDst, 0o644); err != nil {
				return Manifest{}, err
			}
		}
		mSpec.Skills = append(mSpec.Skills, ManifestSkill{
			Slug:        sk.slug,
			Name:        sk.name,
			Description: sk.description,
			Path:        relPath,
		})
	}

	if err := ValidateManifest(&mSpec); err != nil {
		return Manifest{}, err
	}
	return mSpec, nil
}

func (m *Manager) updatePluginSource(id, source string) error {
	state, err := m.LoadState()
	if err != nil {
		return err
	}
	pl, ok := state.Plugins[id]
	if !ok {
		return nil
	}
	pl.Source = source
	pl.UpdatedAt = time.Now().UTC()
	state.Plugins[id] = pl
	return m.saveState(state)
}

func (m *Manager) resolveSafePluginSource(sourcePath string) (cleanSrc string, isArchive bool, err error) {
	raw := strings.TrimSpace(sourcePath)
	if raw == "" {
		return "", false, fmt.Errorf("source_path is required")
	}
	home, _ := m.adapter.HomeDir()
	cfgDir, _ := m.adapter.ConfigDir()
	if raw == "~" || strings.HasPrefix(raw, "~/") || strings.HasPrefix(raw, `~\`) {
		if home == "" {
			return "", false, fmt.Errorf("cannot expand ~ without home directory")
		}
		if raw == "~" {
			raw = home
		} else {
			raw = filepath.Join(home, filepath.FromSlash(raw[2:]))
		}
	}
	cleanSrc = filepath.Clean(raw)
	if !filepath.IsAbs(cleanSrc) {
		return "", false, fmt.Errorf("source_path must be an absolute path")
	}

	allowed := (home != "" && ensureContainedPath(home, cleanSrc) == nil) ||
		(cfgDir != "" && ensureContainedPath(cfgDir, cleanSrc) == nil)
	if !allowed {
		return "", false, fmt.Errorf("refusing to import plugin outside home or config directory: %s", cleanSrc)
	}

	info, err := os.Lstat(cleanSrc)
	if err != nil {
		return "", false, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", false, fmt.Errorf("refusing symlinked plugin source %s", cleanSrc)
	}
	if info.IsDir() {
		return cleanSrc, false, nil
	}
	if info.Mode().IsRegular() && isPluginArchiveExt(cleanSrc) {
		return cleanSrc, true, nil
	}
	return "", false, fmt.Errorf("plugin source %s must be a directory or .mcpb/.dxt/.zip archive", cleanSrc)
}

func isPluginArchiveExt(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".mcpb", ".dxt", ".zip":
		return true
	default:
		return false
	}
}

func readInstalledPluginsRegistry(regPath, home string) []registeredPluginEntry {
	info, err := os.Lstat(regPath)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() > maxManifestReadBytes {
		return nil
	}
	data, err := os.ReadFile(regPath)
	if err != nil {
		return nil
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil
	}
	pluginsRaw, ok := doc["plugins"].(map[string]any)
	if !ok || len(pluginsRaw) == 0 {
		return nil
	}

	keys := make([]string, 0, len(pluginsRaw))
	for k := range pluginsRaw {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var entries []registeredPluginEntry
	for _, key := range keys {
		hintID := strings.TrimSpace(key)
		if at := strings.IndexByte(hintID, '@'); at > 0 {
			hintID = hintID[:at]
		}
		hintID = normalizePluginSlug(hintID)

		var rawRecs []map[string]any
		switch val := pluginsRaw[key].(type) {
		case []any:
			for _, item := range val {
				if m, ok := item.(map[string]any); ok {
					rawRecs = append(rawRecs, m)
				}
			}
		case map[string]any:
			rawRecs = append(rawRecs, val)
		}

		for _, rec := range rawRecs {
			pStr, _ := rec["installPath"].(string)
			if strings.TrimSpace(pStr) == "" {
				pStr, _ = rec["path"].(string)
			}
			pStr = strings.TrimSpace(pStr)
			if pStr == "" {
				continue
			}
			if pStr == "~" || strings.HasPrefix(pStr, "~/") || strings.HasPrefix(pStr, `~\`) {
				pStr = filepath.Join(home, filepath.FromSlash(pStr[2:]))
			}
			cleanPath := filepath.Clean(pStr)
			if !filepath.IsAbs(cleanPath) || ensureContainedPath(home, cleanPath) != nil {
				continue
			}
			dirInfo, statErr := os.Lstat(cleanPath)
			if statErr != nil || dirInfo.Mode()&os.ModeSymlink != 0 || !dirInfo.IsDir() {
				continue
			}
			ver, _ := rec["version"].(string)
			entries = append(entries, registeredPluginEntry{
				hintID:      hintID,
				version:     strings.TrimSpace(ver),
				installPath: cleanPath,
			})
		}
	}
	return entries
}

func collectCandidatePluginDirs(baseDir string, maxDepth int) []string {
	type item struct {
		dir   string
		depth int
	}
	var out []string
	queue := []item{{dir: baseDir, depth: 0}}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur.depth > 0 {
			out = append(out, cur.dir)
			if hasAnyRecognizedPluginManifest(cur.dir) {
				continue
			}
		}
		if cur.depth >= maxDepth {
			continue
		}
		entries, err := os.ReadDir(cur.dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.Type()&os.ModeSymlink != 0 || !entry.IsDir() {
				continue
			}
			name := entry.Name()
			if strings.HasPrefix(name, ".") || skipDiscoverDirNames[name] {
				continue
			}
			queue = append(queue, item{dir: filepath.Join(cur.dir, name), depth: cur.depth + 1})
		}
	}
	return out
}

func hasAnyRecognizedPluginManifest(dir string) bool {
	for _, name := range ManifestFileNames {
		if isRegularNonSymlink(filepath.Join(dir, name)) {
			return true
		}
	}
	return hasExplicitForeignManifest(dir)
}

func hasExplicitForeignManifest(dir string) bool {
	if isRegularNonSymlink(filepath.Join(dir, ".claude-plugin", "plugin.json")) ||
		isRegularNonSymlink(filepath.Join(dir, ".codex-plugin", "plugin.json")) ||
		isRegularNonSymlink(filepath.Join(dir, "gemini-extension.json")) {
		return true
	}
	if doc, ok := readSafeJSONMap(filepath.Join(dir, "plugin.json")); ok {
		if name, _ := doc["name"].(string); strings.TrimSpace(name) != "" {
			return true
		}
	}
	if doc, ok := readSafeJSONMap(filepath.Join(dir, "manifest.json")); ok {
		return isDXTManifestDoc(doc)
	}
	return false
}

func isDXTManifestDoc(doc map[string]any) bool {
	if doc == nil {
		return false
	}
	if dv, _ := doc["dxt_version"].(string); strings.TrimSpace(dv) != "" {
		return true
	}
	if srv, ok := doc["server"].(map[string]any); ok {
		if _, hasCfg := srv["mcp_config"].(map[string]any); hasCfg {
			return true
		}
		if doc["manifest_version"] != nil {
			return true
		}
	}
	return false
}

func inspectPlatformPluginDir(dir string, root platformPluginRoot, hintID, versionHint string, state *PluginState) (DiscoveredPlatformPlugin, bool) {
	if manifest, _, err := LoadManifestFromDir(dir); err == nil {
		_, installed := state.Plugins[manifest.ID]
		return DiscoveredPlatformPlugin{
			ID:           manifest.ID,
			Name:         manifest.Name,
			Description:  manifest.Description,
			Version:      manifest.PluginVersion,
			PlatformID:   root.platformID,
			PlatformName: root.platformName,
			PlatformIcon: root.platformIcon,
			PlatformMono: root.platformMono,
			SourcePath:   dir,
			Kind:         "amb-bundle",
			ServerCount:  len(manifest.Servers),
			SkillCount:   len(manifest.Skills),
			Installed:    installed,
		}, true
	}

	spec, ok := parseForeignPluginDir(dir, dir, hintID, versionHint)
	if !ok {
		return DiscoveredPlatformPlugin{}, false
	}
	if len(spec.servers) == 0 && len(spec.skills) == 0 {
		return DiscoveredPlatformPlugin{}, false
	}

	_, installed := state.Plugins[spec.id]
	return DiscoveredPlatformPlugin{
		ID:           spec.id,
		Name:         spec.name,
		Description:  spec.description,
		Version:      spec.version,
		PlatformID:   root.platformID,
		PlatformName: root.platformName,
		PlatformIcon: root.platformIcon,
		PlatformMono: root.platformMono,
		SourcePath:   dir,
		Kind:         spec.kind,
		ServerCount:  len(spec.servers),
		SkillCount:   len(spec.skills),
		Installed:    installed,
		Warnings:     spec.warnings,
	}, true
}

type foreignPluginSpec struct {
	id          string
	name        string
	description string
	version     string
	author      string
	homepage    string
	license     string
	tags        []string
	kind        string
	servers     []ManifestServer
	skills      []discoveredPluginSkill
	warnings    []string
}

func parseForeignPluginDir(dir, rootVal, hintID, versionHint string) (*foreignPluginSpec, bool) {
	spec := &foreignPluginSpec{
		kind:    "platform-plugin",
		version: strings.TrimSpace(versionHint),
	}

	var manifestDoc map[string]any
	hasExplicit := false

	switch {
	case isRegularNonSymlink(filepath.Join(dir, ".claude-plugin", "plugin.json")):
		if doc, ok := readSafeJSONMap(filepath.Join(dir, ".claude-plugin", "plugin.json")); ok {
			spec.kind = "claude-plugin"
			manifestDoc = doc
			hasExplicit = true
		}
	case isRegularNonSymlink(filepath.Join(dir, ".codex-plugin", "plugin.json")):
		if doc, ok := readSafeJSONMap(filepath.Join(dir, ".codex-plugin", "plugin.json")); ok {
			spec.kind = "codex-plugin"
			manifestDoc = doc
			hasExplicit = true
		}
	case isRegularNonSymlink(filepath.Join(dir, "gemini-extension.json")):
		if doc, ok := readSafeJSONMap(filepath.Join(dir, "gemini-extension.json")); ok {
			spec.kind = "gemini-extension"
			manifestDoc = doc
			hasExplicit = true
		}
	case isRegularNonSymlink(filepath.Join(dir, "manifest.json")):
		if doc, ok := readSafeJSONMap(filepath.Join(dir, "manifest.json")); ok {
			manifestDoc = doc
			if isDXTManifestDoc(doc) {
				spec.kind = "claude-desktop-ext"
				hasExplicit = true
			}
		}
	case isRegularNonSymlink(filepath.Join(dir, "plugin.json")):
		if doc, ok := readSafeJSONMap(filepath.Join(dir, "plugin.json")); ok {
			if name, _ := doc["name"].(string); strings.TrimSpace(name) != "" {
				spec.kind = "agent-plugin"
				manifestDoc = doc
				hasExplicit = true
			}
		}
	}

	if manifestDoc == nil {
		if doc, ok := readSafeJSONMap(filepath.Join(dir, "package.json")); ok {
			manifestDoc = doc
		}
	}

	var manifestID, manifestName string
	var inlineServerMaps []map[string]any
	var extraMCPFiles []string
	var extraSkillDirs []string

	if manifestDoc != nil {
		manifestID, _ = manifestDoc["id"].(string)
		rawName, _ := manifestDoc["name"].(string)
		displayName, _ := manifestDoc["display_name"].(string)
		manifestName = strings.TrimSpace(rawName)
		if iface, ok := manifestDoc["interface"].(map[string]any); ok {
			if dn, _ := iface["displayName"].(string); strings.TrimSpace(dn) != "" && strings.TrimSpace(displayName) == "" {
				displayName = strings.TrimSpace(dn)
			}
			if sd, _ := iface["shortDescription"].(string); strings.TrimSpace(sd) != "" && spec.description == "" {
				spec.description = strings.TrimSpace(sd)
			}
		}
		if strings.TrimSpace(displayName) != "" {
			spec.name = strings.TrimSpace(displayName)
		} else {
			spec.name = manifestName
		}
		if d, _ := manifestDoc["description"].(string); strings.TrimSpace(d) != "" {
			spec.description = strings.TrimSpace(d)
		}
		if v, _ := manifestDoc["version"].(string); strings.TrimSpace(v) != "" {
			spec.version = strings.TrimSpace(v)
		}
		if hp, _ := manifestDoc["homepage"].(string); strings.TrimSpace(hp) != "" {
			spec.homepage = strings.TrimSpace(hp)
		}
		if lic, _ := manifestDoc["license"].(string); strings.TrimSpace(lic) != "" {
			spec.license = strings.TrimSpace(lic)
		}
		switch au := manifestDoc["author"].(type) {
		case string:
			spec.author = strings.TrimSpace(au)
		case map[string]any:
			if n, _ := au["name"].(string); strings.TrimSpace(n) != "" {
				spec.author = strings.TrimSpace(n)
			}
		}
		spec.tags = append(spec.tags, extractPluginStringSlice(manifestDoc["keywords"])...)

		for _, key := range []string{"mcpServers", "mcp_servers"} {
			switch rawMCP := manifestDoc[key].(type) {
			case map[string]any:
				inlineServerMaps = append(inlineServerMaps, rawMCP)
			case string:
				if cleanRel := resolveSafeRelativeJSON(dir, rawMCP); cleanRel != "" {
					extraMCPFiles = append(extraMCPFiles, cleanRel)
				}
			}
		}

		switch rawSkills := manifestDoc["skills"].(type) {
		case string:
			if rel := resolveSafeRelativeDir(dir, rawSkills); rel != "" {
				extraSkillDirs = append(extraSkillDirs, rel)
			}
		case []any:
			for _, s := range extractPluginStringSlice(rawSkills) {
				if rel := resolveSafeRelativeDir(dir, s); rel != "" {
					extraSkillDirs = append(extraSkillDirs, rel)
				}
			}
		}
	}

	spec.id = deriveForeignPluginID(dir, manifestID, manifestName, hintID)
	if ValidateID(spec.id) != nil {
		return nil, false
	}
	if spec.name == "" {
		spec.name = humanizeSlug(spec.id)
	}

	var serverWarns []string
	spec.servers, serverWarns = readPlatformPluginServers(dir, rootVal, spec.id, manifestDoc, inlineServerMaps, extraMCPFiles)
	spec.warnings = append(spec.warnings, serverWarns...)

	var skillWarns []string
	spec.skills, skillWarns = readPlatformPluginSkills(dir, spec.id, hasExplicit, extraSkillDirs)
	spec.warnings = append(spec.warnings, skillWarns...)

	if !hasExplicit && len(spec.servers) == 0 && len(spec.skills) == 0 {
		return nil, false
	}
	return spec, true
}

func deriveForeignPluginID(dir, manifestID, manifestName, hintID string) string {
	candidates := []string{strings.TrimSpace(manifestID)}
	if nm := strings.TrimSpace(manifestName); nm != "" {
		if strings.HasPrefix(nm, "@") {
			if _, after, ok := strings.Cut(nm, "/"); ok && strings.TrimSpace(after) != "" {
				candidates = append(candidates, after)
			}
		}
		candidates = append(candidates, nm)
	}
	if strings.TrimSpace(hintID) != "" {
		candidates = append(candidates, hintID)
	}

	base := filepath.Base(dir)
	if isVersionLikeDirName(base) {
		parent := filepath.Base(filepath.Dir(dir))
		if !nonPluginParentNames[parent] {
			candidates = append(candidates, parent)
		}
	}
	candidates = append(candidates, base)

	for _, c := range candidates {
		slug := normalizePluginSlug(c)
		if slug != "" && ValidateID(slug) == nil {
			return slug
		}
	}
	return ""
}

func isVersionLikeDirName(name string) bool {
	return versionDirPattern.MatchString(strings.TrimSpace(name))
}

func readPlatformPluginServers(
	dir, rootVal, fallbackServerName string,
	manifestDoc map[string]any,
	inlineMaps []map[string]any,
	extraFiles []string,
) ([]ManifestServer, []string) {
	candidates := []string{
		filepath.Join(dir, ".mcp.json"),
		filepath.Join(dir, "mcp.json"),
		filepath.Join(dir, "mcp_config.json"),
		filepath.Join(dir, ".claude-plugin", "mcp.json"),
		filepath.Join(dir, ".codex-plugin", "mcp.json"),
	}
	candidates = append(candidates, extraFiles...)

	var out []ManifestServer
	var warnings []string
	seen := make(map[string]bool)

	consumeServerMap := func(m map[string]any) {
		if len(m) == 0 {
			return
		}
		names := make([]string, 0, len(m))
		for k := range m {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, srvName := range names {
			trimmed := strings.TrimSpace(srvName)
			if trimmed == "" || strings.EqualFold(trimmed, "amb") || seen[trimmed] {
				continue
			}
			entry, ok := m[srvName].(map[string]any)
			if !ok {
				continue
			}
			ms, srvWarns, valid := parsePluginManifestServer(trimmed, entry, rootVal)
			warnings = append(warnings, srvWarns...)
			if !valid {
				continue
			}
			seen[trimmed] = true
			out = append(out, ms)
		}
	}

	// 1. Inline mcpServers maps from manifest.json / plugin.json / gemini-extension.json
	for _, im := range inlineMaps {
		consumeServerMap(im)
	}

	// 2. Claude Desktop DXT/MCPB server.mcp_config
	if manifestDoc != nil {
		if srvDoc, ok := manifestDoc["server"].(map[string]any); ok {
			if mcpCfg, ok := parseDXTServerEntry(fallbackServerName, srvDoc, rootVal); ok && !seen[mcpCfg.Name] {
				ms, srvWarns, valid := parsePluginManifestServer(mcpCfg.Name, mcpCfg.Raw, rootVal)
				warnings = append(warnings, srvWarns...)
				if valid {
					seen[ms.Name] = true
					out = append(out, ms)
				}
			}
		}
	}

	// 3. Companion MCP JSON files
	for _, p := range candidates {
		info, err := os.Lstat(p)
		if err != nil {
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 {
			warnings = append(warnings, fmt.Sprintf("skipped symlinked MCP config %s", filepath.Base(p)))
			continue
		}
		if !info.Mode().IsRegular() || info.Size() > maxManifestReadBytes {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("could not read %s: %v", filepath.Base(p), err))
			continue
		}
		var doc map[string]any
		if err := json.Unmarshal(data, &doc); err != nil {
			warnings = append(warnings, fmt.Sprintf("malformed JSON in %s: %v", filepath.Base(p), err))
			continue
		}
		consumeServerMap(doc)
		for _, key := range []string{"mcpServers", "mcp_servers", "mcp", "servers"} {
			if sub, ok := doc[key].(map[string]any); ok {
				consumeServerMap(sub)
			}
		}
	}

	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, deduplicateStrings(warnings)
}

type dxtParsedServer struct {
	Name string
	Raw  map[string]any
}

func parseDXTServerEntry(defaultName string, srvDoc map[string]any, rootVal string) (dxtParsedServer, bool) {
	srvName := strings.TrimSpace(defaultName)
	if srvName == "" {
		srvName = "server"
	}
	rawCfg := make(map[string]any)
	if mc, ok := srvDoc["mcp_config"].(map[string]any); ok {
		for k, v := range mc {
			rawCfg[k] = v
		}
	}
	if cmd, _ := rawCfg["command"].(string); strings.TrimSpace(cmd) == "" {
		entryPoint, _ := srvDoc["entry_point"].(string)
		entryPoint = strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(entryPoint)), "./")
		srvType := strings.ToLower(strings.TrimSpace(fmt.Sprint(srvDoc["type"])))
		if entryPoint != "" {
			fullEntry := entryPoint
			if rootVal != "" {
				fullEntry = strings.TrimRight(rootVal, `/\`) + "/" + entryPoint
			}
			switch srvType {
			case "node":
				rawCfg["command"] = "node"
				rawCfg["args"] = []any{fullEntry}
			case "python":
				rawCfg["command"] = "python3"
				rawCfg["args"] = []any{fullEntry}
			case "binary":
				rawCfg["command"] = fullEntry
			}
		}
	}
	if len(rawCfg) == 0 {
		return dxtParsedServer{}, false
	}
	return dxtParsedServer{Name: srvName, Raw: rawCfg}, true
}

func parsePluginManifestServer(name string, entry map[string]any, rootVal string) (ManifestServer, []string, bool) {
	var warnings []string
	ms := ManifestServer{
		Name:      name,
		Transport: "stdio",
	}

	rawURL := firstNonEmptyString(entry, "url", "serverUrl", "httpUrl", "uri")
	typ := strings.ToLower(strings.TrimSpace(firstNonEmptyString(entry, "type", "transport")))

	switch typ {
	case "http", "sse", "remote", "streamable-http", "streamable_http", "streamablehttp":
		if strings.TrimSpace(rawURL) == "" {
			warnings = append(warnings, fmt.Sprintf("skipped server %q (%s): missing url", name, typ))
			return ms, warnings, false
		}
		ms.Transport = "http"
		ms.URL = expandPluginRootVars(strings.TrimSpace(rawURL), rootVal)
	case "", "stdio":
		if strings.TrimSpace(rawURL) != "" && entry["command"] == nil {
			ms.Transport = "http"
			ms.URL = expandPluginRootVars(strings.TrimSpace(rawURL), rootVal)
		} else {
			switch cmd := entry["command"].(type) {
			case string:
				ms.Command = expandPluginRootVars(strings.TrimSpace(cmd), rootVal)
				ms.Args = expandPluginRootSlice(extractPluginStringSlice(entry["args"]), rootVal)
			case []any:
				parts := expandPluginRootSlice(extractPluginStringSlice(cmd), rootVal)
				if len(parts) > 0 {
					ms.Command = parts[0]
					if len(parts) > 1 {
						ms.Args = parts[1:]
					}
				}
			}
			if ms.Command == "" {
				warnings = append(warnings, fmt.Sprintf("skipped server %q: missing stdio command", name))
				return ms, warnings, false
			}
			if strings.EqualFold(filepath.Base(ms.Command), "amb") && len(ms.Args) > 0 && ms.Args[0] == "serve" {
				return ms, warnings, false
			}
		}
	default:
		warnings = append(warnings, fmt.Sprintf("skipped server %q: unsupported transport %q", name, typ))
		return ms, warnings, false
	}

	for _, match := range userConfigPattern.FindAllStringSubmatch(ms.Command+" "+strings.Join(ms.Args, " ")+" "+ms.URL, -1) {
		warnings = append(warnings, fmt.Sprintf("server %q references ${user_config.%s} — configure before running", name, match[1]))
	}

	if envMap, envWarns := extractRedactedStringMap(name, "env", entry["env"], rootVal); len(envMap) > 0 || len(envWarns) > 0 {
		ms.Env = envMap
		warnings = append(warnings, envWarns...)
	}
	if hdrMap, hdrWarns := extractRedactedStringMap(name, "header", entry["headers"], rootVal); len(hdrMap) > 0 || len(hdrWarns) > 0 {
		ms.Headers = hdrMap
		warnings = append(warnings, hdrWarns...)
	}
	return ms, warnings, true
}

func expandPluginRootSlice(items []string, rootVal string) []string {
	if len(items) == 0 {
		return nil
	}
	out := make([]string, len(items))
	for i, s := range items {
		out[i] = expandPluginRootVars(s, rootVal)
	}
	return out
}

func expandPluginRootVars(s, rootVal string) string {
	if s == "" || rootVal == "" {
		return s
	}
	for _, token := range []string{
		"${__dirname}",
		"${CLAUDE_PLUGIN_ROOT}",
		"${CODEX_PLUGIN_ROOT}",
		"${PLUGIN_ROOT}",
		"${extensionPath}",
		"${extension_dir}",
	} {
		s = strings.ReplaceAll(s, token, rootVal)
	}
	return s
}

func extractRedactedStringMap(serverName, scope string, raw any, rootVal string) (map[string]string, []string) {
	m, ok := raw.(map[string]any)
	if !ok || len(m) == 0 {
		return nil, nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make(map[string]string, len(m))
	var warnings []string
	for _, rawKey := range keys {
		v := m[rawKey]
		k := strings.TrimSpace(rawKey)
		if k == "" || v == nil {
			continue
		}
		val := expandPluginRootVars(fmt.Sprint(v), rootVal)
		trimmedVal := strings.TrimSpace(val)
		upper := strings.ToUpper(k)
		isSecret := false
		for _, marker := range []string{"TOKEN", "SECRET", "API_KEY", "APIKEY", "PASSWORD", "PASSWD", "AUTH", "BEARER", "COOKIE", "CREDENTIAL"} {
			if strings.Contains(upper, marker) {
				isSecret = true
				break
			}
		}
		hasUserCfg := userConfigPattern.MatchString(trimmedVal)
		if isSecret && trimmedVal != "" {
			if hasUserCfg || !strings.HasPrefix(trimmedVal, "${secret:") {
				secName := normalizeSecretPlaceholderName(k)
				if hasUserCfg || !strings.HasPrefix(trimmedVal, "${") {
					val = "${secret:" + secName + "}"
					warnings = append(warnings, fmt.Sprintf("server %q %s %q mapped to ${secret:%s}", serverName, scope, k, secName))
				}
			}
		} else if hasUserCfg {
			for _, match := range userConfigPattern.FindAllStringSubmatch(trimmedVal, -1) {
				warnings = append(warnings, fmt.Sprintf("server %q %s %q requires ${user_config.%s}", serverName, scope, k, match[1]))
			}
		}
		out[k] = val
	}
	return out, warnings
}

func normalizeSecretPlaceholderName(key string) string {
	upper := strings.ToUpper(strings.TrimSpace(key))
	var b strings.Builder
	for i := 0; i < len(upper); i++ {
		ch := upper[i]
		if (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' {
			b.WriteByte(ch)
		} else {
			b.WriteByte('_')
		}
	}
	res := strings.Trim(b.String(), "_")
	if res == "" {
		return "SECRET_VALUE"
	}
	return res
}

type discoveredPluginSkill struct {
	slug        string
	name        string
	description string
	skillMDPath string
}

func readPlatformPluginSkills(dir, pluginID string, hasExplicit bool, extraSkillDirs []string) ([]discoveredPluginSkill, []string) {
	skillRoots := []string{filepath.Join(dir, "skills")}
	skillRoots = append(skillRoots, extraSkillDirs...)

	var out []discoveredPluginSkill
	var warnings []string
	seenSlugs := make(map[string]bool)
	seenRoots := make(map[string]bool)

	addSkillFile := func(slug, mdPath string) {
		if skills.ValidateSlug(slug) != nil || seenSlugs[slug] {
			return
		}
		mdInfo, err := os.Lstat(mdPath)
		if err != nil {
			return
		}
		if mdInfo.Mode()&os.ModeSymlink != 0 {
			warnings = append(warnings, fmt.Sprintf("skipped symlinked skill %q", slug))
			return
		}
		if !mdInfo.Mode().IsRegular() || mdInfo.Size() > maxManifestReadBytes {
			return
		}
		name, desc := parseSkillFrontmatter(mdPath, slug)
		seenSlugs[slug] = true
		out = append(out, discoveredPluginSkill{
			slug:        slug,
			name:        name,
			description: desc,
			skillMDPath: mdPath,
		})
	}

	for _, root := range skillRoots {
		cleanRoot := filepath.Clean(root)
		if seenRoots[cleanRoot] {
			continue
		}
		seenRoots[cleanRoot] = true

		info, err := os.Lstat(cleanRoot)
		if err != nil {
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 {
			warnings = append(warnings, fmt.Sprintf("skipped symlinked skills directory %s", filepath.Base(cleanRoot)))
			continue
		}
		if !info.IsDir() {
			continue
		}
		entries, err := os.ReadDir(cleanRoot)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.Type()&os.ModeSymlink != 0 || !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
				continue
			}
			subDir := filepath.Join(cleanRoot, entry.Name())
			directMD := filepath.Join(subDir, "SKILL.md")
			if isRegularNonSymlink(directMD) {
				addSkillFile(normalizePluginSlug(entry.Name()), directMD)
				continue
			}
			// Also support nested group directories (e.g. skills/<group>/<slug>/SKILL.md).
			nested, nestedErr := os.ReadDir(subDir)
			if nestedErr != nil {
				continue
			}
			for _, subEntry := range nested {
				if subEntry.Type()&os.ModeSymlink != 0 || !subEntry.IsDir() || strings.HasPrefix(subEntry.Name(), ".") {
					continue
				}
				addSkillFile(normalizePluginSlug(subEntry.Name()), filepath.Join(subDir, subEntry.Name(), "SKILL.md"))
			}
		}
	}

	// Single-skill plugin with root SKILL.md alongside an explicit plugin manifest.
	if len(out) == 0 && hasExplicit && pluginID != "" {
		addSkillFile(pluginID, filepath.Join(dir, "SKILL.md"))
	}

	sort.Slice(out, func(i, j int) bool { return out[i].slug < out[j].slug })
	return out, deduplicateStrings(warnings)
}

func parseSkillFrontmatter(mdPath, fallbackSlug string) (string, string) {
	fallbackName := humanizeSlug(fallbackSlug)
	data, err := os.ReadFile(mdPath)
	if err != nil {
		return fallbackName, ""
	}
	norm := strings.ReplaceAll(string(data), "\r\n", "\n")
	if !strings.HasPrefix(norm, "---\n") {
		return fallbackName, ""
	}
	rest := norm[len("---\n"):]
	idx := strings.Index(rest, "\n---")
	if idx < 0 {
		return fallbackName, ""
	}
	var meta struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
	}
	if err := yaml.Unmarshal([]byte(rest[:idx]), &meta); err != nil {
		return fallbackName, ""
	}
	name := strings.TrimSpace(meta.Name)
	if name == "" {
		name = fallbackName
	}
	return name, strings.TrimSpace(meta.Description)
}

func isRegularNonSymlink(p string) bool {
	info, err := os.Lstat(p)
	return err == nil && info.Mode()&os.ModeSymlink == 0 && info.Mode().IsRegular()
}

func readSafeJSONMap(p string) (map[string]any, bool) {
	info, err := os.Lstat(p)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() > maxManifestReadBytes {
		return nil, false
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, false
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, false
	}
	return doc, true
}

func resolveSafeRelativeJSON(baseDir, rawRel string) string {
	rel := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(rawRel)), "./")
	cleanRel, err := ValidateSafeRelPath(rel)
	if err != nil {
		return ""
	}
	absPath := filepath.Join(baseDir, filepath.FromSlash(cleanRel))
	if ensureContainedPath(baseDir, absPath) != nil || !isRegularNonSymlink(absPath) {
		return ""
	}
	return absPath
}

func resolveSafeRelativeDir(baseDir, rawRel string) string {
	rel := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(rawRel)), "./")
	cleanRel, err := ValidateSafeRelPath(rel)
	if err != nil {
		return ""
	}
	absPath := filepath.Join(baseDir, filepath.FromSlash(cleanRel))
	if ensureContainedPath(baseDir, absPath) != nil {
		return ""
	}
	info, err := os.Lstat(absPath)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return ""
	}
	return absPath
}

func firstNonEmptyString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

func comparePluginVersions(a, b string) int {
	aParts := parseVersionInts(a)
	bParts := parseVersionInts(b)
	for i := 0; i < len(aParts) || i < len(bParts); i++ {
		va, vb := 0, 0
		if i < len(aParts) {
			va = aParts[i]
		}
		if i < len(bParts) {
			vb = bParts[i]
		}
		if va != vb {
			if va > vb {
				return 1
			}
			return -1
		}
	}
	return strings.Compare(strings.TrimSpace(a), strings.TrimSpace(b))
}

func parseVersionInts(v string) []int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if v == "" {
		return nil
	}
	core, _, _ := strings.Cut(v, "-")
	fields := strings.Split(core, ".")
	out := make([]int, 0, len(fields))
	for _, f := range fields {
		n, err := strconv.Atoi(f)
		if err != nil {
			break
		}
		out = append(out, n)
	}
	return out
}

func stringInSlice(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}

func deduplicateStrings(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(items))
	var out []string
	for _, item := range items {
		t := strings.TrimSpace(item)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

func mergeUniqueWarnings(lists ...[]string) []string {
	var all []string
	for _, l := range lists {
		all = append(all, l...)
	}
	return deduplicateStrings(all)
}

func extractPluginStringSlice(raw any) []string {
	arr, ok := raw.([]any)
	if !ok || len(arr) == 0 {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		if item == nil {
			continue
		}
		s := strings.TrimSpace(fmt.Sprint(item))
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func trimNonEmptySlice(items []string) []string {
	var out []string
	for _, item := range items {
		t := strings.TrimSpace(item)
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}

func normalizePluginSlug(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = nonSlugChars.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-_")
	if len(s) > 64 {
		s = strings.Trim(s[:64], "-_")
	}
	return s
}

func ensureSkillFrontmatter(slug, name, desc, content string) string {
	norm := strings.ReplaceAll(content, "\r\n", "\n")
	trimmed := strings.TrimSpace(norm)
	if strings.HasPrefix(trimmed, "---\n") || trimmed == "---" {
		return strings.TrimRight(norm, "\n") + "\n"
	}
	if strings.TrimSpace(name) == "" {
		name = slug
	}
	var b strings.Builder
	b.WriteString("---\nname: ")
	b.WriteString(strings.ReplaceAll(name, "\n", " "))
	if strings.TrimSpace(desc) != "" {
		b.WriteString("\ndescription: ")
		b.WriteString(strings.ReplaceAll(strings.TrimSpace(desc), "\n", " "))
	}
	b.WriteString("\n---\n\n")
	b.WriteString(strings.TrimLeft(strings.TrimRight(norm, "\n"), "\n"))
	b.WriteByte('\n')
	return b.String()
}
