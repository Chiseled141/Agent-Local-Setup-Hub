package skills

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/skills"
)

var slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

var canonicalAgents = []string{"claude", "codex", "gemini", "opencode", "hermes"}

// DefaultAmbSkillMD is shared by the catalog and one-click setup.
var DefaultAmbSkillMD = ambskill.Markdown

// SkillInfo describes a local skill stored in the amb hub and/or agent skills directories.
type SkillInfo struct {
	Slug        string            `json:"slug"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Content     string            `json:"content"`
	InHub       bool              `json:"in_hub"`
	Agents      []string          `json:"agents"`
	SourcePath  string            `json:"source_path"`
	SourcePaths map[string]string `json:"source_paths,omitempty"`
	FileCount   int               `json:"file_count"`
}

// Keep the first discovered folder per agent when multiple copies share a slug.
func (s *SkillInfo) addSource(agent, dir string) {
	s.Agents = appendUniqueString(s.Agents, agent)
	if s.SourcePaths == nil {
		s.SourcePaths = make(map[string]string)
	}
	if s.SourcePaths[agent] == "" {
		s.SourcePaths[agent] = dir
	}
}

// SyncResult records the copy-sync outcome for one skill against one agent target.
type SyncResult struct {
	Slug    string `json:"slug"`
	Agent   string `json:"agent"`
	Path    string `json:"path"`
	Action  string `json:"action"` // "created", "updated", "unchanged", "removed", "dry-run"
	Message string `json:"message,omitempty"`
}

// ListResponse is returned by List with hub/target paths and merged skills.
type ListResponse struct {
	HubDir  string            `json:"hub_dir"`
	Targets map[string]string `json:"targets"`
	Skills  []SkillInfo       `json:"skills"`
}

// ValidateSlug checks that slug is safe as a single directory component.
func ValidateSlug(slug string) error {
	if !slugPattern.MatchString(slug) {
		return fmt.Errorf("invalid skill slug %q: must match ^[a-z0-9][a-z0-9_-]{0,63}$", slug)
	}
	return nil
}

func targetSkillsDir(adapter platform.Adapter, agent string) (string, string, error) {
	switch strings.ToLower(strings.TrimSpace(agent)) {
	case "claude", "claude-code":
		dir, err := adapter.ClaudeSkillsDir()
		return "claude", dir, err
	case "codex", "codex-cli":
		dir, err := adapter.CodexSkillsDir()
		return "codex", dir, err
	case "gemini", "gemini-cli":
		dir, err := adapter.GeminiSkillsDir()
		return "gemini", dir, err
	case "opencode", "open-code":
		dir, err := adapter.OpenCodeSkillsDir()
		return "opencode", dir, err
	case "hermes", "hermesagent", "hermes-agent":
		dir, err := adapter.HermesSkillsDir()
		return "hermes", dir, err
	case "agents", ".agents", "shared":
		dir, err := adapter.SharedSkillsDir()
		return "agents", dir, err
	default:
		return "", "", fmt.Errorf("unknown skills target agent %q", agent)
	}
}

func normalizeTargets(targets []string) ([]string, error) {
	if len(targets) == 0 {
		return append([]string(nil), canonicalAgents...), nil
	}
	seen := make(map[string]bool, len(targets))
	out := make([]string, 0, len(targets))
	for _, t := range targets {
		canon, _, err := targetSkillsDir(&noopErrorAdapter{}, t)
		if err != nil {
			return nil, err
		}
		if !seen[canon] {
			seen[canon] = true
			out = append(out, canon)
		}
	}
	return out, nil
}

type noopErrorAdapter struct{ platform.Adapter }

func (*noopErrorAdapter) ClaudeSkillsDir() (string, error)   { return "", nil }
func (*noopErrorAdapter) CodexSkillsDir() (string, error)    { return "", nil }
func (*noopErrorAdapter) GeminiSkillsDir() (string, error)   { return "", nil }
func (*noopErrorAdapter) OpenCodeSkillsDir() (string, error) { return "", nil }
func (*noopErrorAdapter) HermesSkillsDir() (string, error)   { return "", nil }
func (*noopErrorAdapter) SharedSkillsDir() (string, error)   { return "", nil }

// List scans the amb hub skills directory, Claude/Codex/Gemini/OpenCode/Hermes skills directories,
// and the cross-agent shared directory (~/.agents/skills).
// Symlinks and hidden directories (such as .trash, .system, .git) are skipped.
func List(adapter platform.Adapter) (*ListResponse, error) {
	hubDir, err := adapter.SkillsDir()
	if err != nil {
		return nil, err
	}
	scanAgents := append(append([]string(nil), canonicalAgents...), "agents")
	targets := make(map[string]string, len(scanAgents))
	for _, agent := range scanAgents {
		_, dir, err := targetSkillsDir(adapter, agent)
		if err != nil {
			return nil, err
		}
		targets[agent] = dir
	}

	merged := make(map[string]*SkillInfo)

	hubFound, err := scanSkillsRoot(hubDir)
	if err != nil {
		return nil, err
	}
	for slug, info := range hubFound {
		info.InHub = true
		info.Agents = []string{}
		merged[slug] = info
	}

	for _, agent := range scanAgents {
		found, err := scanSkillsRoot(targets[agent])
		if err != nil {
			return nil, err
		}
		for slug, info := range found {
			if cur, ok := merged[slug]; ok {
				cur.addSource(agent, info.SourcePath)
			} else {
				info.InHub = false
				info.addSource(agent, info.SourcePath)
				merged[slug] = info
			}
		}
	}

	if home, err := adapter.HomeDir(); err == nil && home != "" {
		for _, extra := range extraSkillRoots(home) {
			found, err := scanSkillsRoot(extra.rel)
			if err != nil {
				continue
			}
			for slug, info := range found {
				if cur, ok := merged[slug]; ok {
					cur.addSource(extra.id, info.SourcePath)
				} else {
					info.InHub = false
					info.addSource(extra.id, info.SourcePath)
					merged[slug] = info
				}
			}
		}
	}

	out := make([]SkillInfo, 0, len(merged))
	for _, info := range merged {
		if info.Agents == nil {
			info.Agents = []string{}
		}
		out = append(out, *info)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].InHub != out[j].InHub {
			return out[i].InHub
		}
		return out[i].Slug < out[j].Slug
	})

	return &ListResponse{
		HubDir:  hubDir,
		Targets: targets,
		Skills:  out,
	}, nil
}

// Save writes or updates a skill's SKILL.md in the amb hub atomically.
func Save(adapter platform.Adapter, slug, name, description, content string) (*SkillInfo, error) {
	slug = strings.TrimSpace(slug)
	if err := ValidateSlug(slug); err != nil {
		return nil, err
	}
	hubDir, err := adapter.SkillsDir()
	if err != nil {
		return nil, err
	}
	skillDir := filepath.Join(hubDir, slug)
	if err := ensureNotSymlinkDir(skillDir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		return nil, err
	}

	formatted := formatSkillMarkdown(slug, name, description, content)
	skillFile := filepath.Join(skillDir, "SKILL.md")
	if err := atomicWriteFile(skillFile, []byte(formatted), 0o644); err != nil {
		return nil, err
	}
	return lookupSkill(adapter, slug)
}

// SeedBuiltinAmb saves the built-in amb skill template into the hub.
func SeedBuiltinAmb(adapter platform.Adapter) (*SkillInfo, error) {
	return Save(adapter, "amb", "amb", "", DefaultAmbSkillMD)
}

// Delete removes a skill folder from the amb hub only (leaving agent copies untouched).
func Delete(adapter platform.Adapter, slug string) error {
	slug = strings.TrimSpace(slug)
	if err := ValidateSlug(slug); err != nil {
		return err
	}
	hubDir, err := adapter.SkillsDir()
	if err != nil {
		return err
	}
	skillDir := filepath.Join(hubDir, slug)
	if _, err := os.Lstat(skillDir); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("skill %q not found in hub", slug)
		}
		return err
	}
	return os.RemoveAll(skillDir)
}

// ImportFromAgent copy-imports a skill directory from an agent's skills directory into the hub.
func ImportFromAgent(adapter platform.Adapter, slug, agent string) (*SkillInfo, error) {
	slug = strings.TrimSpace(slug)
	if err := ValidateSlug(slug); err != nil {
		return nil, err
	}
	canon, agentRoot, err := targetSkillsDir(adapter, agent)
	if err != nil {
		return nil, err
	}
	srcDir := filepath.Join(agentRoot, slug)
	if !hasRegularSkillMD(srcDir) {
		return nil, fmt.Errorf("skill %q not found in %s", slug, canon)
	}
	files, err := collectRegularFiles(srcDir)
	if err != nil {
		return nil, err
	}
	hubDir, err := adapter.SkillsDir()
	if err != nil {
		return nil, err
	}
	dstDir := filepath.Join(hubDir, slug)
	if err := ensureNotSymlinkDir(dstDir); err != nil {
		return nil, err
	}
	if _, _, err := writeRegularFiles(files, dstDir, true); err != nil {
		return nil, err
	}
	return lookupSkill(adapter, slug)
}

// Sync copies hub skills (never via symlinks) into selected agent skills directories.
// If slugs is empty, all skills in the hub are synced.
func Sync(adapter platform.Adapter, slugs, targets []string, dryRun bool) ([]SyncResult, error) {
	canonTargets, err := normalizeTargets(targets)
	if err != nil {
		return nil, err
	}
	hubDir, err := adapter.SkillsDir()
	if err != nil {
		return nil, err
	}

	targetSlugs, err := resolveHubSlugs(hubDir, slugs)
	if err != nil {
		return nil, err
	}

	results := make([]SyncResult, 0, len(targetSlugs)*len(canonTargets))
	for _, slug := range targetSlugs {
		srcDir := filepath.Join(hubDir, slug)
		hubFiles, err := collectRegularFiles(srcDir)
		if err != nil {
			return results, err
		}
		if _, hasMD := hubFiles["SKILL.md"]; !hasMD {
			return results, fmt.Errorf("skill %q in hub has no regular SKILL.md", slug)
		}

		for _, agent := range canonTargets {
			_, agentRoot, err := targetSkillsDir(adapter, agent)
			if err != nil {
				return results, err
			}
			dstDir := filepath.Join(agentRoot, slug)
			res, err := syncOneSkill(adapter, slug, agent, hubFiles, dstDir, dryRun)
			if err != nil {
				return results, err
			}
			results = append(results, res)
		}
	}
	return results, nil
}

// Unsync removes a skill copy from selected agent directories after backing up its SKILL.md.
func Unsync(adapter platform.Adapter, slug string, targets []string, dryRun bool) ([]SyncResult, error) {
	slug = strings.TrimSpace(slug)
	if err := ValidateSlug(slug); err != nil {
		return nil, err
	}
	canonTargets, err := normalizeTargets(targets)
	if err != nil {
		return nil, err
	}

	results := make([]SyncResult, 0, len(canonTargets))
	for _, agent := range canonTargets {
		_, agentRoot, err := targetSkillsDir(adapter, agent)
		if err != nil {
			return results, err
		}
		dstDir := filepath.Join(agentRoot, slug)
		info, err := os.Lstat(dstDir)
		if err != nil {
			if os.IsNotExist(err) {
				results = append(results, SyncResult{Slug: slug, Agent: agent, Path: dstDir, Action: "unchanged"})
				continue
			}
			return results, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return results, fmt.Errorf("refusing to remove symlinked skill directory %s", dstDir)
		}
		if dryRun {
			results = append(results, SyncResult{
				Slug:    slug,
				Agent:   agent,
				Path:    dstDir,
				Action:  "dry-run",
				Message: "would remove skill copy",
			})
			continue
		}
		if err := backupSkillMD(adapter, agent, slug, filepath.Join(dstDir, "SKILL.md")); err != nil {
			return results, err
		}
		if err := os.RemoveAll(dstDir); err != nil {
			return results, err
		}
		results = append(results, SyncResult{Slug: slug, Agent: agent, Path: dstDir, Action: "removed"})
	}
	return results, nil
}

func resolveHubSlugs(hubDir string, slugs []string) ([]string, error) {
	if len(slugs) > 0 {
		seen := make(map[string]bool, len(slugs))
		out := make([]string, 0, len(slugs))
		for _, s := range slugs {
			s = strings.TrimSpace(s)
			if err := ValidateSlug(s); err != nil {
				return nil, err
			}
			if !hasRegularSkillMD(filepath.Join(hubDir, s)) {
				return nil, fmt.Errorf("skill %q not found in hub", s)
			}
			if !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
		return out, nil
	}
	found, err := scanSkillsRoot(hubDir)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(found))
	for slug := range found {
		out = append(out, slug)
	}
	sort.Strings(out)
	return out, nil
}

func syncOneSkill(adapter platform.Adapter, slug, agent string, hubFiles map[string][]byte, dstDir string, dryRun bool) (SyncResult, error) {
	if err := ensureNotSymlinkDir(dstDir); err != nil {
		return SyncResult{}, err
	}
	info, err := os.Lstat(dstDir)
	existed := err == nil
	if err != nil && !os.IsNotExist(err) {
		return SyncResult{}, err
	}
	if existed && !info.IsDir() {
		return SyncResult{}, fmt.Errorf("destination %s exists and is not a directory", dstDir)
	}

	if existed {
		dstFiles, err := collectRegularFiles(dstDir)
		if err != nil {
			return SyncResult{}, err
		}
		if mapsEqualBytes(hubFiles, dstFiles) {
			return SyncResult{Slug: slug, Agent: agent, Path: dstDir, Action: "unchanged"}, nil
		}
		if dryRun {
			return SyncResult{Slug: slug, Agent: agent, Path: dstDir, Action: "dry-run", Message: "would update skill copy"}, nil
		}
		if err := backupSkillMD(adapter, agent, slug, filepath.Join(dstDir, "SKILL.md")); err != nil {
			return SyncResult{}, err
		}
		if _, _, err := writeRegularFiles(hubFiles, dstDir, true); err != nil {
			return SyncResult{}, err
		}
		return SyncResult{Slug: slug, Agent: agent, Path: dstDir, Action: "updated"}, nil
	}

	if dryRun {
		return SyncResult{Slug: slug, Agent: agent, Path: dstDir, Action: "dry-run", Message: "would create skill copy"}, nil
	}
	if _, _, err := writeRegularFiles(hubFiles, dstDir, false); err != nil {
		return SyncResult{}, err
	}
	return SyncResult{Slug: slug, Agent: agent, Path: dstDir, Action: "created"}, nil
}

func lookupSkill(adapter platform.Adapter, slug string) (*SkillInfo, error) {
	listed, err := List(adapter)
	if err != nil {
		return nil, err
	}
	for i := range listed.Skills {
		if listed.Skills[i].Slug == slug {
			cp := listed.Skills[i]
			return &cp, nil
		}
	}
	return nil, fmt.Errorf("skill %q not found", slug)
}

func scanSkillsRoot(root string) (map[string]*SkillInfo, error) {
	out := make(map[string]*SkillInfo)
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return nil, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		if ValidateSlug(name) != nil {
			continue
		}
		skillDir := filepath.Join(root, name)
		linfo, err := os.Lstat(skillDir)
		if err != nil || linfo.Mode()&os.ModeSymlink != 0 || !linfo.IsDir() {
			continue
		}
		skillFile := filepath.Join(skillDir, "SKILL.md")
		finfo, err := os.Lstat(skillFile)
		if err != nil || finfo.Mode()&os.ModeSymlink != 0 || !finfo.Mode().IsRegular() {
			continue
		}
		rawBytes, err := os.ReadFile(skillFile)
		if err != nil {
			continue
		}
		files, err := collectRegularFiles(skillDir)
		if err != nil {
			continue
		}
		raw := string(rawBytes)
		title, desc := parseSkillMarkdown(raw, name)
		out[name] = &SkillInfo{
			Slug:        name,
			Name:        title,
			Description: desc,
			Content:     raw,
			SourcePath:  skillDir,
			FileCount:   len(files),
		}
	}
	return out, nil
}

func hasRegularSkillMD(dir string) bool {
	dinfo, err := os.Lstat(dir)
	if err != nil || dinfo.Mode()&os.ModeSymlink != 0 || !dinfo.IsDir() {
		return false
	}
	finfo, err := os.Lstat(filepath.Join(dir, "SKILL.md"))
	return err == nil && finfo.Mode()&os.ModeSymlink == 0 && finfo.Mode().IsRegular()
}

func ensureNotSymlinkDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing symlink skill path %s (symlinks are disabled)", dir)
	}
	return nil
}

func collectRegularFiles(root string) (map[string][]byte, error) {
	files := make(map[string][]byte)
	var walk func(rel string) error
	walk = func(rel string) error {
		cur := root
		if rel != "" {
			cur = filepath.Join(root, rel)
		}
		entries, err := os.ReadDir(cur)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			name := entry.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			full := filepath.Join(cur, name)
			info, err := os.Lstat(full)
			if err != nil {
				return err
			}
			if info.Mode()&os.ModeSymlink != 0 {
				continue
			}
			nextRel := name
			if rel != "" {
				nextRel = filepath.Join(rel, name)
			}
			if info.IsDir() {
				if err := walk(nextRel); err != nil {
					return err
				}
				continue
			}
			if !info.Mode().IsRegular() {
				continue
			}
			data, err := os.ReadFile(full)
			if err != nil {
				return err
			}
			files[filepath.ToSlash(nextRel)] = data
		}
		return nil
	}
	if err := walk(""); err != nil {
		return nil, err
	}
	return files, nil
}

func writeRegularFiles(files map[string][]byte, dstDir string, prune bool) (bool, bool, error) {
	existed := false
	if _, err := os.Lstat(dstDir); err == nil {
		existed = true
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return false, existed, err
	}
	if prune && existed {
		existing, err := collectRegularFiles(dstDir)
		if err != nil {
			return false, existed, err
		}
		for rel := range existing {
			if _, keep := files[rel]; !keep {
				_ = os.Remove(filepath.Join(dstDir, filepath.FromSlash(rel)))
			}
		}
	}
	rels := make([]string, 0, len(files))
	for rel := range files {
		rels = append(rels, rel)
	}
	sort.Strings(rels)

	for _, rel := range rels {
		target := filepath.Join(dstDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return false, existed, err
		}
		if err := atomicWriteFile(target, files[rel], 0o644); err != nil {
			return false, existed, err
		}
	}
	return true, existed, nil
}

func mapsEqualBytes(a, b map[string][]byte) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		vb, ok := b[k]
		if !ok || !bytes.Equal(va, vb) {
			return false
		}
	}
	return true
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".amb-skill-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func backupSkillMD(adapter platform.Adapter, agent, slug, srcPath string) error {
	raw, err := os.ReadFile(srcPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	bdir, err := adapter.BackupDir()
	if err != nil {
		return nil
	}
	if err := os.MkdirAll(bdir, 0o700); err != nil {
		return err
	}
	name := fmt.Sprintf("skill-%s-%s-%s.SKILL.md.bak", agent, slug, time.Now().UTC().Format("20060102-150405.000"))
	return os.WriteFile(filepath.Join(bdir, name), raw, 0o600)
}

func parseSkillMarkdown(raw, fallbackSlug string) (string, string) {
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	name := ""
	desc := ""
	body := norm

	if strings.HasPrefix(norm, "---\n") {
		rest := norm[len("---\n"):]
		idx := strings.Index(rest, "\n---")
		if idx >= 0 {
			fmText := rest[:idx]
			after := rest[idx+len("\n---"):]
			body = strings.TrimPrefix(after, "\n")
			var meta map[string]any
			if err := yaml.Unmarshal([]byte(fmText), &meta); err == nil {
				if v, ok := meta["name"].(string); ok {
					name = strings.TrimSpace(v)
				}
				if v, ok := meta["description"].(string); ok {
					desc = strings.TrimSpace(v)
				}
			}
		}
	}

	if name == "" {
		name = fallbackSlug
	}
	if desc == "" {
		for _, line := range strings.Split(body, "\n") {
			t := strings.TrimSpace(line)
			if t == "" || strings.HasPrefix(t, "#") {
				continue
			}
			desc = t
			break
		}
	}
	return name, desc
}

func formatSkillMarkdown(slug, name, description, content string) string {
	norm := strings.ReplaceAll(content, "\r\n", "\n")
	trimmed := strings.TrimSpace(norm)
	if strings.HasPrefix(trimmed, "---\n") || trimmed == "---" {
		return strings.TrimRight(norm, "\n") + "\n"
	}
	if strings.TrimSpace(name) == "" {
		name = slug
	}
	type fm struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description,omitempty"`
	}
	fmBytes, _ := yaml.Marshal(fm{
		Name:        strings.TrimSpace(name),
		Description: strings.TrimSpace(description),
	})
	body := strings.TrimRight(norm, "\n")
	if strings.TrimSpace(body) == "" {
		body = fmt.Sprintf("# %s", strings.TrimSpace(name))
	}
	return fmt.Sprintf("---\n%s---\n\n%s\n", string(fmBytes), strings.TrimLeft(body, "\n"))
}
