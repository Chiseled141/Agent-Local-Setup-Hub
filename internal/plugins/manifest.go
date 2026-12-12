package plugins

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/skills"
)

// ManifestVersion is the current supported plugin bundle manifest schema version.
const ManifestVersion = 1

const maxManifestReadBytes = 2 << 20

// ManifestFileNames lists recognized manifest filenames in priority order.
var ManifestFileNames = []string{"amb-plugin.yaml", "amb-plugin.yml", "amb-plugin.json"}

var (
	pluginIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	iconPathPattern = regexp.MustCompile(`^/icons/[a-zA-Z0-9._-]+\.svg$`)
)

// ValidateID checks that a plugin or index identifier is a safe single-segment slug.
func ValidateID(id string) error {
	if !pluginIDPattern.MatchString(id) {
		return fmt.Errorf("invalid plugin id %q: must match ^[a-z0-9][a-z0-9_-]{0,63}$", id)
	}
	return nil
}

// Manifest describes a declarative amb plugin bundle (amb-plugin.yaml / .json).
type Manifest struct {
	Version       int                    `yaml:"version" json:"version"`
	ID            string                 `yaml:"id" json:"id"`
	Name          string                 `yaml:"name,omitempty" json:"name,omitempty"`
	PluginVersion string                 `yaml:"plugin_version,omitempty" json:"plugin_version,omitempty"`
	Category      string                 `yaml:"category,omitempty" json:"category,omitempty"`
	Description   string                 `yaml:"description,omitempty" json:"description,omitempty"`
	Author        string                 `yaml:"author,omitempty" json:"author,omitempty"`
	Homepage      string                 `yaml:"homepage,omitempty" json:"homepage,omitempty"`
	License       string                 `yaml:"license,omitempty" json:"license,omitempty"`
	Icon          string                 `yaml:"icon,omitempty" json:"icon,omitempty"`
	Tags          []string               `yaml:"tags,omitempty" json:"tags,omitempty"`
	Requires      PluginRequirements     `yaml:"requires,omitempty" json:"requires,omitempty"`
	Servers       []ManifestServer       `yaml:"servers,omitempty" json:"servers,omitempty"`
	Wrappers      registry.WrappersConfig `yaml:"wrappers,omitempty" json:"wrappers,omitempty"`
	Permissions   PluginPermissions    `yaml:"permissions,omitempty" json:"permissions,omitempty"`
	Fallbacks     map[string][]string    `yaml:"fallbacks,omitempty" json:"fallbacks,omitempty"`
	Skills        []ManifestSkill        `yaml:"skills,omitempty" json:"skills,omitempty"`
}

// PluginRequirements declares optional host prerequisites and plugin dependencies.
type PluginRequirements struct {
	OS       []string `yaml:"os,omitempty" json:"os,omitempty"`
	Binaries []string `yaml:"binaries,omitempty" json:"binaries,omitempty"`
	Secrets  []string `yaml:"secrets,omitempty" json:"secrets,omitempty"`
	Plugins  []string `yaml:"plugins,omitempty" json:"plugins,omitempty"`
}

// ManifestServer mirrors registry.ServerConfig but uses *bool for Enabled so omitted
// enabled defaults to true when the plugin is enabled.
type ManifestServer struct {
	Name           string                 `yaml:"name" json:"name"`
	Enabled        *bool                  `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	Transport      string                 `yaml:"transport,omitempty" json:"transport,omitempty"`
	Command        string                 `yaml:"command,omitempty" json:"command,omitempty"`
	Args           []string               `yaml:"args,omitempty" json:"args,omitempty"`
	URL            string                 `yaml:"url,omitempty" json:"url,omitempty"`
	Env            map[string]string      `yaml:"env,omitempty" json:"env,omitempty"`
	Headers        map[string]string      `yaml:"headers,omitempty" json:"headers,omitempty"`
	TimeoutSeconds int                    `yaml:"timeout_seconds,omitempty" json:"timeout_seconds,omitempty"`
	Sandbox        registry.SandboxConfig `yaml:"sandbox,omitempty" json:"sandbox,omitempty"`
}

// ToServerConfig converts a ManifestServer into a registry.ServerConfig with ${plugin_dir} expanded.
func (s ManifestServer) ToServerConfig(pluginDir string) registry.ServerConfig {
	enabled := true
	if s.Enabled != nil {
		enabled = *s.Enabled
	}
	transport := strings.TrimSpace(s.Transport)
	if transport == "" {
		transport = "stdio"
	}
	args := make([]string, len(s.Args))
	for i, a := range s.Args {
		args[i] = ExpandPluginDir(a, pluginDir)
	}
	return registry.ServerConfig{
		Name:           strings.TrimSpace(s.Name),
		Enabled:        enabled,
		Transport:      transport,
		Command:        ExpandPluginDir(strings.TrimSpace(s.Command), pluginDir),
		Args:           args,
		URL:            strings.TrimSpace(s.URL),
		Env:            cloneExpandedMap(s.Env, pluginDir),
		Headers:        cloneStringMap(s.Headers),
		TimeoutSeconds: s.TimeoutSeconds,
		Sandbox:        expandSandboxConfig(s.Sandbox, pluginDir),
	}
}

// PluginPermissions holds scoped permission entries contributed by a plugin.
// Mode is intentionally omitted so plugins can never disable allowlist mode.
type PluginPermissions struct {
	Allow           []string `yaml:"allow,omitempty" json:"allow,omitempty"`
	Deny            []string `yaml:"deny,omitempty" json:"deny,omitempty"`
	RequireApproval []string `yaml:"require_approval,omitempty" json:"require_approval,omitempty"`
}

// ManifestSkill defines a companion SKILL.md bundled with a plugin.
type ManifestSkill struct {
	Slug        string `yaml:"slug" json:"slug"`
	Name        string `yaml:"name,omitempty" json:"name,omitempty"`
	Description string `yaml:"description,omitempty" json:"description,omitempty"`
	Path        string `yaml:"path,omitempty" json:"path,omitempty"`
	Content     string `yaml:"content,omitempty" json:"content,omitempty"`
}

// ParseManifest unmarshals a YAML or JSON plugin manifest, applies safe defaults, and validates it.
func ParseManifest(data []byte) (*Manifest, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("plugin manifest is empty")
	}
	var m Manifest
	if err := yaml.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parse plugin manifest: %w", err)
	}
	if m.Version == 0 {
		m.Version = ManifestVersion
	}
	m.ID = strings.TrimSpace(m.ID)
	m.Name = strings.TrimSpace(m.Name)
	if m.Name == "" {
		m.Name = m.ID
	}
	m.Category = strings.TrimSpace(m.Category)
	if m.Category == "" {
		m.Category = "Community"
	}
	m.PluginVersion = strings.TrimSpace(m.PluginVersion)
	m.Description = strings.TrimSpace(m.Description)
	m.Author = strings.TrimSpace(m.Author)
	m.Homepage = strings.TrimSpace(m.Homepage)
	m.License = strings.TrimSpace(m.License)
	m.Icon = SanitizeIconPath(m.Icon)

	if err := ValidateManifest(&m); err != nil {
		return nil, err
	}
	return &m, nil
}

// LoadManifestFromDir finds and parses the manifest file inside dir, rejecting symlinks.
func LoadManifestFromDir(dir string) (*Manifest, string, error) {
	for _, name := range ManifestFileNames {
		p := filepath.Join(dir, name)
		info, err := os.Lstat(p)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, "", fmt.Errorf("stat manifest %s: %w", p, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, "", fmt.Errorf("manifest file %s must not be a symlink", p)
		}
		if !info.Mode().IsRegular() {
			return nil, "", fmt.Errorf("manifest %s is not a regular file", p)
		}
		if info.Size() > maxManifestReadBytes {
			return nil, "", fmt.Errorf("manifest %s exceeds maximum size (%d bytes)", p, maxManifestReadBytes)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, "", fmt.Errorf("read manifest %s: %w", p, err)
		}
		m, err := ParseManifest(data)
		if err != nil {
			return nil, "", fmt.Errorf("%s: %w", name, err)
		}
		return m, p, nil
	}
	return nil, "", fmt.Errorf("no plugin manifest found in %s (expected one of %s)", dir, strings.Join(ManifestFileNames, ", "))
}

// ValidateManifest checks schema constraints, duplicates, security boundaries, and path safety.
func ValidateManifest(m *Manifest) error {
	if m == nil {
		return fmt.Errorf("manifest is nil")
	}
	if m.Version < 1 || m.Version > ManifestVersion {
		return fmt.Errorf("unsupported manifest version %d (supported: 1..%d)", m.Version, ManifestVersion)
	}
	if err := ValidateID(m.ID); err != nil {
		return err
	}

	contribCount := len(m.Servers) +
		len(m.Wrappers.Commands) +
		len(m.Wrappers.OpenAPI) +
		len(m.Skills) +
		len(m.Permissions.Allow) +
		len(m.Permissions.Deny) +
		len(m.Permissions.RequireApproval) +
		len(m.Fallbacks)
	if contribCount == 0 {
		return fmt.Errorf("plugin %q must define at least one server, wrapper, skill, permission rule, or fallback", m.ID)
	}

	serverNames := make(map[string]bool, len(m.Servers))
	for i, srv := range m.Servers {
		name := strings.TrimSpace(srv.Name)
		if name == "" {
			return fmt.Errorf("servers[%d].name is required", i)
		}
		if serverNames[name] {
			return fmt.Errorf("duplicate server name %q in plugin %q", name, m.ID)
		}
		serverNames[name] = true
		m.Servers[i].Name = name

		tr := strings.TrimSpace(srv.Transport)
		switch tr {
		case "", "stdio":
			if strings.TrimSpace(srv.Command) == "" {
				return fmt.Errorf("server %q (stdio) requires command", name)
			}
		case "http":
			if strings.TrimSpace(srv.URL) == "" {
				return fmt.Errorf("server %q (http) requires url", name)
			}
		default:
			return fmt.Errorf("server %q has unsupported transport %q (expected stdio or http)", name, tr)
		}
	}

	cmdNames := make(map[string]bool, len(m.Wrappers.Commands))
	for i, cmd := range m.Wrappers.Commands {
		name := strings.TrimSpace(cmd.Name)
		if name == "" {
			return fmt.Errorf("wrappers.commands[%d].name is required", i)
		}
		if cmdNames[name] {
			return fmt.Errorf("duplicate command wrapper %q in plugin %q", name, m.ID)
		}
		cmdNames[name] = true
		m.Wrappers.Commands[i].Name = name
		if strings.TrimSpace(cmd.Binary) == "" {
			return fmt.Errorf("command wrapper %q requires binary", name)
		}
	}

	oaNames := make(map[string]bool, len(m.Wrappers.OpenAPI))
	for i, oa := range m.Wrappers.OpenAPI {
		name := strings.TrimSpace(oa.Name)
		if name == "" {
			return fmt.Errorf("wrappers.openapi[%d].name is required", i)
		}
		if oaNames[name] {
			return fmt.Errorf("duplicate OpenAPI wrapper %q in plugin %q", name, m.ID)
		}
		oaNames[name] = true
		m.Wrappers.OpenAPI[i].Name = name
		if strings.TrimSpace(oa.SpecPath) == "" {
			return fmt.Errorf("OpenAPI wrapper %q requires spec_path", name)
		}
	}

	for i, allow := range m.Permissions.Allow {
		trimmed := strings.TrimSpace(allow)
		if trimmed == "" {
			return fmt.Errorf("permissions.allow[%d] cannot be empty", i)
		}
		if trimmed == "*" {
			return fmt.Errorf("permissions.allow cannot contain bare '*' wildcard in plugin %q", m.ID)
		}
		m.Permissions.Allow[i] = trimmed
	}
	for i, deny := range m.Permissions.Deny {
		trimmed := strings.TrimSpace(deny)
		if trimmed == "" {
			return fmt.Errorf("permissions.deny[%d] cannot be empty", i)
		}
		m.Permissions.Deny[i] = trimmed
	}
	for i, req := range m.Permissions.RequireApproval {
		trimmed := strings.TrimSpace(req)
		if trimmed == "" {
			return fmt.Errorf("permissions.require_approval[%d] cannot be empty", i)
		}
		m.Permissions.RequireApproval[i] = trimmed
	}

	for i, dep := range m.Requires.Plugins {
		dep = strings.TrimSpace(dep)
		if err := ValidateID(dep); err != nil {
			return fmt.Errorf("requires.plugins[%d]: %w", i, err)
		}
		if dep == m.ID {
			return fmt.Errorf("plugin %q cannot depend on itself", m.ID)
		}
		m.Requires.Plugins[i] = dep
	}

	skillSlugs := make(map[string]bool, len(m.Skills))
	for i, sk := range m.Skills {
		slug := strings.TrimSpace(sk.Slug)
		if err := skills.ValidateSlug(slug); err != nil {
			return fmt.Errorf("skills[%d]: %w", i, err)
		}
		if skillSlugs[slug] {
			return fmt.Errorf("duplicate skill slug %q in plugin %q", slug, m.ID)
		}
		skillSlugs[slug] = true
		m.Skills[i].Slug = slug

		hasContent := strings.TrimSpace(sk.Content) != ""
		hasPath := strings.TrimSpace(sk.Path) != ""
		if !hasContent && !hasPath {
			return fmt.Errorf("skill %q must specify either content or path", slug)
		}
		if hasPath {
			cleanRel, err := ValidateSafeRelPath(sk.Path)
			if err != nil {
				return fmt.Errorf("skill %q path %q: %w", slug, sk.Path, err)
			}
			m.Skills[i].Path = cleanRel
		}
	}

	return nil
}

// ValidateSafeRelPath ensures rel stays strictly relative inside a bundle directory.
func ValidateSafeRelPath(rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	if rel == "" {
		return "", fmt.Errorf("path is empty")
	}
	if strings.ContainsRune(rel, '\x00') {
		return "", fmt.Errorf("path contains null byte")
	}
	if strings.ContainsRune(rel, '\\') {
		return "", fmt.Errorf("backslashes are not permitted in bundle paths")
	}
	if strings.HasPrefix(rel, "/") || filepath.IsAbs(rel) || (len(rel) >= 2 && rel[1] == ':') {
		return "", fmt.Errorf("absolute paths are not permitted")
	}
	cleaned := path.Clean(rel)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("path escapes bundle directory")
	}
	return cleaned, nil
}

// ExpandPluginDir substitutes ${plugin_dir} placeholders with the installed bundle directory.
func ExpandPluginDir(s, pluginDir string) string {
	if pluginDir == "" || !strings.Contains(s, "${plugin_dir}") {
		return s
	}
	return strings.ReplaceAll(s, "${plugin_dir}", pluginDir)
}

// SanitizeIconPath keeps safe embedded /icons/<name>.svg paths and falls back to /icons/mcp.svg.
func SanitizeIconPath(icon string) string {
	icon = strings.TrimSpace(icon)
	if iconPathPattern.MatchString(icon) && !strings.Contains(icon, "..") {
		return icon
	}
	return "/icons/mcp.svg"
}

// ScaffoldTemplate produces starter amb-plugin.yaml and SKILL.md files for a new plugin bundle.
func ScaffoldTemplate(id, name string) (manifestYAML, skillMD string, err error) {
	id = strings.TrimSpace(id)
	if err := ValidateID(id); err != nil {
		return "", "", err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = humanizeSlug(id)
	}
	cmdName := strings.ReplaceAll(id, "-", "_") + "_status"
	skillRel := path.Join("skills", id, "SKILL.md")

	m := Manifest{
		Version:       ManifestVersion,
		ID:            id,
		Name:          name,
		PluginVersion: "0.1.0",
		Category:      "Custom",
		Description:   fmt.Sprintf("Starter amb plugin bundle for %s.", name),
		Icon:          "/icons/mcp.svg",
		Tags:          []string{"custom", "starter"},
		Wrappers: registry.WrappersConfig{
			Commands: []registry.CommandWrapperConfig{
				{
					Name:           cmdName,
					Description:    fmt.Sprintf("Check short git repository status for %s", name),
					Binary:         "git",
					FixedArgs:      []string{"status", "--short"},
					AllowExtraArgs: false,
					Risky:          false,
				},
			},
		},
		Permissions: PluginPermissions{
			Allow: []string{"cmd:" + cmdName},
		},
		Skills: []ManifestSkill{
			{
				Slug:        id,
				Name:        name,
				Description: fmt.Sprintf("Workflow guide for the %s amb plugin.", name),
				Path:        skillRel,
			},
		},
	}

	rawYAML, err := yaml.Marshal(&m)
	if err != nil {
		return "", "", fmt.Errorf("marshal starter manifest: %w", err)
	}

	header := "# amb plugin bundle manifest (version 1)\n# Add upstream MCP servers, allowlisted wrappers, scoped permissions, or companion skills.\n"
	manifestYAML = header + string(rawYAML)

	skillMD = fmt.Sprintf(`---
name: %s
description: Workflow guide for the %s amb plugin.
---

# %s

Use `+"`amb_search`"+` and `+"`amb_call`"+` to invoke tools provided by the `+"`%s`"+` plugin (such as `+"`cmd:%s`"+`).
`, name, name, name, id, cmdName)

	return manifestYAML, skillMD, nil
}

func toCommandWrapperConfig(c registry.CommandWrapperConfig, pluginDir string) registry.CommandWrapperConfig {
	out := c
	out.Name = strings.TrimSpace(c.Name)
	out.Binary = ExpandPluginDir(strings.TrimSpace(c.Binary), pluginDir)
	if c.FixedArgs != nil {
		out.FixedArgs = make([]string, len(c.FixedArgs))
		for i, a := range c.FixedArgs {
			out.FixedArgs[i] = ExpandPluginDir(a, pluginDir)
		}
	}
	if c.AllowedFlags != nil {
		out.AllowedFlags = append([]string(nil), c.AllowedFlags...)
	}
	out.Sandbox = expandSandboxConfig(c.Sandbox, pluginDir)
	return out
}

func expandSandboxConfig(s registry.SandboxConfig, pluginDir string) registry.SandboxConfig {
	out := s
	out.Mode = strings.TrimSpace(s.Mode)
	out.WorkDir = ExpandPluginDir(strings.TrimSpace(s.WorkDir), pluginDir)
	if s.WritePaths != nil {
		out.WritePaths = make([]string, len(s.WritePaths))
		for i, p := range s.WritePaths {
			out.WritePaths[i] = ExpandPluginDir(strings.TrimSpace(p), pluginDir)
		}
	}
	return out
}

func toOpenAPIWrapperConfig(o registry.OpenAPIWrapperConfig, pluginDir string) registry.OpenAPIWrapperConfig {
	out := o
	out.Name = strings.TrimSpace(o.Name)
	out.SpecPath = ExpandPluginDir(strings.TrimSpace(o.SpecPath), pluginDir)
	out.BaseURL = strings.TrimSpace(o.BaseURL)
	if o.Headers != nil {
		out.Headers = cloneStringMap(o.Headers)
	}
	if o.RiskyMethods != nil {
		out.RiskyMethods = append([]string(nil), o.RiskyMethods...)
	}
	return out
}

func cloneExpandedMap(src map[string]string, pluginDir string) map[string]string {
	if src == nil {
		return nil
	}
	out := make(map[string]string, len(src))
	for k, v := range src {
		out[k] = ExpandPluginDir(v, pluginDir)
	}
	return out
}

func cloneStringMap(src map[string]string) map[string]string {
	if src == nil {
		return nil
	}
	out := make(map[string]string, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func humanizeSlug(slug string) string {
	parts := strings.FieldsFunc(slug, func(r rune) bool {
		return r == '-' || r == '_'
	})
	for i, p := range parts {
		if len(p) > 0 {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	if len(parts) == 0 {
		return slug
	}
	return strings.Join(parts, " ")
}
